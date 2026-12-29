package ledger

import (
	"errors"
	"strings"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
)

const (
	DedupeCatReclaimableLocal = "reclaimable_local"
	DedupeCatCloudBackedUp    = "cloud_backed_up"
	DedupeCatPhotosLibrary    = "photos_library"
	DedupeCatCloudIntraDup    = "cloud_intra_dup"
	DedupeCatSequenceFrames   = "sequence_frames"
	DedupeCatSamePathOverlap  = "same_path_overlap"
)

var dedupeCategoryOrder = []string{
	DedupeCatReclaimableLocal,
	DedupeCatCloudBackedUp,
	DedupeCatPhotosLibrary,
	DedupeCatCloudIntraDup,
	DedupeCatSequenceFrames,
	DedupeCatSamePathOverlap,
}

const isPhotosLibraryURIExpr = `(r.uri LIKE '%library%' AND (
	replace(r.uri, char(92), '/') LIKE '%.photoslibrary/%' OR
	replace(r.uri, char(92), '/') LIKE '%.photolibrary/%' OR
	replace(r.uri, char(92), '/') LIKE '%.aplibrary/%' OR
	replace(r.uri, char(92), '/') LIKE '%.migratedphotolibrary/%'
))`

const isSequenceFrameExpr = `(instr(r.uri, '://') = 0 AND r.original_name LIKE 'frame%' AND (
	lower(r.original_name) GLOB 'frame[-_][0-9][0-9][0-9]*' OR
	lower(r.original_name) GLOB 'frame[0-9][0-9][0-9]*'
))`

// Keep 100% logically aligned with exactPathFilter in exact_paths.go.
const eligibleLocalReplicaExpr = `(r.sha256 = a.primary_sha256
	AND instr(r.uri, '://') = 0
	AND NOT ` + isPhotosLibraryURIExpr + `
	AND NOT ` + isSequenceFrameExpr + `)`

func dedupeInsightReason(category string) string {
	switch category {
	case DedupeCatCloudBackedUp:
		return "索引关联了本地和云端记录。本次未逐字节核验，无法确认备份完整性，仅供只读查看。"
	case DedupeCatPhotosLibrary:
		return "包含 Apple Photos 或系统图库包内部路径（.photoslibrary），为避免破坏系统图库数据库，默认只读保护。"
	case DedupeCatSequenceFrames:
		return "属于编号序列帧文件（如 frame_001），连续画面可能包含相同静止帧，默认受保护不自动清理。"
	case DedupeCatCloudIntraDup:
		return "索引关联了多个云端路径。本次未逐字节核验，无法确认内容完全一致，仅供只读查看。"
	case DedupeCatSamePathOverlap:
		return "同一物理路径被多个重叠扫描源重复登记，磁盘上仅占一份空间（0 字节额外占用），无需清理。"
	default:
		return "该资产包含多个活动副本，当前仅作只读展示。"
	}
}

func isValidInsightCategory(cat string) bool {
	switch cat {
	case DedupeCatCloudBackedUp,
		DedupeCatPhotosLibrary,
		DedupeCatSequenceFrames,
		DedupeCatCloudIntraDup,
		DedupeCatSamePathOverlap:
		return true
	default:
		return false
	}
}

