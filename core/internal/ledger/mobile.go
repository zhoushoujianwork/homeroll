package ledger

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
)

// MobileDevice represents a paired mobile companion device stored in SQLite.
// Only the SHA-256 hash of its bearer token is persisted; the raw token is never stored.
type MobileDevice struct {
	ID            string `json:"id"`
	FamilyID      string `json:"family_id"`
	Name          string `json:"name"`
	DeviceModel   string `json:"device_model"`
	DeviceModelID string `json:"device_model_id"`
	OSVersion     string `json:"os_version"`
	Platform      string `json:"platform"`
	AppVersion    string `json:"app_version"`
	UploadedCount int    `json:"uploaded_count"`
	CreatedAt     string `json:"created_at"`
	LastSeenAt    string `json:"last_seen_at"`
	RevokedAt     string `json:"revoked_at,omitempty"`
	Revoked       bool   `json:"revoked"`
}

func hashMobileToken(rawToken string) string {
	sum := sha256.Sum256([]byte(rawToken))
	return hex.EncodeToString(sum[:])
}

// CreateMobileDevice registers a newly paired mobile device, storing only the SHA-256 hex digest of rawToken.
func (db *DB) CreateMobileDevice(name, deviceModel, deviceModelID, osVersion, platform, appVersion, rawToken string) (MobileDevice, error) {
	rawToken = strings.TrimSpace(rawToken)
	if rawToken == "" {
		return MobileDevice{}, fmt.Errorf("bearer token is required")
	}
	familyID, _, err := db.EnsureDefaultFamily()
	if err != nil {
		return MobileDevice{}, err
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = "Mobile Device"
	}
	deviceModel = strings.TrimSpace(deviceModel)
	deviceModelID = strings.TrimSpace(deviceModelID)
	osVersion = strings.TrimSpace(osVersion)
	platform = strings.ToLower(strings.TrimSpace(platform))
	if platform == "" {
		platform = "unknown"
	}
	appVersion = strings.TrimSpace(appVersion)

	now := time.Now().UTC().Format(time.RFC3339)
	dev := MobileDevice{
		ID:            newID("mob"),
		FamilyID:      familyID,
		Name:          name,
		DeviceModel:   deviceModel,
		DeviceModelID: deviceModelID,
		OSVersion:     osVersion,
		Platform:      platform,
		AppVersion:    appVersion,
		UploadedCount: 0,
		CreatedAt:     now,
		LastSeenAt:    now,
	}
	tokenHash := hashMobileToken(rawToken)
	_, err = db.sql.Exec(`
		INSERT INTO mobile_devices(
			id, family_id, name, device_model, device_model_id, os_version, platform, app_version, token_hash,
			uploaded_count, created_at, last_seen_at, revoked_at
		) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?, '')
	`, dev.ID, dev.FamilyID, dev.Name, dev.DeviceModel, dev.DeviceModelID, dev.OSVersion, dev.Platform, dev.AppVersion, tokenHash, dev.CreatedAt, dev.LastSeenAt)
	if err != nil {
		return MobileDevice{}, fmt.Errorf("insert mobile device: %w", err)
	}
	return dev, nil
}

// FormatMobileSourceName formats the display name for a mobile ingest source with clear
// device name + model provenance without duplicating the model if already in deviceName.
func FormatMobileSourceName(deviceName, deviceModel string) string {
	name := strings.TrimSpace(deviceName)
	if name == "" {
		name = "Mobile Device"
	}
	model := strings.TrimSpace(deviceModel)
	if model != "" && !strings.Contains(strings.ToLower(name), strings.ToLower(model)) {
		return fmt.Sprintf("手机直传 · %s (%s)", name, model)
	}
	return "手机直传 · " + name
}

