package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"

	"github.com/zhoushoujianwork/rollmori/core/internal/previewbackfill"
)

type mobilePreviewJob struct {
	mu     sync.Mutex
	status previewbackfill.Status
	cancel context.CancelFunc
	closed bool
	wg     sync.WaitGroup
}

func (j *mobilePreviewJob) close() {
	j.mu.Lock()
	j.closed = true
	if j.cancel != nil {
		j.cancel()
	}
	j.mu.Unlock()
	j.wg.Wait()
}
func (s *Server) mobilePreviewRoutes() {
	const base = "/api/s3/mobile-previews/"
	s.mux.HandleFunc("GET "+base+"status", func(w http.ResponseWriter, r *http.Request) {
		j := &s.mobilePreviews
		j.mu.Lock()
		st := j.status
		j.mu.Unlock()
		if st.State == "" {
			st.State = "idle"
		}
		writeJSON(w, http.StatusOK, st)
	})
	s.mux.HandleFunc("POST "+base+"preview", s.startMobilePreviews(false))
	s.mux.HandleFunc("POST "+base+"apply", s.startMobilePreviews(true))
}
func (s *Server) startMobilePreviews(apply bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			RestoredAssetID  *string `json:"restored_asset_id"`
			ConfirmDownload  *bool   `json:"confirm_download"`
			PublishWhenReady bool    `json:"publish_when_ready"`
			Target           string  `json:"target"`
			PlanID           string  `json:"plan_id"`
			Confirm          bool    `json:"confirm"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		dec.DisallowUnknownFields()
		if dec.Decode(&req) != nil || dec.Decode(new(any)) != io.EOF || (apply && (!req.Confirm || req.PlanID == "")) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请先预览并确认发布"})
			return
		}
		restored := req.RestoredAssetID != nil || req.ConfirmDownload != nil
		if (!req.PublishWhenReady && req.Target != "") || req.PublishWhenReady && (apply || restored || strings.TrimSpace(req.Target) == "" || req.PlanID != "") {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "仅支持将本地生成的缩略图发布到指定云归档目标"})
			return
		}
		if restored && (apply || req.RestoredAssetID == nil || strings.TrimSpace(*req.RestoredAssetID) == "" || req.ConfirmDownload == nil || !*req.ConfirmDownload) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请选择一张已解冻照片并确认下载"})
			return
		}
		j := &s.mobilePreviews
		j.mu.Lock()
		if j.closed || j.cancel != nil || (apply && (j.status.State != "ready" || req.PlanID != j.status.PlanID || j.status.Generated == 0)) {
			j.mu.Unlock()
			writeJSON(w, http.StatusConflict, map[string]string{"error": "任务正在运行或计划已失效"})
			return
		}
		var location string
		if req.PublishWhenReady {
			target, loc, err := previewbackfill.CurrentTarget(s.db)
			if err != nil || target != req.Target {
				j.mu.Unlock()
				writeJSON(w, http.StatusConflict, map[string]string{"error": "云归档目标已变化，请刷新后重试"})
				return
			}
			location = loc
		}
		if apply {
			j.status.State = "publishing"
		} else {
			j.status = previewbackfill.Status{State: "preparing", Target: req.Target}
		}
		st := j.status
		ctx, cancel := context.WithCancel(context.Background())
		j.cancel = cancel
		j.wg.Go(func() {
			defer cancel()
			report := func(next previewbackfill.Status) {
				st = next
				if next.State == "ready" || next.State == "completed" {
					return
				}
				j.mu.Lock()
				j.status = st
				j.mu.Unlock()
			}
			var err error
			publish := func() error {
				s.archiveScope.RLock()
				defer s.archiveScope.RUnlock()
				return previewbackfill.Publish(ctx, s.db, s.s3Store(), s.s3PreviewHTTPClient, st, report)
			}
			if apply {
				err = publish()
			} else if restored {
				s.archiveScope.RLock()
				err = previewbackfill.PreviewRestoredWithStore(ctx, s.db, s.s3Store(), s.s3PreviewHTTPClient, *req.RestoredAssetID, report)
				s.archiveScope.RUnlock()
			} else {
				err = previewbackfill.PreviewAt(ctx, s.db, location, report)
				if err == nil && req.PublishWhenReady {
					if st.Generated == 0 {
						st.State = "completed"
					} else {
						err = publish()
					}
				}
			}
			if err != nil {
				st.State = "failed"
				st.Error = err.Error()
			}
			j.mu.Lock()
			j.status = st
			j.cancel = nil
			j.mu.Unlock()
		})
		initial := j.status
		j.mu.Unlock()
		writeJSON(w, http.StatusAccepted, initial)
	}
}
