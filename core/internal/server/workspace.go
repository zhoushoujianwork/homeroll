package server

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/media"
	"github.com/zhoushoujianwork/rollmori/core/internal/planner"
)

type workspaceItem struct {
	ReplicaID    string `json:"replica_id"`
	AssetID      string `json:"asset_id"`
	SHA256       string `json:"sha256"`
	Source       string `json:"source"`
	OriginalName string `json:"original_name"`
	Bytes        int64  `json:"bytes"`
}

type workspacePage struct {
	WorkspaceAuto     bool            `json:"workspace_auto,omitempty"`
	WorkspaceDisabled bool            `json:"workspace_disabled,omitempty"`
	Revision          string          `json:"revision"`
	Workspace         string          `json:"workspace"`
	Pending           int             `json:"pending_count"`
	Ready             int             `json:"ready_count"`
	Items             []workspaceItem `json:"items"`
	NextOffset        int             `json:"next_offset,omitempty"`
}

func (s *Server) workspaceAlbum(w http.ResponseWriter, r *http.Request, state tierState) {
	q := r.URL.Query()
	offset, err := strconv.Atoi(q.Get("offset"))
	if (q.Has("offset") && err != nil) || offset < 0 || (q.Has("ready") && q.Get("ready") != "false" && q.Get("ready") != "true") {
		writeJSON(w, 400, map[string]string{"error": "无效的工作层筛选"})
		return
	}
	page := workspacePage{WorkspaceAuto: state.WorkspaceAuto, WorkspaceDisabled: state.WorkspaceDisabled, Revision: state.Revision, Workspace: state.Layout.Workspace, Items: []workspaceItem{}}
	if page.Workspace == "" {
		writeJSON(w, 200, page)
		return
	}
	marks, err := s.db.WorkspaceReady(r.Context(), page.Workspace)
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": "无法读取工作层状态"})
		return
	}
	ready := q.Get("ready") == "true"
	_, err = s.planTierCandidates(r.Context(), state, "finish", 0, func(id, name string, op planner.TierFile) bool {
		done := marks[id] == op.SHA256
		count := &page.Pending
		if done {
			count = &page.Ready
		}
		*count++
		if done == ready && *count > offset {
			if len(page.Items) < 20 {
				page.Items = append(page.Items, workspaceItem{ReplicaID: op.ReplicaID, AssetID: id, SHA256: op.SHA256, Source: op.Source, OriginalName: name, Bytes: op.Size})
			} else {
				page.NextOffset = offset + 20
			}
		}
		return true
	})
	if err != nil {
		writeJSON(w, 409, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 200, page)
}

func (s *Server) markWorkspace(w http.ResponseWriter, r *http.Request, state tierState) {
	var req struct {
		Revision string `json:"revision"`
		AssetID  string `json:"asset_id"`
		SHA256   string `json:"sha256"`
		Ready    *bool  `json:"ready"`
	}
	if !decodeTierBody(w, r, &req) {
		return
	}
	if req.Ready == nil || req.AssetID == "" || len(req.SHA256) != 64 || req.Revision == "" {
		writeJSON(w, 400, map[string]string{"error": "请选择工作层文件并指定处理状态"})
		return
	}
	if req.Revision != state.Revision || state.Layout.Workspace == "" {
		writeJSON(w, 409, map[string]string{"error": "存储层级已变化，请刷新"})
		return
	}
	if !s.archiveScope.TryLock() {
		writeJSON(w, 409, map[string]string{"error": "归档任务正在运行"})
		return
	}
	defer s.archiveScope.Unlock()
	var selected planner.TierFile
	_, err := s.planTierCandidates(r.Context(), state, "finish", 0, func(id, _ string, op planner.TierFile) bool {
		if req.AssetID == id && req.SHA256 == op.SHA256 {
			selected = op
			return false
		}
		return true
	})
	if err != nil || selected.ReplicaID == "" || (*req.Ready && planner.VerifyWorkspaceSource(r.Context(), selected) != nil) {
		writeJSON(w, 409, map[string]string{"error": "工作层文件已变化，请重新扫描"})
		return
	}
	if err = s.db.MarkWorkspace(r.Context(), state.Layout.Workspace, req.AssetID, req.SHA256, selected.ReplicaID, *req.Ready); err != nil {
		writeJSON(w, 409, map[string]string{"error": "工作层状态已变化，请刷新"})
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// Work exclusively with an open local replica. Original image bytes require a
// full hash check. A poster is a display aid and never backup evidence.
func (s *Server) workspaceImage(w http.ResponseWriter, r *http.Request, rep domain.Replica) {
	const limit = 16 << 20
	poster := r.URL.Query().Has("poster")
	if !localAutoRequest(r) || rep.Status != "active" || rep.SourceID != r.URL.Query().Get("workspace") || rep.SizeBytes <= 0 || (!poster && rep.SizeBytes > limit) {
		http.NotFound(w, r)
		return
	}
	mime := map[string]string{".jpeg": "image/jpeg", ".jpg": "image/jpeg", ".png": "image/png", ".webp": "image/webp", ".avif": "image/avif", ".heif": "image/heif", ".heic": "image/heic"}[strings.ToLower(filepath.Ext(rep.URI))]
	if poster {
		if r.URL.Query().Get("poster") != "1" {
			http.NotFound(w, r)
			return
		}
		mime = "image/jpeg"
	}
	if mime == "" {
		http.NotFound(w, r)
		return
	}
	state, err := s.loadTierState()
	if err != nil || state.Layout.Workspace == "" || state.Layout.Workspace != rep.SourceID {
		http.NotFound(w, r)
		return
	}
	var root string
	for _, node := range state.Nodes {
		if node.ID == rep.SourceID && node.Kind == "local" && node.Online {
			root = node.Location
			break
		}
	}
	info, err := os.Lstat(rep.URI)
	if root == "" || err != nil || !info.Mode().IsRegular() || info.Size() != rep.SizeBytes || planner.WorkspacePath(root, rep.URI) != nil {
		http.NotFound(w, r)
		return
	}
	rel, err := filepath.Rel(root, rep.URI)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	f, err := os.OpenInRoot(root, rel)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	if current, err := f.Stat(); err != nil || !os.SameFile(current, info) {
		http.NotFound(w, r)
		return
	}
	var data []byte
	if poster {
		data, err = media.WorkspacePoster(r.Context(), f, filepath.Ext(rep.URI))
		current, statErr := os.Lstat(rep.URI)
		if err != nil || statErr != nil || !os.SameFile(current, info) || current.Size() != info.Size() || !current.ModTime().Equal(info.ModTime()) {
			http.NotFound(w, r)
			return
		}
	} else {
		data = make([]byte, rep.SizeBytes)
		_, err = io.ReadFull(f, data)
		hash := sha256.Sum256(data)
		if err != nil || hex.EncodeToString(hash[:]) != rep.SHA256 {
			http.NotFound(w, r)
			return
		}
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Write(data)
}
