package ledger

import (
	"context"
	"database/sql"
	"encoding/hex"
	"io/fs"
	"net/url"
	"path/filepath"
	"strings"
)

// OpenPreviewReader opens an existing ledger without migration or initialization.
func OpenPreviewReader(path string) (*DB, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	uri := url.URL{Scheme: "file", Path: filepath.ToSlash(path), RawQuery: "mode=ro"}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return &DB{sql: db}, nil
}

type ColdPreviewSource struct {
	File, Key, Etag string
	Size            int64
}

func (db *DB) ColdPreviewSources(ctx context.Context, loc, bucket, prefix string) ([]ColdPreviewSource, error) {
	rows, err := db.sql.QueryContext(ctx, `SELECT DISTINCT l.uri,s.uri,lower(s.md5),s.size_bytes FROM archived_records a
 JOIN replicas s ON s.uri=a.dest_abs_path AND s.asset_id=a.asset_id AND s.status='active'
 JOIN assets b ON b.id=s.asset_id AND b.media_type IN ('photo','raw')
 JOIN replicas l ON l.asset_id=s.asset_id AND l.status='active' AND l.size_bytes=s.size_bytes AND lower(l.md5)=lower(s.md5)
 WHERE a.target_kind='s3-oss' AND a.target_location=? AND instr(l.uri,'://')=0 AND length(s.md5)=32
 AND s.size_bytes>0 AND lower(s.storage_class) IN ('archive','coldarchive','deepcoldarchive','glacier','deep_archive')
 AND NOT EXISTS (SELECT 1 `+latestMarks+` AND e.family_id=b.family_id AND (e.asset_id=b.id OR e.sha256=l.sha256) AND e.scope IN ('cloud_archive','all_archives'))
 ORDER BY s.uri,l.uri`, loc)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	root := strings.Trim(prefix, "/")
	if root != "" {
		root += "/"
	}
	var out []ColdPreviewSource
	for rows.Next() {
		var s ColdPreviewSource
		var uri string
		if err := rows.Scan(&s.File, &uri, &s.Etag, &s.Size); err != nil {
			return nil, err
		}
		key, ok := strings.CutPrefix(uri, "s3://"+bucket+"/")
		if _, err := hex.DecodeString(s.Etag); err != nil || !ok || !strings.HasPrefix(key, root) || !fs.ValidPath(key) || !filepath.IsAbs(s.File) {
			continue
		}
		if strings.Contains("/"+key, "/.") || strings.Contains("/"+key, "/homeroll-thumbs/") || strings.Contains("/"+key, "/homeroll-sync/") {
			continue
		}
		s.Key = key
		out = append(out, s)
	}
	return out, rows.Err()
}