func mobileSourceConfigJSON(dev MobileDevice) string {
	raw, err := json.Marshal(map[string]string{
		"mobile_device_id": dev.ID,
		"device_name":      dev.Name,
		"device_model":     dev.DeviceModel,
		"device_model_id":  dev.DeviceModelID,
		"os_version":       dev.OSVersion,
	})
	if err != nil {
		return "{}"
	}
	return string(raw)
}

// UpdateMobileDeviceInfo updates non-empty telemetry fields (including device name) for an
// already-paired device and propagates any name/model changes to its linked mobile source row.
func (db *DB) UpdateMobileDeviceInfo(id, deviceName, model, modelID, osVersion, appVersion string) (MobileDevice, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return MobileDevice{}, fmt.Errorf("device_id is required")
	}
	deviceName = strings.TrimSpace(deviceName)
	model = strings.TrimSpace(model)
	modelID = strings.TrimSpace(modelID)
	osVersion = strings.TrimSpace(osVersion)
	appVersion = strings.TrimSpace(appVersion)

	if deviceName != "" || model != "" || modelID != "" || osVersion != "" || appVersion != "" {
		now := time.Now().UTC().Format(time.RFC3339)
		res, err := db.sql.Exec(`
			UPDATE mobile_devices
			SET name = CASE WHEN ? <> '' THEN ? ELSE name END,
			    device_model = CASE WHEN ? <> '' THEN ? ELSE device_model END,
			    device_model_id = CASE WHEN ? <> '' THEN ? ELSE device_model_id END,
			    os_version = CASE WHEN ? <> '' THEN ? ELSE os_version END,
			    app_version = CASE WHEN ? <> '' THEN ? ELSE app_version END,
			    last_seen_at = ?
			WHERE id = ?
		`, deviceName, deviceName, model, model, modelID, modelID, osVersion, osVersion, appVersion, appVersion, now, id)
		if err != nil {
			return MobileDevice{}, err
		}
		n, _ := res.RowsAffected()
		if n == 0 {
			return MobileDevice{}, fmt.Errorf("mobile device not found: %s", id)
		}
	}

	dev, err := db.GetMobileDeviceByID(id)
	if err != nil {
		return MobileDevice{}, err
	}

	// Keep any linked mobile source's display name and provenance metadata in sync.
	sourceName := FormatMobileSourceName(dev.Name, dev.DeviceModel)
	cfgJSON := mobileSourceConfigJSON(dev)
	_, _ = db.sql.Exec(`
		UPDATE sources
		SET name = ?, config_json = ?
		WHERE kind = ? AND json_extract(config_json, '$.mobile_device_id') = ?
	`, sourceName, cfgJSON, string(domain.SourceLocal), dev.ID)

	return dev, nil
}

// GetMobileDeviceByID fetches a paired mobile device by ID.
func (db *DB) GetMobileDeviceByID(id string) (MobileDevice, error) {
	var dev MobileDevice
	err := db.sql.QueryRow(`
		SELECT id, family_id, name, device_model, device_model_id, os_version, platform, app_version, uploaded_count, created_at, last_seen_at, revoked_at
		FROM mobile_devices
		WHERE id = ?
	`, strings.TrimSpace(id)).Scan(
		&dev.ID, &dev.FamilyID, &dev.Name, &dev.DeviceModel, &dev.DeviceModelID, &dev.OSVersion,
		&dev.Platform, &dev.AppVersion, &dev.UploadedCount, &dev.CreatedAt, &dev.LastSeenAt, &dev.RevokedAt,
	)
	if err != nil {
		return MobileDevice{}, err
	}
	dev.Revoked = dev.RevokedAt != ""
	return dev, nil
}

