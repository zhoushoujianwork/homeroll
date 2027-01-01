package server

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/connector"
	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	"github.com/zhoushoujianwork/rollmori/core/internal/media"
	"github.com/zhoushoujianwork/rollmori/core/internal/planner"
)

// A run is bounded and single use. Only the opaque preview ID and row indices cross back
// from the UI. Source paths, destination paths and hashes stay server-owned.
type tierRunItem struct {
	OriginalName      string   `json:"original_name,omitempty"`
	Source            string   `json:"source"`
	Targets           []string `json:"targets"`
	Bytes             int64    `json:"bytes"`
	op                planner.TierFile
	asset, policy     string
	stages            []string
	CloudURI          string `json:"cloud_uri,omitempty"`
	StorageClass      string `json:"storage_class,omitempty"`
	RestoreExpires    string `json:"restore_expires_at,omitempty"`
	proof             *connector.TierCloudProof
	cloudLocation     string
	confirmedDownload bool
}
type tierBatch struct {
	ID         string        `json:"preview_id"`
	Items      []tierRunItem `json:"items"`
	Warnings   []string      `json:"warnings"`
	revision   string
	workAction string
	offset     int
	expires    time.Time
	roots      map[string]os.FileInfo
	Safety     *tierSafety       `json:"safety,omitempty"`
	Cloud      *tierCloudSummary `json:"cloud,omitempty"`
	NextOffset int               `json:"next_offset,omitempty"`
}

func tierDue(policy string, modified, timeNow time.Time) bool {
	switch policy {
	case "after":
		return true
	case "30", "90", "365":
		days, _ := strconv.Atoi(policy)
		return !modified.After(timeNow.AddDate(0, 0, -days))
	}
	return false
}

func tierUnder(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && filepath.IsLocal(rel)
}

// A manual release is limited to the exact content-addressed paths written
// by staging. Never interpret an ordinary workspace file as a scratch copy.
func workspaceTransitPath(root, path, sha string) bool {
	if len(sha) != 64 {
		return false
	}
	for _, dir := range []string{"RollMori-Transit", "HomeRoll-Transit"} {
		if path == filepath.Join(root, dir, sha[:2], sha+filepath.Ext(path)) {
			return true
		}
	}
	return false
}

func (s *Server) planTierRun(ctx context.Context, state tierState, action string) (tierBatch, error) {
	return s.planTierPage(ctx, state, action, 0)
}
func (s *Server) planTierPage(ctx context.Context, state tierState, action string, offset int) (tierBatch, error) {
	return s.planTierCandidates(ctx, state, action, offset, nil)
}

