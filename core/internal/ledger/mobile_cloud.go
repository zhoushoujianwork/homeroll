package ledger

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/media"
)

// MarkS3Index binds a completed listing to its public destination, never credentials.
// Older replicas may remain active after an object disappears from the bucket.
func (db *DB) MarkS3Index(sourceID, target string, started time.Time, cloud domain.ArchiveCloud) error {
	// Only an archive-compatible public destination may be offered for reuse.
	profile := "null"
	if target != "" {
		data, err := json.Marshal(cloud)
		if err != nil {
			return err
		}
		profile = string(data)
	}
	_, err := db.sql.Exec(`UPDATE sources SET last_scan_at = ?, config_json =
        json_set(config_json, '$.s3_target', ?, '$.s3_scan_start', ?, '$.s3_cloud', json(?))
        WHERE id = ? AND kind = 's3-oss'`, time.Now().UTC().Format(time.RFC3339), target, started.UTC().Format(time.RFC3339), profile, sourceID)
	return err
}

// MobileCloudFingerprints uses only the selected index. Legacy sources lacked
// endpoint metadata, so require unambiguous evidence from their alignment records.
func (db *DB) MobileCloudFingerprints(ctx context.Context, cfg domain.ArchiveConfig) ([]string, error) {
	if !cfg.Configured || cfg.Cloud == nil || cfg.CloudLocation == "" || (cfg.TargetKind != domain.ArchiveBoth && cfg.TargetKind != domain.SourceS3OSS) {
		return nil, nil
	}
	location := "s3://" + cfg.Cloud.Bucket + "/" + strings.Trim(cfg.Cloud.Prefix, "/")
	root := strings.TrimSuffix(location, "/") + "/"
	rows, err := db.sql.QueryContext(ctx, `
        WITH pinned AS MATERIALIZED (
            SELECT id, last_scan_at, COALESCE(json_extract(config_json,'$.s3_scan_start'),'') AS started
            FROM sources s
            WHERE kind='s3-oss' AND location IN (?,?) AND last_scan_at IS NOT NULL
              AND COALESCE(json_extract(config_json,'$.s3_target'), (
                  SELECT CASE WHEN min(a.target_location)=max(a.target_location) THEN min(a.target_location) END
                  FROM archived_records a JOIN replicas x ON x.id=a.replica_id
                  WHERE x.source_id=s.id AND x.uri=a.dest_abs_path AND a.target_kind='s3-oss'
              ))=?
        )
        SELECT r.uri, lower(r.md5), r.size_bytes
        FROM pinned s JOIN replicas r ON r.source_id=s.id
        WHERE r.status='active' AND r.size_bytes>0
          AND length(r.md5)=32 AND lower(r.md5) NOT GLOB '*[^a-f0-9]*'
          AND r.discovered_at BETWEEN s.started AND s.last_scan_at
        ORDER BY lower(r.md5),r.size_bytes`, location, root, cfg.CloudLocation)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var uri, md5 string
		var size int64
		if err := rows.Scan(&uri, &md5, &size); err != nil {
			return nil, err
		}
		key, ok := strings.CutPrefix(uri, root)
		if !ok || strings.Contains("/"+key, "/.homeroll/") || strings.Contains("/"+key, "/homeroll-thumbs/") {
			continue
		}
		if _, ok := media.ClassifyMedia(path.Base(key)); !ok {
			continue
		}
		fp := fmt.Sprintf("%s:%d", md5, size)
		if len(out) == 0 || out[len(out)-1] != fp {
			out = append(out, fp)
		}
	}
	return out, rows.Err()
}

// MobileArchiveObject is a hint for the phone to verify with HEAD, never
// evidence of a local backup. Publish no source paths or device identifiers.
type MobileArchiveObject struct {
	Key  string `json:"key"`
	Size int64  `json:"size"`
}

// MobileArchiveObjects omits compressed derivatives, inferred matches from
// bucket listings and other families' archives. Only a verified upload has
// a plan and an original local replica with the same full digest.
func (db *DB) MobileArchiveObjects(ctx context.Context, family, target, bucket, root string) (map[string]MobileArchiveObject, error) {
	rows, err := db.sql.QueryContext(ctx, `
        SELECT a.primary_sha256,a.dest_abs_path,a.written_bytes
        FROM archived_records a JOIN assets x ON a.asset_id=x.id
        JOIN replicas r ON r.id=a.replica_id AND r.asset_id=x.id
        WHERE x.family_id=? AND a.target_kind='s3-oss' AND a.target_location=?
          AND a.plan_id<>'' AND a.compressed=0 AND a.source_bytes=a.written_bytes AND a.written_bytes>0
          AND instr(r.uri,'://')=0 AND r.sha256=a.primary_sha256
          AND length(a.primary_sha256)=64 AND a.primary_sha256 NOT GLOB '*[^0-9a-f]*'
        ORDER BY a.archived_at,a.rowid`, family, target)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	objects := make(map[string]MobileArchiveObject)
	for rows.Next() {
		var hash, uri string
		var size int64
		if err := rows.Scan(&hash, &uri, &size); err != nil {
			return nil, err
		}
		key, ok := strings.CutPrefix(uri, "s3://"+bucket+"/")
		if ok && strings.HasPrefix(key, root+"/") && path.Clean(key) == key && !strings.Contains(key, "\\") {
			objects[hash] = MobileArchiveObject{Key: key, Size: size}
		}
	}
	return objects, rows.Err()
}

// PairedArchiveFamily returns the default family only if it still has a
// paired device. No pairing tokens or device names are needed to publish.
func (db *DB) PairedArchiveFamily(ctx context.Context) (string, error) {
	var family string
	err := db.sql.QueryRowContext(ctx, `SELECT COALESCE((
        SELECT family_id FROM mobile_devices WHERE revoked_at=''
          AND family_id=(SELECT id FROM families ORDER BY created_at ASC LIMIT 1) LIMIT 1
    ),'')`).Scan(&family)
	return family, err
}
