package server

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/connector"
	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
)

const tierSetting = "archive.tiers.v1"

type tierNode struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Location   string `json:"location"`
	Kind       string `json:"kind"`
	Online     bool   `json:"online"`
	Count      int    `json:"count"`
	Bytes      int64  `json:"bytes"`
	CanRelease bool   `json:"can_release"`
	CanTarget  bool   `json:"can_target"`
}

type tierLayout struct {
	Workspace string            `json:"workspace,omitempty"`
	Levels    [][]string        `json:"levels"`
	Release   map[string]string `json:"release"`
}

type tierState struct {
	WorkspaceAuto     bool `json:"workspace_auto,omitempty"`
	WorkspaceDisabled bool `json:"workspace_disabled,omitempty"`
	binding           *workspaceBinding
	workspaceBlocked  bool
	Revision          string     `json:"revision"`
	Nodes             []tierNode `json:"nodes"`
	Layout            tierLayout `json:"layout"`
	Warnings          []string   `json:"warnings"`
}

type savedTiers struct {
	Default   bool              `json:",omitempty"`
	Binding   *workspaceBinding `json:",omitempty"`
	Inventory string
	Layout    tierLayout
}

func tierDigest(v any) string {
	b, _ := json.Marshal(v)
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

// Never pass URL credentials or signed query parameters to the desktop.
func tierLabel(v string) string {
	if !strings.Contains(v, "://") {
		return v
	}
	u, err := url.Parse(v)
	if err != nil || u.Scheme == "" {
		return ""
	}
	u.User = nil
	u.RawQuery = ""
	u.Fragment = ""
	u.ForceQuery = false
	return u.String()
}

func tierLocalPath(path string) bool {
	if !filepath.IsAbs(path) || filepath.Dir(path) == path {
		return false
	}
	for _, part := range strings.Split(filepath.ToSlash(path), "/") {
		if strings.HasSuffix(strings.ToLower(part), ".photoslibrary") || strings.EqualFold(part, ".HomeRoll-Trash") {
			return false
		}
	}
	return true
}

func (s *Server) loadTierState() (tierState, error) {
	state := tierState{Nodes: []tierNode{}, Warnings: []string{}, Layout: tierLayout{Levels: [][]string{{}, {}}, Release: map[string]string{}}}
	cfg, err := s.db.GetArchiveConfig()
	if err != nil {
		return state, err
	}
	sources, err := s.db.ListSources()
	if err != nil {
		return state, err
	}
	stats, err := s.db.ListSourceStats()
	if err != nil {
		return state, err
	}
	sort.Slice(sources, func(i, j int) bool { return sources[i].ID < sources[j].ID })
	// A scan is read-only for every source. Only ordinary local directories can
	// participate in a separately confirmed write or release.
	local := cfg.TargetLocation != "" && (cfg.TargetKind == domain.SourceLocal || cfg.TargetKind == domain.ArchiveBoth)
	cloud := cfg.Cloud != nil && cfg.CloudLocation != "" && (cfg.TargetKind == domain.SourceS3OSS || cfg.TargetKind == domain.ArchiveBoth)
	var cloudSource string
	if cloud {
		loc, e := connector.ArchiveS3Location(cloudConnection(cfg.Cloud, "", ""))
		if e != nil || loc != cfg.CloudLocation {
			cloud = false
			state.Warnings = append(state.Warnings, "云端归档配置无效，请检查目标。")
		} else {
			cloudSource = strings.TrimSuffix("s3://"+cfg.Cloud.Bucket+"/"+cfg.Cloud.Prefix, "/")
		}
	}
	add := func(n tierNode, target bool) {
		idx := 0
		if target {
			idx = 1
			n.CanRelease = false
		}
		state.Nodes = append(state.Nodes, n)
		state.Layout.Levels[idx] = append(state.Layout.Levels[idx], n.ID)
		state.Layout.Release[n.ID] = "keep"
	}
	libraryRoot, _ := s.db.LibraryRoot()
	for _, src := range sources {
		// The app library participates in browsing, not the user's storage layout.
		// Its first download must not invalidate an existing tier inventory.
		if libraryRoot != "" && src.Kind == domain.SourceLocal && filepath.Clean(src.Location) == libraryRoot {
			continue
		}
		st := stats[src.ID]
		n := tierNode{ID: src.ID, Name: tierLabel(src.Name), Kind: string(src.Kind), Location: tierLabel(src.Location), Count: st.TotalItems, Bytes: st.TotalBytes}
		target := false
		switch src.Kind {
		case domain.SourceLocal:
			if filepath.IsAbs(src.Location) {
				n.Location = filepath.Clean(src.Location)
				n.CanTarget = tierLocalPath(n.Location)
				n.CanRelease = n.CanTarget
				fi, e := os.Lstat(n.Location)
				n.Online = e == nil && fi.IsDir()
				if local && n.Location == filepath.Clean(cfg.TargetLocation) {
					local = false
					target = true
				}
			}
		case domain.SourceS3OSS:
			if cloud && (strings.TrimSuffix(src.Location, "/") == cloudSource || src.Location == cfg.CloudLocation) {
				n.Location = cfg.CloudLocation
				n.CanTarget = true
				cloud = false
				target = true
			}
		}
		add(n, target)
	}
	if local {
		path := filepath.Clean(cfg.TargetLocation)
		name := cfg.VolumeName
		if name == "" {
			name = filepath.Base(path)
		}
		online, _, _ := connector.VolumeSpaceForPath(path)
		add(tierNode{ID: "target-" + tierDigest(path), Name: tierLabel(name), Kind: string(domain.SourceLocal), Location: path, Online: online, Count: cfg.LocalArchivedCount, CanTarget: tierLocalPath(path)}, true)
	}
	if cloud {
		add(tierNode{ID: "target-" + tierDigest(cfg.CloudLocation), Name: cfg.Cloud.Bucket, Kind: string(domain.SourceS3OSS), Location: cfg.CloudLocation, Count: cfg.CloudArchivedCount, CanTarget: true}, true)
	}
	// A removed peer or a repointed folder must never silently reduce protection.
	// Invalidate previous release choices when storage identity changes.
	inventory := tierInventory(state.Nodes)
	if err := s.resolveWorkspace(&state, inventory); err != nil {
		return state, err
	}
	state.Revision = tierDigest([]any{inventory, state.Layout, state.binding, state.workspaceBlocked, state.WorkspaceDisabled})
	state.Warnings = append(state.Warnings, tierWarnings(state.Nodes, state.Layout)...)
	return state, nil
}

func tierInventory(nodes []tierNode) string {
	identities := append([]tierNode(nil), nodes...)
	for i := range identities {
		identities[i].Count = 0
		identities[i].Bytes = 0
		identities[i].Online = false
	}
	return tierDigest(identities)
}

func validateTierLayout(nodes []tierNode, l tierLayout) error {
	if len(l.Levels) < 2 || len(l.Levels) > 5 {
		return errors.New("请设置 2 到 5 层存储")
	}
	// A new library may organise work before any archive is configured.
	allowEmptyFinal := l.Workspace != "" || len(l.Levels) == 2
	remaining := make(map[string]tierNode, len(nodes))
	for _, n := range nodes {
		remaining[n.ID] = n
		if n.CanTarget && !n.CanRelease {
			allowEmptyFinal = false
		}
	}
	if l.Workspace != "" {
		if len(l.Levels) != 3 || len(l.Levels[1]) != 1 || l.Levels[1][0] != l.Workspace || (l.Release[l.Workspace] != "" && l.Release[l.Workspace] != "keep") {
			return errors.New("工作层必须单独位于三层布局的中间，且始终保留")
		}
		root := strings.ToLower(remaining[l.Workspace].Location)
		for _, n := range nodes {
			if n.ID == l.Workspace || n.Kind != "local" {
				continue
			}
			other := strings.ToLower(n.Location)
			if tierUnder(root, other) || tierUnder(other, root) {
				return errors.New("工作目录与其他存储不能重叠")
			}
		}
	}
	for id := range l.Release {
		if _, ok := remaining[id]; !ok {
			return errors.New("存在未知释放策略来源")
		}
	}
	for i, level := range l.Levels {
		if i > 0 && len(level) == 0 && !(i == len(l.Levels)-1 && allowEmptyFinal) {
			return errors.New("请填充或移除空层")
		}
		for _, id := range level {
			n, ok := remaining[id]
			if !ok {
				return errors.New("存储重复或已不存在")
			}
			delete(remaining, id)
			final := i == len(l.Levels)-1
			if i > 0 && (!n.CanTarget || (!final && (n.Kind != "local" || !n.CanRelease))) {
				return errors.New("此存储不支持目标层级")
			}
			switch l.Release[id] {
			case "keep", "":
			case "after", "30", "90", "365":
				if final || !n.CanRelease {
					return errors.New("归档副本和受保护来源必须保留")
				}
			default:
				return errors.New("无效的释放策略")
			}
		}
	}
	if len(remaining) > 0 {
		return errors.New("布局缺少部分存储")
	}
	return nil
}

func tierWarnings(nodes []tierNode, l tierLayout) []string {
	var warnings []string
	last := l.Levels[len(l.Levels)-1]
	if len(last) == 0 {
		return []string{"请选择最终归档目标。"}
	}
	if len(last) < 2 {
		warnings = append(warnings, "仅有一个归档目标，暂停释放。")
	}
	targets := map[string]bool{}
	for _, id := range last {
		targets[id] = true
	}
	for _, n := range nodes {
		if targets[n.ID] && n.Kind == "local" && !n.Online {
			warnings = append(warnings, "本地归档目标离线，暂停释放。")
			break
		}
	}
	return warnings
}

func decodeTierBody(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128<<10))
	dec.DisallowUnknownFields()
	if dec.Decode(v) != nil || dec.Decode(new(any)) != io.EOF {
		writeJSON(w, 400, map[string]string{"error": "请求格式无效"})
		return false
	}
	return true
}

