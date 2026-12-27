package photoreview

import (
	"maps"
	"math"
	"slices"
	"testing"
)

func TestRankConservativeIntent(t *testing.T) {
	items := []Item{
		{AssetID: "screen", Tags: []string{"截图"}, FaceCount: 3},
		{AssetID: "chat", Tags: []string{"截图", "聊天截图"}, FaceCount: 4},
		{AssetID: "missed", TagConflict: true},
		{AssetID: "solo", FaceCount: 1},
		{AssetID: "pair", FaceCount: 2},
	}
	scores := map[string]float64{"screen": 0.116, "chat": 0.114, "missed": 0.112, "solo": 0.110, "pair": 0.108}
	baseline := []string{"screen", "chat", "missed", "solo", "pair"}
	for _, tc := range []struct {
		want    string
		queries []string
	}{
		{"pair", []string{"海边的家庭合影", "两个人的合照", "全家福", "两个宝宝一起玩水", "GROUP PHOTO", "family portrait", "four children at a party"}},
		{"solo", []string{"人像照片", "自拍", "Portraits at the beach", "selfie"}},
		{"screen", []string{"手机屏幕截图", "screen shots", "屏幕快照", "截屏里的合影"}},
		{"chat", []string{"聊天截图", "聊天记录", "chat screenshot", "微信截图"}},
	} {
		for _, q := range tc.queries {
			if got := Rank(q, items, scores); len(got) != len(items) || got[0] != tc.want {
				t.Errorf("%s: %v want %s", q, got, tc.want)
			}
		}
	}
	for _, q := range []string{"", "多人游戏", "海边", "生日吃蛋糕", "不含人物的截图", "排除聊天截图", "没有人像的风景", "合影以外", "no portraits", "without a screenshot", "not a family portrait", "exclude screenshots", "don't show selfies", "portraiture", "a group of flowers"} {
		if got := Rank(q, items, scores); !slices.Equal(got, baseline) {
			t.Errorf("%s: %v", q, got)
		}
	}
}

func TestRankBoundedAndStable(t *testing.T) {
	items := []Item{
		{AssetID: "pair", FaceCount: 2},
		{AssetID: "crowd", FaceCount: 70},
		{AssetID: "unrelated", FaceCount: 90},
		{AssetID: "semantic"},
		{AssetID: "avatar", Tags: []string{"截图"}, FaceCount: 20},
		{AssetID: "conflict", TagConflict: true},
	}
	scores := map[string]float64{"semantic": 0.145, "avatar": 0.128, "pair": 0.119, "crowd": 0.119, "conflict": 0.118, "unrelated": 0.081}
	original := maps.Clone(scores)
	if got := Rank("合影", items, scores); !slices.Equal(got, []string{"semantic", "pair", "crowd", "avatar", "conflict", "unrelated"}) {
		t.Fatal(got)
	}
	if got := Rank("", items, scores); !slices.Equal(got, []string{"semantic", "avatar", "pair", "crowd", "conflict", "unrelated"}) {
		t.Fatal(got)
	}
	if !maps.Equal(original, scores) || items[0].AssetID != "pair" {
		t.Fatal("inputs mutated")
	}
}

func TestRankMissingAndInvalid(t *testing.T) {
	items := []Item{
		{AssetID: "no-score"}, {AssetID: "zero"}, {AssetID: "skipped", Quality: "skipped"}, {AssetID: "neg"},
		{AssetID: "nan"}, {AssetID: "inf"}, {AssetID: "zero"}, {},
	}
	scores := map[string]float64{"": 1, "zero": 0, "skipped": 1, "neg": -0.1, "nan": math.NaN(), "inf": math.Inf(1), "other": 1}
	if got := Rank("", items, scores); !slices.Equal(got, []string{"zero", "neg"}) {
		t.Fatal(got)
	}
	if got := Rank("截图", items, nil); len(got) != 0 {
		t.Fatal(got)
	}
}
