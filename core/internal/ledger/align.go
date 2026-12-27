package ledger

import (
	"strings"
	"time"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
)

// ListLocalReplicasBySizes returns active local replicas (URI without "://") whose size_bytes
// is in sizes, chunked safely for SQLite bind parameter limits.
func (db *DB) ListLocalReplicasBySizes(sizes []int64) ([]domain.Replica, error) {
	if len(sizes) == 0 {
		return nil, nil
	}
	unique := make([]int64, 0, len(sizes))
	seen := make(map[int64]struct{}, len(sizes))
	for _, sz := range sizes {
		if sz <= 0 {
			continue
		}
		if _, ok := seen[sz]; ok {
			continue
		}
		seen[sz] = struct{}{}
		unique = append(unique, sz)
	}
	if len(unique) == 0 {
		return nil, nil
	}

	var out []domain.Replica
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
		for i, sz := range chunk {
			args[i] = sz
		}
		rows, err := db.sql.Query(
			`SELECT id, asset_id, source_id, uri, COALESCE(origin_dir, ''), original_name, size_bytes,
			        sha256, COALESCE(md5, ''), perceptual_hash, width, height, quality_score, status,
			        COALESCE(storage_class, ''), COALESCE(restore_status, ''), discovered_at
			 FROM replicas
			 WHERE status = 'active' AND instr(uri, '://') = 0 AND size_bytes IN (`+placeholders+`)
			 ORDER BY quality_score DESC, discovered_at ASC`,
			args...,
		)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var rep domain.Replica
			var discStr string
			if err := rows.Scan(
				&rep.ID, &rep.AssetID, &rep.SourceID, &rep.URI, &rep.OriginDir, &rep.OriginalName, &rep.SizeBytes,
				&rep.SHA256, &rep.MD5, &rep.PerceptualHash, &rep.Width, &rep.Height, &rep.QualityScore, &rep.Status,
				&rep.StorageClass, &rep.RestoreStatus, &discStr,
			); err != nil {
				_ = rows.Close()
				return nil, err
			}
			rep.DiscoveredAt, _ = time.Parse(time.RFC3339, discStr)
			out = append(out, rep)
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = rows.Close()
	}
	return out, nil
}

// UpdateReplicaMD5 persists a lazily computed lowercase MD5 hex digest on a replica.
func (db *DB) UpdateReplicaMD5(replicaID, md5Hex string) error {
	_, err := db.sql.Exec(`UPDATE replicas SET md5 = ? WHERE id = ?`, strings.ToLower(strings.TrimSpace(md5Hex)), replicaID)
	return err
}

// FindAssetsBySHA256PrefixAndSize returns active local replicas whose asset primary_sha256 starts
// with shaPrefix (case-insensitive) and optionally matches sizeBytes (when sizeBytes > 0).
func (db *DB) FindAssetsBySHA256PrefixAndSize(shaPrefix string, sizeBytes int64) ([]domain.Replica, error) {
	prefix := strings.ToLower(strings.TrimSpace(shaPrefix))
	if prefix == "" {
		return nil, nil
	}
	var (
		query string
		args  []any
	)
	if sizeBytes > 0 {
		query = `
			SELECT r.id, r.asset_id, r.source_id, r.uri, COALESCE(r.origin_dir, ''), r.original_name, r.size_bytes,
			       a.primary_sha256, COALESCE(r.md5, ''), r.perceptual_hash, r.width, r.height, r.quality_score, r.status,
			       COALESCE(r.storage_class, ''), COALESCE(r.restore_status, ''), r.discovered_at
			FROM replicas r
			JOIN assets a ON a.id = r.asset_id
			WHERE r.status = 'active' AND instr(r.uri, '://') = 0
			  AND LOWER(a.primary_sha256) LIKE ? AND r.size_bytes = ?
			ORDER BY r.quality_score DESC, r.discovered_at ASC
		`
		args = []any{prefix + "%", sizeBytes}
	} else {
		query = `
			SELECT r.id, r.asset_id, r.source_id, r.uri, COALESCE(r.origin_dir, ''), r.original_name, r.size_bytes,
			       a.primary_sha256, COALESCE(r.md5, ''), r.perceptual_hash, r.width, r.height, r.quality_score, r.status,
			       COALESCE(r.storage_class, ''), COALESCE(r.restore_status, ''), r.discovered_at
			FROM replicas r
			JOIN assets a ON a.id = r.asset_id
			WHERE r.status = 'active' AND instr(r.uri, '://') = 0
			  AND LOWER(a.primary_sha256) LIKE ?
			ORDER BY r.quality_score DESC, r.discovered_at ASC
		`
		args = []any{prefix + "%"}
	}
	rows, err := db.sql.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []domain.Replica
	for rows.Next() {
		var rep domain.Replica
		var discStr string
		if err := rows.Scan(
			&rep.ID, &rep.AssetID, &rep.SourceID, &rep.URI, &rep.OriginDir, &rep.OriginalName, &rep.SizeBytes,
			&rep.SHA256, &rep.MD5, &rep.PerceptualHash, &rep.Width, &rep.Height, &rep.QualityScore, &rep.Status,
			&rep.StorageClass, &rep.RestoreStatus, &discStr,
		); err != nil {
			return nil, err
		}
		rep.DiscoveredAt, _ = time.Parse(time.RFC3339, discStr)
		out = append(out, rep)
	}
	return out, rows.Err()
}