func (s *Server) tierRoutes() {
	var mu sync.Mutex
	var pending struct {
		id, revision string
		layout       tierLayout
		binding      *workspaceBinding
		expires      time.Time
	}
	handle := func(route string, fn func(http.ResponseWriter, *http.Request, tierState)) {
		s.mux.HandleFunc(route, func(w http.ResponseWriter, r *http.Request) {
			if !localAutoRequest(r) {
				writeJSON(w, 403, map[string]string{"error": "仅允许本机访问"})
				return
			}
			mu.Lock()
			defer mu.Unlock()
			state, err := s.loadTierState()
			if err != nil {
				writeJSON(w, 500, map[string]string{"error": "无法读取存储层级"})
				return
			}
			fn(w, r, state)
		})
	}
	s.archiveResultThumbRoutes()
	handle("GET /api/archive/workspace", s.workspaceAlbum)
	handle("POST /api/archive/workspace", s.markWorkspace)
	handle("GET /api/archive/results", s.archiveResults)
	handle("GET /api/archive/tiers", func(w http.ResponseWriter, r *http.Request, state tierState) { writeJSON(w, 200, state) })
	handle("POST /api/archive/tiers/preview", func(w http.ResponseWriter, r *http.Request, state tierState) {
		var req struct {
			Revision string     `json:"revision"`
			Layout   tierLayout `json:"layout"`
		}
		if !decodeTierBody(w, r, &req) {
			return
		}
		if state.Revision != req.Revision {
			writeJSON(w, 409, map[string]string{"error": "存储信息已变化，请刷新后重试"})
			return
		}
		if err := validateTierLayout(state.Nodes, req.Layout); err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		if req.Layout.Release == nil {
			req.Layout.Release = map[string]string{}
		}
		for _, n := range state.Nodes {
			if req.Layout.Release[n.ID] == "" {
				req.Layout.Release[n.ID] = "keep"
			}
		}
		binding, err := s.previewWorkspace(state, req.Layout.Workspace)
		if err != nil {
			writeJSON(w, 409, map[string]string{"error": err.Error()})
			return
		}
		pending.binding = binding
		pending.id = "tiers_" + rand.Text()
		pending.revision = state.Revision
		pending.layout = req.Layout
		pending.expires = time.Now().Add(5 * time.Minute)
		state.WorkspaceAuto = binding != nil && binding.Auto
		state.WorkspaceDisabled = req.Layout.Workspace == ""
		state.Layout = req.Layout
		state.Warnings = append([]string{}, tierWarnings(state.Nodes, state.Layout)...)
		writeJSON(w, 200, struct {
			tierState
			ID string `json:"preview_id"`
		}{state, pending.id})
	})
	handle("POST /api/archive/tiers/apply", func(w http.ResponseWriter, r *http.Request, state tierState) {
		var req struct {
			ID      string `json:"preview_id"`
			Confirm bool   `json:"confirm"`
		}
		if !decodeTierBody(w, r, &req) {
			return
		}
		if !req.Confirm || req.ID == "" {
			writeJSON(w, 400, map[string]string{"error": "请预览并确认保存层级"})
			return
		}
		if pending.id != req.ID || !time.Now().Before(pending.expires) || pending.revision != state.Revision {
			writeJSON(w, 409, map[string]string{"error": "存储已变化或预览已过期，请重新预览"})
			return
		}
		if !s.archiveScope.TryLock() {
			writeJSON(w, 409, map[string]string{"error": "归档任务进行中"})
			return
		}
		defer s.archiveScope.Unlock()
		if pending.binding != nil && pending.binding.Volume != "" && !s.workspaceMatches(pending.binding) {
			writeJSON(w, 409, map[string]string{"error": workspaceOffline})
			return
		}
		pending.id = ""
		value, err := json.Marshal(savedTiers{Binding: pending.binding, Inventory: tierInventory(state.Nodes), Layout: pending.layout})
		if err != nil || s.db.SetSetting(tierSetting, string(value)) != nil {
			writeJSON(w, 500, map[string]string{"error": "无法保存存储层级"})
			return
		}
		saved, err := s.loadTierState()
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": "已保存，请重新读取存储层级"})
			return
		}
		writeJSON(w, 200, saved)
	})
}