// UpsertMobileDeviceSource finds or creates the local source row for a paired mobile device,
// keying first by mobile_device_id in config_json so device renames keep existing replicas linked
// and always update source display name + device provenance metadata.
func (db *DB) UpsertMobileDeviceSource(dev MobileDevice, fallbackLocation string, priority int) (domain.Source, error) {
	familyID, memberID, err := db.EnsureDefaultFamily()
	if err != nil {
		return domain.Source{}, err
	}
	sourceName := FormatMobileSourceName(dev.Name, dev.DeviceModel)
	cfgJSON := mobileSourceConfigJSON(dev)

	var existing domain.Source
	var readOnlyInt int
	var createdStr string
	var lastScan sql.NullString

	scanSource := func(row *sql.Row) error {
		err := row.Scan(
			&existing.ID, &existing.FamilyID, &existing.MemberID, &existing.Name,
			&existing.Kind, &existing.Location, &existing.Priority, &readOnlyInt,
			&existing.ConfigJSON, &lastScan, &createdStr,
		)
		if err != nil {
			return err
		}
		existing.ReadOnly = readOnlyInt == 1
		existing.CreatedAt, _ = time.Parse(time.RFC3339, createdStr)
		if lastScan.Valid && lastScan.String != "" {
			t, _ := time.Parse(time.RFC3339, lastScan.String)
			existing.LastScanAt = &t
		}
		return nil
	}

	// 1. Prefer existing source already linked to this mobile_device_id.
	err = scanSource(db.sql.QueryRow(`
		SELECT id, family_id, member_id, name, kind, location, priority, read_only, config_json, last_scan_at, created_at
		FROM sources
		WHERE family_id = ? AND kind = ? AND json_extract(config_json, '$.mobile_device_id') = ?
		ORDER BY created_at ASC
		LIMIT 1
	`, familyID, string(domain.SourceLocal), dev.ID))
	if err == sql.ErrNoRows {
		// 2. Fallback to existing source at the same folder location (upgrades legacy mobile sources).
		err = scanSource(db.sql.QueryRow(`
			SELECT id, family_id, member_id, name, kind, location, priority, read_only, config_json, last_scan_at, created_at
			FROM sources
			WHERE family_id = ? AND kind = ? AND location = ?
		`, familyID, string(domain.SourceLocal), fallbackLocation))
	}
	if err == nil {
		if existing.Name != sourceName || existing.ConfigJSON != cfgJSON {
			if _, updErr := db.sql.Exec(`UPDATE sources SET name = ?, config_json = ? WHERE id = ?`, sourceName, cfgJSON, existing.ID); updErr != nil {
				return domain.Source{}, updErr
			}
			existing.Name = sourceName
			existing.ConfigJSON = cfgJSON
		}
		return existing, nil
	}
	if err != sql.ErrNoRows {
		return domain.Source{}, err
	}

	now := time.Now().UTC()
	src := domain.Source{
		ID:         newID("src"),
		FamilyID:   familyID,
		MemberID:   memberID,
		Name:       sourceName,
		Kind:       domain.SourceLocal,
		Location:   fallbackLocation,
		Priority:   priority,
		ReadOnly:   true,
		ConfigJSON: cfgJSON,
		CreatedAt:  now,
	}
	_, err = db.sql.Exec(`
		INSERT INTO sources(id, family_id, member_id, name, kind, location, priority, read_only, config_json, created_at)
		VALUES(?, ?, ?, ?, ?, ?, ?, 1, ?, ?)
	`, src.ID, src.FamilyID, src.MemberID, src.Name, string(src.Kind), src.Location, src.Priority, src.ConfigJSON, now.Format(time.RFC3339))
	return src, err
}

