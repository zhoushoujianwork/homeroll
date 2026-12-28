package ledger

import (
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"time"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
	"github.com/zhoushoujianwork/homeroll/core/internal/media"
)

// Only complete archived originals are eligible. A screenshot derivative
// carries the original's SHA in the ledger but contains different bytes.
const archiveOriginalFrom = `
    FROM archived_records ar JOIN assets a ON ar.asset_id=a.id
    WHERE ar.target_kind='local' AND ar.target_location=? AND ar.compressed=0
      AND ar.primary_sha256=a.primary_sha256 AND length(ar.primary_sha256)=64
      AND ar.replica_id<>'' AND ar.written_bytes>0 AND ar.written_bytes=ar.source_bytes`

// LocalArchiveOriginals includes records after a mobile inbox release or a
// reversible source cleanup. Do not change normal active-library queries.
func (db *DB) LocalArchiveOriginals(target string) ([]domain.Asset, error) {
	rows, err := db.sql.Query(`SELECT a.id, a.category, a.capture_time, ar.replica_id,
         ar.primary_sha256, ar.written_bytes, ar.dest_abs_path`+archiveOriginalFrom+`
         ORDER BY a.id`, normalizeTargetLocation(target))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Asset
	for rows.Next() {
		var a domain.Asset
		var capture sql.NullString
		if err := rows.Scan(&a.ID, &a.Category, &capture, &a.CanonicalReplicaID, &a.PrimarySHA256, &a.SizeBytes, &a.CanonicalURI); err != nil {
			return nil, err
		}
		if t, err := time.Parse(time.RFC3339, capture.String); err == nil {
			a.CaptureTime = &t
		}
		a.OriginalName = filepath.Base(a.CanonicalURI)
		out = append(out, a)
	}
	return out, rows.Err()
}

// Validate the resolved file beneath the selected archive, never an original
// location from the cleanup log. macOS resolves /var to /private/var.
func ArchiveOriginalPath(root, name string) bool {
	if !filepath.IsAbs(root) || !filepath.IsAbs(name) || name != filepath.Clean(name) || media.IsPhotoLibraryPath(name) {
		return false
	}
	rel, err := filepath.Rel(root, name)
	if err != nil || !filepath.IsLocal(rel) || rel == "." {
		return false
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return false
	}
	resolved, err := filepath.EvalSymlinks(name)
	if err != nil || resolved != filepath.Join(realRoot, rel) || media.IsPhotoLibraryPath(resolved) {
		return false
	}
	for _, part := range strings.Split(filepath.ToSlash(resolved), "/") {
		switch strings.ToLower(part) {
		case ".trash", ".trashes", ".homeroll-trash", "$recycle.bin":
			return false
		}
	}
	return true
}

// Re-read both destinations and the precise archive row after confirmation.
// The connector must also check the open file's length and SHA before upload.
func (db *DB) ArchiveOriginalForUpload(item domain.SyncPlanItem, cloud string) (domain.Replica, error) {
	cfg, err := db.readArchiveConfig(false)
	if err != nil || !cfg.Configured || cfg.TargetKind != domain.ArchiveBoth || cfg.CloudLocation != cloud {
		return domain.Replica{}, errors.New("dual archive destinations changed; preview again")
	}
	rep := domain.Replica{ID: item.ReplicaID, AssetID: item.AssetID, URI: item.SourceURI, SizeBytes: item.SizeBytes}
	err = db.sql.QueryRow(`SELECT ar.primary_sha256`+archiveOriginalFrom+`
         AND ar.asset_id=? AND ar.replica_id=? AND ar.dest_abs_path=? AND ar.written_bytes=?`,
		normalizeTargetLocation(cfg.TargetLocation), rep.AssetID, rep.ID, rep.URI, rep.SizeBytes).Scan(&rep.SHA256)
	if err != nil || !ArchiveOriginalPath(cfg.TargetLocation, rep.URI) {
		return domain.Replica{}, errors.New("local archive original changed; preview again")
	}
	return rep, nil
}
