package ledger

import (
	"context"
	"time"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
)

// Overlapping scan roots can index one path several times. Only distinct
// local paths with matching content IDs and consistent sizes count.
// Cloud identifiers (e.g. S3 ETag + size) are not SHA-256 of the file bytes.
// Use the same eligibility rules for summary counts, group lists and a
// single preview. The cleanup guard also checks the resolved path on disk.
const indexedPathFilter = `r.status='active' AND r.sha256=a.primary_sha256
	AND (r.uri NOT LIKE '%library%' OR (
		replace(r.uri, char(92), '/') NOT LIKE '%.photoslibrary/%' AND
		replace(r.uri, char(92), '/') NOT LIKE '%.photolibrary/%' AND
		replace(r.uri, char(92), '/') NOT LIKE '%.aplibrary/%' AND
		replace(r.uri, char(92), '/') NOT LIKE '%.migratedphotolibrary/%'
	))`

// A repeated still in a numbered image sequence may be required to hold
// a shot. Keep this index filter aligned with media.IsSequenceFrame. The
// executor checks both the stored name and the actual path independently.
const exactPathFilter = indexedPathFilter + ` AND instr(r.uri, '://') = 0
	AND (r.original_name NOT LIKE 'frame%' OR (
		lower(r.original_name) NOT GLOB 'frame[-_][0-9][0-9][0-9]*' AND
		lower(r.original_name) NOT GLOB 'frame[0-9][0-9][0-9]*'
	))`

func exactGroupSQL(filter string) string {
	return `SELECT r.asset_id, COUNT(DISTINCT r.uri) AS cnt,
		       MAX(r.size_bytes) AS file_size
		FROM replicas r JOIN assets a ON a.id = r.asset_id
		WHERE ` + exactPathFilter + filter + `
		GROUP BY r.asset_id HAVING cnt > 1 AND MIN(r.size_bytes) = MAX(r.size_bytes)`
}

// ListDuplicateClustersForAsset also powers single-group previews. An empty
// asset ID selects the entire library. Order canonical first so a second
// source pointing at the same path never displaces the selected replica.
func (db *DB) ListDuplicateClustersForAsset(assetID string) ([]domain.DedupeCluster, error) {
	return db.ListDuplicateClustersForAssetContext(context.Background(), assetID)
}

func (db *DB) ListDuplicateClustersForAssetContext(ctx context.Context, assetID string) ([]domain.DedupeCluster, error) {
	filter := ""
	var args []any
	if assetID != "" {
		filter = " AND r.asset_id = ?"
		args = append(args, assetID)
	}
	rows, err := db.sql.QueryContext(ctx, `
		WITH duplicates AS (`+exactGroupSQL(filter)+`)
		SELECT a.primary_sha256, d.cnt,
		       r.id, r.asset_id, r.source_id, r.uri, r.original_name, r.size_bytes, r.sha256,
		       r.perceptual_hash, r.width, r.height, r.quality_score, r.status, r.discovered_at
		FROM duplicates d
		JOIN assets a ON a.id=d.asset_id
		JOIN replicas r ON r.asset_id=d.asset_id
		WHERE `+exactPathFilter+`
		ORDER BY d.cnt DESC, a.created_at DESC, a.id, (r.id=a.canonical_replica_id) DESC,
		         r.quality_score DESC, r.size_bytes DESC, r.rowid
	`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var clusters []domain.DedupeCluster
	seen := make(map[string]bool)
	for rows.Next() {
		var sha, discStr string
		var count int
		var rep domain.Replica
		if err := rows.Scan(&sha, &count, &rep.ID, &rep.AssetID, &rep.SourceID, &rep.URI,
			&rep.OriginalName, &rep.SizeBytes, &rep.SHA256, &rep.PerceptualHash, &rep.Width, &rep.Height,
			&rep.QualityScore, &rep.Status, &discStr); err != nil {
			return nil, err
		}
		rep.DiscoveredAt, _ = time.Parse(time.RFC3339, discStr)
		if len(clusters) == 0 || clusters[len(clusters)-1].AssetID != rep.AssetID {
			clear(seen)
			clusters = append(clusters, domain.DedupeCluster{
				AssetID: rep.AssetID, SHA256: sha, CanonicalID: rep.ID, ReplicaCount: count,
				Replicas: make([]domain.Replica, 0, count),
			})
		}
		if seen[rep.URI] {
			continue
		}
		seen[rep.URI] = true
		group := &clusters[len(clusters)-1]
		group.Replicas = append(group.Replicas, rep)
		if rep.ID != group.CanonicalID {
			group.ReclaimableSize += rep.SizeBytes
		}
	}
	return clusters, rows.Err()
}
