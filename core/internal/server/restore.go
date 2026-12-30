package server

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/planner"
)

type restorePreview struct {
	planner.RestorePlan
	ID      string `json:"preview_id"`
	expires time.Time
}

func (s *Server) restoreRoutes() {
	s.batchRestoreRoutes()
	s.mux.HandleFunc("POST /api/cleanup/restore/preview", func(w http.ResponseWriter, r *http.Request) {
		if !localAutoRequest(r) {
			writeJSON(w, 403, map[string]string{"error": "仅允许本机操作"})
			return
		}
		var req struct {
			LogID string `json:"log_id"`
		}
		if json.NewDecoder(r.Body).Decode(&req) != nil || req.LogID == "" {
			writeJSON(w, 400, map[string]string{"error": "请选择清理记录"})
			return
		}
		plan, err := planner.PreviewRestore(r.Context(), s.db, req.LogID)
		if err != nil {
			writeJSON(w, 409, map[string]string{"error": "无法读取清理记录，请刷新重试"})
			return
		}
		p := restorePreview{RestorePlan: plan}
		if plan.Blocked == "" {
			p.ID = newPrefixedPreviewID("restore")
			p.expires = time.Now().Add(5 * time.Minute)
			s.restorePreview.Store(&p)
		} else {
			s.restorePreview.Store(nil)
		}
		writeJSON(w, 200, p)
	})
	s.mux.HandleFunc("POST /api/cleanup/restore", func(w http.ResponseWriter, r *http.Request) {
		if !localAutoRequest(r) {
			writeJSON(w, 403, map[string]string{"error": "仅允许本机操作"})
			return
		}
		var req struct {
			LogID   string `json:"log_id"`
			ID      string `json:"preview_id"`
			Confirm bool   `json:"confirm"`
		}
		if json.NewDecoder(r.Body).Decode(&req) != nil || req.LogID == "" {
			writeJSON(w, 400, map[string]string{"error": "请选择清理记录"})
			return
		}
		if !s.archiveScope.TryLock() {
			writeJSON(w, 409, map[string]string{"error": "归档任务进行中，请稍后再试"})
			return
		}
		defer s.archiveScope.Unlock()
		if !s.canChangeMark(w, req.LogID) {
			return
		}
		if req.ID == "" || !req.Confirm {
			writeJSON(w, 400, map[string]string{"error": "需要预览并确认恢复"})
			return
		}
		p := s.restorePreview.Load()
		if p == nil || req.ID != p.ID || req.LogID != p.Log.ID || !time.Now().Before(p.expires) || !s.restorePreview.CompareAndSwap(p, nil) {
			writeJSON(w, 409, map[string]string{"error": "预览已失效，请重新预览"})
			return
		}
		entry, err := planner.ApplyRestore(r.Context(), s.db, p.RestorePlan, req.Confirm)
		if err != nil {
			writeJSON(w, 409, map[string]string{"error": err.Error()})
			return
		}
		s.archivePreview.Store(nil)
		s.hub.RecordLedgerMutation("cleanup_restored", "ui", map[string]any{"log_id": entry.ID, "original_uri": entry.OriginalURI})
		writeJSON(w, 200, entry)
	})
}
