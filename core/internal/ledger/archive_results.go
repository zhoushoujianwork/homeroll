package ledger

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/media"
)

type ArchiveResultItem struct {
	RecordID       string           `json:"record_id"`
	LocalReplicaID string           `json:"local_replica_id,omitempty"`
	AssetID        string           `json:"asset_id"`
	Name           string           `json:"name"`
	Path           string           `json:"path"`
	Bytes          int64            `json:"bytes"`
	ArchivedAt     time.Time        `json:"archived_at"`
	MediaType      domain.MediaType `json:"media_type"`
}

type ArchiveTotals struct {
	Count int   `json:"count"`
	Bytes int64 `json:"bytes"`
}

type ArchiveDay struct {
	Day string `json:"day"`
	ArchiveTotals
}

type ArchiveResults struct {
	Total    int                      `json:"total"`
	Bytes    int64                    `json:"bytes"`
	Eligible int                      `json:"eligible"`
	Covered  int                      `json:"covered"`
	Items    []ArchiveResultItem      `json:"items"`
	History  []ArchiveDay             `json:"history"`
	HasMore  bool                     `json:"has_more"`
	ByRoot   map[string]ArchiveTotals `json:"-"`
}

// Active local originals are counted once even when indexed in multiple sources.
// Exclude managed copies, library-internal data and sequence frames just as in
// tier planning. Offline indexed originals remain in the denominator.
func activeOriginals(ctx context.Context, tx *sql.Tx, sourceIDs []string) (map[string]bool, error) {
	ids, err := json.Marshal(sourceIDs)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `
 SELECT r.asset_id,r.uri,r.original_name FROM replicas r
 JOIN sources s ON s.id=r.source_id
 JOIN assets a ON a.id=r.asset_id
 WHERE r.source_id IN (SELECT value FROM json_each(?)) AND s.kind='local'
 AND r.status='active' AND r.size_bytes>0 AND length(a.primary_sha256)=64
 AND a.primary_sha256 NOT GLOB '*[^0-9A-Fa-f]*' AND instr(r.uri,'://')=0`, string(ids))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	active := make(map[string]bool)
	for rows.Next() {
		var id, path, name string
		if err := rows.Scan(&id, &path, &name); err != nil {
			return nil, err
		}
		if !filepath.IsAbs(path) || media.IsPhotoLibraryPath(path) || media.IsSequenceFrame(path) || media.IsSequenceFrame(name) || IsTierOriginalPath(path) {
			continue
		}
		active[id] = false
	}
	return active, rows.Err()
}

