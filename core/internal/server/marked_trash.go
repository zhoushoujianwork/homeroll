package server

import (
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/planner"
)

func (s *Server) canChangeMark(w http.ResponseWriter, id string) bool {
	if active, err := s.db.HasMarkedTrash(id); err != nil || active {
		writeJSON(w, 409, map[string]string{"error": "请先恢复回收站中的本地归档，再更改标记或恢复输入副本"})
		return false
	}
	return true
}

func (s *Server) markedTrashRoutes() {
	type preview struct {
		ID string `json:"preview_id"`
		planner.MarkedTrashPlan
		logID   string
		expires time.Time
	}
	var mu sync.Mutex
	var pending preview
	s.mux.HandleFunc("POST /api/cleanup/marked-trash/preview", func(w http.ResponseWriter, r *http.Request) {
		if !localAutoRequest(r) {
			writeJSON(w, 403, map[string]string{"error": "仅允许本机操作"})
			return
		}
		var req struct {
			ID      string `json:"log_id"`
			Restore *bool  `json:"restore"`
		}
		if json.NewDecoder(r.Body).Decode(&req) != nil || req.ID == "" || req.Restore == nil {
			writeJSON(w, 400, map[string]string{"error": "请指定清理记录和操作方向"})
			return
		}
		plan, err := planner.PreviewMarkedTrash(s.db, req.ID, *req.Restore)
		if err != nil {
			writeJSON(w, 409, map[string]string{"error": err.Error()})
			return
		}
		p := preview{newPrefixedPreviewID("archive_trash"), plan, req.ID, time.Now().Add(5 * time.Minute)}
		mu.Lock()
		pending = p
		mu.Unlock()
		writeJSON(w, 200, p)
	})
	s.mux.HandleFunc("POST /api/cleanup/marked-trash/apply", func(w http.ResponseWriter, r *http.Request) {
		if !localAutoRequest(r) {
			writeJSON(w, 403, map[string]string{"error": "仅允许本机操作"})
			return
		}
		var req struct {
			ID      string `json:"preview_id"`
			Confirm bool   `json:"confirm"`
		}
		if json.NewDecoder(r.Body).Decode(&req) != nil || req.ID == "" || !req.Confirm {
			writeJSON(w, 400, map[string]string{"error": "需要预览并确认"})
			return
		}
		mu.Lock()
		p := pending
		if req.ID != p.ID || time.Now().After(p.expires) {
			mu.Unlock()
			writeJSON(w, 409, map[string]string{"error": "预览已失效，请重新预览"})
			return
		}
		pending = preview{}
		mu.Unlock()
		if !s.archiveScope.TryLock() {
			writeJSON(w, 409, map[string]string{"error": "归档任务进行中，请稍后再试"})
			return
		}
		defer s.archiveScope.Unlock()
		if err := planner.ApplyMarkedTrash(r.Context(), s.db, p.MarkedTrashPlan, req.Confirm); err != nil {
			writeJSON(w, 409, map[string]string{"error": err.Error()})
			return
		}
		s.archivePreview.Store(nil)
		e, err := s.db.GetCleanupLogByID(p.logID)
		if err != nil || s.enrichCleanupLog(&e) != nil {
			writeJSON(w, 500, map[string]string{"error": "归档操作已完成，请刷新清理记录"})
			return
		}
		s.hub.RecordLedgerMutation("cleanup_scope_changed", "ui", map[string]any{"log_id": e.ID, "asset_id": e.AssetID, "scope": e.DeletionScope})
		writeJSON(w, 200, e)
	})
}
