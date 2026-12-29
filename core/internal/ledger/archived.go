package ledger

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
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
			dest_rel_path, dest_abs_path, storage_class, compressed, source_bytes, written_bytes,
			saved_bytes, plan_id, archived_at
		) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(asset_id, target_location) DO UPDATE SET
			replica_id = excluded.replica_id,
			primary_sha256 = CASE WHEN excluded.primary_sha256 != '' THEN excluded.primary_sha256 ELSE archived_records.primary_sha256 END,
			target_kind = excluded.target_kind,
			dest_rel_path = excluded.dest_rel_path,
			dest_abs_path = excluded.dest_abs_path,
			storage_class = CASE WHEN excluded.storage_class != '' THEN excluded.storage_class ELSE archived_records.storage_class END,
			compressed = excluded.compressed,
			source_bytes = excluded.source_bytes,
			written_bytes = excluded.written_bytes,
			saved_bytes = excluded.saved_bytes,
			plan_id = CASE WHEN excluded.plan_id != '' THEN excluded.plan_id ELSE archived_records.plan_id END,
			archived_at = excluded.archived_at
	`, rec.ID, rec.AssetID, rec.ReplicaID, rec.PrimarySHA256, string(rec.TargetKind), rec.TargetLocation,
		rec.DestRelPath, rec.DestAbsPath, strings.TrimSpace(rec.StorageClass), compressedInt, rec.SourceBytes, rec.WrittenBytes,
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
		&rec.StorageClass, &compressedInt, &rec.SourceBytes, &rec.WrittenBytes, &rec.SavedBytes,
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
		       dest_rel_path, dest_abs_path, COALESCE(storage_class, ''), compressed, source_bytes, written_bytes,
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
			        dest_rel_path, dest_abs_path, COALESCE(storage_class, ''), compressed, source_bytes, written_bytes,
			        saved_bytes, plan_id, archived_at
			 FROM completed_archive_records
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

// CountArchivedAssets counts assets that have reached every selected destination.
func (db *DB) CountArchivedAssets() (int, error) {
	var cnt int
	err := db.sql.QueryRow(`SELECT COUNT(DISTINCT asset_id) FROM completed_archive_records`).Scan(&cnt)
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
			       dest_rel_path, dest_abs_path, COALESCE(storage_class, ''), compressed, source_bytes, written_bytes,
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
			       dest_rel_path, dest_abs_path, COALESCE(storage_class, ''), compressed, source_bytes, written_bytes,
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

// GetArchivedRecordForAssetAndPath verifies that assetID has an archived_records row matching destAbsPath.
func (db *DB) GetArchivedRecordForAssetAndPath(assetID, destAbsPath string) (domain.ArchivedRecord, error) {
	assetID = strings.TrimSpace(assetID)
	destAbsPath = strings.TrimSpace(destAbsPath)
	if assetID == "" || destAbsPath == "" {
		return domain.ArchivedRecord{}, sql.ErrNoRows
	}
	cleanTarget := filepath.Clean(destAbsPath)

	rows, err := db.sql.Query(`
		SELECT id, asset_id, replica_id, primary_sha256, target_kind, target_location,
		       dest_rel_path, dest_abs_path, COALESCE(storage_class, ''), compressed, source_bytes, written_bytes,
		       saved_bytes, plan_id, archived_at
		FROM archived_records
		WHERE asset_id = ?
		ORDER BY archived_at DESC, rowid DESC
	`, assetID)
	if err != nil {
		return domain.ArchivedRecord{}, err
	}
	defer rows.Close()

	for rows.Next() {
		rec, err := scanArchivedRecord(rows)
		if err != nil {
			return domain.ArchivedRecord{}, err
		}
		if rec.DestAbsPath == destAbsPath || filepath.Clean(rec.DestAbsPath) == cleanTarget {
			return rec, nil
		}
	}
	if err := rows.Err(); err != nil {
		return domain.ArchivedRecord{}, err
	}
	return domain.ArchivedRecord{}, sql.ErrNoRows
}

// ListActiveReplicasForAssets loads active replicas (ordered by quality/priority/size/discovered_at)
// and canonical_replica_id for the given asset IDs using batched IN (...) queries (chunk size 500, zero N+1).
func (db *DB) ListActiveReplicasForAssets(assetIDs []string) (map[string][]domain.Replica, map[string]string, error) {
	replicasByAsset := make(map[string][]domain.Replica, len(assetIDs))
	canonicalByAsset := make(map[string]string, len(assetIDs))
	if len(assetIDs) == 0 {
		return replicasByAsset, canonicalByAsset, nil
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
		return replicasByAsset, canonicalByAsset, nil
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

		aRows, err := db.sql.Query(
			`SELECT id, canonical_replica_id FROM assets WHERE id IN (`+placeholders+`)`,
			args...,
		)
		if err != nil {
			return nil, nil, err
		}
		for aRows.Next() {
			var aid, canonID string
			if err := aRows.Scan(&aid, &canonID); err != nil {
				_ = aRows.Close()
				return nil, nil, err
			}
			canonicalByAsset[aid] = canonID
		}
		if err := aRows.Err(); err != nil {
			_ = aRows.Close()
			return nil, nil, err
		}
		_ = aRows.Close()

		rRows, err := db.sql.Query(
			`SELECT r.id, r.asset_id, r.source_id, r.uri, r.original_name, r.size_bytes,
			        r.sha256, COALESCE(r.md5, ''), r.perceptual_hash, r.width, r.height, r.quality_score, r.status,
			        COALESCE(r.storage_class, ''), COALESCE(r.restore_status, ''), r.discovered_at
			 FROM replicas r
			 JOIN sources s ON s.id = r.source_id
			 WHERE r.asset_id IN (`+placeholders+`) AND r.status = 'active'
			 ORDER BY r.quality_score DESC, s.priority DESC, r.size_bytes DESC, r.discovered_at ASC`,
			args...,
		)
		if err != nil {
			return nil, nil, err
		}
		for rRows.Next() {
			var rep domain.Replica
			var discStr string
			if err := rRows.Scan(
				&rep.ID, &rep.AssetID, &rep.SourceID, &rep.URI, &rep.OriginalName, &rep.SizeBytes,
				&rep.SHA256, &rep.MD5, &rep.PerceptualHash, &rep.Width, &rep.Height, &rep.QualityScore, &rep.Status,
				&rep.StorageClass, &rep.RestoreStatus, &discStr,
			); err != nil {
				_ = rRows.Close()
				return nil, nil, err
			}
			rep.DiscoveredAt, _ = time.Parse(time.RFC3339, discStr)
			replicasByAsset[rep.AssetID] = append(replicasByAsset[rep.AssetID], rep)
		}
		if err := rRows.Err(); err != nil {
			_ = rRows.Close()
			return nil, nil, err
		}
		_ = rRows.Close()
	}

	return replicasByAsset, canonicalByAsset, nil
}
