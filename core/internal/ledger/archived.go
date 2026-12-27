package ledger

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
)

func normalizeTargetLocation(targetLocation string) string {
	t := strings.TrimSpace(targetLocation)
	if t == "" || strings.Contains(t, "://") {
		return t
	}
	return filepath.Clean(t)
}

// UpsertArchivedRecord inserts or updates an archive index entry keyed by (asset_id, target_location).
func (db *DB) UpsertArchivedRecord(rec domain.ArchivedRecord) error {
	rec.AssetID = strings.TrimSpace(rec.AssetID)
	rec.TargetLocation = normalizeTargetLocation(rec.TargetLocation)
	if rec.AssetID == "" {
		return fmt.Errorf("asset_id is required")
	}
	if rec.TargetLocation == "" {
		return fmt.Errorf("target_location is required")
	}
	if rec.ID == "" {
		rec.ID = newID("arc")
	}
	if rec.TargetKind == "" {
		rec.TargetKind = domain.SourceLocal
	}
	if rec.ArchivedAt.IsZero() {
		rec.ArchivedAt = time.Now().UTC()
	}
	compressedInt := 0
	if rec.Compressed {
		compressedInt = 1
	}

	_, err := db.sql.Exec(`
		INSERT INTO archived_records(
			id, asset_id, replica_id, primary_sha256, target_kind, target_location,
			dest_rel_path, dest_abs_path, compressed, source_bytes, written_bytes,
			saved_bytes, plan_id, archived_at
		) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(asset_id, target_location) DO UPDATE SET
			replica_id = excluded.replica_id,
			primary_sha256 = CASE WHEN excluded.primary_sha256 != '' THEN excluded.primary_sha256 ELSE archived_records.primary_sha256 END,
			target_kind = excluded.target_kind,
			dest_rel_path = excluded.dest_rel_path,
			dest_abs_path = excluded.dest_abs_path,
			compressed = excluded.compressed,
			source_bytes = excluded.source_bytes,
			written_bytes = excluded.written_bytes,
			saved_bytes = excluded.saved_bytes,
			plan_id = CASE WHEN excluded.plan_id != '' THEN excluded.plan_id ELSE archived_records.plan_id END,
			archived_at = excluded.archived_at
	`, rec.ID, rec.AssetID, rec.ReplicaID, rec.PrimarySHA256, string(rec.TargetKind), rec.TargetLocation,
		rec.DestRelPath, rec.DestAbsPath, compressedInt, rec.SourceBytes, rec.WrittenBytes,
		rec.SavedBytes, rec.PlanID, rec.ArchivedAt.UTC().Format(time.RFC3339))
	return err
}

func scanArchivedRecord(scanner interface {
	Scan(dest ...any) error
}) (domain.ArchivedRecord, error) {
	var rec domain.ArchivedRecord
	var targetKind string
	var compressedInt int
	var archivedStr string
	if err := scanner.Scan(
		&rec.ID, &rec.AssetID, &rec.ReplicaID, &rec.PrimarySHA256,
		&targetKind, &rec.TargetLocation, &rec.DestRelPath, &rec.DestAbsPath,
		&compressedInt, &rec.SourceBytes, &rec.WrittenBytes, &rec.SavedBytes,
		&rec.PlanID, &archivedStr,
	); err != nil {
		return domain.ArchivedRecord{}, err
	}
	rec.TargetKind = domain.SourceKind(targetKind)
	rec.Compressed = compressedInt == 1
	rec.ArchivedAt, _ = time.Parse(time.RFC3339, archivedStr)
	return rec, nil
}

