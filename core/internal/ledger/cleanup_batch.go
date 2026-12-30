package ledger

import "context"

type CleanupBatch struct {
	BatchID   string `json:"batch_id"`
	CreatedAt string `json:"created_at"`
	Count     int    `json:"count"`
	Bytes     int64  `json:"bytes"`
}

// Keep the original execution date even after individual items are restored.
// Empty IDs belong to pre-migration records and never form an implicit batch.
func (db *DB) CleanupBatches(ctx context.Context) ([]CleanupBatch, error) {
	rows, err := db.sql.QueryContext(ctx, `SELECT batch_id,MIN(created_at),COUNT(*) FILTER(WHERE status='trashed'),
 SUM(size_bytes) FILTER(WHERE status='trashed')
 FROM cleanup_logs WHERE batch_id <> '' GROUP BY batch_id
 HAVING COUNT(*) FILTER(WHERE status='trashed') > 0
 ORDER BY MIN(created_at) DESC,MIN(rowid) DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CleanupBatch{}
	for rows.Next() {
		var b CleanupBatch
		if err := rows.Scan(&b.BatchID, &b.CreatedAt, &b.Count, &b.Bytes); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (db *DB) PendingCleanupIDs(ctx context.Context, id string) ([]string, error) {
	rows, err := db.sql.QueryContext(ctx, `SELECT id FROM cleanup_logs WHERE batch_id=? AND batch_id<>'' AND status='trashed' ORDER BY rowid`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var logID string
		if err := rows.Scan(&logID); err != nil {
			return nil, err
		}
		ids = append(ids, logID)
	}
	return ids, rows.Err()
}
