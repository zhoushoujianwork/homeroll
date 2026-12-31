package server

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/planner"
)

type batchPreview struct {
	BatchID string                `json:"batch_id"`
	ID      string                `json:"preview_id"`
	Items   []planner.RestorePlan `json:"items"`
	expires time.Time
}

func (s *Server) batchRestoreRoutes() {
	s.mux.HandleFunc("GET /api/cleanup/batches", func(w http.ResponseWriter, r *http.Request) {
		if !localAutoRequest(r) {
			writeJSON(w, 403, map[string]string{"error": "仅允许本机操作"})
			return
		}
		batches, err := s.db.CleanupBatches(r.Context())
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": "无法读取清理批次"})
			return
		}
		writeJSON(w, 200, map[string]any{"batches": batches})
	})
	s.mux.HandleFunc("POST /api/cleanup/batches/preview", s.reviewBatch)
	s.mux.HandleFunc("POST /api/cleanup/batches/restore", s.reviewBatch)
}

func (s *Server) reviewBatch(w http.ResponseWriter, r *http.Request) {
	fail := func(code int, message string) { writeJSON(w, code, map[string]string{"error": message}) }
	if !localAutoRequest(r) {
		fail(403, "仅允许本机操作")
		return
	}
	var req struct {
		BatchID string `json:"batch_id"`
		ID      string `json:"preview_id"`
		Confirm bool   `json:"confirm"`
	}
	if json.NewDecoder(r.Body).Decode(&req) != nil || req.BatchID == "" {
		fail(400, "请选择清理批次")
		return
	}
	if !s.archiveScope.TryLock() {
		fail(409, "归档任务进行中，请稍后再试")
		return
	}
	defer s.archiveScope.Unlock()
	if r.URL.Path == "/api/cleanup/batches/preview" {
		items, err := planner.PreviewBatchRestore(r.Context(), s.db, req.BatchID)
		if err != nil {
			fail(409, "无法预览批次，请稍后刷新重试")
			return
		}
		p := batchPreview{BatchID: req.BatchID, Items: items}
		s.batchPreview.Store(nil)
		for _, item := range items {
			if item.Blocked == "" {
				p.ID = newPrefixedPreviewID("batch_restore")
				p.expires = time.Now().Add(5 * time.Minute)
				s.batchPreview.Store(&p)
				break
			}
		}
		writeJSON(w, 200, p)
		return
	}
	if req.ID == "" || !req.Confirm {
		fail(400, "需要预览并确认恢复")
		return
	}
	p := s.batchPreview.Load()
	if p == nil || p.ID != req.ID || p.BatchID != req.BatchID || !time.Now().Before(p.expires) || !s.batchPreview.CompareAndSwap(p, nil) {
		fail(409, "预览已失效，请重新预览")
		return
	}
	result, err := planner.ApplyBatchRestore(r.Context(), s.db, p.BatchID, p.Items, req.Confirm)
	if len(result.RestoredIDs) > 0 {
		s.archivePreview.Store(nil)
		s.hub.RecordLedgerMutation("cleanup_restored", "ui", map[string]any{"batch_id": p.BatchID, "count": len(result.RestoredIDs)})
	}
	if err != nil {
		fail(409, err.Error())
		return
	}
	writeJSON(w, 200, result)
}