// AuthenticateMobileToken validates a raw bearer token against its stored SHA-256 digest.
// Revoked devices are rejected. Valid calls refresh last_seen_at.
func (db *DB) AuthenticateMobileToken(rawToken string) (MobileDevice, bool, error) {
	rawToken = strings.TrimSpace(rawToken)
	if rawToken == "" {
		return MobileDevice{}, false, nil
	}
	tokenHash := hashMobileToken(rawToken)

	var dev MobileDevice
	err := db.sql.QueryRow(`
		SELECT id, family_id, name, device_model, device_model_id, os_version, platform, app_version, uploaded_count, created_at, last_seen_at, revoked_at
		FROM mobile_devices
		WHERE token_hash = ?
	`, tokenHash).Scan(
		&dev.ID, &dev.FamilyID, &dev.Name, &dev.DeviceModel, &dev.DeviceModelID, &dev.OSVersion,
		&dev.Platform, &dev.AppVersion, &dev.UploadedCount, &dev.CreatedAt, &dev.LastSeenAt, &dev.RevokedAt,
	)
	if err == sql.ErrNoRows {
		return MobileDevice{}, false, nil
	}
	if err != nil {
		return MobileDevice{}, false, err
	}
	if dev.RevokedAt != "" {
		return MobileDevice{}, false, nil
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, _ = db.sql.Exec(`UPDATE mobile_devices SET last_seen_at = ? WHERE id = ?`, now, dev.ID)
	dev.LastSeenAt = now
	return dev, true, nil
}

// ListMobileDevices returns all paired mobile devices, active devices first.
func (db *DB) ListMobileDevices() ([]MobileDevice, error) {
	rows, err := db.sql.Query(`
		SELECT id, family_id, name, device_model, device_model_id, os_version, platform, app_version, uploaded_count, created_at, last_seen_at, revoked_at
		FROM mobile_devices
		ORDER BY (revoked_at = '') DESC, created_at DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]MobileDevice, 0)
	for rows.Next() {
		var dev MobileDevice
		if err := rows.Scan(
			&dev.ID, &dev.FamilyID, &dev.Name, &dev.DeviceModel, &dev.DeviceModelID, &dev.OSVersion,
			&dev.Platform, &dev.AppVersion, &dev.UploadedCount, &dev.CreatedAt, &dev.LastSeenAt, &dev.RevokedAt,
		); err != nil {
			return nil, err
		}
		dev.Revoked = dev.RevokedAt != ""
		out = append(out, dev)
	}
	return out, rows.Err()
}

// CountActiveMobileDevices returns the number of non-revoked mobile devices.
func (db *DB) CountActiveMobileDevices() (int, error) {
	var n int
	err := db.sql.QueryRow(`SELECT COUNT(*) FROM mobile_devices WHERE revoked_at = ''`).Scan(&n)
	return n, err
}

// RevokeMobileDevice marks a paired mobile device as revoked so its token is immediately rejected.
func (db *DB) RevokeMobileDevice(id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return fmt.Errorf("device_id is required")
	}
	now := time.Now().UTC().Format(time.RFC3339)
	res, err := db.sql.Exec(`
		UPDATE mobile_devices
		SET revoked_at = CASE WHEN revoked_at = '' THEN ? ELSE revoked_at END
		WHERE id = ?
	`, now, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return fmt.Errorf("mobile device not found: %s", id)
	}
	return nil
}

// TouchMobileDeviceUpload increments uploaded_count by delta and updates last_seen_at.
func (db *DB) TouchMobileDeviceUpload(id string, delta int) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return fmt.Errorf("device_id is required")
	}
	now := time.Now().UTC().Format(time.RFC3339)
	res, err := db.sql.Exec(`
		UPDATE mobile_devices
		SET uploaded_count = uploaded_count + ?, last_seen_at = ?
		WHERE id = ?
	`, delta, now, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return fmt.Errorf("mobile device not found: %s", id)
	}
	return nil
}

// ListActiveAssetSHA256s returns sorted distinct SHA-256 digests of all active assets in the family ledger.
func (db *DB) ListActiveAssetSHA256s() ([]string, error) {
	rows, err := db.sql.Query(`
		SELECT DISTINCT LOWER(a.primary_sha256)
		FROM assets a
		WHERE a.primary_sha256 <> ''
		  AND EXISTS (SELECT 1 FROM replicas r WHERE r.asset_id = a.id AND r.status = 'active')
		ORDER BY LOWER(a.primary_sha256) ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]string, 0)
	for rows.Next() {
		var sha string
		if err := rows.Scan(&sha); err != nil {
			return nil, err
		}
		if sha != "" {
			out = append(out, sha)
		}
	}
	return out, rows.Err()
}

