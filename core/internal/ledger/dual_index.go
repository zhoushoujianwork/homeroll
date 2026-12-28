package ledger

import (
	"context"
	"strings"
	"time"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
)

// Legacy indexes may describe cold objects but lack the exact credentials-free
// destination and scan interval. Only a pinned complete scan authorizes a pull.
type IndexedCloudCopy struct {
	domain.Replica
	Pinned bool
}

func (db *DB) DualCloudIndex(ctx context.Context, cfg domain.ArchiveConfig) ([]IndexedCloudCopy, error) {
	root := strings.TrimSuffix("s3://"+cfg.Cloud.Bucket+"/"+strings.Trim(cfg.Cloud.Prefix, "/"), "/")
	rows, err := db.sql.QueryContext(ctx, `SELECT r.id,r.asset_id,r.source_id,r.uri,r.original_name,r.size_bytes,r.sha256,r.md5,r.storage_class,r.restore_status,r.discovered_at,
 coalesce(json_extract(s.config_json,'$.s3_target'),'')=? AND json_extract(s.config_json,'$.s3_scan_start') IS NOT NULL
 FROM replicas r JOIN sources s ON s.id=r.source_id
 WHERE r.status='active' AND s.kind='s3-oss' AND s.location IN (?,?) AND
 (json_extract(s.config_json,'$.s3_target')=? OR
 (json_extract(s.config_json,'$.s3_target') IS NULL AND
  (SELECT CASE WHEN min(a.target_location)=max(a.target_location) THEN min(a.target_location) END FROM archived_records a JOIN replicas x ON a.replica_id=x.id WHERE x.source_id=s.id AND x.uri=a.dest_abs_path AND a.target_kind='s3-oss')=?))
 AND r.discovered_at BETWEEN coalesce(json_extract(s.config_json,'$.s3_scan_start'),'') AND s.last_scan_at
 ORDER BY lower(r.storage_class)='standard' DESC,r.uri,r.id`, cfg.CloudLocation, root, root+"/", cfg.CloudLocation, cfg.CloudLocation)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var copies []IndexedCloudCopy
	for rows.Next() {
		var c IndexedCloudCopy
		var stamp string
		if err := rows.Scan(&c.ID, &c.AssetID, &c.SourceID, &c.URI, &c.OriginalName, &c.SizeBytes, &c.SHA256, &c.MD5, &c.StorageClass, &c.RestoreStatus, &stamp, &c.Pinned); err != nil {
			return nil, err
		}
		c.DiscoveredAt, _ = time.Parse(time.RFC3339, stamp)
		c.Status = "active"
		copies = append(copies, c)
	}
	return copies, rows.Err()
}

// Include preserved digest metadata for released sources, never their trashed paths.
func (db *DB) ArchiveFingerprints() (map[string]domain.Replica, error) {
	rows, err := db.sql.Query(`SELECT id,asset_id,sha256,md5,size_bytes FROM replicas WHERE instr(uri,'://')=0`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	m := map[string]domain.Replica{}
	for rows.Next() {
		var r domain.Replica
		if err := rows.Scan(&r.ID, &r.AssetID, &r.SHA256, &r.MD5, &r.SizeBytes); err != nil {
			return nil, err
		}
		m[r.ID] = r
	}
	return m, rows.Err()
}
