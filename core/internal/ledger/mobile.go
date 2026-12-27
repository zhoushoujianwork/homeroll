package ledger

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
)

// MobileDevice represents a paired mobile companion device stored in SQLite.
// Only the SHA-256 hash of its bearer token is persisted; the raw token is never stored.
type MobileDevice struct {
	ID            string `json:"id"`
	FamilyID      string `json:"family_id"`
	Name          string `json:"name"`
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
func (db *DB) CreateMobileDevice(name, platform, appVersion, rawToken string) (MobileDevice, error) {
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
		Platform:      platform,
		AppVersion:    appVersion,
		UploadedCount: 0,
		CreatedAt:     now,
		LastSeenAt:    now,
	}
	tokenHash := hashMobileToken(rawToken)
	_, err = db.sql.Exec(`
		INSERT INTO mobile_devices(
			id, family_id, name, platform, app_version, token_hash,
			uploaded_count, created_at, last_seen_at, revoked_at
		) VALUES(?, ?, ?, ?, ?, ?, 0, ?, ?, '')
	`, dev.ID, dev.FamilyID, dev.Name, dev.Platform, dev.AppVersion, tokenHash, dev.CreatedAt, dev.LastSeenAt)
	if err != nil {
		return MobileDevice{}, fmt.Errorf("insert mobile device: %w", err)
	}
	return dev, nil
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
		SELECT id, family_id, name, platform, app_version, uploaded_count, created_at, last_seen_at, revoked_at
		FROM mobile_devices
		WHERE token_hash = ?
	`, tokenHash).Scan(
		&dev.ID, &dev.FamilyID, &dev.Name, &dev.Platform, &dev.AppVersion,
		&dev.UploadedCount, &dev.CreatedAt, &dev.LastSeenAt, &dev.RevokedAt,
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
		SELECT id, family_id, name, platform, app_version, uploaded_count, created_at, last_seen_at, revoked_at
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
			&dev.ID, &dev.FamilyID, &dev.Name, &dev.Platform, &dev.AppVersion,
			&dev.UploadedCount, &dev.CreatedAt, &dev.LastSeenAt, &dev.RevokedAt,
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
