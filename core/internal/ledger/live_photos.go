package ledger

import (
	"encoding/json"
	"strings"
)

// Require explicit mobile identities or verified Apple metadata. Determine uniqueness across
// active assets in the family before applying gallery filters or pagination.
// Origins matter when a second phone's upload was deduplicated on ingest.
const liveCandidates = `
 live_candidates AS (
   SELECT family_id, pair_group,
     MAX(CASE WHEN pair_role='primary' THEN id END) AS photo_id,
     MAX(CASE WHEN pair_role='live_video' THEN id END) AS video_id
   FROM assets p
   WHERE pair_group GLOB 'lp_?*'
     AND ((pair_role='primary' AND media_type='photo') OR (pair_role='live_video' AND media_type='video'))
     AND EXISTS (SELECT 1 FROM replicas pr WHERE pr.asset_id=p.id AND pr.status='active')
   GROUP BY family_id,pair_group
   HAVING COUNT(*)=2 AND COUNT(DISTINCT pair_role)=2
   UNION ALL
   SELECT a.family_id,a.pair_group,a.id,b.id FROM verified_live_exports e
   JOIN assets a ON a.id=e.photo_id JOIN assets b ON b.id=e.video_id
   WHERE a.family_id=b.family_id AND a.pair_group=b.pair_group
     AND a.pair_role='still_image' AND b.pair_role='motion_companion'
     AND EXISTS (SELECT 1 FROM replicas x JOIN replicas y ON x.source_id=y.source_id
       WHERE x.asset_id=a.id AND y.asset_id=b.id AND x.status='active' AND y.status='active'
       AND x.uri LIKE '/%' AND y.uri LIKE '/%')
 )`

const livePhotoPairs = liveCandidates + `,
 live_pairs AS MATERIALIZED (
   SELECT photo_id,video_id FROM live_candidates c
   WHERE EXISTS (
     SELECT 1 FROM (
       SELECT source_id FROM replicas WHERE asset_id=c.photo_id AND status='active'
       UNION SELECT source_id FROM asset_origins WHERE asset_id=c.photo_id
     ) ps
     WHERE ps.source_id IN (
       SELECT source_id FROM replicas WHERE asset_id=c.video_id AND status='active'
       UNION SELECT source_id FROM asset_origins WHERE asset_id=c.video_id
     ) AND (? = '' OR ps.source_id = ?)
   )
 )`

func (opts AssetQuery) galleryCTE(args []any, grouping bool) (string, []any) {
	sid := strings.TrimSpace(opts.SourceID)
	if scope := catalogScope(sid); scope != "" || opts.MobileSourceIDs != nil {
		var q string
		if opts.MobileSourceIDs != nil {
			// The second phone may have reported the same asset without sending
			// another copy. Include historical origins in Live Photo pairing too.
			ids, _ := json.Marshal(opts.MobileSourceIDs)
			args = append([]any{string(ids)}, args...)
			q = `WITH mobile_sources AS (SELECT value FROM json_each(?)),
				scope_replicas AS MATERIALIZED (
					SELECT asset_id,source_id FROM replicas WHERE status='active' AND source_id IN mobile_sources
					UNION SELECT asset_id,source_id FROM asset_origins WHERE source_id IN mobile_sources)`
		} else {
			q = `WITH scope_replicas AS MATERIALIZED (
				SELECT r.asset_id,r.source_id FROM replicas r JOIN sources s ON s.id=r.source_id
				WHERE r.status='active' AND ` + scope + `)`
		}
		if opts.CollapseLive {
			// Never hide a companion if its still is outside this collection.
			q += ", " + liveCandidates + `, live_pairs AS MATERIALIZED (
				SELECT photo_id,video_id FROM live_candidates c WHERE EXISTS (
					SELECT 1 FROM scope_replicas p JOIN scope_replicas v ON v.source_id=p.source_id
					WHERE p.asset_id=c.photo_id AND v.asset_id=c.video_id))`
		}
		if grouping {
			q += ", "
		}
		return q + " ", args
	}
	if !opts.CollapseLive {
		if grouping {
			return "WITH ", args
		}
		return "", args
	}
	q := "WITH " + livePhotoPairs + " "
	if grouping {
		q += ", "
	}
	return q, append([]any{sid, sid}, args...)
}
