package ledger

import "context"

// LiveExports limits native inspection to unambiguous local candidates.
// Name matching only nominates files. It can never establish a pairing.
type LiveExport struct{ Photo, Movie, StillPath, MoviePath string }

func (db *DB) LiveExports(ctx context.Context, source string) ([]LiveExport, error) {
	rows, err := db.sql.QueryContext(ctx, `
 WITH candidates AS (
 SELECT a.family_id,a.pair_group,r.source_id,
 max(CASE WHEN a.pair_role='still_image' THEN a.id END) AS photo,
 max(CASE WHEN a.pair_role='motion_companion' THEN a.id END) AS movie,
 max(CASE WHEN a.pair_role='still_image' THEN r.uri END) AS still_path,
 max(CASE WHEN a.pair_role='motion_companion' THEN r.uri END) AS movie_path
 FROM assets a JOIN replicas r ON r.asset_id=a.id
 WHERE a.pair_group<>'' AND ((a.media_type='photo' AND a.pair_role='still_image') OR
 (a.media_type='video' AND a.pair_role='motion_companion'))
 AND r.status='active' AND r.uri LIKE '/%' AND r.sha256=a.primary_sha256
 AND (?='' OR r.source_id=?)
 GROUP BY a.family_id,a.pair_group,r.source_id
 HAVING count(*)=2 AND count(distinct a.pair_role)=2)
 SELECT photo,movie,still_path,movie_path FROM candidates
 WHERE NOT EXISTS (SELECT 1 FROM verified_live_exports WHERE photo_id=photo AND video_id=movie)`, source, source)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var results []LiveExport
	for rows.Next() {
		var p LiveExport
		if err := rows.Scan(&p.Photo, &p.Movie, &p.StillPath, &p.MoviePath); err != nil {
			return nil, err
		}
		results = append(results, p)
	}
	return results, rows.Err()
}

func (db *DB) RecordLiveExport(ctx context.Context, p LiveExport) error {
	_, err := db.sql.ExecContext(ctx, `INSERT OR IGNORE INTO verified_live_exports(photo_id,video_id)
 SELECT a.id,b.id FROM assets a JOIN assets b ON a.family_id=b.family_id AND a.pair_group=b.pair_group
 JOIN replicas x ON x.asset_id=a.id JOIN replicas y ON y.asset_id=b.id AND x.source_id=y.source_id
 WHERE a.id=? AND b.id=? AND x.uri=? AND y.uri=? AND x.status='active' AND y.status='active'
 AND a.pair_role='still_image' AND b.pair_role='motion_companion'
 AND x.sha256=a.primary_sha256 AND y.sha256=b.primary_sha256`, p.Photo, p.Movie, p.StillPath, p.MoviePath)
	return err
}