// dedupeClassifiedCTE builds a single-pass CTE that pre-filters to multi-replica
// active assets (optionally scoped to assets having at least one active replica in
// sourceID) and classifies each multi-replica asset into exactly one mutually
// exclusive bucket.
func dedupeClassifiedCTE(sourceID string) (string, []any) {
	var args []any
	multiWhere := "status = 'active'"
	multiHaving := "COUNT(*) > 1"
	if sid := strings.TrimSpace(sourceID); sid != "" {
		multiWhere += " AND asset_id IN (SELECT asset_id FROM replicas WHERE source_id = ? AND status = 'active')"
		args = append(args, sid)
	}

	cte := `WITH multi_assets AS (
		SELECT asset_id
		FROM replicas
		WHERE ` + multiWhere + `
		GROUP BY asset_id
		HAVING ` + multiHaving + `
	),
	grouped AS (
		SELECT
			r.asset_id,
			a.canonical_replica_id,
			COUNT(*) AS total_reps,
			COUNT(DISTINCT r.uri) AS distinct_uris,
			COUNT(DISTINCT CASE WHEN ` + eligibleLocalReplicaExpr + ` THEN r.uri END) AS eligible_local_uris,
			COALESCE(MIN(CASE WHEN ` + eligibleLocalReplicaExpr + ` THEN r.size_bytes END), -1) AS min_elig_sz,
			COALESCE(MAX(CASE WHEN ` + eligibleLocalReplicaExpr + ` THEN r.size_bytes END), -2) AS max_elig_sz,
			MAX(CASE WHEN ` + isPhotosLibraryURIExpr + ` THEN 1 ELSE 0 END) AS has_photos_lib,
			MAX(CASE WHEN ` + isSequenceFrameExpr + ` THEN 1 ELSE 0 END) AS has_sequence_frame,
			COUNT(DISTINCT CASE WHEN r.uri LIKE 's3://%' OR r.uri LIKE 'google-photos://%' THEN r.uri END) AS cloud_distinct_uris,
			SUM(CASE WHEN instr(r.uri, '://') = 0 OR r.uri LIKE 'apple-photos://%' THEN 1 ELSE 0 END) AS local_or_apple_reps,
			COALESCE(MAX(r.size_bytes), 0) AS file_size
		FROM multi_assets m
		JOIN assets a ON a.id = m.asset_id
		JOIN replicas r ON r.asset_id = m.asset_id AND r.status = 'active'
		GROUP BY r.asset_id
	),
	classified AS (
		SELECT
			asset_id,
			canonical_replica_id,
			total_reps,
			distinct_uris,
			eligible_local_uris,
			cloud_distinct_uris,
			file_size,
			max_elig_sz,
			CASE
				WHEN eligible_local_uris > 1 AND min_elig_sz = max_elig_sz THEN '` + DedupeCatReclaimableLocal + `'
				WHEN has_photos_lib = 1 THEN '` + DedupeCatPhotosLibrary + `'
				WHEN has_sequence_frame = 1 THEN '` + DedupeCatSequenceFrames + `'
				WHEN cloud_distinct_uris > 1 THEN '` + DedupeCatCloudIntraDup + `'
				WHEN cloud_distinct_uris >= 1 AND local_or_apple_reps >= 1 THEN '` + DedupeCatCloudBackedUp + `'
				ELSE '` + DedupeCatSamePathOverlap + `'
			END AS category
		FROM grouped
	)`
	return cte, args
}

