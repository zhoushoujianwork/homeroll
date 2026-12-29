package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/ai"
	"github.com/zhoushoujianwork/rollmori/core/internal/connector"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	"github.com/zhoushoujianwork/rollmori/core/internal/photoreview"
)

const (
	maxReviewPhotos = 60
	maxSceneCalls   = 3
	modelWarning    = "无法确认本机模型，已保留专项识别结果"
)

func decodeReview(w http.ResponseWriter, r *http.Request, dst any) bool {
	w.Header().Set("Cache-Control", "no-store")
	if !allowedOrigin(r.Header.Get("Origin")) {
		writeJSON(w, 403, map[string]string{"error": "不允许的请求来源"})
		return false
	}
	if kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); kind != "application/json" {
		writeJSON(w, 415, map[string]string{"error": "需要 application/json 请求"})
		return false
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
	dec.DisallowUnknownFields()
	if dec.Decode(dst) != nil || dec.Decode(new(any)) != io.EOF {
		writeJSON(w, 400, map[string]string{"error": "请求格式无效"})
		return false
	}
	return true
}

type reviewRequest struct {
	Limit       int      `json:"limit"`
	Query       string   `json:"query"`
	SampleDates bool     `json:"sample_dates"`
	CheckChat   bool     `json:"check_chat"`
	Offset      int      `json:"offset"`
	AssetIDs    []string `json:"asset_ids"`
	UseOllama   bool     `json:"use_ollama"`
}

type reviewPreview struct {
	id              string
	expires         time.Time
	proposals       map[string]ledger.ReviewedTags
	ranked, matched []string
	searchState     string
}