// An album observer sees the same deduplicated finish candidates but cannot
// mint a preview or execute operations. Offline peers use the catalog only.
func (s *Server) planTierCandidates(ctx context.Context, state tierState, action string, offset int, observe func(string, string, planner.TierFile) bool) (tierBatch, error) {
	b := tierBatch{revision: state.Revision, Items: []tierRunItem{}, Warnings: []string{}, roots: map[string]os.FileInfo{}}
	if state.workspaceBlocked {
		return b, errors.New(workspaceOffline)
	}
	levels := state.Layout.Levels
	stage, finish := action == "stage", action == "finish" || action == "ready"
	workspaceRelease := action == "workspace_release"
	work := stage || finish || workspaceRelease
	var ready map[string]string
	if action == "ready" || workspaceRelease {
		var err error
		ready, err = s.db.WorkspaceReady(ctx, state.Layout.Workspace)
		if err != nil {
			return b, err
		}
	}
	if work {
		if state.Layout.Workspace == "" || validateTierLayout(state.Nodes, state.Layout) != nil {
			return b, errors.New("请先设置工作层")
		}
		b.workAction, b.offset = action, offset
		if workspaceRelease {
			action = "release"
		} else {
			action = "copy"
		}
	} else if action == "copy" && state.Layout.Workspace != "" {
		return b, errors.New("请先暂存到工作层，再选择已处理的项目归档")
	}
	if len(levels) < 2 || (action != "copy" && action != "release") {
		return b, errors.New("请先设置接入层和最终归档层")
	}
	release := action == "release"
	if release {
		b.Safety = &tierSafety{Examples: []tierSafetyExample{}}
	}
	nodes := map[string]tierNode{}
	for _, n := range state.Nodes {
		nodes[n.ID] = n
	}
	positions := map[string]int{}
	var roots, stages []string
	offline := map[string]bool{}
	var bottom int
	cloud := ""
	for i, level := range levels {
		if i > 0 && len(level) == 0 && !(i == len(levels)-1 && (stage || observe != nil)) {
			return b, errors.New("请先填充或移除空层")
		}
		if i == len(levels)-1 {
			bottom = len(roots)
		}
		for _, id := range level {
			n, ok := nodes[id]
			if !ok {
				return b, errors.New("存储已变化，请重新布局")
			}
			positions[id] = i
			if i == 0 || stage && i == len(levels)-1 {
				continue
			}
			if n.Kind == "s3-oss" && i == len(levels)-1 {
				if cloud != "" {
					return b, errors.New("暂不支持多个云端目标")
				}
				cloud = n.Location
				continue
			}
			if observe != nil && i == len(levels)-1 && n.Kind == "local" {
				if fi, err := os.Stat(n.Location); !n.Online || err != nil || !fi.IsDir() {
					offline[n.Location] = true
					roots = append(roots, n.Location)
					continue
				}
			}
			if n.Kind != "local" || !n.CanTarget || !n.Online {
				return b, fmt.Errorf("请先连接可写的本地目标 %s", n.Name)
			}
			fi, err := os.Stat(n.Location)
			if err != nil || !fi.IsDir() {
				return b, errors.New("目标目录不可用")
			}
			for _, other := range roots {
				if tierUnder(other, n.Location) || tierUnder(n.Location, other) || (!offline[other] && os.SameFile(fi, b.roots[other])) {
					return b, errors.New("目标目录重复或相互包含，请选择独立的存储位置")
				}
			}
			if i < len(levels)-1 {
				if !n.CanRelease {
					return b, errors.New("固定归档目录不能作为临时中转，请选择可管理的本地来源")
				}
				stages = append(stages, id)
			}
			b.roots[n.Location] = fi
			roots = append(roots, n.Location)
		}
	}
	var route *tierCloudRoute
	if offset < 0 || offset > 0 && !work && (!release || cloud == "") {
		return b, errors.New("无效的预览页")
	}
	if cloud != "" {
		if release {
			cfg, err := s.tierCloudDestination(cloud)
			if err != nil {
				return b, err
			}
			m, _, err := s.db.ListArchivedAssetIDsForTarget(cloud)
			if err != nil {
				return b, err
			}
			route = &tierCloudRoute{location: cloud, cfg: cfg, records: m}
			b.Cloud = &tierCloudSummary{}
		} else {
			b.Warnings = append(b.Warnings, "本批仅补齐本地层。云端写入请使用下方云归档功能。")
		}
	}
	if (observe == nil && !stage && len(roots) == bottom) || (release && route == nil && len(roots)-bottom < 2) {
		b.Warnings = append(b.Warnings, "至少需要一个在线本地归档目标。释放还需另一份独立本地备份或经读回核验的云端原件。")
		return b, nil
	}
	records := map[string]map[string]domain.ArchivedRecord{}
	defaultDirs := make(map[string]string, len(roots))
	for i, root := range roots {
		if i < bottom {
			defaultDirs[root] = planner.TierDefaultDir(root, "Transit")
			continue
		}
		if !offline[root] {
			defaultDirs[root] = planner.TierDefaultDir(root, "Originals")
		}
		m, _, err := s.db.ListArchivedAssetIDsForTarget(root)
		if err != nil {
			return b, err
		}
		records[root] = m
	}
	blocked, err := s.db.ArchiveDeletionBlocks()
	if err != nil {
		return b, err
	}
	reps, err := s.db.ListActiveLocalReplicasForAlignment()
	if err != nil {
		return b, err
	}
	if work {
		sort.Slice(reps, func(i, j int) bool { return reps[i].ID < reps[j].ID })
	}
	var staged map[string]bool
	if stage {
		var locations []string
		for _, id := range levels[len(levels)-1] {
			locations = append(locations, nodes[id].Location)
		}
		staged, err = s.db.TierArchivedKeys(ctx, locations)
		if err != nil {
			return b, err
		}
		for _, r := range reps {
			if r.SourceID == state.Layout.Workspace && tierUnder(roots[0], r.URI) {
				if info, e := os.Lstat(r.URI); e == nil && info.Mode().IsRegular() && info.Size() == r.SizeBytes {
					staged[r.AssetID], staged[r.SHA256] = true, true
				}
			}
		}
	}
	// Existing indexed originals on a peer already cover that device.
	// Treat them as possible keep paths, subject to the same full checks at release.
	for _, r := range reps {
		// Manual workspace release additionally requires explicit archive
		// records. An unrelated scan of an identical file is insufficient.
		if workspaceRelease {
			break
		}
		if positions[r.SourceID] != len(levels)-1 || media.IsPhotoLibraryPath(r.URI) || media.IsSequenceFrame(r.URI) {
			continue
		}
		root := nodes[r.SourceID].Location
		if m := records[root]; m != nil && !offline[root] && tierUnder(root, r.URI) {
			if _, found := m[r.AssetID]; !found {
				if fi, err := os.Lstat(r.URI); err == nil && fi.Mode().IsRegular() && fi.Size() == r.SizeBytes {
					m[r.AssetID] = domain.ArchivedRecord{PrimarySHA256: r.SHA256, DestAbsPath: r.URI}
				}
			}
		}
	}
	// Keep cloud-aligned originals together so the same files can be
	// completed locally before making any requests against cold storage.
	if cloud != "" && !work {
		aligned := map[string]domain.ArchivedRecord{}
		if route != nil {
			aligned = route.records
		} else {
			aligned, _, err = s.db.ListArchivedAssetIDsForTarget(cloud)
			if err != nil {
				return b, err
			}
		}
		sort.SliceStable(reps, func(i, j int) bool {
			_, a := aligned[reps[i].AssetID]
			_, d := aligned[reps[j].AssetID]
			if a != d {
				return a
			}
			if reps[i].SizeBytes != reps[j].SizeBytes {
				return reps[i].SizeBytes < reps[j].SizeBytes
			}
			return reps[i].ID < reps[j].ID
		})
	}
	eligible := 0
	seen := map[string]bool{}
	seenSources := map[string]bool{}
	skipped := 0
	for _, rep := range reps {
		if err := ctx.Err(); err != nil {
			return b, err
		}
		pos, known := positions[rep.SourceID]
		node := nodes[rep.SourceID]
		peer := pos == len(levels)-1
		if !known || node.Kind != "local" || (peer && release) || !node.Online {
			continue
		}
		if stage && (pos != 0 || staged[rep.AssetID] || staged[rep.SHA256]) ||
			finish && (rep.SourceID != state.Layout.Workspace || !tierUnder(node.Location, rep.URI)) ||
			ready != nil && ready[rep.AssetID] != rep.SHA256 ||
			workspaceRelease && (rep.SourceID != state.Layout.Workspace || !workspaceTransitPath(node.Location, rep.URI, rep.SHA256)) ||
			release && !workspaceRelease && rep.SourceID == state.Layout.Workspace {
			continue
		}
		if rep.SizeBytes <= 0 || len(rep.SHA256) != 64 || media.IsPhotoLibraryPath(rep.URI) || media.IsSequenceFrame(rep.URI) || media.IsSequenceFrame(rep.OriginalName) || ledger.IsTierOriginalPath(rep.URI) {
			continue
		}
		if _, err := hex.DecodeString(rep.SHA256); err != nil {
			continue
		}
		if !release && seen[rep.AssetID] {
			continue
		}
		policy := state.Layout.Release[node.ID]
		if workspaceRelease {
			// This one-shot action never changes the saved workspace keep policy.
			policy = "after"
		}
		if release && (!node.CanRelease || policy == "" || policy == "keep") {
			continue
		}
		if blocked.Local[rep.AssetID] || blocked.Local[rep.SHA256] {
			if release && route == nil && !seenSources[rep.URI] {
				seenSources[rep.URI] = true
				b.Safety.reject(rep.URI, rep.SizeBytes, false)
			}
			continue
		}
		if release {
			if seenSources[rep.URI] {
				continue
			}
			seenSources[rep.URI] = true
		}
		start := 0
		if release || peer {
			start = bottom
		} else if pos > 0 {
			for j := 1; j <= pos; j++ {
				start += len(levels[j])
			}
		}
		// A bottom-layer source may fill gaps on other peers only.
		var destinations []string
		overlaps := false
		for _, root := range roots[start:] {
			if peer && node.Location == root {
				continue
			}
			destinations = append(destinations, root)
			if tierUnder(root, node.Location) || tierUnder(node.Location, root) {
				overlaps = true
				break
			}
		}
		if overlaps {
			if release && route == nil {
				b.Safety.reject(rep.URI, rep.SizeBytes, false)
			}
			skipped++
			continue
		}
		op := planner.TierFile{Action: action, ReplicaID: rep.ID, Source: rep.URI, SourceRoot: node.Location, SHA256: rep.SHA256, Size: rep.SizeBytes, Roots: destinations}
		missing, unavailable := stage || (observe != nil && len(destinations) == 0), false
		for idx, root := range op.Roots {
			dst := filepath.Join(defaultDirs[root], rep.SHA256[:2], rep.SHA256+filepath.Ext(rep.URI))
			// Transit copies are ordinary indexed source replicas, never backup
			// evidence. Do not recreate released transit files on a complete route.
			if start+idx < bottom {
				op.Targets = append(op.Targets, dst)
				continue
			}
			record, ok := records[root][rep.AssetID]
			if ok && !record.Compressed && record.PrimarySHA256 == rep.SHA256 && tierUnder(root, record.DestAbsPath) {
				if offline[root] {
					continue
				}
				dst = record.DestAbsPath
				if st, e := os.Lstat(dst); e != nil || !st.Mode().IsRegular() || st.Size() != rep.SizeBytes {
					missing = true
					if !os.IsNotExist(e) {
						unavailable = true
					}
				}
			} else {
				missing = true
				if ok {
					unavailable = true
				}
			}
			op.Targets = append(op.Targets, dst)
		}
		if !release && !missing {
			continue
		}
		info, e := os.Lstat(op.Source)
		if e != nil || !info.Mode().IsRegular() || info.Size() != op.Size {
			if release && route == nil {
				b.Safety.reject(rep.URI, rep.SizeBytes, false)
			}
			skipped++
			continue
		}
		if release {
			if !tierDue(policy, info.ModTime(), time.Now()) {
				continue
			}
			if route != nil || workspaceRelease {
				eligible++
				if eligible <= offset {
					continue
				}
				if eligible-offset > 20 {
					b.NextOffset = offset + 20
					break
				}
			}
			if route != nil {
				// Planning cannot authorize a read, even if passed to the executor.
				op.CloudCheck = func(context.Context) error { return errors.New("请确认下载核验") }
			}
			if missing || planner.CheckTierTargetsContext(ctx, op) != nil {
				if err := ctx.Err(); err != nil {
					return b, err
				}
				b.Safety.reject(rep.URI, rep.SizeBytes, missing && !unavailable)
				if route != nil {
					b.Cloud.LocalMissing++
				} else {
					skipped++
				}
				continue
			}
		}
		if (observe != nil || ready != nil) && planner.WorkspacePath(node.Location, rep.URI) != nil {
			continue
		}
		seen[rep.AssetID] = true
		if observe != nil {
			name := rep.OriginalName
			if name == "" {
				name = rep.URI
			}
			if !observe(rep.AssetID, filepath.Base(name), op) {
				break
			}
			continue
		}
		if work && !workspaceRelease {
			eligible++
			if eligible <= offset {
				continue
			}
			if len(b.Items) == 20 {
				b.NextOffset = offset + 20
				break
			}
			if _, ok := b.roots[node.Location]; !ok {
				fi, e := os.Stat(node.Location)
				if e != nil || !fi.IsDir() {
					return b, errors.New("来源目录已变化")
				}
				b.roots[node.Location] = fi
			}
		}
		item := tierRunItem{Source: op.Source, Targets: op.Targets, Bytes: op.Size, op: op, asset: rep.AssetID, policy: policy, stages: stages[start:]}
		if work && rep.OriginalName != "" {
			item.OriginalName = filepath.Base(rep.OriginalName)
		}
		if route != nil && !s.inspectTierItem(ctx, &b, route, &item, blocked.Cloud[item.asset] || blocked.Cloud[op.SHA256]) {
			b.Safety.reject(rep.URI, rep.SizeBytes, false)
			continue
		}
		if route != nil {
			b.Safety.PendingCloud.add(rep.SizeBytes)
		} else if release {
			b.Safety.Verified.add(rep.SizeBytes)
		}
		b.Items = append(b.Items, item)
		if !work && route == nil && len(b.Items) == 20 {
			b.Warnings = append(b.Warnings, "每批最多 20 项，完成后可继续预览。")
			break
		}
	}
	if err := ctx.Err(); err != nil {
		return b, err
	}
	if workspaceRelease && len(b.Items) == 0 {
		b.Warnings = append(b.Warnings, "本批没有可回收的工作副本。仅检查已标记完成并通过归档核验的暂存文件。")
	} else if route != nil && eligible == 0 {
		b.Warnings = append(b.Warnings, "尚无符合释放条件的上层文件，请检查保留策略、文件修改时间和来源连接。")
	}
	if skipped > 0 {
		b.Warnings = append(b.Warnings, fmt.Sprintf("%d 项因路径重叠、文件变化或独立归档副本不足已跳过。", skipped))
	}
	if len(b.Items) > 0 {
		b.ID = newPrefixedPreviewID("tier_run")
		b.expires = time.Now().Add(5 * time.Minute)
	}
	return b, nil
}

