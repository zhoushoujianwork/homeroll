package ledger

import (
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
)

var (
	ErrMobileDeviceActive   = errors.New("cannot remove an active mobile device; revoke it first")
	ErrMobileDeviceNotFound = errors.New("mobile device not found")
)

// MobileDevice represents a paired mobile companion device stored in SQLite.
// Only the SHA-256 hash of its bearer token is persisted; the raw token is never stored.
type MobileDevice struct {
	MemberID      string `json:"member_id,omitempty"`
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
	return db.CreateMemberMobileDevice("", name, deviceModel, deviceModelID, osVersion, platform, appVersion, rawToken)
}

// MobilePairingMemberExists limits new grants to the current local family.
func (db *DB) MobilePairingMemberExists(memberID string) (bool, error) {
	familyID, _, err := db.EnsureDefaultFamily()
	if err != nil {
		return false, err
	}
	var exists bool
	err = db.sql.QueryRow("SELECT EXISTS(SELECT 1 FROM members WHERE id=? AND family_id=?)", memberID, familyID).Scan(&exists)
	return exists, err
}

// MobileDeviceCanWrite resolves the current role at request and approval time.
// Empty IDs are legacy or generic invitations with the pre-existing permissions.
func (db *DB) MobileDeviceCanWrite(dev MobileDevice) bool {
	if dev.MemberID == "" {
		return true
	}
	var role string
	err := db.sql.QueryRow("SELECT role FROM members WHERE id=? AND family_id=?", dev.MemberID, dev.FamilyID).Scan(&role)
	return err == nil && (role == "member" || role == "owner")
}

