package ledger

import (
	"encoding/json"
	"fmt"
	"path"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
)

const maxOriginDirBytes = 512

// NormalizeOriginDir cleans an arbitrary relative folder/album path into a safe,
// forward-slash-delimited path without leading/trailing slashes or traversal segments.
func NormalizeOriginDir(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	s = strings.ReplaceAll(s, "\\", "/")
	s = strings.Trim(s, "/")
	if s == "" {
		return ""
	}
	parts := strings.Split(s, "/")
	clean := make([]string, 0, len(parts))
	for _, seg := range parts {
		seg = strings.TrimSpace(seg)
		if seg == "" || seg == "." || seg == ".." {
			continue
		}
		clean = append(clean, seg)
	}
	if len(clean) == 0 {
		return ""
	}
	joined := strings.Join(clean, "/")
	if len(joined) <= maxOriginDirBytes {
		return joined
	}
	var b strings.Builder
	b.Grow(maxOriginDirBytes)
	for _, r := range joined {
		rl := utf8.RuneLen(r)
		if rl < 0 {
			continue
		}
		if b.Len()+rl > maxOriginDirBytes {
			break
		}
		b.WriteRune(r)
	}
	return strings.TrimRight(b.String(), "/")
}

// RecordAssetOrigin records persistent device/source provenance for an asset
// even when no new physical replica is created (e.g., cross-device SHA-256 duplicate hit).
func (db *DB) RecordAssetOrigin(assetID, sourceID, originDir, originName string) error {
	_, err := db.RecordAssetOriginChange(assetID, sourceID, originDir, originName)
	return err
}