func (s *Server) executeTierItem(ctx context.Context, item tierRunItem) error {
	op := item.op
	if item.proof != nil {
		if !item.confirmedDownload {
			return errors.New("请先确认云端读回费用")
		}
		if !item.proof.Expires.IsZero() {
			var cancel context.CancelFunc
			ctx, cancel = context.WithDeadline(ctx, item.proof.Expires)
			defer cancel()
		}
		op.CloudCheck = func(ctx context.Context) error { return s.verifyTierItem(ctx, item, item.confirmedDownload) }
	}
	if op.Action == "release" {
		info, err := os.Lstat(op.Source)
		if err != nil || !tierDue(item.policy, info.ModTime(), time.Now()) {
			return errors.New("保留期限已变化")
		}
	}
	if err := planner.ApplyTierFile(ctx, s.db, op, true); err != nil {
		return err
	}
	if op.Action == "release" {
		return nil
	}
	for i, root := range op.Roots {
		if i < len(item.stages) {
			name := item.OriginalName
			if name == "" {
				name = filepath.Base(op.Source)
			}
			_, _, _, err := s.db.UpsertAssetReplica(ledger.IngestItem{SourceID: item.stages[i], URI: op.Targets[i], OriginalName: name, SizeBytes: op.Size, SHA256: op.SHA256})
			if err != nil {
				return err
			}
			continue
		}
		rel, err := filepath.Rel(root, op.Targets[i])
		if err != nil {
			return err
		}
		if err = s.db.UpsertArchivedRecord(domain.ArchivedRecord{AssetID: item.asset, ReplicaID: op.ReplicaID, PrimarySHA256: op.SHA256, TargetKind: domain.SourceLocal, TargetLocation: root, DestRelPath: rel, DestAbsPath: op.Targets[i], SourceBytes: op.Size, WrittenBytes: op.Size}); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) tierRunRoutes() {
	var pending tierBatch // guarded by archiveScope
	for _, stage := range []string{"preview", "apply"} {
		s.mux.HandleFunc("POST /api/archive/tiers/run/"+stage, func(w http.ResponseWriter, r *http.Request) {
			fail := func(code int, msg string) { writeJSON(w, code, map[string]string{"error": msg}) }
			if !localAutoRequest(r) {
				fail(403, "仅限本机操作")
				return
			}
			var req struct {
				Revision  string          `json:"revision"`
				Action    string          `json:"action"`
				ID        string          `json:"preview_id"`
				Confirm   bool            `json:"confirm"`
				Downloads bool            `json:"confirm_downloads"`
				Offset    int             `json:"offset"`
				Selection json.RawMessage `json:"selected_indices"`
			}
			if !decodeTierBody(w, r, &req) {
				return
			}
			if !s.archiveScope.TryLock() {
				fail(409, "归档任务正在运行")
				return
			}
			defer s.archiveScope.Unlock()
			state, err := s.loadTierState()
			if err != nil {
				fail(409, err.Error())
				return
			}
			if req.Selection != nil && stage == "preview" {
				fail(400, "当前操作不支持指定项目")
				return
			}
			if stage == "preview" {
				if req.Revision != state.Revision {
					fail(409, "存储层级已变化，请刷新")
					return
				}
				p, e := s.planTierPage(r.Context(), state, req.Action, req.Offset)
				if e != nil {
					fail(409, e.Error())
					return
				}
				pending = p
				writeJSON(w, 200, p)
				return
			}
			if !req.Confirm || req.ID == "" || req.ID != pending.ID || state.Revision != pending.revision || time.Now().After(pending.expires) {
				fail(409, "需要重新预览并确认")
				return
			}
			if pending.workAction == "" && req.Selection != nil {
				fail(400, "当前操作不支持指定项目")
				return
			}
			if pending.Cloud != nil && !req.Downloads {
				fail(409, "请确认云端原件下载核验及可能产生的费用")
				return
			}
			p := pending
			if p.workAction != "" {
				var indices []*int
				if json.Unmarshal(req.Selection, &indices) != nil || len(indices) == 0 {
					fail(400, "请勾选要处理的项目")
					return
				}
				selected := make([]bool, len(p.Items))
				for _, idx := range indices {
					if idx == nil || *idx < 0 || *idx >= len(p.Items) || selected[*idx] {
						fail(400, "无效或重复的项目")
						return
					}
					selected[*idx] = true
				}
				// A scan or archive may have changed eligibility since preview. Bind
				// selection to the original operations even when row order changes.
				fresh, e := s.planTierPage(r.Context(), state, p.workAction, p.offset)
				if e != nil {
					fail(409, e.Error())
					return
				}
				var chosen []tierRunItem
				for i, item := range p.Items {
					if !selected[i] {
						continue
					}
					if i >= len(fresh.Items) || fresh.Items[i].op.ReplicaID != item.op.ReplicaID || fresh.Items[i].op.SHA256 != item.op.SHA256 || fresh.Items[i].Source != item.Source || !slices.Equal(fresh.Items[i].Targets, item.Targets) {
						fail(409, "待处理项目已变化，请重新预览")
						return
					}
					if item.proof != nil && (fresh.Items[i].proof == nil || *item.proof != *fresh.Items[i].proof || item.CloudURI != fresh.Items[i].CloudURI) {
						fail(409, "云端归档记录已变化，请重新预览")
						return
					}
					chosen = append(chosen, item)
				}
				p.Items = chosen
			}
			pending = tierBatch{}
			blocked, err := s.db.ArchiveDeletionBlocks()
			if err != nil {
				fail(409, err.Error())
				return
			}
			count := 0
			warnings := []string{}
			batchID := ledger.NewCleanupBatchID()
			for _, item := range p.Items {
				item.op.BatchID = batchID
				for path, prev := range p.roots {
					if info, err := os.Stat(path); err != nil || !os.SameFile(info, prev) {
						warnings = append(warnings, "目标目录已变化，已停止执行。")
						break
					}
				}
				if len(warnings) > 0 {
					break
				}
				if item.proof != nil {
					if blocked.Cloud[item.asset] || blocked.Cloud[item.op.SHA256] {
						warnings = append(warnings, "云端保护标记已变化")
						break
					}
					item.confirmedDownload = req.Downloads
				}
				if blocked.Local[item.asset] || blocked.Local[item.op.SHA256] {
					warnings = append(warnings, "归档保护标记已变化，请重新预览。")
					break
				}
				if err = s.executeTierItem(r.Context(), item); err != nil {
					warnings = append(warnings, filepath.Base(item.Source)+" · "+err.Error())
					break
				}
				count++
			}
			if count > 0 {
				s.hub.RecordLedgerMutation("archive_tier_completed", "ui", map[string]any{"completed": count})
			}
			writeJSON(w, 200, map[string]any{"completed": count, "warnings": warnings})
		})
	}
}
