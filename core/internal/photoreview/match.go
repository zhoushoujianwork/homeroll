package photoreview

import (
	"math"
	"regexp"
	"slices"
	"strings"

	"github.com/zhoushoujianwork/homeroll/core/internal/photomodel"
)

// SearchEnabled is evaluated once from the launch channel, before serving
// requests. Runtime UI metadata and update preferences are both editable.
func SearchEnabled(channel string) bool {
	return channel == "dev" || channel == "beta"
}

const SearchBetaOnly = "按描述搜图仅在 Beta 版提供"

// The same text projection works for an in-memory batch and an existing
// private index. Retain the literal vector for the MCP semantic baseline.
type Search struct {
	Literal, Vector []float32
	Scale           float64
}

const reference = "一张照片"

// Short scene terms are often swamped by other words (especially "family"
// and "photo"). Use a second, concrete caption in the model's other language.
// Avoid expanding negations, ambiguous substrings, or unrelated compound nouns.
var captions = []struct {
	term *regexp.Regexp
	text string
}{
	{regexp.MustCompile(`海边|海滩|沙滩|海岸|海景|海滨|\b(beach|seaside|seashore|coastline)\b`), "a beach on the coast"},
	{regexp.MustCompile(`^(大海|海洋|海|海浪|ocean|sea|waves)$`), "a photo of ocean waves"},
	{regexp.MustCompile(`^(猫|小猫|猫咪|猫猫|家猫|cat|cats|kitten)$`), "a photo of a cat"},
	{regexp.MustCompile(`^(狗|小狗|狗狗|犬|dog|dogs|puppy)$`), "a photo of a dog"},
	{regexp.MustCompile(`^(山|高山|山脉|群山|mountains?)$`), "a photo of mountains"},
	{regexp.MustCompile(`^(风景|自然风光|风景照|landscape)$`), "a photo of a landscape"},
	{regexp.MustCompile(`^(生日蛋糕|生日吃蛋糕|birthday cake)$`), "a photo of a birthday cake"},
	{regexp.MustCompile(`^(美食|食物|饭菜|food)$`), "a photo of food"},
}

func caption(q string) string {
	q = strings.ToLower(strings.TrimSpace(q))
	if !negativeQuery.MatchString(q) {
		for _, c := range captions {
			if c.term.MatchString(q) {
				return c.text
			}
		}
	}
	return ""
}

func NewSearch(model *photomodel.Model, query string) (Search, error) {
	var out Search
	encode := func(text string) ([]float32, error) {
		r, err := model.Infer("text", text)
		if err != nil || r.Error != "" || len(r.Faces) != 0 || !unit(r.Vector) {
			return nil, photomodel.ErrModel
		}
		return r.Vector, nil
	}
	literal, err := encode(query)
	if err != nil {
		return out, err
	}
	neutral, err := encode(reference)
	if err != nil {
		return out, err
	}
	subject := literal
	if prompt := caption(query); prompt != "" {
		subject, err = encode(prompt)
		if err != nil {
			return out, err
		}
	}

	// Discount images with high scores for generic text. Project once so the
	// index still does a single dot product per image. Undo normalization before
	// comparing scores or applying bounded Vision bonuses.
	v := make([]float32, len(literal))
	for i := range v {
		v[i] = .35*literal[i] + .65*subject[i] - .5*neutral[i]
	}
	scale := math.Sqrt(dot(v, v))
	if !(scale > 1e-6) {
		return out, photomodel.ErrModel
	}
	for i := range v {
		v[i] /= float32(scale)
	}
	return Search{Literal: literal, Vector: v, Scale: scale}, nil
}

func dot(a, b []float32) float64 {
	var sum float64
	for i, x := range a {
		sum += float64(x) * float64(b[i])
	}
	return sum
}

func unit(v []float32) bool {
	return len(v) == 768 && math.Abs(dot(v, v)-1) < 1e-4
}

// A high *relative* rank alone never implies a match. These are conservative
// operating points for the pinned SigLIP 2 INT8 model, not probabilities.
// Compare unboosted scores, independent of batch size or neighboring photos.
// A plain category can be corroborated directly by a specialist. Compound
// searches still need visual evidence for the rest of the description.
func Matches(query string, items []Item, scores map[string]float64, ranked []string) []string {
	byID := make(map[string]Item, len(items))
	for _, v := range items {
		byID[v.AssetID] = v
	}
	q := strings.ToLower(strings.TrimSpace(query))
	want := queryIntent(q)
	scene := caption(q) != ""
	out := []string{}
	for _, id := range ranked {
		it, exists := byID[id]
		score, ok := scores[id]
		if !exists || !ok || it.Quality == "skipped" || math.IsNaN(score) || math.IsInf(score, 0) {
			continue
		}
		isChat := slices.Contains(it.Tags, "聊天截图")
		isScreen := isChat || slices.Contains(it.Tags, "截图")
		const minimum = .062
		match := score >= minimum
		switch q {
		case "多人", "多人照", "多人合影", "合影", "合照", "团体照", "group photo", "group shot":
			match = !isScreen && it.FaceCount >= 2
		case "人像", "人像照片", "人物照", "肖像", "portrait", "portraits":
			match = !isScreen && it.FaceCount >= 1
		case "截图", "截屏", "屏幕快照", "手机截图", "手机屏幕截图", "screenshot", "screenshots":
			match = isScreen || match
		case "聊天截图", "聊天记录", "微信截图", "chat screenshot":
			match = isChat || (isScreen && match)
		default:
			switch want {
			case group:
				match = match && !isScreen && it.FaceCount >= 2
			case portrait:
				match = match && !isScreen && it.FaceCount >= 1
			case semantic:
				if isScreen && scene {
					match = false
				}
			}
		}
		if match {
			out = append(out, id)
		}
	}
	return out
}