func (db *DB) CreateMemberMobileDevice(memberID, name, deviceModel, deviceModelID, osVersion, platform, appVersion, rawToken string) (MobileDevice, error) {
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
		MemberID:      memberID,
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
	res, err := db.sql.Exec(`
		INSERT INTO mobile_devices(
			id, family_id, member_id, name, device_model, device_model_id, os_version, platform, app_version, token_hash,
			uploaded_count, created_at, last_seen_at, revoked_at
		) SELECT ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?, ''
		WHERE ? = '' OR EXISTS(SELECT 1 FROM members WHERE id=? AND family_id=?)
	`, dev.ID, dev.FamilyID, dev.MemberID, dev.Name, dev.DeviceModel, dev.DeviceModelID, dev.OSVersion, dev.Platform, dev.AppVersion, tokenHash, dev.CreatedAt, dev.LastSeenAt, memberID, memberID, familyID)
	if err != nil {
		return MobileDevice{}, fmt.Errorf("insert mobile device: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return MobileDevice{}, errors.New("pairing member unavailable")
	}
	return dev, nil
}

// RenewMobileDevice rotates an existing grant only when the phone proves it
// still holds the active token. A miss is a normal new-device enrollment.
// Check and rotate inside one transaction, including the original source,
// so a failed source update cannot strand the phone without a working token.
func (db *DB) RenewMobileDevice(profile MobileDevice, sessionID, mobilePubKey, proof, rawToken, fallbackLocation string) (MobileDevice, bool, error) {
	if len(proof) != sha256.Size*2 || proof != strings.ToLower(proof) {
		return MobileDevice{}, false, nil
	}
	signature, err := hex.DecodeString(proof)
	if err != nil {
		return MobileDevice{}, false, nil
	}
	if strings.TrimSpace(rawToken) == "" {
		return MobileDevice{}, false, errors.New("bearer token is required")
	}
	familyID, defaultMember, err := db.EnsureDefaultFamily()
	if err != nil {
		return MobileDevice{}, false, err
	}
	tx, err := db.sql.Begin()
	if err != nil {
		return MobileDevice{}, false, err
	}
	defer tx.Rollback()

	// Iterate family credentials locally instead of requiring a stable phone
	// identifier on the wire. Generic invitations preserve explicit roles.
	rows, err := tx.Query(`
		SELECT token_hash FROM mobile_devices d
		WHERE d.family_id=?1 AND d.revoked_at=''
		AND (d.member_id='' OR EXISTS (SELECT 1 FROM members WHERE id=d.member_id AND family_id=d.family_id))
		AND (?2='' OR d.member_id=?2 OR (d.member_id='' AND ?2=?3 AND EXISTS (
			SELECT 1 FROM members WHERE id=?3 AND family_id=d.family_id AND role='owner'
		)))`, familyID, profile.MemberID, defaultMember)
	if err != nil {
		return MobileDevice{}, false, err
	}
	defer rows.Close()
	message := []byte("homeroll-reinvite-v1\n" + sessionID + "\n" + mobilePubKey)
	var matched string
	for rows.Next() {
		var hash string
		if err := rows.Scan(&hash); err != nil {
			return MobileDevice{}, false, err
		}
		key, err := hex.DecodeString(hash)
		if err != nil || len(key) != sha256.Size {
			continue
		}
		mac := hmac.New(sha256.New, key)
		mac.Write(message)
		if hmac.Equal(signature, mac.Sum(nil)) {
			matched = hash
		}
	}
	if err := rows.Err(); err != nil || matched == "" {
		return MobileDevice{}, false, err
	}

	var dev MobileDevice
	err = tx.QueryRow(`
		UPDATE mobile_devices SET token_hash=?, last_seen_at=?,
			member_id=COALESCE(NULLIF(?, ''), member_id),
			name=COALESCE(NULLIF(?, ''), name),
			device_model=COALESCE(NULLIF(?, ''), device_model),
			device_model_id=COALESCE(NULLIF(?, ''), device_model_id),
			os_version=COALESCE(NULLIF(?, ''), os_version),
			app_version=COALESCE(NULLIF(?, ''), app_version)
		WHERE family_id=? AND token_hash=? AND revoked_at=''
		RETURNING id, family_id, member_id, name, device_model, device_model_id, os_version, platform, app_version, uploaded_count, created_at, last_seen_at
	`, hashMobileToken(rawToken), time.Now().UTC().Format(time.RFC3339), profile.MemberID,
		strings.TrimSpace(profile.Name), strings.TrimSpace(profile.DeviceModel), strings.TrimSpace(profile.DeviceModelID),
		strings.TrimSpace(profile.OSVersion), strings.TrimSpace(profile.AppVersion), familyID, matched,
	).Scan(&dev.ID, &dev.FamilyID, &dev.MemberID, &dev.Name, &dev.DeviceModel, &dev.DeviceModelID, &dev.OSVersion,
		&dev.Platform, &dev.AppVersion, &dev.UploadedCount, &dev.CreatedAt, &dev.LastSeenAt)
	if err != nil {
		return MobileDevice{}, false, err
	}
	memberID := dev.MemberID
	if memberID == "" {
		memberID = defaultMember
	}
	if _, err := upsertMobileDeviceSource(tx, familyID, memberID, dev, fallbackLocation, 65); err != nil {
		return MobileDevice{}, false, err
	}
	if err := tx.Commit(); err != nil {
		return MobileDevice{}, false, err
	}
	return dev, true, nil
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
		SELECT id, family_id, member_id, name, device_model, device_model_id, os_version, platform, app_version, uploaded_count, created_at, last_seen_at, revoked_at
		FROM mobile_devices
		WHERE id = ?
	`, strings.TrimSpace(id)).Scan(
		&dev.ID, &dev.FamilyID, &dev.MemberID, &dev.Name, &dev.DeviceModel, &dev.DeviceModelID, &dev.OSVersion,
		&dev.Platform, &dev.AppVersion, &dev.UploadedCount, &dev.CreatedAt, &dev.LastSeenAt, &dev.RevokedAt,
	)
	if err != nil {
		return MobileDevice{}, err
	}
	dev.Revoked = dev.RevokedAt != ""
	return dev, nil
}

// UpsertMobileAssetReplica attributes new assets to their trusted device source.
// Exact duplicates keep their original owner.
func (db *DB) UpsertMobileAssetReplica(src domain.Source, item IngestItem) (string, string, bool, error) {
	item.SourceID = src.ID
	return db.upsertAssetReplica(item, src.FamilyID, src.MemberID, nil)
}

// MobileDeviceSourceLocation returns the original folder even after a device rename.
func (db *DB) MobileDeviceSourceLocation(deviceID string) (string, error) {
	var location string
	err := db.sql.QueryRow(`
		SELECT location FROM sources
		WHERE kind = ? AND json_extract(config_json, '$.mobile_device_id') = ?
		ORDER BY created_at ASC LIMIT 1
	`, string(domain.SourceLocal), deviceID).Scan(&location)
	return location, err
}

// UpsertMobileDeviceSource finds or creates the local source row for a paired mobile device,
// keying first by mobile_device_id in config_json so device renames keep existing replicas linked
// and always update source display name + device provenance metadata.
func (db *DB) UpsertMobileDeviceSource(dev MobileDevice, fallbackLocation string, priority int) (domain.Source, error) {
	familyID, memberID, err := db.EnsureDefaultFamily()
	if err != nil {
		return domain.Source{}, err
	}
	if dev.MemberID != "" {
		memberID = dev.MemberID
	}
	// Reserve the folder in the same transaction as the device lookup so
	// simultaneous QR and discovery approvals cannot claim the same path.
	tx, err := db.sql.Begin()
	if err != nil {
		return domain.Source{}, err
	}
	defer tx.Rollback()
	src, err := upsertMobileDeviceSource(tx, familyID, memberID, dev, fallbackLocation, priority)
	if err != nil {
		return domain.Source{}, err
	}
	return src, tx.Commit()
}

func upsertMobileDeviceSource(tx *sql.Tx, familyID, memberID string, dev MobileDevice, fallbackLocation string, priority int) (domain.Source, error) {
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

	// Prefer existing source already linked to this mobile_device_id.
	err := scanSource(tx.QueryRow(`
		SELECT id, family_id, member_id, name, kind, location, priority, read_only, config_json, last_scan_at, created_at
		FROM sources
		WHERE family_id = ? AND kind = ? AND json_extract(config_json, '$.mobile_device_id') = ?
		ORDER BY created_at ASC
		LIMIT 1
	`, familyID, string(domain.SourceLocal), dev.ID))
	if err == nil {
		if existing.Name != sourceName || existing.ConfigJSON != cfgJSON {
			if _, updErr := tx.Exec(`UPDATE sources SET name = ?, config_json = ? WHERE id = ?`, sourceName, cfgJSON, existing.ID); updErr != nil {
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

	// Device names are not identities. In particular, iOS often reports just
	// "iPhone". Never adopt a folder belonging to another device or local source.
	location := fallbackLocation
	for n := 2; ; n++ {
		var used bool
		err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM sources WHERE kind = ? AND location = ? COLLATE NOCASE)`,
			string(domain.SourceLocal), location).Scan(&used)
		if err != nil {
			return domain.Source{}, err
		}
		if !used {
			break
		}
		location = fmt.Sprintf("%s (%d)", fallbackLocation, n)
	}

	now := time.Now().UTC()
	src := domain.Source{
		ID:         newID("src"),
		FamilyID:   familyID,
		MemberID:   memberID,
		Name:       sourceName,
		Kind:       domain.SourceLocal,
		Location:   location,
		Priority:   priority,
		ReadOnly:   true,
		ConfigJSON: cfgJSON,
		CreatedAt:  now,
	}
	_, err = tx.Exec(`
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
		SELECT id, family_id, member_id, name, device_model, device_model_id, os_version, platform, app_version, uploaded_count, created_at, last_seen_at, revoked_at
		FROM mobile_devices
		WHERE token_hash = ? AND (member_id = '' OR EXISTS (
			SELECT 1 FROM members m WHERE m.id=mobile_devices.member_id AND m.family_id=mobile_devices.family_id
		))
	`, tokenHash).Scan(
		&dev.ID, &dev.FamilyID, &dev.MemberID, &dev.Name, &dev.DeviceModel, &dev.DeviceModelID, &dev.OSVersion,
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
		SELECT id, family_id, member_id, name, device_model, device_model_id, os_version, platform, app_version, uploaded_count, created_at, last_seen_at, revoked_at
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
			&dev.ID, &dev.FamilyID, &dev.MemberID, &dev.Name, &dev.DeviceModel, &dev.DeviceModelID, &dev.OSVersion,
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

// DeleteRevokedMobileDevice permanently removes an already-revoked mobile device history record
// from mobile_devices without touching any ingested assets, replicas, or sources.
func (db *DB) DeleteRevokedMobileDevice(id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return fmt.Errorf("device_id is required")
	}
	var revokedAt string
	err := db.sql.QueryRow(`SELECT revoked_at FROM mobile_devices WHERE id = ?`, id).Scan(&revokedAt)
	if err == sql.ErrNoRows {
		return ErrMobileDeviceNotFound
	}
	if err != nil {
		return err
	}
	if revokedAt == "" {
		return ErrMobileDeviceActive
	}
	res, err := db.sql.Exec(`DELETE FROM mobile_devices WHERE id = ? AND revoked_at != ''`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrMobileDeviceNotFound
	}
	return nil
}

