package ledger

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
	"github.com/zhoushoujianwork/homeroll/core/internal/media"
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