// ListActiveLocalReplicasForAlignment loads all active local replicas in a single query for fast zero-N+1 alignment.
func (db *DB) ListActiveLocalReplicasForAlignment() ([]domain.Replica, error) {
	rows, err := db.sql.Query(`
		SELECT r.id, r.asset_id, r.source_id, r.uri, COALESCE(r.origin_dir, ''), r.original_name, r.size_bytes,
		       a.primary_sha256, COALESCE(r.md5, ''), r.perceptual_hash, r.width, r.height, r.quality_score, r.status,
		       COALESCE(r.storage_class, ''), COALESCE(r.restore_status, ''), r.discovered_at
		FROM replicas r
		JOIN assets a ON a.id = r.asset_id
		WHERE r.status = 'active' AND instr(r.uri, '://') = 0
		ORDER BY r.quality_score DESC, r.discovered_at ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []domain.Replica
	for rows.Next() {
		var rep domain.Replica
		var discStr string
		if err := rows.Scan(
			&rep.ID, &rep.AssetID, &rep.SourceID, &rep.URI, &rep.OriginDir, &rep.OriginalName, &rep.SizeBytes,
			&rep.SHA256, &rep.MD5, &rep.PerceptualHash, &rep.Width, &rep.Height, &rep.QualityScore, &rep.Status,
			&rep.StorageClass, &rep.RestoreStatus, &discStr,
		); err != nil {
			return nil, err
		}
		rep.DiscoveredAt, _ = time.Parse(time.RFC3339, discStr)
		out = append(out, rep)
	}
	return out, rows.Err()
}

// CountActiveLocalCanonicalAssetsNotArchived counts distinct active assets that have at least one
// active local replica and do NOT yet have an archived_records row for targetLocation.
func (db *DB) CountActiveLocalCanonicalAssetsNotArchived(targetLocation string) (int, error) {
	norm := normalizeTargetLocation(targetLocation)
	var cnt int
	err := db.sql.QueryRow(`
		SELECT COUNT(DISTINCT a.id)
		FROM assets a
		WHERE EXISTS (
			SELECT 1 FROM replicas r
			WHERE r.asset_id = a.id AND r.status = 'active' AND instr(r.uri, '://') = 0
		)
		AND NOT EXISTS (
			SELECT 1 FROM archived_records ar
			WHERE ar.target_location = ?
			  AND (ar.asset_id = a.id OR (ar.primary_sha256 <> '' AND ar.primary_sha256 = a.primary_sha256))
		)
	`, norm).Scan(&cnt)
	return cnt, err
}

// ListArchivedAssetIDsForTargetKind returns lookup maps keyed by asset_id and primary_sha256
// for all archived_records rows matching targetKind (across any destination location of that kind).
func (db *DB) ListArchivedAssetIDsForTargetKind(kind domain.SourceKind) (map[string]domain.ArchivedRecord, map[string]domain.ArchivedRecord, error) {
	byAssetID := make(map[string]domain.ArchivedRecord)
	byPrimarySHA256 := make(map[string]domain.ArchivedRecord)
	rows, err := db.sql.Query(`
		SELECT id, asset_id, replica_id, primary_sha256, target_kind, target_location,
		       dest_rel_path, dest_abs_path, COALESCE(storage_class, ''), compressed, source_bytes, written_bytes,
		       saved_bytes, plan_id, archived_at
		FROM archived_records
		WHERE target_kind = ?
		ORDER BY archived_at DESC, rowid DESC
	`, string(kind))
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
	return byAssetID, byPrimarySHA256, rows.Err()
}

// ListAssetIDsWithSourceKind returns a set of asset IDs that currently have an active replica
// belonging to any source of the given kind.
func (db *DB) ListAssetIDsWithSourceKind(kind domain.SourceKind) (map[string]bool, error) {
	out := make(map[string]bool)
	rows, err := db.sql.Query(`
		SELECT DISTINCT r.asset_id
		FROM replicas r
		JOIN sources s ON s.id = r.source_id
		WHERE r.status = 'active' AND s.kind = ?
	`, string(kind))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// CountGooglePhotosStats returns the number of active assets indexed from Google Photos sources
// and the number of assets recorded as uploaded to Google Photos in archived_records.
func (db *DB) CountGooglePhotosStats() (indexedCount int, uploadedCount int, err error) {
	if err = db.sql.QueryRow(`
		SELECT COUNT(DISTINCT r.asset_id)
		FROM replicas r
		JOIN sources s ON s.id = r.source_id
		WHERE r.status = 'active' AND s.kind = ?
	`, string(domain.SourceGooglePhotos)).Scan(&indexedCount); err != nil {
		return 0, 0, err
	}
	if err = db.sql.QueryRow(`
		SELECT COUNT(DISTINCT asset_id)
		FROM archived_records
		WHERE target_kind = ?
	`, string(domain.SourceGooglePhotos)).Scan(&uploadedCount); err != nil {
		return indexedCount, 0, err
	}
	return indexedCount, uploadedCount, nil
}
