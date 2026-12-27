package photoreview

import (
	"cmp"
	"math"
	"regexp"
	"slices"
	"strings"
)

// Restrict reranking to explicit cues. A negative or otherwise ambiguous
// request is left entirely to the language encoder.
type intent int

const (
	semantic intent = iota
	chat
	screen
	group
	portrait
)

var (
	negativeQuery = regexp.MustCompile("不|非|没|无|排除|去掉|除外|以外|别|排掉|剔除|\\b(no|non|not|without|skip|except|excluding|exclude|avoid|never)\\b|n['’]t\\b")
	chatQuery     = regexp.MustCompile("聊天记录|(聊天|微信|群聊)(截图|截屏)|\\b(chat|wechat|message|conversation) (screenshots?|screen shots?|history|logs?)\\b")
	screenQuery   = regexp.MustCompile("截图|截屏|屏幕快照|\\bscreen[- ]?(shots?|captures?)\\b")
	groupQuery    = regexp.MustCompile("合影|合照|全家福|团体照|^多人$|多人照|[两二三四五六2-6]个?(人|大人|宝宝|孩子|小孩|小朋友)|\\b(group|family) (photos?|shots?|pictures?|portraits?)\\b|\\b(two|three|four|[234]) (people|kids|children|babies)\\b")
	portraitQuery = regexp.MustCompile("人像|人物照|肖像|自拍|单人照|\\b(portraits?|selfies?|headshots?)\\b")
)

func queryIntent(query string) intent {
	q := strings.ToLower(strings.TrimSpace(query))
	switch {
	case q == "" || negativeQuery.MatchString(q):
		return semantic
	case chatQuery.MatchString(q):
		return chat
	case screenQuery.MatchString(q):
		return screen
	case groupQuery.MatchString(q):
		return group
	case portraitQuery.MatchString(q):
		return portrait
	default:
		return semantic
	}
}

// Only consult private face counts for a people-related request.
func NeedsFaceCount(query string) bool {
	want := queryIntent(query)
	return want == group || want == portrait
}

// This is a bounded tie-breaker in SigLIP 2 cosine units, not a calibrated
// probability. Counting extra people never raises the bonus. Missed detections
// must not exclude a photo or override a substantially stronger semantic hit.
func bonus(want intent, item Item) float64 {
	const boost = 0.012
	if want == semantic {
		return 0
	}
	isChat := slices.Contains(item.Tags, "聊天截图")
	isScreen := isChat || slices.Contains(item.Tags, "截图")
	switch want {
	case chat:
		if isChat {
			return boost
		}
	case screen:
		if isScreen {
			return boost
		}
	case group, portrait:
		// A chat avatar can also produce a strong face detection.
		if isScreen {
			return -boost / 2
		}
		if (want == group && item.FaceCount >= 2) || (want == portrait && item.FaceCount >= 1) {
			return boost
		}
	}
	return 0
}

// Rank returns every successfully scored candidate once, in descending order.
// Passing "" gives the semantic baseline. Ties retain the original item order.
func Rank(query string, items []Item, scores map[string]float64) []string {
	want := queryIntent(query)
	ids := make([]string, 0, len(items))
	adjusted := make(map[string]float64, len(items))
	for _, it := range items {
		s, ok := scores[it.AssetID]
		if !ok || it.AssetID == "" || it.Quality == "skipped" || math.IsNaN(s) || math.IsInf(s, 0) {
			continue
		}
		if _, seen := adjusted[it.AssetID]; seen {
			continue
		}
		adjusted[it.AssetID] = s + bonus(want, it)
		ids = append(ids, it.AssetID)
	}
	slices.SortStableFunc(ids, func(a, b string) int { return cmp.Compare(adjusted[b], adjusted[a]) })
	return ids
}
