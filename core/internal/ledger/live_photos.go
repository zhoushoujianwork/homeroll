package ledger

import "strings"

// Only explicit mobile pair identities qualify. Determine uniqueness across
// active assets in the family before applying gallery filters or pagination.
// Origins matter when a second phone's upload was deduplicated on ingest.
const livePhotoPairs = `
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
 ),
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
	sid := strings.TrimSpace(opts.SourceID)
	return q, append([]any{sid, sid}, args...)
}
