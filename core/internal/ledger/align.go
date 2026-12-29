package ledger

import (
	"database/sql"
	"strings"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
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

// GetAssetCaptureTime returns the capture_time (may be nil) and media_type for an asset.
func (db *DB) GetAssetCaptureTime(assetID string) (*time.Time, domain.MediaType, error) {
	var capStr sql.NullString
	var mediaType string
	err := db.sql.QueryRow(`SELECT capture_time, media_type FROM assets WHERE id = ?`, assetID).Scan(&capStr, &mediaType)
	if err != nil {
		return nil, "", err
	}
	var capTime *time.Time
	if capStr.Valid && strings.TrimSpace(capStr.String) != "" {
		if t, pErr := time.Parse(time.RFC3339, capStr.String); pErr == nil {
			capTime = &t
		}
	}
	return capTime, domain.MediaType(mediaType), nil
}

// FindBestLocalOrCachedReplicaForAsset finds any active local replica of assetID, OR any active
// local replica in the same pair_group (e.g. RAW+JPEG companion) so RAW/cloud assets can reuse
// local thumbnails with zero cloud traffic.
func (db *DB) FindBestLocalOrCachedReplicaForAsset(assetID string) (domain.Replica, bool, error) {
	assetID = strings.TrimSpace(assetID)
	if assetID == "" {
		return domain.Replica{}, false, nil
	}

	scanReplica := func(row *sql.Row) (domain.Replica, bool, error) {
		var rep domain.Replica
		var discStr string
		err := row.Scan(
			&rep.ID, &rep.AssetID, &rep.SourceID, &rep.URI, &rep.OriginDir, &rep.OriginalName, &rep.SizeBytes,
			&rep.SHA256, &rep.MD5, &rep.PerceptualHash, &rep.Width, &rep.Height, &rep.QualityScore, &rep.Status,
			&rep.StorageClass, &rep.RestoreStatus, &discStr,
		)
		if err == sql.ErrNoRows {
			return domain.Replica{}, false, nil
		}
		if err != nil {
			return domain.Replica{}, false, err
		}
		rep.DiscoveredAt, _ = time.Parse(time.RFC3339, discStr)
		return rep, true, nil
	}

	// 1. Direct active local replica on the same asset.
	rep, found, err := scanReplica(db.sql.QueryRow(`
		SELECT r.id, r.asset_id, r.source_id, r.uri, COALESCE(r.origin_dir, ''), r.original_name, r.size_bytes,
		       r.sha256, COALESCE(r.md5, ''), r.perceptual_hash, r.width, r.height, r.quality_score, r.status,
		       COALESCE(r.storage_class, ''), COALESCE(r.restore_status, ''), r.discovered_at
		FROM replicas r
		WHERE r.asset_id = ? AND r.status = 'active' AND r.uri <> '' AND instr(r.uri, '://') = 0
		ORDER BY r.quality_score DESC, r.size_bytes DESC, r.discovered_at ASC
		LIMIT 1
	`, assetID))
	if err != nil || found {
		return rep, found, err
	}

	// 2. Companion active local replica in the same pair_group (prefer non-RAW JPEG/HEIC photo).
	var pairGroup string
	if err := db.sql.QueryRow(`SELECT COALESCE(pair_group, '') FROM assets WHERE id = ?`, assetID).Scan(&pairGroup); err != nil {
		if err == sql.ErrNoRows {
			return domain.Replica{}, false, nil
		}
		return domain.Replica{}, false, err
	}
	pairGroup = strings.TrimSpace(pairGroup)
	if pairGroup == "" {
		return domain.Replica{}, false, nil
	}

	return scanReplica(db.sql.QueryRow(`
		SELECT r.id, r.asset_id, r.source_id, r.uri, COALESCE(r.origin_dir, ''), r.original_name, r.size_bytes,
		       r.sha256, COALESCE(r.md5, ''), r.perceptual_hash, r.width, r.height, r.quality_score, r.status,
		       COALESCE(r.storage_class, ''), COALESCE(r.restore_status, ''), r.discovered_at
		FROM replicas r
		JOIN assets a ON a.id = r.asset_id
		WHERE a.pair_group = ? AND r.status = 'active' AND r.uri <> '' AND instr(r.uri, '://') = 0
		ORDER BY CASE WHEN a.media_type = 'photo' THEN 0 ELSE 1 END, r.quality_score DESC, r.discovered_at ASC
		LIMIT 1
	`, pairGroup))
}

// CloudPreviewCoverageRow describes one cloud-backed asset in a bucket for preview coverage checks.
type CloudPreviewCoverageRow struct {
	AssetID         string
	PrimarySHA256   string
	PairGroup       string
	URI             string
	StorageClass    string
	RestoreStatus   string
	HasLocalReplica bool
}

// loadLocalAssetAndPairSets returns O(1) lookup sets of asset IDs and non-empty pair groups
// that have at least one active local replica on disk.
func (db *DB) loadLocalAssetAndPairSets() (map[string]struct{}, map[string]struct{}, error) {
	localAssets := make(map[string]struct{})
	localPairs := make(map[string]struct{})
	rows, err := db.sql.Query(`
		SELECT DISTINCT r.asset_id, COALESCE(a.pair_group, '')
		FROM replicas r
		JOIN assets a ON a.id = r.asset_id
		WHERE r.status = 'active' AND r.uri <> '' AND instr(r.uri, '://') = 0
	`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var assetID, pairGroup string
		if err := rows.Scan(&assetID, &pairGroup); err != nil {
			return nil, nil, err
		}
		localAssets[assetID] = struct{}{}
		if pairGroup != "" {
			localPairs[pairGroup] = struct{}{}
		}
	}
	return localAssets, localPairs, rows.Err()
}

// ListCloudPreviewCoverageForBucket returns distinct assets present in the specified S3/OSS bucket
// (either via active s3://<bucket>/ replicas or archived_records matching targetLocation/bucket),
// annotated with whether a local replica (or pair-group local companion) exists.
func (db *DB) ListCloudPreviewCoverageForBucket(bucket, targetLocation string) ([]CloudPreviewCoverageRow, error) {
	bucket = strings.TrimSpace(bucket)
	normTarget := normalizeTargetLocation(targetLocation)
	s3Prefix := ""
	if bucket != "" {
		s3Prefix = "s3://" + bucket + "/%"
	}

	localAssets, localPairs, err := db.loadLocalAssetAndPairSets()
	if err != nil {
		return nil, err
	}
	hasLocal := func(assetID, pairGroup string) bool {
		if _, ok := localAssets[assetID]; ok {
			return true
		}
		if pairGroup != "" {
			if _, ok := localPairs[pairGroup]; ok {
				return true
			}
		}
		return false
	}

	rowsByAsset := make(map[string]CloudPreviewCoverageRow)
	var order []string

	// 1. Active S3 replicas for this bucket.
	if s3Prefix != "" {
		rows, err := db.sql.Query(`
			SELECT a.id, a.primary_sha256, COALESCE(a.pair_group, ''), r.uri,
			       COALESCE(r.storage_class, ''), COALESCE(r.restore_status, '')
			FROM replicas r
			JOIN assets a ON a.id = r.asset_id
			WHERE r.status = 'active' AND r.uri LIKE ?
			ORDER BY r.discovered_at ASC
		`, s3Prefix)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var row CloudPreviewCoverageRow
			if err := rows.Scan(&row.AssetID, &row.PrimarySHA256, &row.PairGroup, &row.URI, &row.StorageClass, &row.RestoreStatus); err != nil {
				_ = rows.Close()
				return nil, err
			}
			if isInternalThumbOrSyncURI(row.URI) {
				continue
			}
			row.HasLocalReplica = hasLocal(row.AssetID, row.PairGroup)
			if strings.TrimSpace(row.StorageClass) == "" {
				row.StorageClass = "Standard"
			}
			if _, exists := rowsByAsset[row.AssetID]; !exists {
				order = append(order, row.AssetID)
				rowsByAsset[row.AssetID] = row
			}
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = rows.Close()
	}

	// 2. Archived records targeting this location or bucket (covers assets archived via ArchiveToS3 without S3 rescan).
	if normTarget != "" || s3Prefix != "" {
		rows, err := db.sql.Query(`
			SELECT a.id, a.primary_sha256, COALESCE(a.pair_group, ''), ar.dest_abs_path,
			       COALESCE(ar.storage_class, '')
			FROM archived_records ar
			JOIN assets a ON a.id = ar.asset_id
			WHERE ar.target_kind = 's3-oss'
			  AND ((? <> '' AND ar.target_location = ?) OR (? <> '' AND ar.dest_abs_path LIKE ?))
		`, normTarget, normTarget, s3Prefix, s3Prefix)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var row CloudPreviewCoverageRow
			if err := rows.Scan(&row.AssetID, &row.PrimarySHA256, &row.PairGroup, &row.URI, &row.StorageClass); err != nil {
				_ = rows.Close()
				return nil, err
			}
			if isInternalThumbOrSyncURI(row.URI) {
				continue
			}
			row.HasLocalReplica = hasLocal(row.AssetID, row.PairGroup)
			if strings.TrimSpace(row.StorageClass) == "" {
				row.StorageClass = "Standard"
			}
			if _, exists := rowsByAsset[row.AssetID]; !exists {
				order = append(order, row.AssetID)
				rowsByAsset[row.AssetID] = row
			}
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = rows.Close()
	}

	out := make([]CloudPreviewCoverageRow, 0, len(order))
	for _, id := range order {
		out = append(out, rowsByAsset[id])
	}
	return out, nil
}

func isInternalThumbOrSyncURI(uri string) bool {
	return strings.Contains(uri, "/homeroll-thumbs/") || strings.Contains(uri, "/homeroll-sync/")
}

// ListActiveS3ReplicasByAssetIDs returns active s3:// replicas belonging to assetIDs.
func (db *DB) ListActiveS3ReplicasByAssetIDs(assetIDs []string) ([]domain.Replica, error) {
	if len(assetIDs) == 0 {
		return nil, nil
	}
	unique := make([]string, 0, len(assetIDs))
	seen := make(map[string]struct{}, len(assetIDs))
	for _, id := range assetIDs {
		id = strings.TrimSpace(id)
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
		for i, id := range chunk {
			args[i] = id
		}
		rows, err := db.sql.Query(`
			SELECT id, asset_id, source_id, uri, COALESCE(origin_dir, ''), original_name, size_bytes,
			       sha256, COALESCE(md5, ''), perceptual_hash, width, height, quality_score, status,
			       COALESCE(storage_class, ''), COALESCE(restore_status, ''), discovered_at
			FROM replicas
			WHERE status = 'active' AND uri LIKE 's3://%' AND asset_id IN (`+placeholders+`)
			ORDER BY discovered_at ASC
		`, args...)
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

// UpdateReplicaRestoreStatus persists an updated OSS/S3 restore status string on a replica.
func (db *DB) UpdateReplicaRestoreStatus(replicaID, restoreStatus string) error {
	_, err := db.sql.Exec(`UPDATE replicas SET restore_status = ? WHERE id = ?`, strings.TrimSpace(restoreStatus), strings.TrimSpace(replicaID))
	return err
}

// ListLocalReplicasForPreviewWarmup returns active local photo/RAW replicas (one per asset) ordered newest first.
func (db *DB) ListLocalReplicasForPreviewWarmup(limit int) ([]domain.Replica, error) {
	if limit <= 0 {
		limit = 500
	}
	rows, err := db.sql.Query(`
		SELECT r.id, r.asset_id, r.source_id, r.uri, COALESCE(r.origin_dir, ''), r.original_name, r.size_bytes,
		       a.primary_sha256, COALESCE(r.md5, ''), r.perceptual_hash, r.width, r.height, r.quality_score, r.status,
		       COALESCE(r.storage_class, ''), COALESCE(r.restore_status, ''), r.discovered_at
		FROM assets a
		JOIN replicas r ON r.id = (
			SELECT rr.id FROM replicas rr
			WHERE rr.asset_id = a.id AND rr.status = 'active' AND rr.uri <> '' AND instr(rr.uri, '://') = 0
			ORDER BY rr.quality_score DESC, rr.size_bytes DESC, rr.discovered_at ASC
			LIMIT 1
		)
		WHERE a.media_type IN ('photo', 'raw')
		ORDER BY COALESCE(a.capture_time, a.created_at) DESC
		LIMIT ?
	`, limit)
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

// ListStandardS3ReplicasForPreviewWarmup returns active s3:// replicas (optionally filtered by bucket)
// for cloud-only photo/RAW assets (no active local replica on the asset or its pair_group).
func (db *DB) ListStandardS3ReplicasForPreviewWarmup(bucket string, limit int) ([]domain.Replica, error) {
	if limit <= 0 {
		limit = 500
	}
	localAssets, localPairs, err := db.loadLocalAssetAndPairSets()
	if err != nil {
		return nil, err
	}
	uriPattern := "s3://%"
	if b := strings.TrimSpace(bucket); b != "" {
		uriPattern = "s3://" + b + "/%"
	}
	rows, err := db.sql.Query(`
		SELECT r.id, r.asset_id, r.source_id, r.uri, COALESCE(r.origin_dir, ''), r.original_name, r.size_bytes,
		       a.primary_sha256, COALESCE(r.md5, ''), r.perceptual_hash, r.width, r.height, r.quality_score, r.status,
		       COALESCE(r.storage_class, ''), COALESCE(r.restore_status, ''), r.discovered_at, COALESCE(a.pair_group, '')
		FROM replicas r
		JOIN assets a ON a.id = r.asset_id
		WHERE r.status = 'active' AND r.uri LIKE ? AND a.media_type IN ('photo', 'raw')
		ORDER BY COALESCE(a.capture_time, a.created_at) DESC, r.discovered_at ASC
	`, uriPattern)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	seenAssets := make(map[string]struct{})
	var out []domain.Replica
	for rows.Next() {
		var rep domain.Replica
		var discStr, pairGroup string
		if err := rows.Scan(
			&rep.ID, &rep.AssetID, &rep.SourceID, &rep.URI, &rep.OriginDir, &rep.OriginalName, &rep.SizeBytes,
			&rep.SHA256, &rep.MD5, &rep.PerceptualHash, &rep.Width, &rep.Height, &rep.QualityScore, &rep.Status,
			&rep.StorageClass, &rep.RestoreStatus, &discStr, &pairGroup,
		); err != nil {
			return nil, err
		}
		if isInternalThumbOrSyncURI(rep.URI) {
			continue
		}
		if _, dup := seenAssets[rep.AssetID]; dup {
			continue
		}
		if _, ok := localAssets[rep.AssetID]; ok {
			continue
		}
		if pairGroup != "" {
			if _, ok := localPairs[pairGroup]; ok {
				continue
			}
		}
		seenAssets[rep.AssetID] = struct{}{}
		rep.DiscoveredAt, _ = time.Parse(time.RFC3339, discStr)
		out = append(out, rep)
		if len(out) >= limit {
			break
		}
	}
	return out, rows.Err()
}

// HasIndexedReplica includes inactive rows so a backfill cannot revive them.
func (db *DB) HasIndexedReplica(sourceID, uri string) (bool, error) {
	var found bool
	err := db.sql.QueryRow("SELECT EXISTS(SELECT 1 FROM replicas WHERE source_id=? AND uri=?)", sourceID, uri).Scan(&found)
	return found, err
}
