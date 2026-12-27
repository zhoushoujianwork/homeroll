package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/zhoushoujianwork/homeroll/core/internal/ai"
	"github.com/zhoushoujianwork/homeroll/core/internal/connector"
	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
	"github.com/zhoushoujianwork/homeroll/core/internal/media"
)

const (
	maxReviewPhotos = 60
	maxSceneCalls   = 3
	modelWarning    = "无法确认本机模型，已保留专项识别结果"
)

type reviewItem struct {
	AssetID    string   `json:"asset_id"`
	ReplicaID  string   `json:"replica_id"`
	Name       string   `json:"name"`
	Tags       []string `json:"tags"`
	SceneTags  []string `json:"scene_tags"`
	FaceCount  int      `json:"face_count"`
	HumanCount int      `json:"human_count"`
	Quality    string   `json:"quality"`
	Reason     string   `json:"reason"`
	ModelUsed  bool     `json:"model_used"`
	needsScene bool
}

// Keep the fast background index and interactive review consistent. The
// generative model never decides identity, screenshot status or photo quality.
func assessPhoto(in ledger.VisionInputItem, v connector.VisionTagResult) reviewItem {
	item := reviewItem{AssetID: in.AssetID, Tags: []string{}, SceneTags: []string{}, Quality: "ok", FaceCount: v.FaceCount, HumanCount: v.HumanCount}
	hasText := strings.TrimSpace(v.OCRSnippet) != ""
	camera := v.HasCamera || in.Camera
	known := in.Category == domain.CategoryScreenshot || media.DetectCategory(filepath.Base(in.Path)) == domain.CategoryScreenshot
	screenCue := slices.Contains(v.Tags, "截图") || slices.Contains(v.Tags, "聊天截图")
	screen := known || (!camera && screenCue && hasText && (v.IsUtility || slices.Contains(v.Tags, "聊天截图")))
	if !known && camera && screenCue {
		item.Reason = "相机信息与截图线索冲突，暂缓截图标签"
	}
	people := v.FaceCount > 0 || (v.HumanCount > 0 && slices.Contains(v.Tags, "人像"))
	// Low detail alone often means a soft background or a graphic. Request
	// review only with a second signal. A low aesthetic score is never enough.
	extreme := v.Brightness != nil && (*v.Brightness < 10 || *v.Brightness > 245)
	soft := v.Detail != nil && *v.Detail < 30 && (v.AestheticScore == nil && *v.Detail < 8 || v.AestheticScore != nil && *v.AestheticScore < -0.5)
	if extreme || soft {
		if hasText || screen || v.IsUtility || v.FaceCount > 0 || v.HumanCount > 0 || slices.Contains(v.Tags, "人像") {
			item.Quality = "protected"
			item.Reason = "检测到人物、文字或实用内容，建议保留"
		} else {
			item.Quality = "review"
			item.Reason = "画面细节偏少，请核对原图"
			if extreme {
				item.Reason = "画面接近全黑或全白，请核对原图"
			}
		}
	}
	if screen {
		item.Tags = append(item.Tags, "截图")
		if slices.Contains(v.Tags, "聊天截图") {
			item.Tags = append(item.Tags, "聊天截图")
		}
	} else if people {
		item.Tags = append(item.Tags, "人像")
		if v.FaceCount > 1 {
			item.Tags = append(item.Tags, "多人")
		}
	}
	hasContent := false
	for _, t := range v.Tags {
		group := ledger.TagGroupFor(t)
		if t == "聊天截图" || t == "人像" || t == "多人" || slices.Contains(item.Tags, t) {
			continue
		}
		if group == "document" || (group == "scene" && !screen && item.Quality != "review") {
			item.Tags = append(item.Tags, t)
			hasContent = true
		}
	}
	// No model work for screenshots, readable text, utility images, quality
	// warnings, previously settled scenes or items with conflicting screen cues.
	item.needsScene = !hasContent && !screen && !screenCue && !hasText && !v.IsUtility && item.Quality == "ok"
	return item
}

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
	Limit     int      `json:"limit"`
	AssetIDs  []string `json:"asset_ids"`
	UseOllama bool     `json:"use_ollama"`
}

type reviewPreview struct {
	id        string
	expires   time.Time
	proposals map[string]ledger.ReviewedTags
}