// RecordAssetOriginChange reports an insert or filename update, so retries
// of an already recorded upload do not cause spurious library refreshes.
func (db *DB) RecordAssetOriginChange(assetID, sourceID, originDir, originName string) (bool, error) {
	assetID = strings.TrimSpace(assetID)
	sourceID = strings.TrimSpace(sourceID)
	if assetID == "" || sourceID == "" {
		return false, fmt.Errorf("asset_id and source_id are required")
	}
	normDir := NormalizeOriginDir(originDir)
	originName = strings.TrimSpace(originName)
	now := time.Now().UTC().Format(time.RFC3339)

	res, err := db.sql.Exec(`
		INSERT INTO asset_origins(id, asset_id, source_id, origin_dir, origin_name, discovered_at)
		VALUES(?, ?, ?, ?, ?, ?)
		ON CONFLICT(asset_id, source_id, origin_dir) DO UPDATE SET
			origin_name = excluded.origin_name
		WHERE excluded.origin_name <> '' AND excluded.origin_name IS NOT asset_origins.origin_name
	`, newID("org"), assetID, sourceID, normDir, originName, now)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

type sourceConfigMeta struct {
	MobileDeviceID string `json:"mobile_device_id"`
	DeviceName     string `json:"device_name"`
	DeviceModel    string `json:"device_model"`
}

func isLegacyMobileSource(sourceName, sourceLocation string) bool {
	if strings.HasPrefix(strings.TrimSpace(sourceName), "手机直传") {
		return true
	}
	sloc := "/" + filepath.ToSlash(strings.TrimSpace(sourceLocation)) + "/"
	return strings.Contains(sloc, "/RollMori Mobile Inbox/") || strings.Contains(sloc, "/HomeRoll Mobile Inbox/")
}

func parseSourceMobileMeta(configJSON string) (isMobile bool, deviceName string, deviceModel string) {
	trimmed := strings.TrimSpace(configJSON)
	if trimmed == "" || trimmed == "{}" {
		return false, "", ""
	}
	var cfg sourceConfigMeta
	if err := json.Unmarshal([]byte(trimmed), &cfg); err != nil {
		return false, "", ""
	}
	if strings.TrimSpace(cfg.MobileDeviceID) != "" {
		isMobile = true
	}
	return isMobile, strings.TrimSpace(cfg.DeviceName), strings.TrimSpace(cfg.DeviceModel)
}

func deriveFallbackOriginDir(kind domain.SourceKind, sourceLocation, replicaURI string, isMobile bool) string {
	// Never derive RollMori's synthetic YYYY-MM mobile inbox folder as the original device directory.
	if isMobile {
		return ""
	}
	sourceLocation = strings.TrimSpace(sourceLocation)
	replicaURI = strings.TrimSpace(replicaURI)
	if sourceLocation == "" || replicaURI == "" {
		return ""
	}

	switch kind {
	case domain.SourceLocal, domain.SourceYiKeImport, domain.SourceGooglePhotos:
		if strings.Contains(replicaURI, "://") || strings.Contains(sourceLocation, "://") {
			return ""
		}
		cleanRoot := filepath.Clean(sourceLocation)
		cleanParent := filepath.Dir(filepath.Clean(replicaURI))
		rel, err := filepath.Rel(cleanRoot, cleanParent)
		if err != nil {
			return ""
		}
		if rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || strings.HasPrefix(rel, "../") || filepath.IsAbs(rel) {
			return ""
		}
		return NormalizeOriginDir(rel)

	case domain.SourceS3OSS:
		if !strings.HasPrefix(replicaURI, "s3://") || !strings.HasPrefix(sourceLocation, "s3://") {
			return ""
		}
		locRest := strings.TrimPrefix(sourceLocation, "s3://")
		uriRest := strings.TrimPrefix(replicaURI, "s3://")
		locParts := strings.SplitN(locRest, "/", 2)
		uriParts := strings.SplitN(uriRest, "/", 2)
		if len(locParts) < 1 || len(uriParts) != 2 || locParts[0] == "" || locParts[0] != uriParts[0] {
			return ""
		}
		locPrefix := ""
		if len(locParts) == 2 {
			locPrefix = strings.Trim(locParts[1], "/")
		}
		objKey := strings.TrimPrefix(uriParts[1], "/")
		relKey := objKey
		if locPrefix != "" {
			if !strings.HasPrefix(objKey, locPrefix+"/") {
				return ""
			}
			relKey = strings.TrimPrefix(objKey, locPrefix+"/")
		}
		dir := path.Dir(relKey)
		if dir == "." || dir == "/" {
			return ""
		}
		return NormalizeOriginDir(dir)

	default:
		return ""
	}
}

// GetProvenanceForAssets resolves source & original-directory provenance for a batch of asset IDs
// from both active replicas and persistent asset_origins records, deduplicating per (source_id, origin_dir)
// and placing the canonical source first.
func (db *DB) GetProvenanceForAssets(assetIDs []string) (map[string][]domain.AssetOrigin, error) {
	return db.getProvenanceForAssets(assetIDs, nil)
}

// A historical origin identifies where a file came from, not where it still
// exists. Collect exact copies while reading the active rows, before merging
// origins; use URIs only inside this batch, not as presentation fields.
func (db *DB) getProvenanceForAssets(assetIDs []string, copies map[string][]domain.CopySite) (map[string][]domain.AssetOrigin, error) {
	out := make(map[string][]domain.AssetOrigin, len(assetIDs))
	if len(assetIDs) == 0 {
		return out, nil
	}

	unique := make([]string, 0, len(assetIDs))
	seenIDs := make(map[string]struct{}, len(assetIDs))
	for _, id := range assetIDs {
		if id == "" {
			continue
		}
		if _, ok := seenIDs[id]; ok {
			continue
		}
		seenIDs[id] = struct{}{}
		unique = append(unique, id)
	}
	if len(unique) == 0 {
		return out, nil
	}

	rawByAsset := make(map[string][]domain.AssetOrigin, len(unique))
	canonicalSource := make(map[string]string, len(unique))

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

		type siteKey struct{ assetID, uri string }
		seenSites := make(map[siteKey]struct{})
		addSite := func(aid, uri string, site domain.CopySite) {
			key := siteKey{aid, uri}
			if _, seen := seenSites[key]; seen || uri == "" {
				return
			}
			seenSites[key] = struct{}{}
			copies[aid] = append(copies[aid], site)
		}

		// 1. Active replicas (canonical replica first).
		repRows, err := db.sql.Query(`
			SELECT r.asset_id, r.source_id, s.name, s.kind, s.location, s.config_json,
			       COALESCE(r.origin_dir, ''), r.uri, r.original_name, (r.sha256<>'' AND r.sha256=a.primary_sha256)
			FROM replicas r
			JOIN assets a ON a.id = r.asset_id
			JOIN sources s ON s.id = r.source_id
			WHERE r.asset_id IN (`+placeholders+`) AND r.status = 'active'
			ORDER BY r.asset_id ASC, (r.id = a.canonical_replica_id) DESC, r.quality_score DESC, r.discovered_at ASC, r.rowid ASC
		`, args...)
		if err != nil {
			return nil, err
		}
		for repRows.Next() {
			var aid, sid, sname, skind, sloc, cfgJSON, originDir, uri, origName string
			var exact bool
			if err := repRows.Scan(&aid, &sid, &sname, &skind, &sloc, &cfgJSON, &originDir, &uri, &origName, &exact); err != nil {
				_ = repRows.Close()
				return nil, err
			}
			isMobile, devName, devModel := parseSourceMobileMeta(cfgJSON)
			if !isMobile && isLegacyMobileSource(sname, sloc) {
				isMobile = true
			}
			kind := domain.SourceKind(skind)
			if copies != nil && exact {
				addSite(aid, uri, domain.CopySite{SourceKind: kind, SourceName: sname, IsMobile: isMobile})
			}
			normDir := NormalizeOriginDir(originDir)
			if normDir == "" && !isMobile {
				normDir = deriveFallbackOriginDir(kind, sloc, uri, isMobile)
			}
			if _, ok := canonicalSource[aid]; !ok {
				canonicalSource[aid] = sid
			}
			rawByAsset[aid] = append(rawByAsset[aid], domain.AssetOrigin{
				SourceID:    sid,
				SourceName:  sname,
				SourceKind:  kind,
				DeviceName:  devName,
				DeviceModel: devModel,
				OriginDir:   normDir,
				OriginName:  origName,
				IsMobile:    isMobile,
			})
		}
		if err := repRows.Err(); err != nil {
			_ = repRows.Close()
			return nil, err
		}
		_ = repRows.Close()

		if copies != nil {
			// Include individual archives even when a dual backup is incomplete.
			// A bucket object can be both an input replica and an archive record.
			rows, err := db.sql.Query(`
				SELECT ar.asset_id, ar.dest_abs_path, ar.target_kind
				FROM archived_records ar JOIN assets a ON a.id=ar.asset_id
				WHERE ar.asset_id IN (`+placeholders+`) AND ar.compressed=0
				  AND ar.primary_sha256<>'' AND ar.primary_sha256=a.primary_sha256
				  AND NOT EXISTS (SELECT 1 FROM replicas r WHERE r.asset_id=ar.asset_id AND r.uri=ar.dest_abs_path)
				ORDER BY ar.asset_id, ar.archived_at DESC, ar.rowid DESC`, args...)
			if err != nil {
				return nil, err
			}
			for rows.Next() {
				var aid, uri string
				var kind domain.SourceKind
				if err := rows.Scan(&aid, &uri, &kind); err != nil {
					rows.Close()
					return nil, err
				}
				addSite(aid, uri, domain.CopySite{SourceKind: kind, Archive: true})
			}
			if err := rows.Err(); err != nil {
				rows.Close()
				return nil, err
			}
			rows.Close()
			for _, aid := range chunk {
				if len(copies[aid]) < 2 {
					delete(copies, aid)
				}
			}
		}

		// 2. Persistent asset_origins records.
		origRows, err := db.sql.Query(`
			SELECT ao.asset_id, ao.source_id, s.name, s.kind, s.location, s.config_json,
			       COALESCE(ao.origin_dir, ''), COALESCE(ao.origin_name, '')
			FROM asset_origins ao
			JOIN sources s ON s.id = ao.source_id
			WHERE ao.asset_id IN (`+placeholders+`)
			ORDER BY ao.asset_id ASC, ao.discovered_at ASC, ao.rowid ASC
		`, args...)
		if err != nil {
			return nil, err
		}
		for origRows.Next() {
			var aid, sid, sname, skind, sloc, cfgJSON, originDir, origName string
			if err := origRows.Scan(&aid, &sid, &sname, &skind, &sloc, &cfgJSON, &originDir, &origName); err != nil {
				_ = origRows.Close()
				return nil, err
			}
			isMobile, devName, devModel := parseSourceMobileMeta(cfgJSON)
			if !isMobile && isLegacyMobileSource(sname, sloc) {
				isMobile = true
			}
			rawByAsset[aid] = append(rawByAsset[aid], domain.AssetOrigin{
				SourceID:    sid,
				SourceName:  sname,
				SourceKind:  domain.SourceKind(skind),
				DeviceName:  devName,
				DeviceModel: devModel,
				OriginDir:   NormalizeOriginDir(originDir),
				OriginName:  origName,
				IsMobile:    isMobile,
			})
		}
		if err := origRows.Err(); err != nil {
			_ = origRows.Close()
			return nil, err
		}
		_ = origRows.Close()
	}

	type dedupKey struct {
		sourceID  string
		originDir string
	}
	for _, aid := range unique {
		raw := rawByAsset[aid]
		if len(raw) == 0 {
			continue
		}
		hasNonEmptyDir := make(map[string]bool, len(raw))
		for _, o := range raw {
			if o.OriginDir != "" {
				hasNonEmptyDir[o.SourceID] = true
			}
		}

		deduped := make([]domain.AssetOrigin, 0, len(raw))
		idxByKey := make(map[dedupKey]int, len(raw))
		for _, o := range raw {
			if o.OriginDir == "" && hasNonEmptyDir[o.SourceID] {
				continue
			}
			k := dedupKey{sourceID: o.SourceID, originDir: o.OriginDir}
			if idx, exists := idxByKey[k]; exists {
				if deduped[idx].OriginName == "" && o.OriginName != "" {
					deduped[idx].OriginName = o.OriginName
				}
				continue
			}
			idxByKey[k] = len(deduped)
			deduped = append(deduped, o)
		}

		// Ensure the canonical source appears first even if its empty-dir replica entry was superseded
		// by a richer origin_dir entry from asset_origins.
		if canonSID := canonicalSource[aid]; canonSID != "" && len(deduped) > 1 && deduped[0].SourceID != canonSID {
			for i := 1; i < len(deduped); i++ {
				if deduped[i].SourceID == canonSID {
					chosen := deduped[i]
					copy(deduped[1:i+1], deduped[0:i])
					deduped[0] = chosen
					break
				}
			}
		}

		if len(deduped) > 0 {
			out[aid] = deduped
		}
	}

	return out, nil
}