// DeleteAllRevokedMobileDevices removes all revoked mobile device history records
// while leaving active devices and all ingested assets, replicas, and sources untouched.
func (db *DB) DeleteAllRevokedMobileDevices() (int64, error) {
	res, err := db.sql.Exec(`DELETE FROM mobile_devices WHERE revoked_at != ''`)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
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

// MobileLocalCoverage returns nil for legacy routing. A configured local
// target with no indexed files returns a non-nil empty list.
func (db *DB) MobileLocalCoverage(cfg domain.ArchiveConfig) ([]string, error) {
	if !mobileNeedsLocal(cfg) {
		return nil, nil
	}
	return db.listMobileHashes("SELECT DISTINCT sha FROM (" + mobileLocalFiles + ") ORDER BY sha")
}

func mobileNeedsLocal(cfg domain.ArchiveConfig) bool {
	return cfg.Configured && (cfg.TargetKind == domain.SourceLocal || cfg.TargetKind == domain.ArchiveBoth)
}

// A device snapshot can claim a local source kind but use device:// URIs.
// Match the path-based rule used to resolve local copies. No disk probes or
// cloud reads are needed to build the index, including for offline archives.
const mobileLocalFiles = `
    SELECT asset_id, lower(sha256) AS sha FROM replicas
    WHERE status = 'active' AND sha256 <> '' AND uri <> '' AND instr(uri, '://') = 0
    UNION ALL
    SELECT asset_id, lower(primary_sha256) AS sha FROM archived_records
    WHERE target_kind = 'local' AND primary_sha256 <> ''
      AND dest_abs_path <> '' AND instr(dest_abs_path, '://') = 0
`

// FindMobileDuplicate applies the same coverage as the manifest even if a
// client retries after an interrupted upload or uses a stale manifest.
func (db *DB) FindMobileDuplicate(sha string) (string, bool, error) {
	cfg, err := db.readArchiveConfig(false)
	if err != nil {
		return "", false, err
	}
	if !mobileNeedsLocal(cfg) {
		return db.FindAssetBySHA256(sha)
	}
	var id string
	err = db.sql.QueryRow("SELECT asset_id FROM ("+mobileLocalFiles+") WHERE sha = ? LIMIT 1", strings.ToLower(sha)).Scan(&id)
	if err == sql.ErrNoRows {
		return "", false, nil
	}
	return id, err == nil, err
}

// ListActiveAssetSHA256s returns sorted distinct SHA-256 digests of all active assets
// and archived records in the family ledger so mobile clients never re-upload released staging files.
func (db *DB) ListActiveAssetSHA256s() ([]string, error) {
	return db.listMobileHashes(`
		SELECT sha FROM (
			SELECT LOWER(a.primary_sha256) AS sha
			FROM assets a
			WHERE a.primary_sha256 <> ''
			  AND EXISTS (SELECT 1 FROM replicas r WHERE r.asset_id = a.id AND r.status = 'active')
			UNION
			SELECT LOWER(primary_sha256) AS sha
			FROM archived_records
			WHERE primary_sha256 <> ''
		)
		ORDER BY sha ASC
	`)
}

func (db *DB) listMobileHashes(query string) ([]string, error) {
	rows, err := db.sql.Query(query)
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

// FindAssetBySHA256 looks up an active or archived family asset matching the given SHA-256 digest.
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
		err = db.sql.QueryRow(`
			SELECT asset_id
			FROM archived_records
			WHERE LOWER(primary_sha256) = ?
			ORDER BY archived_at DESC, rowid DESC
			LIMIT 1
		`, sha).Scan(&assetID)
		if err == sql.ErrNoRows {
			return "", false, nil
		}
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
// If no active local replica exists (e.g. after mobile inbox staging release), it falls back to
// the latest local archived_records entry whose file still exists as a regular file on disk.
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
		return rep, nil
	}
	if err != sql.ErrNoRows {
		return domain.Replica{}, err
	}

	var arcID, recAssetID, recReplicaID, recSHA, destAbsPath, archivedStr string
	var writtenBytes, sourceBytes int64
	err = db.sql.QueryRow(`
		SELECT id, asset_id, replica_id, primary_sha256, dest_abs_path, written_bytes, source_bytes, archived_at
		FROM archived_records
		WHERE asset_id = ?
		  AND target_kind = 'local'
		  AND dest_abs_path <> ''
		ORDER BY archived_at DESC, rowid DESC
		LIMIT 1
	`, assetID).Scan(&arcID, &recAssetID, &recReplicaID, &recSHA, &destAbsPath, &writtenBytes, &sourceBytes, &archivedStr)
	if err != nil {
		return domain.Replica{}, err
	}
	if strings.Contains(destAbsPath, "://") {
		return domain.Replica{}, sql.ErrNoRows
	}
	st, statErr := os.Stat(destAbsPath)
	if statErr != nil || !st.Mode().IsRegular() {
		return domain.Replica{}, sql.ErrNoRows
	}
	id := recReplicaID
	if id == "" {
		id = arcID
	}
	size := st.Size()
	if size <= 0 {
		if writtenBytes > 0 {
			size = writtenBytes
		} else {
			size = sourceBytes
		}
	}
	discoveredAt, _ := time.Parse(time.RFC3339, archivedStr)
	return domain.Replica{
		ID:           id,
		AssetID:      recAssetID,
		URI:          destAbsPath,
		OriginalName: filepath.Base(destAbsPath),
		SizeBytes:    size,
		SHA256:       recSHA,
		Status:       "archived",
		DiscoveredAt: discoveredAt,
	}, nil
}

