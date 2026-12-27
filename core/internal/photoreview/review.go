package photoreview

import (
	"context"
	"errors"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/zhoushoujianwork/homeroll/core/internal/connector"
	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
	"github.com/zhoushoujianwork/homeroll/core/internal/media"
	"github.com/zhoushoujianwork/homeroll/core/internal/photomodel"
)

func ValidQuery(q string) bool {
	return utf8.ValidString(q) && utf8.RuneCountInString(q) <= 160 && strings.IndexFunc(q, unicode.IsControl) < 0
}

// Thumbnail is opt-in and only used by the interactive local Ollama path.
// Derived results and ranking never depend on a generative model.
type Options struct {
	Query     string
	Thumbnail func() bool
	Emit      func(ledger.PhotoCandidate, Item, []byte) bool
}

type Results struct {
	Items             []Item
	Ranked, Matched   []string
	Semantic          []string
	SearchUnavailable bool
}

// Analyze does not mutate the ledger or create a discovery index. Start the
// optional encoder once per request. For each validated batch, Vision and
// SigLIP run concurrently; both finish before another batch is admitted.
func Analyze(ctx context.Context, db *ledger.DB, photos []ledger.PhotoCandidate, opts Options) (Results, error) {
	out := Results{Ranked: []string{}, Matched: []string{}}
	if len(photos) == 0 {
		return out, nil
	}
	bin := connector.ResolveVisionTaggerHelper("")
	if !connector.CheckVisionTaggerAvailable(bin) {
		return out, errors.New("本机照片审阅需要 Apple Vision")
	}
	old, err := db.RuleChatTags(ctx, photos)
	if err != nil {
		return out, err
	}
	var encoder *photomodel.Model
	var search Search
	literal := make(map[string]float64)
	scores := make(map[string]float64)
	if opts.Query != "" {
		encoder, err = photomodel.Open(ctx)
		if err == nil {
			defer encoder.Close()
			search, err = NewSearch(encoder, opts.Query)
		}
		out.SearchUnavailable = err != nil
	}
	for batch := range slices.Chunk(photos, 8) {
		inputs := make([]ledger.VisionInputItem, 0, len(batch))
		ready := map[string]bool{}
		for _, c := range batch {
			if ctx.Err() != nil {
				return out, ctx.Err()
			}
			if connector.ReviewFileCurrent(c) {
				c.Review = opts.Thumbnail != nil && opts.Thumbnail()
				inputs = append(inputs, c.VisionInputItem)
				ready[c.AssetID] = true
			}
		}
		var scoring chan bool
		if search.Vector != nil && len(inputs) > 0 {
			scoring = make(chan bool, 1)
			go func() { scoring <- scoreBatch(ctx, encoder, search, inputs, scores, literal) }()
		}
		results, err := connector.RunVisionTaggerBatch(ctx, bin, inputs)
		if scoring != nil && !<-scoring {
			search = Search{}
			out.SearchUnavailable = true
		}
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		if err != nil {
			return out, errors.New("无法完成本地照片审阅")
		}
		byID := map[string]connector.VisionTagResult{}
		for _, v := range results {
			byID[v.AssetID] = v
		}
		for _, c := range batch {
			v, ok := byID[c.AssetID]
			item := Item{AssetID: c.AssetID, Quality: "skipped", Tags: []string{}, SceneTags: []string{}, Reason: "文件不可用或已变更"}
			if ready[c.AssetID] && (!ok || v.Error != "") {
				item.Reason = "无法读取图片"
			} else if ready[c.AssetID] && connector.ReviewFileCurrent(c) {
				item = Assess(c.VisionInputItem, v)
				// A historical chat rule may have fired solely because of the
				// folder. Missing corroboration is a review hint, not a verdict.
				if old[c.AssetID] && !slices.Contains(item.Tags, "聊天截图") {
					tags := media.InferRuleTags(c.Name, c.Path, "photo", c.Category)
					item.TagConflict = !slices.Contains(tags, "聊天截图")
				}
			}
			item.ReplicaID, item.Name = c.ReplicaID, c.Name
			if ctx.Err() != nil || (opts.Emit != nil && !opts.Emit(c, item, v.Thumbnail)) {
				return out, context.Canceled
			}
			out.Items = append(out.Items, item)
		}
	}
	if opts.Query != "" && !out.SearchUnavailable {
		out.Ranked = Rank(opts.Query, out.Items, scores)
		out.Semantic = Rank("", out.Items, literal)
		out.Matched = Matches(opts.Query, out.Items, scores, out.Ranked)
	}
	return out, nil
}

// visual returns only a global image vector, never biometric features. If a
// damaged file is unscored, other images can still be ranked. If the encoder
// itself fails, discard the entire ranking and keep the Vision review.
func scoreBatch(ctx context.Context, model *photomodel.Model, search Search, inputs []ledger.VisionInputItem, scores, literal map[string]float64) bool {
	for _, in := range inputs {
		if ctx.Err() != nil {
			return false
		}
		result, err := model.Infer("visual", in.Path)
		if err == nil && result.Error == "decode" {
			continue
		}
		if err != nil || result.Error != "" || len(result.Faces) != 0 {
			return false
		}
		if !unit(result.Vector) {
			return false
		}
		literal[in.AssetID] = dot(search.Literal, result.Vector)
		scores[in.AssetID] = dot(search.Vector, result.Vector) * search.Scale
	}
	return true
}

func (r Results) SearchState() string {
	if r.SearchUnavailable {
		return "unavailable"
	}
	if len(r.Matched) > 0 {
		return "matched"
	}
	return "no_match"
}