// Keep one bounded, short-lived preview per local daemon. Never cache OCR,
// thumbnails or model prose. No client-supplied tags or paths are accepted.
func (s *Server) photoReviewRoutes() {
	// Serialize model work, but a read-only search does not acquire the
	// tag preview lock. An existing review can still be confirmed mid-search.
	var analyze, tags sync.Mutex
	var current reviewPreview
	s.mux.HandleFunc("POST /api/ai/photo-review", func(w http.ResponseWriter, r *http.Request) {
		var req reviewRequest
		if !decodeReview(w, r, &req) {
			return
		}
		if strings.TrimSpace(req.Query) != "" && !s.photoBeta {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": photoreview.SearchBetaOnly})
			return
		}
		if !photoreview.ValidQuery(req.Query) {
			writeJSON(w, 400, map[string]string{"error": "搜索描述最多 160 个字且不能包含控制字符"})
			return
		}
		req.Query = strings.TrimSpace(req.Query)
		background := r.URL.Query().Get("background") == "1"
		if background {
			if !localPhotoTaskRequest(w, r) {
				return
			}
			if req.Query != "" {
				writeJSON(w, 400, map[string]string{"error": "快速搜图需要保持请求连接"})
				return
			}
		}
		if req.Offset < 0 || (req.SampleDates && (req.CheckChat || req.AssetIDs != nil)) || (req.AssetIDs != nil && (len(req.AssetIDs) == 0 || req.Offset != 0 || req.CheckChat)) {
			writeJSON(w, 400, map[string]string{"error": "审阅范围无效"})
			return
		}
		if req.Limit == 0 {
			req.Limit = 24
			if len(req.AssetIDs) > 0 {
				req.Limit = len(req.AssetIDs)
			}
		}
		if req.Limit < 1 || req.Limit > maxReviewPhotos || len(req.AssetIDs) > req.Limit {
			writeJSON(w, 400, map[string]string{"error": "每次可审阅 1 至 60 张本地照片"})
			return
		}
		bin := connector.ResolveVisionTaggerHelper("")
		if !connector.CheckVisionTaggerAvailable(bin) {
			writeJSON(w, 503, map[string]string{"error": "不支持照片审阅，请安装 macOS 版 Apple Vision 助手"})
			return
		}
		if !analyze.TryLock() {
			writeJSON(w, 409, map[string]string{"error": "已有照片审阅任务正在运行"})
			return
		}
		if req.Query == "" && !tags.TryLock() {
			analyze.Unlock()
			writeJSON(w, 409, map[string]string{"error": "已有照片审阅任务正在运行"})
			return
		}
		release := func() {
			if req.Query == "" {
				tags.Unlock()
			}
			analyze.Unlock()
		}
		transferred := false
		defer func() {
			if !transferred {
				release()
			}
		}()
		var candidates []ledger.PhotoCandidate
		var err error
		if req.SampleDates {
			candidates, err = s.db.SampleDateCandidates(r.Context(), req.Limit, req.Offset)
		} else {
			candidates, err = s.db.ReviewCandidates(r.Context(), req.AssetIDs, req.Limit+1, req.Offset, req.CheckChat)
		}
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": "无法读取本地照片列表"})
			return
		}
		more := len(candidates) > req.Limit
		if more {
			candidates = candidates[:req.Limit]
		}
		if background {
			start := map[string]any{
				"stage": "start", "total": len(candidates), "limit": req.Limit,
				"offset": req.Offset, "check_chat": req.CheckChat, "sample_dates": req.SampleDates,
			}
			transferred = true
			task := s.photoReviewTask.start(start, true, func(ctx context.Context, emit func(any) bool) photoTaskResult {
				preview, terminal, failed := s.completePhotoReview(ctx, candidates, req, more, emit)
				return photoTaskResult{
					event: terminal, failed: failed, previewID: preview.id,
					commit: func() { current = preview },
				}
			}, release)
			if task == nil {
				writeJSON(w, 503, map[string]string{"error": "暂时无法启动后台照片审阅"})
				return
			}
			writeJSON(w, 202, task)
			return
		}
		w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
		enc := json.NewEncoder(w)
		ctrl := http.NewResponseController(w)
		emit := func(data any) bool { return r.Context().Err() == nil && enc.Encode(data) == nil && ctrl.Flush() == nil }
		if !emit(map[string]any{"stage": "start", "total": len(candidates)}) {
			return
		}
		preview, terminal, failed := s.completePhotoReview(r.Context(), candidates, req, more, emit)
		// Search streams retain a nonempty ID for NDJSON clients, but it
		// never becomes a token accepted by /photo-review/apply.
		if emit(terminal) && !failed && req.Query == "" {
			current = preview
			s.photoReviewTask.invalidateReview(preview.id)
		}
	})
	s.mux.HandleFunc("POST /api/ai/photo-review/apply", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID       string   `json:"preview_id"`
			AssetIDs []string `json:"asset_ids"`
			Confirm  bool     `json:"confirm"`
		}
		if !decodeReview(w, r, &req) {
			return
		}
		if !req.Confirm || req.ID == "" || len(req.AssetIDs) == 0 || len(req.AssetIDs) > maxReviewPhotos {
			writeJSON(w, 400, map[string]string{"error": "请先预览并确认所选照片"})
			return
		}
		if !tags.TryLock() {
			writeJSON(w, 409, map[string]string{"error": "已有照片审阅任务正在运行"})
			return
		}
		defer tags.Unlock()
		stale := func() { writeJSON(w, 409, map[string]string{"error": ledger.ErrStaleReview.Error()}) }
		if current.id != req.ID || time.Now().After(current.expires) {
			stale()
			return
		}
		var edits []ledger.ReviewedTags
		seen := map[string]bool{}
		for _, id := range req.AssetIDs {
			e, ok := current.proposals[id]
			if !ok || seen[id] || !connector.ReviewFileCurrent(e.PhotoCandidate) {
				stale()
				return
			}
			seen[id] = true
			edits = append(edits, e)
		}
		n, err := s.db.ApplyReviewedTags(r.Context(), edits)
		if err == ledger.ErrStaleReview {
			stale()
			return
		}
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": "标签保存失败"})
			return
		}
		s.photoReviewTask.markApplied(current.id, n)
		current = reviewPreview{}
		if n > 0 {
			s.hub.RecordLedgerMutation("tags_indexed", "ui", map[string]any{"added": n})
		}
		writeJSON(w, 200, map[string]int64{"added": n})
	})
}

