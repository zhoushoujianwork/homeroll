package ledger

import (
	"context"
	"errors"
	"io/fs"
	"strings"
	"unicode"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
)

// RestoredPreviewSource is deliberately narrower than a bucket search. The
// request supplies only a ledger asset ID, never a remote URI or destination.
func (db *DB) RestoredPreviewSource(ctx context.Context, loc, bucket, prefix, assetID string) (ColdPreviewSource, error) {
	var empty ColdPreviewSource
	invalid := errors.New("未找到唯一的已对齐冷归档照片，请重新核对云归档")
	cfg, e := db.readArchiveConfig(false)
	if e != nil || !cfg.Configured || cfg.Cloud == nil || (cfg.TargetKind != domain.ArchiveBoth && cfg.TargetKind != domain.SourceS3OSS) ||
		loc == "" || cfg.CloudLocation != loc || cfg.Cloud.Bucket != bucket || cfg.Cloud.Prefix != prefix || strings.TrimSpace(assetID) == "" {
		return empty, invalid
	}
	root := strings.TrimSuffix("s3://"+bucket+"/"+strings.Trim(prefix, "/"), "/")
	// A cloud-only asset may have no archived_records row. In that case
	// require the scan interval and destination pinned by MarkS3Index.
	rows, e := db.sql.QueryContext(ctx, `SELECT DISTINCT r.uri,lower(r.md5),r.size_bytes
 FROM replicas r JOIN assets a ON a.id=r.asset_id JOIN sources s ON s.id=r.source_id
 WHERE r.asset_id=? AND a.media_type IN ('photo','raw') AND r.status='active'
 AND s.kind='s3-oss' AND s.location IN (?,?) AND r.size_bytes>0
 AND length(r.md5)=32 AND lower(r.md5) NOT GLOB '*[^0-9a-f]*'
 AND lower(r.storage_class) IN ('archive','coldarchive','deepcoldarchive','glacier','deep_archive')
 AND ((json_extract(s.config_json,'$.s3_target')=?
       AND r.discovered_at BETWEEN json_extract(s.config_json,'$.s3_scan_start') AND s.last_scan_at)
   OR (json_extract(s.config_json,'$.s3_target') IS NULL AND EXISTS(
       SELECT 1 FROM archived_records ar WHERE ar.target_kind='s3-oss' AND ar.asset_id=r.asset_id
         AND ar.replica_id=r.id AND ar.dest_abs_path=r.uri AND ar.target_location=?)))
 AND NOT EXISTS (SELECT 1 `+latestMarks+` AND e.family_id=a.family_id AND (e.asset_id=a.id OR e.sha256=r.sha256)
             AND e.scope IN ('cloud_archive','all_archives'))
 LIMIT 2`, assetID, root, root+"/", loc, loc)
	if e != nil {
		return empty, invalid
	}
	defer rows.Close()
	var uri string
	var out ColdPreviewSource
	if !rows.Next() || rows.Scan(&uri, &out.Etag, &out.Size) != nil || rows.Next() || rows.Err() != nil {
		return empty, invalid
	}
	key, ok := strings.CutPrefix(uri, "s3://"+bucket+"/")
	if !ok || !strings.HasPrefix(uri, root+"/") || !fs.ValidPath(key) || len(key) > 1024 || strings.Contains(key, "\\") || strings.IndexFunc(key, unicode.IsControl) >= 0 {
		return empty, invalid
	}
	for part := range strings.SplitSeq(strings.ToLower(key), "/") {
		if strings.HasPrefix(part, ".") || part == "homeroll-sync" || part == "homeroll-thumbs" || part == "__macosx" {
			return empty, invalid
		}
	}
	out.Key = key
	return out, nil
}
