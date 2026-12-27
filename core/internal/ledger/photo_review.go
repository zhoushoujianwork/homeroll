package ledger

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// DiscoveryPath isolates biometric data per ledger. Never put these tables
// into a ledger, family export, or the source folder itself.
func (db *DB) DiscoveryPath(ctx context.Context) (string, error) {
	var path string
	if err := db.sql.QueryRowContext(ctx, "SELECT file FROM pragma_database_list WHERE name='main'").Scan(&path); err != nil {
		return "", err
	}
	if path == "" {
		return "", nil // no persistent sidecar for an in-memory ledger
	}
	return filepath.Join(path+".discovery", "index-v1.db"), nil
}

// PhotoCandidate stays in the core. Only the asset/replica IDs and display name
// go to the shell. Unlike canonical replicas, these must be local originals.
type PhotoCandidate struct {
	VisionInputItem
	ReplicaID, Root, SHA256, Name string
	Size                          int64
}

// Both ordinary reviews and date samples must resolve exactly the same
// eligible replica. dayExpr is a fixed internal SQL expression, never user input.
func reviewCandidateSQL(dayExpr string) string {
	absolute := `p.uri LIKE '/%' AND p.uri NOT LIKE '//%'`
	if runtime.GOOS == "windows" {
		absolute = `p.uri GLOB '[A-Za-z]:[\/]*'`
	}
	return `
  SELECT a.id, a.category, COALESCE(json_extract(a.photo_metadata, '$.camera'), '') <> '',
     r.id, r.uri, r.original_name, r.sha256, r.size_bytes, s.location, ` + dayExpr + `
  FROM assets a JOIN replicas r ON r.id=(
    SELECT p.id FROM replicas p JOIN sources src ON src.id=p.source_id
    WHERE p.asset_id=a.id AND p.status='active'
      AND src.kind IN ('local','google-photos','yike-import')
      AND instr(src.location,'://')=0 AND instr(p.uri,'://')=0
      AND ` + absolute + ` AND p.uri NOT LIKE '%.photoslibrary/%'
      AND p.size_bytes>0 AND p.sha256=a.primary_sha256
    ORDER BY p.quality_score DESC, p.id LIMIT 1
  ) JOIN sources s ON s.id=r.source_id
  WHERE a.media_type='photo'`
}

func scanReviewCandidate(rows *sql.Rows) (PhotoCandidate, string, error) {
	var c PhotoCandidate
	var day string
	err := rows.Scan(&c.AssetID, &c.Category, &c.Camera, &c.ReplicaID, &c.Path, &c.Name, &c.SHA256, &c.Size, &c.Root, &day)
	return c, day, err
}

func (db *DB) PhotoCandidates(ctx context.Context, ids []string, limit int) ([]PhotoCandidate, error) {
	return db.ReviewCandidates(ctx, ids, limit, 0, false)
}

// ReviewCandidates applies the optional audit scope before pagination so
// that an empty page never falls back to an unrelated batch of recent photos.
func (db *DB) ReviewCandidates(ctx context.Context, ids []string, limit, offset int, checkChat bool) ([]PhotoCandidate, error) {
	args := []any{}
	filter := ""
	if len(ids) > 0 {
		filter = " AND a.id IN (" + strings.Repeat("?,", len(ids)-1) + "?)"
		for _, id := range ids {
			args = append(args, id)
		}
	}
	if checkChat {
		filter += ` AND a.category!='screenshot' AND EXISTS (
		  SELECT 1 FROM asset_tags t WHERE t.asset_id=a.id AND t.tag='聊天截图' AND t.source='rule')`
	}
	args = append(args, limit, offset)
	rows, err := db.sql.QueryContext(ctx, reviewCandidateSQL("''")+filter+`
  ORDER BY COALESCE(a.capture_time,a.created_at) DESC, a.id LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PhotoCandidate
	for rows.Next() {
		c, _, err := scanReviewCandidate(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

type ReviewedTags struct {
	PhotoCandidate
	Tags, SceneTags []string
}

// RuleChatTags is only for previewing historical rule hints. Manual,
// imported and Vision tags are not targets of this audit.
func (db *DB) RuleChatTags(ctx context.Context, photos []PhotoCandidate) (map[string]bool, error) {
	out := make(map[string]bool)
	if len(photos) == 0 {
		return out, nil
	}
	args := make([]any, len(photos))
	for i, c := range photos {
		args[i] = c.AssetID
	}
	rows, err := db.sql.QueryContext(ctx, `SELECT asset_id FROM asset_tags
	WHERE source='rule' AND tag='聊天截图' AND asset_id IN (`+strings.Repeat("?,", len(args)-1)+"?)", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

var ErrStaleReview = errors.New("预览已过期，请重新审阅")

// ApplyReviewedTags inserts only the server's previewed suggestions. A stale
// replica invalidates the whole transaction. No OCR or category changes.
func (db *DB) ApplyReviewedTags(ctx context.Context, entries []ReviewedTags) (int64, error) {
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var added int64
	now := time.Now().UTC().Format(time.RFC3339)
	for _, e := range entries {
		var current bool
		err = tx.QueryRowContext(ctx, `SELECT EXISTS(
    SELECT 1 FROM replicas r JOIN assets a ON a.id=r.asset_id
    WHERE r.id=? AND r.asset_id=? AND r.uri=? AND r.status='active'
    AND r.sha256=? AND a.primary_sha256=r.sha256 AND a.category=?)`, e.ReplicaID, e.AssetID, e.Path, e.SHA256, e.Category).Scan(&current)
		if err != nil {
			return 0, err
		}
		if !current {
			return 0, ErrStaleReview
		}
		insert := func(source string, tags []string) error {
			for _, tag := range tags {
				res, err := tx.ExecContext(ctx, `INSERT INTO asset_tags(asset_id,tag,source,created_at)
     VALUES(?,?,?,?) ON CONFLICT(asset_id,tag) DO NOTHING`, e.AssetID, tag, source, now)
				if err != nil {
					return err
				}
				n, err := res.RowsAffected()
				if err != nil {
					return err
				}
				added += n
			}
			return nil
		}
		if err := insert("vision_review", e.Tags); err != nil {
			return 0, err
		}
		if err := insert("ollama", e.SceneTags); err != nil {
			return 0, err
		}
	}
	return added, tx.Commit()
}
