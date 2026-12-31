package ledger

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
)

// ExistingCheckpoint is disposable preview state. It is never queried by
// coverage, registration, cleanup or archive planning.
type ExistingCheckpoint struct {
	AssetID, BackupKey, SourceKey, SHA256 string
}

func (db *DB) ExistingCheckpoint(ctx context.Context, sourceID, root, backupKey string) (ExistingCheckpoint, error) {
	c := ExistingCheckpoint{BackupKey: backupKey}
	err := db.sql.QueryRowContext(ctx, `SELECT asset_id, source_key, sha256 FROM existing_backup_progress
 WHERE source_id=? AND root=? AND backup_key=?`, sourceID, root, backupKey).Scan(&c.AssetID, &c.SourceKey, &c.SHA256)
	if errors.Is(err, sql.ErrNoRows) {
		return ExistingCheckpoint{}, nil
	}
	return c, err
}

func (db *DB) SaveExistingCheckpoint(ctx context.Context, sourceID, root string, c ExistingCheckpoint) error {
	_, err := db.sql.ExecContext(ctx, `INSERT INTO existing_backup_progress(source_id,root,asset_id,backup_key,source_key,sha256)
 VALUES(?,?,?,?,?,?) ON CONFLICT(source_id,root,backup_key) DO UPDATE SET
 asset_id=excluded.asset_id, source_key=excluded.source_key, sha256=excluded.sha256`, sourceID, root, c.AssetID, c.BackupKey, c.SourceKey, c.SHA256)
	return err
}

func (db *DB) ClearExistingProgress(ctx context.Context, sourceID, root string) error {
	_, err := db.sql.ExecContext(ctx, `DELETE FROM existing_backup_progress WHERE source_id=? AND root=?`, sourceID, filepath.Clean(root))
	return err
}
