package ledger

import (
	"database/sql"
	"errors"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
)

// The source marker, not a display name, distinguishes app-owned originals
// from a user folder. Never infer ownership from an archive configuration.
const librarySourceSQL = `(s.kind='local' AND CASE WHEN json_valid(s.config_json)
	THEN COALESCE(json_extract(s.config_json,'$.library_originals')=1,0) ELSE 0 END)`

func (db *DB) librarySummary() (domain.LibrarySummary, error) {
	var result domain.LibrarySummary
	root, err := db.LibraryRoot()
	if errors.Is(err, errNoLibraryRoot) {
		return result, nil // In-memory ledgers have no persistent collection.
	}
	if err != nil {
		return result, err
	}
	result.Path = root
	err = db.sql.QueryRow(`SELECT s.id FROM sources s WHERE s.location=? AND `+librarySourceSQL, root).Scan(&result.SourceID)
	if errors.Is(err, sql.ErrNoRows) {
		return result, nil
	}
	if err != nil {
		return result, err
	}
	// Count originals, not paths. RAW and panoramas belong in the photo total.
	err = db.sql.QueryRow(`SELECT COUNT(*) FILTER (WHERE a.media_type<>'video'),
		COUNT(*) FILTER (WHERE a.media_type='video'), COALESCE(SUM(original.size),0)
		FROM (SELECT asset_id,MAX(size_bytes) AS size FROM replicas
			WHERE source_id=? AND status='active' GROUP BY asset_id) original
		JOIN assets a ON a.id=original.asset_id`, result.SourceID).
		Scan(&result.Photos, &result.Videos, &result.Bytes)
	return result, err
}

// Google Takeout and Picker records can have real local paths. Conversely,
// device:// entries in a family snapshot do not prove that a local copy exists.
const localReplicaSQL = `(r.uri<>'' AND (instr(r.uri,'://')=0 OR r.uri LIKE 'apple-photos://%') AND s.kind<>'s3-oss')`

// Scope membership is determined by active replicas, never historical origins.
// Only these hardcoded SQL fragments are used to construct the gallery CTE.
func catalogScope(sourceID string) string {
	switch sourceID {
	case "@library":
		return librarySourceSQL + ` AND ` + localReplicaSQL
	case "@external":
		return localReplicaSQL + ` AND NOT ` + librarySourceSQL
	case "@cloud-only":
		return `(s.kind='s3-oss' OR r.uri LIKE 'google-photos://%') AND r.asset_id NOT IN (
			SELECT r.asset_id FROM replicas r JOIN sources s ON s.id=r.source_id
			WHERE r.status='active' AND ` + localReplicaSQL + `)`
	default:
		return ""
	}
}
