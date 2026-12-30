package builtin

import (
	"context"
	"fmt"
	"strings"

	"github.com/zhoushoujianwork/rollmori/core/internal/connector"
	"github.com/zhoushoujianwork/rollmori/core/internal/scancatalog"
	"github.com/zhoushoujianwork/rollmori/core/pkg/source"
)

type Candidate = connector.LocalCandidate

// Discover probes standard media locations and optional extra roots without
// connecting sources. Only call it when the user requests discovery.
func Discover(ctx context.Context, c *source.Catalog, extraRoots []string) ([]Candidate, error) {
	db, err := scancatalog.DB(ctx, c)
	if err != nil {
		return nil, err
	}
	return connector.DiscoverLocalCandidates(db, extraRoots)
}

type RescanReport struct {
	SourcesRescanned int            `json:"sources_rescanned"`
	MediaIndexed     int            `json:"media_indexed"`
	NewAssets        int            `json:"new_assets"`
	DuplicateHits    int            `json:"duplicate_hits"`
	SkippedUnchanged int            `json:"skipped_unchanged"`
	PerSource        []source.Stats `json:"per_source"`
	Errors           []string       `json:"errors,omitempty"`
}

// RescanLocalSources performs incremental read-only rescans on one local source (if sourceID != "") or all filesystem sources.
func RescanLocalSources(ctx context.Context, c *source.Catalog, sourceID string) (RescanReport, error) {
	db, err := scancatalog.DB(ctx, c)
	if err != nil {
		return RescanReport{}, err
	}
	var targets []source.Source
	single := strings.TrimSpace(sourceID) != ""
	if single {
		src, err := db.GetSourceByID(sourceID)
		if err != nil {
			return RescanReport{}, fmt.Errorf("source not found: %w", err)
		}
		targets = []source.Source{src}
	} else {
		targets, err = c.Sources()
		if err != nil {
			return RescanReport{}, err
		}
	}

	report := RescanReport{
		PerSource: make([]source.Stats, 0, len(targets)),
	}
	managed := connector.ManagedLibraryFilter(db)
	for _, src := range targets {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		scanner := directory(src.Name, src.Kind, src.Location)
		if scanner == nil || strings.Contains(src.Location, "://") {
			if single {
				report.Errors = append(report.Errors, fmt.Sprintf("%s (%s): remote/native source requires interactive scan", src.Name, src.Kind))
			}
			continue
		}
		if managed(src.Location) {
			continue
		}
		stats, err := scanner.Scan(ctx, c, nil)
		if ctx.Err() != nil {
			return report, ctx.Err()
		}
		if err != nil {
			report.Errors = append(report.Errors, fmt.Sprintf("%s: %v", src.Name, err))
			continue
		}
		report.SourcesRescanned++
		report.MediaIndexed += stats.MediaIndexed
		report.NewAssets += stats.NewAssets
		report.DuplicateHits += stats.DuplicateHits
		report.SkippedUnchanged += stats.SkippedUnchanged
		report.PerSource = append(report.PerSource, stats)
	}
	return report, nil
}