// Keep one bounded, short-lived preview per local daemon. Never cache OCR,
// thumbnails or model prose. No client-supplied tags or paths are accepted.
func (s *Server) photoReviewRoutes() {
	var lock sync.Mutex
	var current reviewPreview
	s.mux.HandleFunc("POST /api/ai/photo-review", func(w http.ResponseWriter, r *http.Request) {
		var req reviewRequest
		if !decodeReview(w, r, &req) {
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
		if !lock.TryLock() {
			writeJSON(w, 409, map[string]string{"error": "已有照片审阅任务正在运行"})
			return
		}
		defer lock.Unlock()
		candidates, err := s.db.PhotoCandidates(r.Context(), req.AssetIDs, req.Limit)
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": "无法读取本地照片列表"})
			return
		}
		w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
		enc := json.NewEncoder(w)
		ctrl := http.NewResponseController(w)
		emit := func(data any) bool { return r.Context().Err() == nil && enc.Encode(data) == nil && ctrl.Flush() == nil }
		if !emit(map[string]any{"stage": "start", "total": len(candidates)}) {
			return
		}
		preview, calls, warning, err := s.runReview(r.Context(), bin, candidates, req.UseOllama, func(it reviewItem) bool {
			return emit(map[string]any{"stage": "item", "item": it})
		})
		if err != nil {
			emit(map[string]string{"stage": "error", "message": "无法完成本地照片审阅"})
			return
		}
		if emit(map[string]any{"stage": "done", "preview_id": preview.id, "model_calls": calls, "warning": warning}) {
			current = preview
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
		if !lock.TryLock() {
			writeJSON(w, 409, map[string]string{"error": "已有照片审阅任务正在运行"})
			return
		}
		defer lock.Unlock()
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
		current = reviewPreview{}
		if n > 0 {
			s.hub.RecordLedgerMutation("tags_indexed", "ui", map[string]any{"added": n})
		}
		writeJSON(w, 200, map[string]int64{"added": n})
	})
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

func (s *Server) runReview(ctx context.Context, bin string, candidates []ledger.PhotoCandidate, useModel bool, emit func(reviewItem) bool) (reviewPreview, int, string, error) {
	p := reviewPreview{proposals: make(map[string]ledger.ReviewedTags)}
	var token [16]byte
	if _, err := rand.Read(token[:]); err != nil {
		return p, 0, "", err
	}
	calls := 0
	var warning, model string
	if useModel {
		model = s.reviewModel()
		if model == "" {
			warning = modelWarning
		}
	}
	for batch := range slices.Chunk(candidates, 8) {
		var inputs []ledger.VisionInputItem
		ready := map[string]bool{}
		for _, c := range batch {
			if err := ctx.Err(); err != nil {
				return p, calls, warning, err
			}
			if connector.ReviewFileCurrent(c) {
				c.Review = model != "" && calls < maxSceneCalls
				inputs = append(inputs, c.VisionInputItem)
				ready[c.AssetID] = true
			}
		}
		results, err := connector.RunVisionTaggerBatch(ctx, bin, inputs)
		if err != nil {
			return p, calls, warning, err
		}
		byID := map[string]connector.VisionTagResult{}
		for _, v := range results {
			byID[v.AssetID] = v
		}
		for _, c := range batch {
			v, ok := byID[c.AssetID]
			item := reviewItem{AssetID: c.AssetID, Quality: "skipped", Tags: []string{}, SceneTags: []string{}, Reason: "文件不可用或已变更"}
			if ready[c.AssetID] && (!ok || v.Error != "") {
				item.Reason = "无法读取图片"
			} else if ready[c.AssetID] {
				item = assessPhoto(c.VisionInputItem, v)
				entry := ledger.ReviewedTags{PhotoCandidate: c, Tags: item.Tags}
				if item.needsScene && model != "" && calls < maxSceneCalls {
					if len(v.Thumbnail) == 0 || s.reviewModel() != model {
						warning, model = modelWarning, ""
					} else {
						calls++
						tags, err := ai.ReviewLocalScene(ctx, s.ollamaHostOverride, model, v.Thumbnail)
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
				if len(item.Tags) > 0 {
					p.proposals[c.AssetID] = entry
				}
			}
			item.ReplicaID, item.Name = c.ReplicaID, c.Name
			if ctx.Err() != nil || !emit(item) {
				return p, calls, warning, context.Canceled
			}
		}
	}
	p.id = hex.EncodeToString(token[:])
	p.expires = time.Now().Add(30 * time.Minute)
	return p, calls, warning, nil
}
