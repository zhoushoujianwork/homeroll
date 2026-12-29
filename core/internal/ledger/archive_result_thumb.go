package ledger

import (
	"context"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
)

// A result thumbnail is addressed by an archive row, never a caller-supplied file path.
func (db *DB) LocalArchiveResult(ctx context.Context, id string) (domain.ArchivedRecord, error) {
	return scanArchivedRecord(db.sql.QueryRowContext(ctx, `
 SELECT ar.id, ar.asset_id, ar.replica_id, ar.primary_sha256, ar.target_kind, ar.target_location,
 ar.dest_rel_path, ar.dest_abs_path, ar.storage_class, ar.compressed, ar.source_bytes, ar.written_bytes,
 ar.saved_bytes, ar.plan_id, ar.archived_at FROM archived_records ar
 JOIN assets a ON a.id=ar.asset_id AND a.primary_sha256=ar.primary_sha256
 WHERE ar.id=? AND ar.target_kind='local' AND ar.compressed=0 AND ar.source_bytes=ar.written_bytes AND ar.written_bytes>0`, id))
}
