package ledger

import (
	"context"
	"errors"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
)

// ExistingBackup is historical evidence. It may filter an explicitly requested
// unregistered repair, but never counts as managed coverage, changes regular
// archive plans, or authorizes release.
type ExistingBackup struct {
	AssetID    string `json:"asset_id"`
	SourcePath string `json:"source_path"`
	BackupPath string `json:"backup_path"`
	Bytes      int64  `json:"bytes"`
	VerifiedAt string `json:"verified_at,omitempty"`
	SHA256     string `json:"-"`
	ReplicaID  string `json:"-"`
}

func (db *DB) ExistingBackups(ctx context.Context, source string) ([]ExistingBackup, error) {
	rows, err := db.sql.QueryContext(ctx, `SELECT asset_id,source_path,backup_path,size_bytes,verified_at
 FROM existing_backup_evidence WHERE source_id=? ORDER BY verified_at DESC, source_path, backup_path`, source)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ExistingBackup{}
	for rows.Next() {
		var b ExistingBackup
		if err := rows.Scan(&b.AssetID, &b.SourcePath, &b.BackupPath, &b.Bytes, &b.VerifiedAt); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

var ErrExistingChanged = errors.New("existing backup scope changed")

type EvidenceResult struct {
	Registered int   `json:"registered"`
	Bytes      int64 `json:"bytes"`
}

func (db *DB) RegisterExistingBackups(ctx context.Context, source domain.Source, target string, items []ExistingBackup) (result EvidenceResult, err error) {
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	var added EvidenceResult
	now := time.Now().UTC().Format(time.RFC3339)
	for _, b := range items {
		var valid bool
		err = tx.QueryRowContext(ctx, `SELECT EXISTS (
 SELECT 1 FROM replicas r JOIN assets a ON a.id=r.asset_id JOIN sources s ON r.source_id=s.id
 WHERE s.id=? AND s.location=? AND s.kind=? AND r.id=? AND r.asset_id=? AND r.uri=? AND r.size_bytes=?
 AND r.status='active' AND r.sha256=? AND a.primary_sha256=r.sha256
 AND COALESCE((SELECT target_location FROM archive_configs WHERE id=?),'')=?
 AND NOT EXISTS (SELECT 1 FROM archived_records l WHERE l.asset_id=r.asset_id AND l.target_kind='local' AND (?='' OR l.target_location=?))
 )`, source.ID, source.Location, source.Kind, b.ReplicaID, b.AssetID, b.SourcePath, b.Bytes, b.SHA256, defaultArchiveConfigID, target, target, target).Scan(&valid)
		if err != nil {
			return result, err
		}
		if !valid {
			return result, ErrExistingChanged
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO existing_backup_evidence(source_id,asset_id,source_path,backup_path,size_bytes,sha256,verified_at) VALUES (?,?,?,?,?,?,?)
 ON CONFLICT(source_id,asset_id,backup_path) DO NOTHING`, source.ID, b.AssetID, b.SourcePath, b.BackupPath, b.Bytes, b.SHA256, now)
		if err != nil {
			return result, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return result, err
		}
		if n == 1 {
			added.Registered++
			added.Bytes += b.Bytes
		}
	}
	if err = tx.Commit(); err != nil {
		return result, err
	}
	return added, nil
}
