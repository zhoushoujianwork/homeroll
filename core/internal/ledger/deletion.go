package ledger

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
)

// Keep each scope decision, including cancellations. Restoring the trashed
// source deactivates its mark without losing its history.
const latestMarks = ` FROM archive_deletion_events e JOIN cleanup_logs c ON c.id=e.log_id
 WHERE c.status='trashed' AND e.revision=(SELECT max(revision) FROM archive_deletion_events WHERE log_id=e.log_id)`

type ArchiveBlocks struct {
	Local, Cloud map[string]bool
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
	res, err := db.sql.Exec(`INSERT INTO archive_deletion_events(log_id,asset_id,sha256,scope,marked_at)
 SELECT c.id,c.asset_id,lower(coalesce(a.primary_sha256,r.sha256,'')),?,?
 FROM cleanup_logs c LEFT JOIN assets a ON a.id=c.asset_id LEFT JOIN replicas r ON r.id=c.replica_id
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
