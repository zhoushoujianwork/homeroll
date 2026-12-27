package ledger

import (
	"fmt"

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

// PhotoGroups ignores pagination, ranks asset IDs (not replica rows) and fetches
// the thumbnail information only for the first matching asset in each group.
func (db *DB) PhotoGroups(opts AssetQuery, dimension string) ([]PhotoGroup, error) {
	expr, err := photoFacet(dimension)
	if err != nil {
		return nil, err
	}
	where, args, err := assetFilter(opts)
	if err != nil {
		return nil, err
	}
	order := "qty DESC, bucket ASC"
	if dimension == "year" || dimension == "month" || dimension == "day" {
		order = "bucket DESC"
	}
	rows, err := db.sql.Query(`
		WITH ranked AS (
			SELECT a.id, `+expr+` AS bucket,
				COUNT(*) OVER (PARTITION BY `+expr+`) AS qty,
				ROW_NUMBER() OVER (PARTITION BY `+expr+` ORDER BY `+assetOrder+`) AS rn`+
		assetFrom+where+`
		)
		SELECT bucket, qty, a.id, COALESCE(r.id, ''), COALESCE(r.uri, ''),
			COALESCE(r.original_name, ''), a.media_type
		FROM ranked g JOIN assets a ON a.id=g.id
		LEFT JOIN replicas r ON r.id=a.canonical_replica_id AND r.asset_id=a.id AND r.status='active'
		WHERE rn=1
		ORDER BY (bucket='unknown'), `+order, args...)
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