// DedupeBreakdown classifies every multi-replica active asset in the ledger
// (optionally filtered to assets present in sourceID) into six mutually
// exclusive buckets in a single SQLite pass.
func (db *DB) DedupeBreakdown(sourceID string) (domain.DedupeBreakdown, error) {
	catIdx := make(map[string]int, len(dedupeCategoryOrder))
	categories := make([]domain.DedupeCategorySummary, len(dedupeCategoryOrder))
	for i, key := range dedupeCategoryOrder {
		catIdx[key] = i
		categories[i] = domain.DedupeCategorySummary{
			Key:        key,
			Actionable: key == DedupeCatReclaimableLocal,
		}
	}
	out := domain.DedupeBreakdown{
		Categories: categories,
	}

	cte, args := dedupeClassifiedCTE(sourceID)
	query := cte + `
	SELECT
		category,
		COUNT(*) AS groups_cnt,
		COALESCE(SUM(total_reps - 1), 0) AS extra_replicas,
		COALESCE(SUM(CASE WHEN category = '` + DedupeCatReclaimableLocal + `' THEN eligible_local_uris - 1 ELSE 0 END), 0) AS reclaimable_copies,
		COALESCE(SUM(
			CASE category
				WHEN '` + DedupeCatReclaimableLocal + `' THEN max_elig_sz * (eligible_local_uris - 1)
				WHEN '` + DedupeCatPhotosLibrary + `' THEN file_size * (CASE WHEN distinct_uris > 1 THEN distinct_uris - 1 ELSE 0 END)
				WHEN '` + DedupeCatSequenceFrames + `' THEN file_size * (CASE WHEN distinct_uris > 1 THEN distinct_uris - 1 ELSE 0 END)
				WHEN '` + DedupeCatCloudIntraDup + `' THEN file_size * (cloud_distinct_uris - 1)
				WHEN '` + DedupeCatCloudBackedUp + `' THEN file_size * (CASE WHEN distinct_uris > 1 THEN distinct_uris - 1 ELSE 0 END)
				ELSE 0
			END
		), 0) AS cat_bytes
	FROM classified
	GROUP BY category`

	rows, err := db.sql.Query(query, args...)
	if err != nil {
		return out, err
	}
	defer rows.Close()

	for rows.Next() {
		var cat string
		var groups, extraReps, reclaimCopies int
		var catBytes int64
		if err := rows.Scan(&cat, &groups, &extraReps, &reclaimCopies, &catBytes); err != nil {
			return out, err
		}

		out.TotalMultiAssets += groups
		out.TotalExtraReplicas += extraReps

		if idx, ok := catIdx[cat]; ok {
			out.Categories[idx].Groups += groups
			out.Categories[idx].ExtraReplicas += extraReps
			out.Categories[idx].Bytes += catBytes
		}

		switch cat {
		case DedupeCatReclaimableLocal:
			out.ReclaimableGroups += groups
			out.ReclaimableCopies += reclaimCopies
			out.ReclaimableBytes += catBytes
		case DedupeCatPhotosLibrary, DedupeCatSequenceFrames, DedupeCatCloudIntraDup:
			out.ProtectedGroups += groups
			out.ProtectedReplicas += extraReps
			out.ProtectedBytes += catBytes
		case DedupeCatCloudBackedUp:
			out.CloudBackedGroups += groups
		case DedupeCatSamePathOverlap:
			out.OverlapGroups += groups
			out.OverlapReplicas += extraReps
		}
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	return out, nil
}

// ListDedupeInsights returns read-only details for non-reclaimable multi-replica
// assets (cloud-backed, photos library, sequence frames, cloud intra-duplicates,
// or same-path overlaps) ordered by extra_bytes DESC, replica_count DESC.
func (db *DB) ListDedupeInsights(category, sourceID string, limit int) ([]domain.DedupeInsightItem, error) {
	return db.ListDedupeInsightsPage(category, sourceID, limit, 0)
}

// DedupeInsightLimit returns the effective page size for both SQL and HTTP metadata.
func DedupeInsightLimit(limit int) int {
	if limit <= 0 {
		return 60
	}
	return min(limit, 200)
}

// ListDedupeInsightsPage paginates assets, never individual replicas.
// The asset ID breaks size and count ties for a stable order on a fixed ledger.
func (db *DB) ListDedupeInsightsPage(category, sourceID string, limit, offset int) ([]domain.DedupeInsightItem, error) {
	if offset < 0 {
		return nil, errors.New("offset must be non-negative")
	}
	limit = DedupeInsightLimit(limit)

	cat := strings.TrimSpace(category)
	if cat == "all" {
		cat = ""
	}
	if cat != "" && !isValidInsightCategory(cat) {
		return []domain.DedupeInsightItem{}, nil
	}

	cte, args := dedupeClassifiedCTE(sourceID)
	whereClause := "category <> '" + DedupeCatReclaimableLocal + "'"
	if cat != "" {
		whereClause += " AND category = ?"
		args = append(args, cat)
	}
	args = append(args, limit, offset)

	query := cte + `
	SELECT
		asset_id,
		canonical_replica_id,
		category,
		total_reps,
		CASE category
			WHEN '` + DedupeCatPhotosLibrary + `' THEN file_size * (CASE WHEN distinct_uris > 1 THEN distinct_uris - 1 ELSE 0 END)
			WHEN '` + DedupeCatSequenceFrames + `' THEN file_size * (CASE WHEN distinct_uris > 1 THEN distinct_uris - 1 ELSE 0 END)
			WHEN '` + DedupeCatCloudIntraDup + `' THEN file_size * (cloud_distinct_uris - 1)
			WHEN '` + DedupeCatCloudBackedUp + `' THEN file_size * (CASE WHEN distinct_uris > 1 THEN distinct_uris - 1 ELSE 0 END)
			ELSE 0
		END AS extra_bytes
	FROM classified
	WHERE ` + whereClause + `
	ORDER BY extra_bytes DESC, total_reps DESC, asset_id ASC
	LIMIT ? OFFSET ?`

	rows, err := db.sql.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := []domain.DedupeInsightItem{}
	indexByAsset := make(map[string]int)
	assetIDs := make([]string, 0, limit)

	for rows.Next() {
		var item domain.DedupeInsightItem
		if err := rows.Scan(&item.AssetID, &item.CanonicalID, &item.Category, &item.ReplicaCount, &item.ExtraBytes); err != nil {
			return nil, err
		}
		item.Reason = dedupeInsightReason(item.Category)
		item.Replicas = []domain.Replica{}
		indexByAsset[item.AssetID] = len(items)
		assetIDs = append(assetIDs, item.AssetID)
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return items, nil
	}

	placeholders := make([]string, len(assetIDs))
	repArgs := make([]any, len(assetIDs))
	for i, aid := range assetIDs {
		placeholders[i] = "?"
		repArgs[i] = aid
	}

	repQuery := `
		SELECT r.id, r.asset_id, r.source_id, r.uri, COALESCE(r.origin_dir, ''), r.original_name,
		       r.size_bytes, r.sha256, COALESCE(r.md5, ''), r.perceptual_hash, r.width, r.height,
		       r.quality_score, r.status, COALESCE(r.storage_class, ''), COALESCE(r.restore_status, ''),
		       r.discovered_at
		FROM replicas r
		JOIN assets a ON a.id = r.asset_id
		WHERE r.status = 'active' AND r.asset_id IN (` + strings.Join(placeholders, ",") + `)
		ORDER BY r.asset_id, (r.id = a.canonical_replica_id) DESC, r.quality_score DESC, r.size_bytes DESC, r.rowid ASC`

	repRows, err := db.sql.Query(repQuery, repArgs...)
	if err != nil {
		return nil, err
	}
	defer repRows.Close()

	for repRows.Next() {
		var rep domain.Replica
		var discStr string
		if err := repRows.Scan(
			&rep.ID, &rep.AssetID, &rep.SourceID, &rep.URI, &rep.OriginDir, &rep.OriginalName,
			&rep.SizeBytes, &rep.SHA256, &rep.MD5, &rep.PerceptualHash, &rep.Width, &rep.Height,
			&rep.QualityScore, &rep.Status, &rep.StorageClass, &rep.RestoreStatus, &discStr,
		); err != nil {
			return nil, err
		}
		rep.DiscoveredAt, _ = time.Parse(time.RFC3339, discStr)
		if idx, ok := indexByAsset[rep.AssetID]; ok {
			it := &items[idx]
			it.Replicas = append(it.Replicas, rep)
			if it.OriginalName == "" && rep.OriginalName != "" {
				it.OriginalName = rep.OriginalName
			}
			if it.CanonicalID == "" {
				it.CanonicalID = rep.ID
			}
		}
	}
	if err := repRows.Err(); err != nil {
		return nil, err
	}
	return items, nil
}