func isLocalPathInsideDir(path, dir string) bool {
	path = strings.TrimSpace(path)
	dir = strings.TrimSpace(dir)
	if path == "" || dir == "" || strings.Contains(path, "://") || strings.Contains(dir, "://") {
		return false
	}
	check := func(p, d string) bool {
		cleanP := filepath.Clean(p)
		cleanD := filepath.Clean(d)
		if absP, err := filepath.Abs(cleanP); err == nil {
			cleanP = absP
		}
		if absD, err := filepath.Abs(cleanD); err == nil {
			cleanD = absD
		}
		rel, err := filepath.Rel(cleanD, cleanP)
		if err != nil {
			return false
		}
		if rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			return false
		}
		return true
	}
	if check(path, dir) {
		return true
	}
	realP, errP := filepath.EvalSymlinks(path)
	realD, errD := filepath.EvalSymlinks(dir)
	if errP == nil && errD == nil {
		return check(realP, realD)
	}
	return false
}

// ListActiveMobileInboxReplicas returns active local replicas belonging to paired mobile device sources
// (optionally filtered by deviceID) whose URI is a local path inside inboxDir.
func (db *DB) ListActiveMobileInboxReplicas(inboxDir, deviceID string) ([]domain.Replica, error) {
	inboxDir = strings.TrimSpace(inboxDir)
	deviceID = strings.TrimSpace(deviceID)
	if inboxDir == "" {
		return []domain.Replica{}, nil
	}

	rows, err := db.sql.Query(`
		SELECT r.id, r.asset_id, r.source_id, r.uri, r.original_name, r.size_bytes,
		       r.sha256, r.perceptual_hash, r.width, r.height, r.quality_score, r.status, r.discovered_at
		FROM replicas r
		JOIN sources s ON s.id = r.source_id
		WHERE r.status = 'active'
		  AND r.uri <> ''
		  AND instr(r.uri, '://') = 0
		  AND s.kind = ?
		  AND COALESCE(json_extract(s.config_json, '$.mobile_device_id'), '') <> ''
		  AND (? = '' OR json_extract(s.config_json, '$.mobile_device_id') = ?)
		ORDER BY r.discovered_at ASC, r.id ASC
	`, string(domain.SourceLocal), deviceID, deviceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]domain.Replica, 0)
	for rows.Next() {
		var rep domain.Replica
		var discStr string
		if err := rows.Scan(
			&rep.ID, &rep.AssetID, &rep.SourceID, &rep.URI, &rep.OriginalName, &rep.SizeBytes,
			&rep.SHA256, &rep.PerceptualHash, &rep.Width, &rep.Height, &rep.QualityScore, &rep.Status, &discStr,
		); err != nil {
			return nil, err
		}
		if !isLocalPathInsideDir(rep.URI, inboxDir) {
			continue
		}
		rep.DiscoveredAt, _ = time.Parse(time.RFC3339, discStr)
		out = append(out, rep)
	}
	return out, rows.Err()
}

