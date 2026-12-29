// Package photoreview shares on-device review decisions between the desktop,
// background indexing and read-only MCP operations.
package photoreview

import (
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/zhoushoujianwork/rollmori/core/internal/connector"
	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	"github.com/zhoushoujianwork/rollmori/core/internal/media"
)

type Item struct {
	AssetID     string   `json:"asset_id"`
	ReplicaID   string   `json:"replica_id"`
	Name        string   `json:"name"`
	Tags        []string `json:"tags"`
	SceneTags   []string `json:"scene_tags"`
	FaceCount   int      `json:"face_count"`
	HumanCount  int      `json:"human_count"`
	Quality     string   `json:"quality"`
	Reason      string   `json:"reason"`
	ModelUsed   bool     `json:"model_used"`
	TagConflict bool     `json:"tag_conflict,omitempty"`
	NeedsScene  bool     `json:"-"`
}

// Keep the fast background index and interactive review consistent. The
// generative model never decides identity, screenshot status or photo quality.
func Assess(in ledger.VisionInputItem, v connector.VisionTagResult) Item {
	item := Item{AssetID: in.AssetID, Tags: []string{}, SceneTags: []string{}, Quality: "ok", FaceCount: v.FaceCount, HumanCount: v.HumanCount}
	text := strings.TrimSpace(v.OCRSnippet)
	hasText := text != ""
	camera := v.HasCamera || in.Camera
	known := in.Category == domain.CategoryScreenshot || media.DetectCategory(filepath.Base(in.Path)) == domain.CategoryScreenshot
	screenCue := slices.Contains(v.Tags, "截图") || slices.Contains(v.Tags, "聊天截图")
	// A stray OCR character protects content from quality flags, but is
	// insufficient evidence for classifying a chat or a screenshot.
	screen := known || (!camera && screenCue && utf8.RuneCountInString(text) >= 2 && (v.IsUtility || slices.Contains(v.Tags, "聊天截图")))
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
	item.NeedsScene = !hasContent && !screen && !screenCue && !hasText && !v.IsUtility && item.Quality == "ok"
	return item
}
