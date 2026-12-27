package photoreview

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/zhoushoujianwork/homeroll/core/internal/connector"
	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
)

func TestChatRequiresEvidence(t *testing.T) {
	in := ledger.VisionInputItem{Path: "/WeChat/截图备份/IMG_001.jpg"}
	for _, tc := range []struct {
		name  string
		input connector.VisionTagResult
		tags  []string
	}{
		{"not the folder", connector.VisionTagResult{FaceCount: 1}, []string{"人像"}},
		{"isolated OCR character", connector.VisionTagResult{Tags: []string{"聊天截图"}, OCRSnippet: " 聊 ", IsUtility: true}, nil},
		{"utility image without screen cues", connector.VisionTagResult{OCRSnippet: "文件", IsUtility: true}, nil},
		{"camera", connector.VisionTagResult{Tags: []string{"聊天截图"}, OCRSnippet: "按住说话", HasCamera: true, FaceCount: 2}, []string{"人像", "多人"}},
		{"chat avatars", connector.VisionTagResult{Tags: []string{"聊天截图", "人像", "多人"}, OCRSnippet: "按住说话", FaceCount: 4}, []string{"截图", "聊天截图"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			it := Assess(in, tc.input)
			if !slices.Equal(it.Tags, tc.tags) {
				t.Fatalf("got %v want %v", it.Tags, tc.tags)
			}
		})
	}
}

func TestUncertainScenesExcludePrivateTextAndQualityFlags(t *testing.T) {
	in := ledger.VisionInputItem{AssetID: "a", Path: "/private/a.jpg"}
	dark := 0.0
	it := Assess(in, connector.VisionTagResult{Brightness: &dark, OCRSnippet: "private OCR"})
	if it.NeedsScene || it.Quality != "protected" {
		t.Fatal(it)
	}
	it = Assess(in, connector.VisionTagResult{Brightness: &dark})
	if it.NeedsScene || it.Quality != "review" {
		t.Fatal(it)
	}
	it = Assess(in, connector.VisionTagResult{})
	if !it.NeedsScene || it.Quality != "ok" {
		t.Fatal(it)
	}
	it.TagConflict = true
	b, err := json.Marshal(it)
	if err != nil || strings.Contains(string(b), "private") || strings.Contains(string(b), "NeedsScene") || !strings.Contains(string(b), `"tag_conflict":true`) {
		t.Fatalf("%s %v", b, err)
	}
}
