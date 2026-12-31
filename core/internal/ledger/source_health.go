package ledger

import (
	"context"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
)

// SourceHealthEntry describes recorded archive coverage, not a fresh verification
// of the destination. Keep probe inputs out of serialized responses.
type SourceHealthEntry struct {
	SourceID       string            `json:"source_id"`
	Kind           domain.SourceKind `json:"-"`
	Location       string            `json:"-"`
	ArchivedBytes  int64             `json:"archived_bytes"`
	ArchivedAssets int               `json:"archived_assets"`
}

// SourceHealthInventory counts an asset once per source, regardless of the
// number of local copies or archive targets. Bytes are original source sizes.
func (db *DB) SourceHealthInventory(ctx context.Context) ([]SourceHealthEntry, error) {
	rows, err := db.sql.QueryContext(ctx, `
 WITH covered AS (
  SELECT r.source_id, r.asset_id, MAX(r.size_bytes) AS bytes
  FROM (SELECT DISTINCT asset_id FROM completed_archive_records) ar
  JOIN replicas r ON r.asset_id = ar.asset_id AND r.status = 'active'
  GROUP BY r.source_id, r.asset_id
 )
 SELECT s.id, s.kind, s.location, COALESCE(SUM(c.bytes),0), COUNT(c.asset_id)
 FROM sources s LEFT JOIN covered c ON c.source_id = s.id
 GROUP BY s.id ORDER BY s.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SourceHealthEntry
	for rows.Next() {
		var item SourceHealthEntry
		if err := rows.Scan(&item.SourceID, &item.Kind, &item.Location, &item.ArchivedBytes, &item.ArchivedAssets); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}
