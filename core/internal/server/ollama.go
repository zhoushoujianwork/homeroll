package server

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"sync"

	"github.com/zhoushoujianwork/rollmori/core/internal/ai"
)

func (s *Server) ollamaRoutes() {
	s.mux.HandleFunc("GET /api/ai/ollama/status", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, ai.LocalOllamaStatus(r.Context(), s.ollamaHostOverride))
	})

	var running sync.Mutex
	s.mux.HandleFunc("POST /api/ai/ollama/run", func(w http.ResponseWriter, r *http.Request) {
		if !allowedOrigin(r.Header.Get("Origin")) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "不允许的请求来源"})
			return
		}
		if mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mediaType != "application/json" {
			writeJSON(w, http.StatusUnsupportedMediaType, map[string]string{"error": "需要 application/json 请求"})
			return
		}
		var req struct {
			Model          string `json:"model"`
			SendThumbnails bool   `json:"send_thumbnails"`
			Confirm        bool   `json:"confirm"`
			AllowPull      *bool  `json:"allow_pull"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&req) != nil || decoder.Decode(new(any)) != io.EOF {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求格式无效"})
			return
		}

		if req.Confirm {
			if !running.TryLock() {
				writeJSON(w, http.StatusConflict, map[string]string{"error": "已有本地模型正在安装或启动，请稍后重试"})
				return
			}
			defer running.Unlock()
		}

		ctx := r.Context()
		plan, err := ai.PlanOllama(ctx, s.ollamaHostOverride, req.Model)
		if err != nil {
			code := http.StatusBadRequest
			if errors.Is(err, ai.ErrOllamaOffline) {
				code = http.StatusServiceUnavailable
			}
			writeJSON(w, code, map[string]string{"error": err.Error()})
			return
		}
		if !req.Confirm {
			writeJSON(w, http.StatusOK, plan)
			return
		}

		// The user may have previewed an installed model that was since removed.
		if plan.NeedsPull && req.AllowPull != nil && !*req.AllowPull {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "本机模型已变化，请重新检测后确认下载"})
			return
		}
		w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		enc := json.NewEncoder(w)
		controller := http.NewResponseController(w)
		emit := func(progress ai.OllamaProgress) error {
			if err := enc.Encode(progress); err != nil {
				return err
			}
			return controller.Flush()
		}
		cfg, err := plan.Run(ctx, req.SendThumbnails, emit)
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			cfg, err = s.db.SaveVerifiedAIConfig(ctx, cfg)
		}
		if err != nil {
			_ = emit(ai.OllamaProgress{Stage: "error", Message: err.Error()})
			return
		}
		s.hub.RecordLedgerMutation("ai_config_updated", "ui", map[string]any{
			"provider_id": cfg.ProviderID,
			"model":       cfg.Model,
			"configured":  cfg.Configured,
			"has_api_key": cfg.HasAPIKey,
		})
		_ = emit(ai.OllamaProgress{Stage: "done", Message: "本地模型已运行并保存", Config: &cfg})
	})
}