// TierArchiveResults reads one consistent ledger snapshot. It does not inspect
// individual files or assert that a recorded copy can be restored or released.
func (db *DB) TierArchiveResults(ctx context.Context, sourceIDs, roots []string, offset, limit int) (ArchiveResults, error) {
	out := ArchiveResults{Items: []ArchiveResultItem{}, History: []ArchiveDay{}, ByRoot: map[string]ArchiveTotals{}}
	tx, err := db.sql.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	active, err := activeOriginals(ctx, tx, sourceIDs)
	if err != nil {
		return out, err
	}
	out.Eligible = len(active)
	if len(roots) == 0 {
		return out, nil
	}
	targets, err := json.Marshal(roots)
	if err != nil {
		return out, err
	}
	rows, err := tx.QueryContext(ctx, `
 SELECT ar.id,ar.asset_id,ar.target_location,ar.primary_sha256,ar.dest_rel_path,ar.dest_abs_path,
 ar.written_bytes,ar.archived_at,a.media_type,COALESCE(r.original_name,''),
 CASE WHEN r.status='active' AND instr(r.uri,'://')=0 AND s.kind='local'
 AND r.sha256=ar.primary_sha256 AND r.size_bytes=ar.source_bytes THEN r.id ELSE '' END
 FROM archived_records ar JOIN assets a ON a.id=ar.asset_id AND a.primary_sha256=ar.primary_sha256
 LEFT JOIN replicas r ON r.id=ar.replica_id AND r.asset_id=ar.asset_id
 LEFT JOIN sources s ON s.id=r.source_id
 WHERE ar.target_location IN (SELECT value FROM json_each(?)) AND ar.target_kind='local'
 AND ar.compressed=0 AND ar.source_bytes=ar.written_bytes AND ar.written_bytes>0
 AND (ar.dest_rel_path GLOB 'HomeRoll-Originals[/\]*' OR ar.dest_rel_path GLOB 'RollMori-Originals[/\]*')
 ORDER BY ar.archived_at DESC,ar.rowid DESC`, string(targets))
	if err != nil {
		return out, err
	}
	defer rows.Close()
	days := map[string]ArchiveTotals{}
	for rows.Next() {
		var it ArchiveResultItem
		var root, sha, rel, stamp string
		if err := rows.Scan(&it.RecordID, &it.AssetID, &root, &sha, &rel, &it.Path, &it.Bytes, &stamp, &it.MediaType, &it.Name, &it.LocalReplicaID); err != nil {
			return out, err
		}
		if !ValidTierArchivePath(root, sha, rel, it.Path) {
			continue
		}
		it.ArchivedAt, err = time.Parse(time.RFC3339, stamp)
		if err != nil {
			continue
		}
		if covered, ok := active[it.AssetID]; ok && !covered {
			active[it.AssetID] = true
			out.Covered++
		}
		if out.Total >= offset && len(out.Items) < limit {
			if _, ok := active[it.AssetID]; !ok {
				it.LocalReplicaID = ""
			}
			if it.Name == "" {
				it.Name = filepath.Base(it.Path)
			} else {
				it.Name = filepath.Base(it.Name)
			}
			out.Items = append(out.Items, it)
		}
		out.Total++
		out.Bytes += it.Bytes
		addTotal(out.ByRoot, root, it.Bytes)
		addTotal(days, it.ArchivedAt.Local().Format(time.DateOnly), it.Bytes)
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	out.HasMore = out.Total-offset > len(out.Items)
	for day, counts := range days {
		out.History = append(out.History, ArchiveDay{day, counts})
	}
	slices.SortFunc(out.History, func(a, b ArchiveDay) int { return strings.Compare(b.Day, a.Day) })
	return out, nil
}

func addTotal(m map[string]ArchiveTotals, k string, n int64) {
	v := m[k]
	v.Count++
	v.Bytes += n
	m[k] = v
}

// IsTierOriginalPath identifies managed final copies in both storage layouts.
func IsTierOriginalPath(uri string) bool {
	for part := range strings.SplitSeq(filepath.ToSlash(uri), "/") {
		if strings.EqualFold(part, "RollMori-Originals") || strings.EqualFold(part, "HomeRoll-Originals") {
			return true
		}
	}
	return false
}

// ValidTierArchivePath verifies the lexical layout written by tier_run.
// Callers opening a file must additionally prevent symlink traversal.
func ValidTierArchivePath(root, sha, rel, path string) bool {
	if len(sha) != 64 || !filepath.IsAbs(root) || filepath.Clean(root) != root || filepath.Dir(root) == root {
		return false
	}
	if _, err := hex.DecodeString(sha); err != nil {
		return false
	}
	ext := filepath.Ext(path)
	if strings.ContainsAny(ext, "/:\\\x00") {
		return false
	}
	for _, dir := range []string{"HomeRoll-Originals", "RollMori-Originals"} {
		want := filepath.Join(dir, sha[:2], sha+ext)
		if rel == want && path == filepath.Join(root, want) {
			return true
		}
	}
	return false
}

// TierArchivedKeys filters the inbox using recorded local or cloud archives
// only. A file found during a scan of a final peer is not an archive event.
func (db *DB) TierArchivedKeys(ctx context.Context, roots []string) (map[string]bool, error) {
	targets, err := json.Marshal(roots)
	if err != nil {
		return nil, err
	}
	rows, err := db.sql.QueryContext(ctx, `SELECT asset_id,primary_sha256 FROM archived_records
 WHERE target_location IN (SELECT value FROM json_each(?)) AND target_kind IN ('local','s3-oss')`, string(targets))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	keys := make(map[string]bool)
	for rows.Next() {
		var id, sha string
		if err := rows.Scan(&id, &sha); err != nil {
			return nil, err
		}
		keys[id] = true
		if sha != "" {
			keys[sha] = true
		}
	}
	return keys, rows.Err()
}