func (s *Server) completePhotoReview(ctx context.Context, candidates []ledger.PhotoCandidate, req reviewRequest, more bool, emit func(any) bool) (reviewPreview, map[string]any, bool) {
	preview, calls, warning, err := s.runReview(ctx, candidates, req, func(it photoreview.Item) bool {
		return emit(map[string]any{"stage": "item", "item": it})
	})
	if err != nil {
		return reviewPreview{}, map[string]any{"stage": "error", "message": "无法完成本地照片审阅"}, true
	}
	done := map[string]any{"stage": "done", "preview_id": preview.id, "model_calls": calls, "warning": warning, "ranked_ids": preview.ranked, "has_more": more}
	if req.Query != "" {
		done["matched_ids"], done["search_state"] = preview.matched, preview.searchState
	}
	return preview, done, false
}

func (s *Server) reviewModel() string {
	cfg, err := s.db.GetAIConfig()
	if err != nil || !cfg.Configured || cfg.ProviderID != "ollama" || cfg.VerifiedAt == nil || !cfg.SendThumbnails {
		return ""
	}
	switch strings.TrimSuffix(cfg.BaseURL, "/") {
	case "http://127.0.0.1:11434/v1", "http://localhost:11434/v1", "http://[::1]:11434/v1":
		return cfg.Model
	}
	return ""
}

func (s *Server) runReview(ctx context.Context, candidates []ledger.PhotoCandidate, req reviewRequest, emit func(photoreview.Item) bool) (reviewPreview, int, string, error) {
	p := reviewPreview{proposals: make(map[string]ledger.ReviewedTags)}
	var token [16]byte
	if _, err := rand.Read(token[:]); err != nil {
		return p, 0, "", err
	}
	calls := 0
	var warning, model string
	if req.UseOllama {
		model = s.reviewModel()
		if model == "" {
			warning = modelWarning
		}
	}

	results, err := photoreview.Analyze(ctx, s.db, candidates, photoreview.Options{
		Query:     req.Query,
		Thumbnail: func() bool { return model != "" && calls < maxSceneCalls },
		Emit: func(c ledger.PhotoCandidate, item photoreview.Item, thumbnail []byte) bool {
			entry := ledger.ReviewedTags{PhotoCandidate: c, Tags: item.Tags}
			if item.NeedsScene && model != "" && calls < maxSceneCalls {
				if len(thumbnail) == 0 || s.reviewModel() != model {
					warning, model = modelWarning, ""
				} else {
					calls++
					tags, err := ai.ReviewLocalScene(ctx, s.ollamaHostOverride, model, thumbnail)
					if err != nil {
						warning, model = modelWarning, ""
					} else {
						item.ModelUsed = true
						item.SceneTags = append(item.SceneTags, tags...)
						item.Tags = append(item.Tags, tags...)
						entry.SceneTags = tags
					}
				}
			}
			if req.Query == "" && len(item.Tags) > 0 {
				p.proposals[c.AssetID] = entry
			}

			return emit(item)
		},
	})
	if err != nil {
		return p, calls, warning, err
	}
	p.ranked, p.matched, p.searchState = results.Ranked, results.Matched, results.SearchState()
	if results.SearchUnavailable {
		if warning != "" {
			warning += "\n"
		}
		warning += "本机搜图模型不可用，已保留审阅结果"
	}
	p.id = hex.EncodeToString(token[:])
	p.expires = time.Now().Add(30 * time.Minute)
	return p, calls, warning, nil
}
