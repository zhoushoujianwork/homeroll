package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	"github.com/zhoushoujianwork/rollmori/core/internal/planner"
)

func (s *Server) existingBackupRoutes() {
	s.largeBackup.routes(s)
	var mu sync.Mutex
	var plan *planner.ExistingPlan
	var id string
	var expires time.Time
	handler := func(w http.ResponseWriter, r *http.Request) {
		fail := func(code int, msg string) { writeJSON(w, code, map[string]string{"error": msg}) }
		if !localAutoRequest(r) {
			fail(403, "仅允许本机操作")
			return
		}
		if r.Method == http.MethodGet {
			source := r.URL.Query().Get("source_id")
			if _, err := s.db.GetSourceByID(source); err != nil {
				fail(400, "请选择接入来源")
				return
			}
			items, err := s.db.ExistingBackups(r.Context(), source)
			if err != nil {
				fail(500, "无法读取登记记录")
				return
			}
			writeJSON(w, 200, map[string]any{"items": items})
			return
		}
		if !mu.TryLock() {
			fail(409, "已有备份核验正在进行")
			return
		}
		defer mu.Unlock()
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 65536))
		decoder.DisallowUnknownFields()
		if r.URL.Path == "/api/archive/existing/preview" {
			var req struct {
				SourceID     string `json:"source_id"`
				Root         string `json:"root"`
				IncludeLarge bool   `json:"include_large"`
			}
			if decoder.Decode(&req) != nil || decoder.Decode(&struct{}{}) != io.EOF || req.SourceID == "" || req.Root == "" {
				fail(400, "请选择接入来源和旧目录")
				return
			}
			plan, id = nil, ""
			p, err := planner.PreviewExisting(r.Context(), s.db, req.SourceID, req.Root, req.IncludeLarge)
			if err != nil {
				switch {
				case errors.Is(err, planner.ErrExistingDirectory):
					fail(400, err.Error())
				case errors.Is(err, ledger.ErrExistingChanged):
					fail(409, "目录已变化，请重新核验")
				default:
					fail(500, "无法完成已有备份核验")
				}
				return
			}
			if len(p.Items) > 0 {
				id = newPrefixedPreviewID("existing")
				expires = time.Now().Add(5 * time.Minute)
				plan = p
			}
			writeJSON(w, 200, struct {
				*planner.ExistingPlan
				ID string `json:"preview_id"`
			}{p, id})
			return
		}
		var req struct {
			ID      string `json:"preview_id"`
			Confirm bool   `json:"confirm"`
		}
		if decoder.Decode(&req) != nil || decoder.Decode(&struct{}{}) != io.EOF || req.ID == "" || !req.Confirm {
			fail(400, "请预览并确认登记")
			return
		}
		var approved *planner.ExistingPlan
		if strings.HasPrefix(req.ID, "large_") {
			approved = s.largeBackup.claim(req.ID)
		} else if plan != nil && req.ID == id && time.Now().Before(expires) {
			approved = plan
			plan, id = nil, ""
		}
		if approved == nil {
			fail(409, "预览已失效，请重新核验")
			return
		}

		result, err := approved.Apply(r.Context(), s.db, req.Confirm)
		if strings.HasPrefix(req.ID, "large_") {
			s.largeBackup.finishApply(s.db, err == nil)
		}
		if errors.Is(err, ledger.ErrExistingChanged) {
			fail(409, "文件或接入来源已变化，请重新核验")
			return
		}
		if err != nil {
			fail(500, "无法登记已有备份")
			return
		}
		writeJSON(w, 200, result)
	}
	s.mux.HandleFunc("GET /api/archive/existing", handler)
	s.mux.HandleFunc("POST /api/archive/existing/preview", handler)
	s.mux.HandleFunc("POST /api/archive/existing/apply", handler)
}
