package photoreview

import (
	"math"
	"slices"
	"testing"
)

func TestMatchesRequireEvidence(t *testing.T) {
	items := []Item{
		{AssetID: "icon"},
		{AssetID: "avatar", FaceCount: 2, Tags: []string{"截图"}},
		{AssetID: "chat", Tags: []string{"截图", "聊天截图"}},
		{AssetID: "beach"},
		{AssetID: "beachGroup", FaceCount: 2},
		{AssetID: "indoors", FaceCount: 4},
		{AssetID: "broken", Quality: "skipped"},
		{AssetID: "unknown"},
	}
	scores := map[string]float64{"icon": .01, "avatar": .10, "chat": .002, "beach": .09, "beachGroup": .083, "indoors": .055, "broken": .12, "unknown": math.NaN()}
	for _, tc := range []struct {
		query string
		want  []string
	}{
		{"海边", []string{"beach", "beachGroup"}},
		{"海边的家庭合影", []string{"beachGroup"}},
		{"多人合影", []string{"beachGroup", "indoors"}},
		{"聊天截图", []string{"avatar", "chat"}},
	} {
		ranked := Rank(tc.query, items, scores)
		if got := Matches(tc.query, items, scores, ranked); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %v", tc.query, got)
		}
	}
	for _, ranked := range [][]string{{"icon"}, {"missing", "broken", "unknown", "indoors", "icon"}, nil} {
		if got := Matches("海边的家庭合影", items, scores, ranked); got == nil || len(got) > 0 {
			t.Fatal("weak or invalid results", got)
		}
	}
}

func TestCaptionBoundaries(t *testing.T) {
	for _, q := range []string{"海边", "海滩", "海边合照", "family at the BEACH"} {
		if caption(q) == "" {
			t.Error(q)
		}
	}
	for _, q := range []string{"排除海边", "no beach", "沙滩车以外", "猫头鹰", "热狗", "大熊猫", "上海", "beachball"} {
		if caption(q) != "" {
			t.Error(q)
		}
	}
}