// ListArchivedAssetIDsForTarget returns O(1) lookup maps keyed by asset_id and primary_sha256
// for all records archived to the normalized targetLocation.
func (db *DB) ListArchivedAssetIDsForTarget(targetLocation string) (map[string]domain.ArchivedRecord, map[string]domain.ArchivedRecord, error) {
	byAssetID := make(map[string]domain.ArchivedRecord)
	byPrimarySHA256 := make(map[string]domain.ArchivedRecord)

	norm := normalizeTargetLocation(targetLocation)
	if norm == "" {
		return byAssetID, byPrimarySHA256, nil
	}

	rows, err := db.sql.Query(`
		SELECT id, asset_id, replica_id, primary_sha256, target_kind, target_location,
		       dest_rel_path, dest_abs_path, compressed, source_bytes, written_bytes,
		       saved_bytes, plan_id, archived_at
		FROM archived_records
		WHERE target_location = ?
		ORDER BY archived_at DESC, rowid DESC
	`, norm)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()

	for rows.Next() {
		rec, err := scanArchivedRecord(rows)
		if err != nil {
			return nil, nil, err
		}
		if _, exists := byAssetID[rec.AssetID]; !exists {
			byAssetID[rec.AssetID] = rec
		}
		if rec.PrimarySHA256 != "" {
			if _, exists := byPrimarySHA256[rec.PrimarySHA256]; !exists {
				byPrimarySHA256[rec.PrimarySHA256] = rec
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	return byAssetID, byPrimarySHA256, nil
}

// GetArchivedInfoForAssets loads the latest ArchivedRecord per asset_id in batched IN (...) queries (zero N+1).
func (db *DB) GetArchivedInfoForAssets(assetIDs []string) (map[string]domain.ArchivedRecord, error) {
	out := make(map[string]domain.ArchivedRecord, len(assetIDs))
	if len(assetIDs) == 0 {
		return out, nil
	}

	unique := make([]string, 0, len(assetIDs))
	seen := make(map[string]struct{}, len(assetIDs))
	for _, id := range assetIDs {
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		unique = append(unique, id)
	}
	if len(unique) == 0 {
		return out, nil
	}

	const chunkSize = 500
	for start := 0; start < len(unique); start += chunkSize {
		end := start + chunkSize
		if end > len(unique) {
			end = len(unique)
		}
		chunk := unique[start:end]
		placeholders := strings.Repeat("?,", len(chunk))
		placeholders = placeholders[:len(placeholders)-1]
		args := make([]any, len(chunk))
		for i, id := range chunk {
			args[i] = id
		}

		rows, err := db.sql.Query(
			`SELECT id, asset_id, replica_id, primary_sha256, target_kind, target_location,
			        dest_rel_path, dest_abs_path, compressed, source_bytes, written_bytes,
			        saved_bytes, plan_id, archived_at
			 FROM archived_records
			 WHERE asset_id IN (`+placeholders+`)
			 ORDER BY archived_at DESC, rowid DESC`,
			args...,
		)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			rec, err := scanArchivedRecord(rows)
			if err != nil {
				_ = rows.Close()
				return nil, err
			}
			if _, exists := out[rec.AssetID]; !exists {
				out[rec.AssetID] = rec
			}
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = rows.Close()
	}
	return out, nil
}

// CountArchivedAssets returns the number of distinct logical assets present in archived_records.
func (db *DB) CountArchivedAssets() (int, error) {
	var cnt int
	err := db.sql.QueryRow(`SELECT COUNT(DISTINCT asset_id) FROM archived_records`).Scan(&cnt)
	return cnt, err
}

// ListArchivedRecords returns recent archived records, optionally filtered by targetLocation.
func (db *DB) ListArchivedRecords(targetLocation string, limit int) ([]domain.ArchivedRecord, error) {
	if limit <= 0 {
		limit = 100
	}
	norm := normalizeTargetLocation(targetLocation)

	var (
		query string
		args  []any
	)
	if norm != "" {
		query = `
			SELECT id, asset_id, replica_id, primary_sha256, target_kind, target_location,
			       dest_rel_path, dest_abs_path, compressed, source_bytes, written_bytes,
			       saved_bytes, plan_id, archived_at
			FROM archived_records
			WHERE target_location = ?
			ORDER BY archived_at DESC, rowid DESC
			LIMIT ?
		`
		args = []any{norm, limit}
	} else {
		query = `
			SELECT id, asset_id, replica_id, primary_sha256, target_kind, target_location,
			       dest_rel_path, dest_abs_path, compressed, source_bytes, written_bytes,
			       saved_bytes, plan_id, archived_at
			FROM archived_records
			ORDER BY archived_at DESC, rowid DESC
			LIMIT ?
		`
		args = []any{limit}
	}

	rows, err := db.sql.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	records := []domain.ArchivedRecord{}
	for rows.Next() {
		rec, err := scanArchivedRecord(rows)
		if err != nil {
			return nil, err
		}
		records = append(records, rec)
	}
	return records, rows.Err()
}