// FindAssetBySHA256 looks up an active family asset matching the given SHA-256 digest.
func (db *DB) FindAssetBySHA256(sha string) (string, bool, error) {
	sha = strings.ToLower(strings.TrimSpace(sha))
	if sha == "" {
		return "", false, nil
	}
	var assetID string
	err := db.sql.QueryRow(`
		SELECT a.id
		FROM assets a
		WHERE LOWER(a.primary_sha256) = ?
		  AND EXISTS (SELECT 1 FROM replicas r WHERE r.asset_id = a.id AND r.status = 'active')
		LIMIT 1
	`, sha).Scan(&assetID)
	if err == sql.ErrNoRows {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return assetID, true, nil
}

// DefaultFamilyInfo returns the default family's ID and display name.
func (db *DB) DefaultFamilyInfo() (id, name string, err error) {
	familyID, _, err := db.EnsureDefaultFamily()
	if err != nil {
		return "", "", err
	}
	err = db.sql.QueryRow(`SELECT id, name FROM families WHERE id = ?`, familyID).Scan(&id, &name)
	return id, name, err
}

// GetSourceNamesForAssets returns a map of asset_id -> canonical source display name for the given asset IDs.
func (db *DB) GetSourceNamesForAssets(assetIDs []string) (map[string]string, error) {
	out := make(map[string]string, len(assetIDs))
	if len(assetIDs) == 0 {
		return out, nil
	}
	placeholders := make([]string, len(assetIDs))
	args := make([]any, len(assetIDs))
	for i, id := range assetIDs {
		placeholders[i] = "?"
		args[i] = id
	}
	query := `
		SELECT a.id, COALESCE(s.name, '')
		FROM assets a
		LEFT JOIN replicas r ON r.id = a.canonical_replica_id AND r.asset_id = a.id AND r.status = 'active'
		LEFT JOIN sources s ON s.id = r.source_id
		WHERE a.id IN (` + strings.Join(placeholders, ",") + `)
	`
	rows, err := db.sql.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var assetID, sourceName string
		if err := rows.Scan(&assetID, &sourceName); err != nil {
			return nil, err
		}
		if sourceName != "" {
			out[assetID] = sourceName
		}
	}
	return out, rows.Err()
}

// ResolveLocalReplicaForAsset returns the best active local (non-"://") replica for an asset.
func (db *DB) ResolveLocalReplicaForAsset(assetID string) (domain.Replica, error) {
	assetID = strings.TrimSpace(assetID)
	if assetID == "" {
		return domain.Replica{}, sql.ErrNoRows
	}
	var rep domain.Replica
	var discStr string
	err := db.sql.QueryRow(`
		SELECT r.id, r.asset_id, r.source_id, r.uri, r.original_name, r.size_bytes,
		       r.sha256, r.perceptual_hash, r.width, r.height, r.quality_score, r.status, r.discovered_at
		FROM replicas r
		JOIN assets a ON a.id = r.asset_id
		WHERE r.asset_id = ?
		  AND r.status = 'active'
		  AND r.uri <> ''
		  AND instr(r.uri, '://') = 0
		ORDER BY (r.id = a.canonical_replica_id) DESC, r.quality_score DESC, r.size_bytes DESC, r.discovered_at ASC
		LIMIT 1
	`, assetID).Scan(
		&rep.ID, &rep.AssetID, &rep.SourceID, &rep.URI, &rep.OriginalName, &rep.SizeBytes,
		&rep.SHA256, &rep.PerceptualHash, &rep.Width, &rep.Height, &rep.QualityScore, &rep.Status, &discStr,
	)
	if err == nil {
		rep.DiscoveredAt, _ = time.Parse(time.RFC3339, discStr)
	}
	return rep, err
}
