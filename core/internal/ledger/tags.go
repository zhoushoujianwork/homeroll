package ledger

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/media"
)

type AssetQuery struct {
	FamilyID string
	// Non-nil restricts the gallery to the union of these device sources.
	MobileSourceIDs []string
	CollapseLive    bool
	MediaType       string
	Category        string
	Tag             string
	SourceID        string
	Query           string
	ExcludeClutter  bool
	OnlyClutter     bool
	ExcludeArchived bool
	OnlyArchived    bool
	Limit           int
	Offset          int
	Facets          map[string]string
	IncludeMetadata bool
}

type VisionInputItem struct {
	AssetID  string               `json:"asset_id"`
	Path     string               `json:"path"`
	Review   bool                 `json:"review,omitempty"`
	Category domain.AssetCategory `json:"-"`
	Camera   bool                 `json:"-"`
}

// TagGroupFor maps canonical Chinese App-Level tags into UI grouping buckets.
func TagGroupFor(tag string) string {
	switch strings.TrimSpace(tag) {
	case "证件", "票据账单", "聊天截图", "文档白板", "快递物流":
		return "document"
	case "人像", "多人", "美食", "风景", "宠物动物", "花草自然", "交通出行", "建筑城市", "运动休闲",
		"室内", "户外", "旅行", "聚会", "生日", "婚礼", "露营", "海边", "雪景", "夜景", "电子设备", "生活用品":
		return "scene"
	case "截图", "视频", "RAW 原片", "全景":
		return "media"
	default:
		return "custom"
	}
}

func normalizeTagList(tags []string) []string {
	seen := make(map[string]struct{}, len(tags))
	out := make([]string, 0, len(tags))
	for _, raw := range tags {
		t := strings.TrimSpace(raw)
		if t == "" {
			continue
		}
		if _, exists := seen[t]; exists {
			continue
		}
		seen[t] = struct{}{}
		out = append(out, t)
	}
	return out
}

// SetAssetTags inserts/replaces addTags and deletes removeTags for assetID, returning the sorted current tag list.
func (db *DB) SetAssetTags(assetID string, addTags []string, removeTags []string, source string, confidence float64) ([]string, error) {
	assetID = strings.TrimSpace(assetID)
	if assetID == "" {
		return nil, fmt.Errorf("asset_id is required")
	}
	var exists int
	if err := db.sql.QueryRow(`SELECT COUNT(*) FROM assets WHERE id = ?`, assetID).Scan(&exists); err != nil {
		return nil, err
	}
	if exists == 0 {
		return nil, fmt.Errorf("asset not found: %s", assetID)
	}

	source = strings.TrimSpace(source)
	if source == "" {
		source = "user"
	}
	if confidence <= 0 {
		confidence = 1.0
	}

	now := time.Now().UTC().Format(time.RFC3339)
	for _, tag := range normalizeTagList(addTags) {
		if _, err := db.sql.Exec(`
			INSERT INTO asset_tags(asset_id, tag, source, confidence, created_at)
			VALUES(?, ?, ?, ?, ?)
			ON CONFLICT(asset_id, tag) DO UPDATE SET
				source = excluded.source,
				confidence = excluded.confidence,
				created_at = excluded.created_at
		`, assetID, tag, source, confidence, now); err != nil {
			return nil, err
		}
	}
	for _, tag := range normalizeTagList(removeTags) {
		if _, err := db.sql.Exec(`DELETE FROM asset_tags WHERE asset_id = ? AND tag = ?`, assetID, tag); err != nil {
			return nil, err
		}
	}

	rows, err := db.sql.Query(`SELECT tag FROM asset_tags WHERE asset_id = ? ORDER BY tag ASC`, assetID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	tags := []string{}
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			return nil, err
		}
		tags = append(tags, t)
	}
	return tags, rows.Err()
}

