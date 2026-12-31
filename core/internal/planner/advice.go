package planner

import (
	"cmp"
	"context"
	"slices"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	"github.com/zhoushoujianwork/rollmori/core/internal/media"
)

type AdviceAction struct {
	SourceID string `json:"source_id"`
	Group    string `json:"group"`
	domain.CoverageTotal
}

type BackupAdvice struct {
	Missing     domain.CoverageTotal `json:"missing"`
	Mobile      domain.CoverageTotal `json:"mobile"`
	Panorama    domain.CoverageTotal `json:"panorama"`
	Other       domain.CoverageTotal `json:"other"`
	CloudOnly   domain.CoverageTotal `json:"cloud_only"`
	Sequence    domain.CoverageTotal `json:"sequence"`
	Unavailable domain.CoverageTotal `json:"unavailable"`
	Actions     []AdviceAction       `json:"actions"`
}

const (
	mobile = iota
	panorama
	other
	sequence
	unavailable
	cloudOnly
)

func adviceRank(dirs cleanupDirs, item ledger.AdviceInput) int {
	if item.CloudOnly {
		return cloudOnly
	}
	if ledger.IsTierOriginalPath(item.CanonicalURI) {
		return unavailable
	}
	if _, err := dirs.archiveSource(canonicalSource(item.Asset)); err != nil {
		return unavailable
	}
	if media.IsSequenceFrame(item.OriginalName) || media.IsSequenceFrame(item.CanonicalURI) {
		return sequence
	}
	if item.Mobile {
		return mobile
	}
	if item.MediaType == domain.MediaPanorama360 {
		return panorama
	}
	return other
}

// ArchiveAdvice selects a single representative per asset, before filtering
// by action. The same selection is repeated for preview and confirmation.
func ArchiveAdvice(ctx context.Context, db *ledger.DB, cfg *domain.ArchiveConfig, sourceID, group string) (BackupAdvice, []domain.Asset, error) {
	out := BackupAdvice{Actions: []AdviceAction{}}
	rows, err := db.AdviceInputs(ctx, cfg)
	if err != nil {
		return out, nil, err
	}
	dirs := cleanupDirs{}
	type key struct {
		rank   int
		source string
	}
	totals := map[key]domain.CoverageTotal{}
	counts := [...]*domain.CoverageTotal{&out.Mobile, &out.Panorama, &out.Other, &out.Sequence, &out.Unavailable, &out.CloudOnly}
	groups := [...]string{domain.AdviceMobile, domain.AdvicePanorama, domain.AdviceOther}
	var candidates []domain.Asset
	for len(rows) > 0 {
		if err := ctx.Err(); err != nil {
			return BackupAdvice{}, nil, err
		}
		chosen := rows[0]
		rank := adviceRank(dirs, chosen)
		rows = rows[1:]
		// Rows are sorted by asset/source/replica. Ties therefore stay stable
		// even when a source is rescanned between overview and preview.
		for len(rows) > 0 && rows[0].ID == chosen.ID {
			if err := ctx.Err(); err != nil {
				return BackupAdvice{}, nil, err
			}
			if rank != mobile && rank != cloudOnly {
				if next := adviceRank(dirs, rows[0]); next < rank {
					rank, chosen = next, rows[0]
				}
			}
			rows = rows[1:]
		}
		counts[rank].Count++
		counts[rank].Bytes += chosen.SizeBytes
		if rank >= sequence {
			continue
		}
		out.Missing.Count++
		out.Missing.Bytes += chosen.SizeBytes
		k := key{rank, chosen.SourceID}
		t := totals[k]
		t.Count++
		t.Bytes += chosen.SizeBytes
		totals[k] = t
		if chosen.SourceID == sourceID && groups[rank] == group {
			candidates = append(candidates, chosen.Asset)
		}
	}
	for k, t := range totals {
		out.Actions = append(out.Actions, AdviceAction{k.source, groups[k.rank], t})
	}
	slices.SortFunc(out.Actions, func(a, b AdviceAction) int {
		if a.Group != b.Group {
			return cmp.Compare(slices.Index(groups[:], a.Group), slices.Index(groups[:], b.Group))
		}
		if a.Bytes != b.Bytes {
			return cmp.Compare(b.Bytes, a.Bytes)
		}
		return cmp.Compare(a.SourceID, b.SourceID)
	})
	return out, candidates, ctx.Err()
}
