package ledger

import (
	"fmt"
	"strings"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
)

type PhotoGroup struct {
	Key            string           `json:"key"`
	Count          int              `json:"count"`
	CoverID        string           `json:"cover_id"`
	CoverReplicaID string           `json:"cover_replica_id,omitempty"`
	CoverURI       string           `json:"cover_uri,omitempty"`
	CoverName      string           `json:"cover_name,omitempty"`
	CoverMediaType domain.MediaType `json:"cover_media_type,omitempty"`
}

// Only these expressions may enter SQL. Facet values are always bound parameters.
// Keep photo-local calendar boundaries even when the UTC instant is a day earlier.
func photoFacet(dimension string) (string, error) {
	const clock = `COALESCE(NULLIF(json_extract(a.photo_metadata, '$.local_time'), ''), a.capture_time)`
	var expr string
	switch dimension {
	case "year":
		expr = `substr(` + clock + `, 1, 4)`
	case "month":
		expr = `substr(` + clock + `, 1, 7)`
	case "day":
		expr = `substr(` + clock + `, 1, 10)`
	case "place", "camera", "lens":
		expr = `json_extract(a.photo_metadata, '$.` + dimension + `')`
	case "media_type", "date_source":
		expr = "a." + dimension
	case "orientation":
		expr = `CASE WHEN r.width>0 AND r.height>0 THEN
			CASE WHEN r.width>r.height THEN 'landscape'
				WHEN r.width<r.height THEN 'portrait' ELSE 'square' END
			END`
	default:
		return "", fmt.Errorf("unsupported photo dimension: %q", dimension)
	}
	return `COALESCE(NULLIF(` + expr + `, ''), 'unknown')`, nil
}

// PhotoGroups ignores pagination, groups active assets in a single pass, and
// fetches thumbnail metadata only for each group's cover asset.
func (db *DB) PhotoGroups(opts AssetQuery, dimension string) ([]PhotoGroup, error) {
	expr, err := photoFacet(dimension)
	if err != nil {
		return nil, err
	}
	where, args, err := assetFilter(opts)
	if err != nil {
		return nil, err
	}
	order := "g.qty DESC, g.bucket ASC"
	if dimension == "year" || dimension == "month" || dimension == "day" {
		order = "g.bucket DESC"
	}
	innerFrom := ` FROM assets a WHERE `
	if dimension == "orientation" || strings.TrimSpace(opts.Query) != "" {
		innerFrom = assetFrom
	} else if _, ok := opts.Facets["orientation"]; ok {
		innerFrom = assetFrom
	}
	cte, args := opts.galleryCTE(args, true)
	rows, err := db.sql.Query(cte+`grouped AS (
			SELECT `+expr+` AS bucket,
				COUNT(*) AS qty,
				a.id AS cover_id,
				MAX(COALESCE(a.capture_time, a.created_at, '') || char(1) || a.id) AS sort_key`+
		innerFrom+where+`
			GROUP BY bucket
		)
		SELECT g.bucket, g.qty, a.id, COALESCE(r.id, ''), COALESCE(r.uri, ''),
			COALESCE(r.original_name, ''), a.media_type
		FROM grouped g
		JOIN assets a ON a.id = g.cover_id
		LEFT JOIN replicas r ON r.id = a.canonical_replica_id AND r.asset_id = a.id AND r.status = 'active'
		ORDER BY (g.bucket='unknown'), `+order, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	groups := []PhotoGroup{}
	for rows.Next() {
		var g PhotoGroup
		if err := rows.Scan(&g.Key, &g.Count, &g.CoverID, &g.CoverReplicaID, &g.CoverURI, &g.CoverName, &g.CoverMediaType); err != nil {
			return nil, err
		}
		groups = append(groups, g)
	}
	return groups, rows.Err()
}
