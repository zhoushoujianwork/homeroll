package ledger

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

// MobileOrigin is the public identity of a phone source. Sources survive
// removal of a revoked device from the pairing history.
type MobileOrigin struct {
	SourceID   string `json:"-"`
	MemberID   string `json:"member_id"`
	MemberName string `json:"member_name"`
	DeviceID   string `json:"device_id"`
	DeviceName string `json:"device_name"`
}

func (db *DB) MobileOrigins(familyID string) ([]MobileOrigin, error) {
	rows, err := db.sql.Query(`
		SELECT s.id,m.id,m.name,json_extract(s.config_json,'$.mobile_device_id'),
			COALESCE(NULLIF(json_extract(s.config_json,'$.device_name'),''), s.name)
		FROM sources s JOIN members m ON m.id=s.member_id AND m.family_id=s.family_id
		WHERE s.family_id=? AND s.kind='local' AND json_extract(s.config_json,'$.mobile_device_id') <> ''
			AND (EXISTS(SELECT 1 FROM asset_origins o WHERE o.source_id=s.id)
				OR EXISTS(SELECT 1 FROM replicas r WHERE r.source_id=s.id AND r.status='active'))
		ORDER BY m.name,m.id,s.name,s.id`, familyID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	origins := []MobileOrigin{}
	for rows.Next() {
		var origin MobileOrigin
		if err := rows.Scan(&origin.SourceID, &origin.MemberID, &origin.MemberName, &origin.DeviceID, &origin.DeviceName); err != nil {
			return nil, err
		}
		origins = append(origins, origin)
	}
	return origins, rows.Err()
}

// RecordMobileOrigins records only new source associations for known hashes.
// The paired device determines the source. This creates no backup evidence,
// does not change the owner, and preserves richer album and filename metadata.
func (db *DB) RecordMobileOrigins(dev MobileDevice, hashes []string) (int, error) {
	if len(hashes) == 0 {
		return 0, nil
	}
	if len(hashes) > 500 {
		return 0, errors.New("too many mobile origins")
	}
	raw, err := json.Marshal(hashes)
	if err != nil {
		return 0, err
	}
	res, err := db.sql.Exec(`
		INSERT INTO asset_origins(id,asset_id,source_id,origin_dir,origin_name,discovered_at)
		SELECT 'org_'||lower(hex(randomblob(8))),a.id,s.id,'','',?
		FROM mobile_devices d
		JOIN sources s ON s.family_id=d.family_id AND s.kind='local'
			AND json_extract(s.config_json,'$.mobile_device_id')=d.id
		JOIN members m ON m.id=s.member_id AND m.family_id=d.family_id
		JOIN assets a ON a.family_id=d.family_id
		WHERE d.id=? AND d.family_id=? AND d.revoked_at=''
			AND (d.member_id='' OR (d.member_id=m.id AND m.role IN ('member','owner')))
			AND a.primary_sha256 IN (SELECT value FROM json_each(?))
			AND NOT EXISTS(SELECT 1 FROM asset_origins o WHERE o.asset_id=a.id AND o.source_id=s.id)
	`, time.Now().UTC().Format(time.RFC3339), dev.ID, dev.FamilyID, string(raw))
	if err != nil {
		return 0, err
	}
	count, err := res.RowsAffected()
	return int(count), err
}

// ArchiveOrigins limits the public cloud index to verified originals and
// devices included in the current desktop approval. Never publish local paths.
func (db *DB) ArchiveOrigins(ctx context.Context, family string, objects map[string]MobileArchiveObject, approved map[string]string) (map[string][]MobileOrigin, error) {
	choices, err := db.MobileOrigins(family)
	if err != nil {
		return nil, err
	}
	selected := map[string]MobileOrigin{}
	for _, o := range choices {
		if approved[o.DeviceID] == o.MemberID && o.MemberID != "" {
			selected[o.SourceID] = o
		}
	}
	if len(selected) == 0 {
		return nil, nil
	}
	rows, err := db.sql.QueryContext(ctx, `
 SELECT a.primary_sha256,o.source_id FROM asset_origins o JOIN assets a ON o.asset_id=a.id WHERE a.family_id=?
 UNION SELECT a.primary_sha256,r.source_id FROM replicas r JOIN assets a ON a.id=r.asset_id WHERE a.family_id=? AND r.status='active'
 ORDER BY 1,2`, family, family)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := map[string][]MobileOrigin{}
	for rows.Next() {
		var hash, src string
		if err := rows.Scan(&hash, &src); err != nil {
			return nil, err
		}
		if o, ok := selected[src]; ok && objects[hash].Key != "" {
			result[hash] = append(result[hash], o)
		}
	}
	return result, rows.Err()
}
