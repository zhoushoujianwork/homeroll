package ledger

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
)

// Keep each scope decision, including cancellations. Restoring the trashed
// source deactivates its mark without losing its history.
const latestMarks = ` FROM archive_deletion_events e JOIN cleanup_logs c ON c.id=e.log_id
 WHERE c.status='trashed' AND e.revision=(SELECT max(revision) FROM archive_deletion_events WHERE log_id=e.log_id)`

type ArchiveBlocks struct {
	Local, Cloud map[string]bool
}

// Preserve the family at the point a user marks a file. Removing an input
// later can remove the asset row. Never assign orphaned history to a new family.
func (db *DB) migrateMobileDeletionMarks() error {
	if err := db.ensureColumn("archive_deletion_events", "family_id", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	_, err := db.sql.Exec(`
        CREATE INDEX IF NOT EXISTS deletion_events_digest ON archive_deletion_events(family_id,sha256);
        UPDATE archive_deletion_events SET family_id=(SELECT family_id FROM assets WHERE id=archive_deletion_events.asset_id)
        WHERE family_id='' AND EXISTS(SELECT 1 FROM assets WHERE id=archive_deletion_events.asset_id)`)
	return err
}

type MobileDeletionMarks struct {
	Local []string `json:"local"`
	Cloud []string `json:"cloud"`
}

// Only reversible moves of physical files provide mobile content identities.
// Remote placeholders and asset IDs must never appear as file SHA-256s.
const mobileMarks = latestMarks + ` AND e.family_id=? AND c.original_uri<>'' AND instr(c.original_uri,'://')=0
    AND length(e.sha256)=64 AND e.sha256 NOT GLOB '*[^0-9a-f]*' AND e.scope<>'replica'`

func (db *DB) MobileDeletionSnapshot(ctx context.Context, familyID string) (MobileDeletionMarks, error) {
	marks := MobileDeletionMarks{Local: []string{}, Cloud: []string{}}
	if familyID == "" {
		return marks, errors.New("missing paired family")
	}
	rows, err := db.sql.QueryContext(ctx, `SELECT e.sha256,MAX(e.scope IN ('local_archive','all_archives')),
        MAX(e.scope IN ('cloud_archive','all_archives'))`+mobileMarks+` GROUP BY e.sha256 ORDER BY e.sha256`, familyID)
	if err != nil {
		return marks, err
	}
	defer rows.Close()
	for rows.Next() {
		var sha string
		var local, cloud bool
		if err := rows.Scan(&sha, &local, &cloud); err != nil {
			return marks, err
		}
		if local {
			marks.Local = append(marks.Local, sha)
		}
		if cloud {
			marks.Cloud = append(marks.Cloud, sha)
		}
	}
	return marks, rows.Err()
}

// Probe the indexed digest, not the whole snapshot, for each late upload.
func (db *DB) MobileLocalMarked(ctx context.Context, familyID, sha string) (bool, error) {
	if familyID == "" {
		return false, errors.New("missing paired family")
	}
	var found bool
	err := db.sql.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1`+mobileMarks+`
        AND e.sha256=? AND e.scope IN ('local_archive','all_archives'))`, familyID, sha).Scan(&found)
	return found, err
}

func (db *DB) ArchiveDeletionBlocks() (ArchiveBlocks, error) {
	b := ArchiveBlocks{map[string]bool{}, map[string]bool{}}
	rows, err := db.sql.Query("SELECT e.asset_id,e.sha256,e.scope" + latestMarks + " AND e.scope<>'replica'")
	if err != nil {
		return b, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, sha, scope string
		if err := rows.Scan(&id, &sha, &scope); err != nil {
			return b, err
		}
		for _, key := range []string{id, sha} {
			if key == "" {
				continue
			}
			if scope != "cloud_archive" {
				b.Local[key] = true
			}
			if scope != "local_archive" {
				b.Cloud[key] = true
			}
		}
	}
	return b, rows.Err()
}

func (db *DB) SetDeletionScope(logID, scope string) error {
	res, err := db.sql.Exec(`INSERT INTO archive_deletion_events(log_id,family_id,asset_id,sha256,scope,marked_at)
 SELECT c.id,coalesce(a.family_id,prior.family_id,''),c.asset_id,
        lower(coalesce(nullif(r.sha256,''),nullif(prior.sha256,''),a.primary_sha256,'')),?,?
 FROM cleanup_logs c LEFT JOIN assets a ON a.id=c.asset_id
 LEFT JOIN replicas r ON r.id=c.replica_id AND r.asset_id=c.asset_id AND r.uri=c.original_uri
 LEFT JOIN archive_deletion_events prior ON prior.revision=(SELECT MAX(revision) FROM archive_deletion_events WHERE log_id=c.id)
 WHERE c.id=? AND c.status='trashed'`, scope, time.Now().UTC().Format(time.RFC3339Nano), logID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return errors.New("cleanup already restored or missing")
	}
	return nil
}

func (db *DB) DeletionMetadata(entry *CleanupLog) error {
	entry.DeletionScope = "replica"
	rows, err := db.sql.Query("SELECT e.scope,e.marked_at"+latestMarks+" AND e.log_id=?", entry.ID)
	if err != nil {
		return err
	}
	if rows.Next() {
		err = rows.Scan(&entry.DeletionScope, &entry.MarkedAt)
	}
	rows.Close()
	if err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if entry.DeletionScope == "replica" {
		return nil
	}
	_, _, err = db.DeletionTargets(entry)
	return err
}

// Only a known online local root or a complete newer listing of the exact
// cloud destination can establish absence. Offline storage is not deletion.
func (db *DB) DeletionTargets(entry *CleanupLog) (int, int, error) {
	entry.LocalState, entry.CloudState = "not_selected", "not_selected"
	local, cloud := 0, 0
	unknownLocal, unknownCloud, presentLocal, presentCloud := false, false, false, false
	rows, err := db.sql.Query(`SELECT target_kind,target_location,dest_abs_path,
 (SELECT MAX(json_extract(config_json,'$.s3_scan_start')) FROM sources
 WHERE kind='s3-oss' AND json_extract(config_json,'$.s3_target')=a.target_location),
 EXISTS(SELECT 1 FROM replicas r JOIN sources s ON r.source_id=s.id
 WHERE s.kind='s3-oss' AND json_extract(s.config_json,'$.s3_target')=a.target_location
 AND r.uri=a.dest_abs_path AND r.status='active' AND r.discovered_at BETWEEN json_extract(s.config_json,'$.s3_scan_start') AND s.last_scan_at)
 FROM archived_records a WHERE asset_id=?`, entry.AssetID)
	if err != nil {
		return 0, 0, err
	}
	defer rows.Close()
	marked, _ := time.Parse(time.RFC3339Nano, entry.MarkedAt)
	for rows.Next() {
		var kind domain.SourceKind
		var root, path string
		var scan *string
		var present bool
		if err := rows.Scan(&kind, &root, &path, &scan, &present); err != nil {
			return 0, 0, err
		}
		switch kind {
		case domain.SourceLocal:
			if entry.DeletionScope != "local_archive" && entry.DeletionScope != "all_archives" {
				continue
			}
			local++
			rel, e := filepath.Rel(root, path)
			if e != nil || !filepath.IsAbs(root) || !filepath.IsLocal(rel) {
				unknownLocal = true
				continue
			}
			if st, e := os.Stat(root); e != nil || !st.IsDir() {
				unknownLocal = true
				continue
			}
			if _, e := os.Lstat(path); e == nil {
				presentLocal = true
			} else if !os.IsNotExist(e) {
				unknownLocal = true
			}
		case domain.SourceS3OSS:
			if entry.DeletionScope != "cloud_archive" && entry.DeletionScope != "all_archives" {
				continue
			}
			cloud++
			if present {
				presentCloud = true
				continue
			}
			if scan == nil {
				unknownCloud = true
				continue
			}
			start, e := time.Parse(time.RFC3339Nano, *scan)
			if e != nil || !start.After(marked) || marked.IsZero() {
				unknownCloud = true
			}
		}
	}
	state := func(n int, present, unknown bool) string {
		if present {
			return "pending"
		}
		if unknown || n == 0 {
			return "unknown"
		}
		return "absent"
	}
	if strings.HasPrefix(entry.DeletionScope, "local_") || entry.DeletionScope == "all_archives" {
		entry.LocalState = state(local, presentLocal, unknownLocal)
	}
	if strings.HasPrefix(entry.DeletionScope, "cloud_") || entry.DeletionScope == "all_archives" {
		entry.CloudState = state(cloud, presentCloud, unknownCloud)
	}
	return local, cloud, rows.Err()
}