// MobilePreviewCandidates returns active files, local archives (newest first),
// then remote identities for disk-cache lookup. Release the SQL cursor before
// touching removable disks or decoding media.
func (db *DB) MobilePreviewCandidates(assetID string) ([]domain.Replica, error) {
	rows, err := db.sql.Query(`
		SELECT uri, sha FROM (
		  SELECT r.uri AS uri, r.sha256 AS sha,
		         CASE WHEN instr(r.uri, '://') = 0 THEN 0 ELSE 2 END AS tier,
		         r.id = a.canonical_replica_id AS preferred, r.quality_score AS quality,
		         r.size_bytes AS size, NULL AS archived, r.discovered_at AS discovered
		  FROM replicas r JOIN assets a ON a.id = r.asset_id
		  WHERE r.asset_id = ? AND r.status = 'active' AND r.uri <> ''
		  UNION ALL
		  SELECT dest_abs_path, primary_sha256, 1, 0, 0, 0, archived_at, NULL
		  FROM archived_records WHERE asset_id = ? AND target_kind = 'local'
		    AND dest_abs_path <> '' AND instr(dest_abs_path, '://') = 0
		) ORDER BY tier, preferred DESC, quality DESC, size DESC, archived DESC, discovered
	`, assetID, assetID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Replica
	for rows.Next() {
		var rep domain.Replica
		if err := rows.Scan(&rep.URI, &rep.SHA256); err != nil {
			return nil, err
		}
		out = append(out, rep)
	}
	return out, rows.Err()
}