func normalizeAssetIDs(assetIDs []string) []string {
	seen := make(map[string]struct{}, len(assetIDs))
	out := make([]string, 0, len(assetIDs))
	for _, raw := range assetIDs {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if _, exists := seen[id]; exists {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

// BatchUpdateAssetTags atomically adds and/or removes tags across multiple existing assets
// inside a single SQLite batch transaction, returning the count of distinct existing assets updated.
func (db *DB) BatchUpdateAssetTags(assetIDs, addTags, removeTags []string, source string) (int, error) {
	uniqueIDs := normalizeAssetIDs(assetIDs)
	if len(uniqueIDs) == 0 {
		return 0, nil
	}
	normAdd := normalizeTagList(addTags)
	normRemove := normalizeTagList(removeTags)
	if len(normAdd) == 0 && len(normRemove) == 0 {
		return 0, nil
	}

	source = strings.TrimSpace(source)
	if source == "" {
		source = "user"
	}
	now := time.Now().UTC().Format(time.RFC3339)

	updated := 0
	err := db.WithBatchTx(func() error {
		existing := make([]string, 0, len(uniqueIDs))
		const chunkSize = 500
		for start := 0; start < len(uniqueIDs); start += chunkSize {
			end := start + chunkSize
			if end > len(uniqueIDs) {
				end = len(uniqueIDs)
			}
			chunk := uniqueIDs[start:end]
			placeholders := strings.Repeat("?,", len(chunk))
			placeholders = placeholders[:len(placeholders)-1]
			args := make([]any, len(chunk))
			for i, id := range chunk {
				args[i] = id
			}
			rows, err := db.sql.Query(`SELECT id FROM assets WHERE id IN (`+placeholders+`)`, args...)
			if err != nil {
				return err
			}
			for rows.Next() {
				var id string
				if err := rows.Scan(&id); err != nil {
					_ = rows.Close()
					return err
				}
				existing = append(existing, id)
			}
			if err := rows.Err(); err != nil {
				_ = rows.Close()
				return err
			}
			_ = rows.Close()
		}
		if len(existing) == 0 {
			return nil
		}

		var addStmt, removeStmt *sql.Stmt
		var err error
		if len(normAdd) > 0 {
			addStmt, err = db.sql.Prepare(`
				INSERT INTO asset_tags(asset_id, tag, source, confidence, created_at)
				VALUES(?, ?, ?, 1.0, ?)
				ON CONFLICT(asset_id, tag) DO UPDATE SET
					source = excluded.source,
					confidence = excluded.confidence,
					created_at = excluded.created_at
			`)
			if err != nil {
				return err
			}
			defer addStmt.Close()
		}
		if len(normRemove) > 0 {
			removeStmt, err = db.sql.Prepare(`DELETE FROM asset_tags WHERE asset_id = ? AND tag = ?`)
			if err != nil {
				return err
			}
			defer removeStmt.Close()
		}

		for _, assetID := range existing {
			for _, tag := range normAdd {
				if _, err := addStmt.Exec(assetID, tag, source, now); err != nil {
					return err
				}
			}
			for _, tag := range normRemove {
				if _, err := removeStmt.Exec(assetID, tag); err != nil {
					return err
				}
			}
		}
		updated = len(existing)
		return nil
	})
	if err != nil {
		return 0, err
	}
	return updated, nil
}

// AddVisionTags inserts or upgrades non-user tags from macOS Vision without clobbering manual user tags.
func (db *DB) AddVisionTags(assetID string, tags []string, confidence float64) error {
	norm := normalizeTagList(tags)
	if len(norm) == 0 {
		return nil
	}
	if confidence <= 0 {
		confidence = 0.85
	}
	now := time.Now().UTC().Format(time.RFC3339)
	for _, tag := range norm {
		if _, err := db.sql.Exec(`
			INSERT INTO asset_tags(asset_id, tag, source, confidence, created_at)
			VALUES(?, ?, 'vision', ?, ?)
			ON CONFLICT(asset_id, tag) DO UPDATE SET
				source = CASE WHEN asset_tags.source = 'user' THEN asset_tags.source ELSE excluded.source END,
				confidence = CASE WHEN asset_tags.source = 'user' THEN asset_tags.confidence ELSE excluded.confidence END,
				created_at = CASE WHEN asset_tags.source = 'user' THEN asset_tags.created_at ELSE excluded.created_at END
		`, assetID, tag, confidence, now); err != nil {
			return err
		}
	}
	return nil
}

// SetAssetOCRSnippet trims snippet to max 400 runes and updates assets.ocr_text.
func (db *DB) SetAssetOCRSnippet(assetID string, snippet string) error {
	assetID = strings.TrimSpace(assetID)
	if assetID == "" {
		return fmt.Errorf("asset_id is required")
	}
	trimmed := strings.TrimSpace(snippet)
	runes := []rune(trimmed)
	if len(runes) > 400 {
		trimmed = string(runes[:400])
	}
	res, err := db.sql.Exec(`UPDATE assets SET ocr_text = ? WHERE id = ?`, trimmed, assetID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return fmt.Errorf("asset not found: %s", assetID)
	}
	return nil
}

// GetTagsForAssets loads tags for many asset IDs in batched IN (...) queries (zero N+1).
func (db *DB) GetTagsForAssets(assetIDs []string) (map[string][]string, error) {
	out := make(map[string][]string, len(assetIDs))
	if len(assetIDs) == 0 {
		return out, nil
	}

	// Deduplicate assetIDs and query in chunks of 500 to stay well under SQLite's bind limit.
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
			`SELECT asset_id, tag FROM asset_tags WHERE asset_id IN (`+placeholders+`) ORDER BY asset_id ASC, tag ASC`,
			args...,
		)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var aid, tag string
			if err := rows.Scan(&aid, &tag); err != nil {
				_ = rows.Close()
				return nil, err
			}
			out[aid] = append(out[aid], tag)
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = rows.Close()
	}
	return out, nil
}

// ListTagSummaries aggregates tags across active assets, choosing the most recent asset's canonical replica as cover.
func (db *DB) ListTagSummaries(excludeClutter bool) (tags []domain.TagSummary, totalTagged int, untaggedLocal int, err error) {
	excludeInt := 0
	if excludeClutter {
		excludeInt = 1
	}

	rows, err := db.sql.Query(`
		WITH ranked AS (
			SELECT
				t.tag,
				a.id AS asset_id,
				a.canonical_replica_id,
				COALESCE(r.uri, '') AS uri,
				COALESCE(r.original_name, '') AS original_name,
				a.media_type,
				COUNT(*) OVER (PARTITION BY t.tag) AS cnt,
				ROW_NUMBER() OVER (
					PARTITION BY t.tag
					ORDER BY COALESCE(a.capture_time, a.created_at) DESC, a.id DESC
				) AS rn
			FROM asset_tags t
			JOIN assets a ON a.id = t.asset_id
			LEFT JOIN replicas r ON r.id = a.canonical_replica_id AND r.status = 'active'
			WHERE EXISTS (SELECT 1 FROM replicas ra WHERE ra.asset_id = a.id AND ra.status = 'active')
			  AND (? = 0 OR a.category NOT IN ('screenshot', 'non_photo'))
		)
		SELECT tag, cnt, asset_id, canonical_replica_id, uri, original_name, media_type
		FROM ranked
		WHERE rn = 1
		ORDER BY cnt DESC, tag ASC
	`, excludeInt)
	if err != nil {
		return nil, 0, 0, err
	}
	defer rows.Close()

	tags = []domain.TagSummary{}
	for rows.Next() {
		var ts domain.TagSummary
		if err := rows.Scan(
			&ts.Tag, &ts.Count, &ts.CoverAssetID, &ts.CoverReplicaID,
			&ts.CoverURI, &ts.CoverName, &ts.CoverMediaType,
		); err != nil {
			return nil, 0, 0, err
		}
		ts.Group = TagGroupFor(ts.Tag)
		tags = append(tags, ts)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, 0, err
	}

	if err := db.sql.QueryRow(`
		SELECT COUNT(DISTINCT t.asset_id)
		FROM asset_tags t
		JOIN assets a ON a.id = t.asset_id
		WHERE EXISTS (SELECT 1 FROM replicas ra WHERE ra.asset_id = a.id AND ra.status = 'active')
		  AND (? = 0 OR a.category NOT IN ('screenshot', 'non_photo'))
	`, excludeInt).Scan(&totalTagged); err != nil {
		return nil, 0, 0, err
	}

	if err := db.sql.QueryRow(`
		SELECT COUNT(*)
		FROM assets a
		WHERE a.media_type IN ('photo', 'raw')
		  AND a.vision_indexed=0
		  AND COALESCE(a.ocr_text, '') = ''
		  AND EXISTS (
		      SELECT 1 FROM replicas r
		      WHERE r.asset_id = a.id AND r.status = 'active' AND r.uri != '' AND instr(r.uri, '://') = 0
		  )
		  AND NOT EXISTS (
		      SELECT 1 FROM asset_tags t
		      WHERE t.asset_id = a.id AND t.source = 'vision'
		  )
	`).Scan(&untaggedLocal); err != nil {
		return nil, 0, 0, err
	}

	return tags, totalTagged, untaggedLocal, nil
}

// Both the group overview and the asset pages must see exactly the same set of photos.
func assetFilter(opts AssetQuery) (string, []any, error) {
	var conds []string
	var args []any

	conds = append(conds, `EXISTS (SELECT 1 FROM replicas ra WHERE ra.asset_id = a.id AND ra.status = 'active')`)

	if opts.FamilyID != "" {
		conds = append(conds, "a.family_id = ?")
		args = append(args, opts.FamilyID)
	}
	if opts.CollapseLive {
		conds = append(conds, "a.id NOT IN (SELECT video_id FROM live_pairs)")
	}
	if mt := strings.TrimSpace(opts.MediaType); mt != "" {
		conds = append(conds, `a.media_type = ?`)
		args = append(args, mt)
	}
	if cat := strings.TrimSpace(opts.Category); cat != "" {
		conds = append(conds, `a.category = ?`)
		args = append(args, cat)
	}
	if opts.ExcludeClutter {
		conds = append(conds, `a.category NOT IN ('screenshot', 'non_photo')`)
	}
	if opts.OnlyClutter {
		conds = append(conds, `(a.category IN ('screenshot', 'non_photo') OR EXISTS (SELECT 1 FROM asset_tags t WHERE t.asset_id = a.id AND t.tag IN ('待清理', 'discard')))`)
	}
	if opts.ExcludeArchived {
		conds = append(conds, `NOT EXISTS (SELECT 1 FROM completed_archive_records ar WHERE ar.asset_id = a.id)`)
	}
	if opts.OnlyArchived {
		conds = append(conds, `EXISTS (SELECT 1 FROM completed_archive_records ar WHERE ar.asset_id = a.id)`)
	}
	if tag := strings.TrimSpace(opts.Tag); tag != "" {
		conds = append(conds, `EXISTS (SELECT 1 FROM asset_tags t WHERE t.asset_id = a.id AND t.tag = ?)`)
		args = append(args, tag)
	}
	if sid := strings.TrimSpace(opts.SourceID); catalogScope(sid) != "" || opts.MobileSourceIDs != nil {
		conds = append(conds, `a.id IN (SELECT asset_id FROM scope_replicas)`)
	} else if sid != "" {
		conds = append(conds, `(EXISTS (SELECT 1 FROM replicas rs WHERE rs.asset_id = a.id AND rs.status = 'active' AND rs.source_id = ?) OR EXISTS (SELECT 1 FROM asset_origins ao WHERE ao.asset_id = a.id AND ao.source_id = ?))`)
		args = append(args, sid, sid)
	}
	if q := strings.TrimSpace(opts.Query); q != "" {
		pat := "%" + strings.ToLower(q) + "%"
		conds = append(conds, `(
			LOWER(COALESCE(r.original_name, '')) LIKE ?
			OR LOWER(COALESCE(r.uri, '')) LIKE ?
			OR LOWER(COALESCE(a.capture_time, '')) LIKE ?
			OR LOWER(COALESCE(a.ocr_text, '')) LIKE ?
			OR LOWER(json_extract(a.photo_metadata, '$.local_time')) LIKE ?
			OR LOWER(json_extract(a.photo_metadata, '$.place')) LIKE ?
			OR LOWER(json_extract(a.photo_metadata, '$.camera')) LIKE ?
			OR LOWER(json_extract(a.photo_metadata, '$.lens')) LIKE ?
			OR EXISTS (SELECT 1 FROM asset_tags t WHERE t.asset_id = a.id AND LOWER(t.tag) LIKE ?)
			OR EXISTS (SELECT 1 FROM replicas rs JOIN sources ss ON ss.id = rs.source_id WHERE rs.asset_id = a.id AND rs.status = 'active' AND (LOWER(ss.name) LIKE ? OR LOWER(COALESCE(rs.origin_dir, '')) LIKE ?))
			OR EXISTS (SELECT 1 FROM asset_origins ao JOIN sources ss ON ss.id = ao.source_id WHERE ao.asset_id = a.id AND (LOWER(ss.name) LIKE ? OR LOWER(COALESCE(ao.origin_dir, '')) LIKE ?))
		)`)
		args = append(args, pat, pat, pat, pat, pat, pat, pat, pat, pat, pat, pat, pat, pat)
	}

	for name, value := range opts.Facets {
		expr, err := photoFacet(name)
		if err != nil {
			return "", nil, err
		}
		conds = append(conds, expr+" = ?")
		args = append(args, value)
	}
	return strings.Join(conds, " AND "), args, nil
}

const assetFrom = ` FROM assets a LEFT JOIN replicas r ON r.id = a.canonical_replica_id AND r.asset_id=a.id AND r.status='active' WHERE `
const assetOrder = `COALESCE(a.capture_time, a.created_at) DESC, a.id DESC`

// CountAssets returns the total number of active assets matching opts (ignoring Limit and Offset).
func (db *DB) CountAssets(opts AssetQuery) (int, error) {
	where, args, err := assetFilter(opts)
	if err != nil {
		return 0, err
	}
	var total int
	cte, args := opts.galleryCTE(args, false)
	err = db.sql.QueryRow(cte+`SELECT COUNT(*)`+assetFrom+where, args...).Scan(&total)
	return total, err
}

// SearchAssets filters active assets before pagination and fetches tags and archive status in batches.
func (db *DB) SearchAssets(opts AssetQuery) ([]domain.Asset, error) {
	where, args, err := assetFilter(opts)
	if err != nil {
		return nil, err
	}
	limit := opts.Limit
	if limit <= 0 {
		limit = 200
	}
	args = append(args, limit, max(0, opts.Offset))
	metadata := "NULL"
	if opts.IncludeMetadata {
		metadata = "a.photo_metadata"
	}
	cte, args := opts.galleryCTE(args, false)
	liveID := "''"
	if opts.CollapseLive {
		liveID = `CASE WHEN a.pair_role IN ('primary','still_image') THEN COALESCE((SELECT video_id FROM live_pairs WHERE photo_id=a.id),'') ELSE '' END`
	}
	sqlQuery := cte + `
		SELECT a.id, a.family_id, a.owner_member_id, a.media_type, a.capture_time, a.date_source, a.date_reliable,
		       a.pair_group, a.pair_role, COALESCE(a.burst_id, ''), a.category, a.canonical_replica_id, a.primary_sha256,
		       COALESCE(r.original_name, ''), COALESCE(r.uri, ''), COALESCE(r.size_bytes, 0),
		       COALESCE(r.width, 0), COALESCE(r.height, 0), COALESCE(r.storage_class, ''), COALESCE(r.restore_status, ''),
		       COALESCE(a.ocr_text, ''), a.created_at, ` + metadata + ", " + liveID +
		assetFrom + where + ` ORDER BY ` + assetOrder + ` LIMIT ? OFFSET ?`

	rows, err := db.sql.Query(sqlQuery, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	assets := []domain.Asset{}
	assetIDs := []string{}
	for rows.Next() {
		var a domain.Asset
		var capStr, rawMetadata sql.NullString
		var relInt int
		var createdStr string
		if err := rows.Scan(
			&a.ID, &a.FamilyID, &a.OwnerMemberID, &a.MediaType, &capStr, &a.DateSource, &relInt,
			&a.PairGroup, &a.PairRole, &a.BurstID, &a.Category, &a.CanonicalReplicaID, &a.PrimarySHA256,
			&a.OriginalName, &a.CanonicalURI, &a.SizeBytes, &a.Width, &a.Height, &a.StorageClass, &a.RestoreStatus,
			&a.OCRSnippet, &createdStr, &rawMetadata, &a.LiveVideoID,
		); err != nil {
			return nil, err
		}
		if a.LiveVideoID != "" && a.PairRole == "still_image" {
			a.PairGroup, a.PairRole = "lp_"+a.ID, "primary"
		}
		if rawMetadata.Valid && rawMetadata.String != "{}" {
			if err := json.Unmarshal([]byte(rawMetadata.String), &a.Metadata); err != nil {
				return nil, fmt.Errorf("decode photo metadata: %w", err)
			}
		}
		a.DateReliable = relInt == 1
		if capStr.Valid && capStr.String != "" {
			t, _ := time.Parse(time.RFC3339, capStr.String)
			a.CaptureTime = &t
		}
		if strings.HasPrefix(a.CanonicalURI, "s3://") && a.PrimarySHA256 != "" {
			a.PreviewCached = media.HasCachedCloudPreview(a.PrimarySHA256)
		}
		a.CreatedAt, _ = time.Parse(time.RFC3339, createdStr)
		assets = append(assets, a)
		assetIDs = append(assetIDs, a.ID)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	if len(assetIDs) > 0 {
		tagsMap, err := db.GetTagsForAssets(assetIDs)
		if err != nil {
			return nil, err
		}
		archivedMap, err := db.GetArchivedInfoForAssets(assetIDs)
		if err != nil {
			return nil, err
		}
		copies := make(map[string][]domain.CopySite)
		provMap, err := db.getProvenanceForAssets(assetIDs, copies)
		if err != nil {
			return nil, err
		}
		for i := range assets {
			assets[i].CopyLocations = copies[assets[i].ID]
			if tags := tagsMap[assets[i].ID]; len(tags) > 0 {
				assets[i].Tags = tags
			}
			if rec, ok := archivedMap[assets[i].ID]; ok {
				assets[i].Archived = true
				archivedAt := rec.ArchivedAt
				assets[i].ArchivedAt = &archivedAt
				if rec.DestAbsPath != "" {
					assets[i].ArchivedPath = rec.DestAbsPath
				} else {
					assets[i].ArchivedPath = rec.DestRelPath
				}
			}
			if origins := provMap[assets[i].ID]; len(origins) > 0 {
				assets[i].Origins = origins
				assets[i].SourceID = origins[0].SourceID
				assets[i].SourceName = origins[0].SourceName
				assets[i].SourceKind = origins[0].SourceKind
				assets[i].OriginDir = origins[0].OriginDir
			}
		}
	}
	return assets, nil
}

// ListLocalPhotosForVision returns local photo/raw assets with active non-"://" replicas ordered newest-first,
// skipping successful analyses (even with no recognized tags) unless reprocess is true.
func (db *DB) ListLocalPhotosForVision(limit int, reprocess bool) ([]VisionInputItem, error) {
	if limit <= 0 {
		limit = 300
	}
	reprocessInt := 0
	if reprocess {
		reprocessInt = 1
	}

	rows, err := db.sql.Query(`
		SELECT a.id,
		       COALESCE(
		           CASE WHEN cr.status = 'active' AND cr.uri != '' AND instr(cr.uri, '://') = 0 THEN cr.uri END,
		           (
		               SELECT r.uri FROM replicas r
		               WHERE r.asset_id = a.id AND r.status = 'active' AND r.uri != '' AND instr(r.uri, '://') = 0
		               ORDER BY r.quality_score DESC, r.size_bytes DESC
		               LIMIT 1
		           )
		       ) AS local_uri, a.category, COALESCE(json_extract(a.photo_metadata, '$.camera'), '') <> ''
		FROM assets a
		LEFT JOIN replicas cr ON cr.id = a.canonical_replica_id
		WHERE a.media_type IN ('photo', 'raw')
		  AND EXISTS (
		      SELECT 1 FROM replicas r
		      WHERE r.asset_id = a.id AND r.status = 'active' AND r.uri != '' AND instr(r.uri, '://') = 0
		  )
		  AND (? = 1 OR (
		      a.vision_indexed=0 AND
		      COALESCE(a.ocr_text, '') = ''
		      AND NOT EXISTS (SELECT 1 FROM asset_tags t WHERE t.asset_id = a.id AND t.source = 'vision')
		  ))
		ORDER BY COALESCE(a.capture_time, a.created_at) DESC
		LIMIT ?
	`, reprocessInt, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := []VisionInputItem{}
	for rows.Next() {
		var it VisionInputItem
		if err := rows.Scan(&it.AssetID, &it.Path, &it.Category, &it.Camera); err != nil {
			return nil, err
		}
		if it.Path != "" {
			items = append(items, it)
		}
	}
	return items, rows.Err()
}

// MarkVisionIndexed is called only on successful background analyses. A
// preview, skipped file or failed helper must not advance the queue.
func (db *DB) MarkVisionIndexed(assetID string) error {
	_, err := db.sql.Exec("UPDATE assets SET vision_indexed=1 WHERE id=?", assetID)
	return err
}

type ruleTagCandidate struct {
	id        string
	mediaType domain.MediaType
	category  domain.AssetCategory
	name      string
	uri       string
}

// IndexRuleTags runs the cross-platform rule tagger across all active assets in a single batch transaction.
func (db *DB) IndexRuleTags() (scanned int, tagged int, err error) {
	rows, err := db.sql.Query(`
		SELECT a.id, a.media_type, a.category, COALESCE(r.original_name, ''), COALESCE(r.uri, '')
		FROM assets a
		LEFT JOIN replicas r ON r.id = a.canonical_replica_id
		WHERE EXISTS (SELECT 1 FROM replicas ra WHERE ra.asset_id = a.id AND ra.status = 'active')
	`)
	if err != nil {
		return 0, 0, err
	}
	var cands []ruleTagCandidate
	for rows.Next() {
		var c ruleTagCandidate
		if err := rows.Scan(&c.id, &c.mediaType, &c.category, &c.name, &c.uri); err != nil {
			_ = rows.Close()
			return 0, 0, err
		}
		cands = append(cands, c)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return 0, 0, err
	}
	_ = rows.Close()

	scanned = len(cands)
	if scanned == 0 {
		return 0, 0, nil
	}

	now := time.Now().UTC().Format(time.RFC3339)
	err = db.WithBatchTx(func() error {
		for _, c := range cands {
			ruleTags := media.InferRuleTags(c.name, c.uri, c.mediaType, c.category)
			if len(ruleTags) == 0 {
				continue
			}
			tagged++
			for _, tag := range ruleTags {
				if _, execErr := db.sql.Exec(`
					INSERT OR IGNORE INTO asset_tags(asset_id, tag, source, confidence, created_at)
					VALUES(?, ?, 'rule', 0.9, ?)
				`, c.id, tag, now); execErr != nil {
					return execErr
				}
			}
		}
		return nil
	})
	return scanned, tagged, err
}
