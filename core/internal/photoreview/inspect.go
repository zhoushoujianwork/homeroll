package photoreview

import (
	"context"
	"errors"
	"strings"

	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	"github.com/zhoushoujianwork/rollmori/core/internal/photomodel"
)

// Explicit MCP allowlist. Never forward the desktop preview, file names,
// OCR, source paths, photos, embeddings, or a token usable for confirmation.
type Finding struct {
	AssetID      string   `json:"asset_id"`
	Tags         []string `json:"tags"`
	FaceCount    int      `json:"face_count"`
	HumanCount   int      `json:"human_count"`
	Quality      string   `json:"quality"`
	Reason       string   `json:"reason"`
	TagConflict  bool     `json:"tag_conflict,omitempty"`
	SemanticRank int      `json:"semantic_rank,omitempty"`
}

type Report struct {
	Requested    int       `json:"requested"`
	Reviewed     int       `json:"reviewed"`
	Skipped      int       `json:"skipped"`
	TagConflicts int       `json:"tag_conflicts"`
	Engine       string    `json:"engine"`
	SearchState  string    `json:"search_state,omitempty"`
	MatchedIDs   []string  `json:"matched_ids"`
	Items        []Finding `json:"items"`
}

func Inspect(ctx context.Context, db *ledger.DB, ids []string, limit int, query string) (Report, error) {
	report := Report{Engine: "vision", Items: []Finding{}, MatchedIDs: []string{}}
	query = strings.TrimSpace(query)
	if (ids != nil && len(ids) == 0) || limit < 1 || limit > 48 || len(ids) > limit || !ValidQuery(query) {
		return report, errors.New("无效的审阅范围")
	}
	if query != "" {
		report.Engine = "vision+siglip2"
	}
	candidates, err := db.PhotoCandidates(ctx, ids, limit)
	if err != nil {
		return report, err
	}
	report.Requested = max(len(ids), len(candidates))
	results, err := Analyze(ctx, db, candidates, Options{Query: query})
	if err != nil {
		return report, err
	}
	if results.SearchUnavailable {
		return report, photomodel.ErrModel
	}
	if query != "" {
		report.SearchState = results.SearchState()
		report.MatchedIDs = results.Matched
	}
	baseline := map[string]int{}
	for i, id := range results.Semantic {
		baseline[id] = i + 1
	}
	byID := map[string]Finding{}
	for _, it := range results.Items {
		if it.Quality == "skipped" {
			continue
		}
		f := Finding{AssetID: it.AssetID, Tags: it.Tags, FaceCount: it.FaceCount, HumanCount: it.HumanCount, Quality: it.Quality, Reason: it.Reason, TagConflict: it.TagConflict, SemanticRank: baseline[it.AssetID]}
		if query == "" {
			report.Items = append(report.Items, f)
		} else {
			byID[it.AssetID] = f
		}
	}
	for _, id := range results.Ranked {
		report.Items = append(report.Items, byID[id])
	}
	for _, f := range report.Items {
		if f.TagConflict {
			report.TagConflicts++
		}
	}
	report.Reviewed = len(report.Items)
	report.Skipped = report.Requested - report.Reviewed
	return report, nil
}
