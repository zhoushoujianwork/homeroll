package ledger

import (
	"context"
	"database/sql"
	"encoding/json"
	"math"
	"math/bits"
	"time"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
)

type visualPhoto struct {
	id, assetID, hash string
	width, height     int
	distance          int
	screenshot        bool
	weak              bool
}

// ListSimilarClusters partitions distinct assets into disjoint review groups.
// Each member must match every other member directly. The highest-resolution
// member is a fixed comparison reference, never a cleanup recommendation.
func (db *DB) ListSimilarClusters(maxDistance int) ([]domain.SimilarCluster, error) {
	return db.ListSimilarClustersContext(context.Background(), maxDistance)
}

func (db *DB) ListSimilarClustersContext(ctx context.Context, maxDistance int) ([]domain.SimilarCluster, error) {
	photos, groups, err := visualGroups(ctx, db.sql, maxDistance)
	if err != nil {
		return nil, err
	}
	return db.visualDetails(ctx, photos, groups)
}

type visualQuery interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func visualGroups(ctx context.Context, q visualQuery, maxDistance int) ([]visualPhoto, [][]int, error) {
	if maxDistance <= 0 {
		maxDistance = 8
	}

	// Require both sides of the canonical link. An overwritten file may leave
	// its former asset pointing at a replica that now belongs to a new asset.
	// Exclude macOS Photos library internal bundles and numbered video frame
	// sequences so thumbnail caches and render frames never pollute visual groups.
	rows, err := q.QueryContext(ctx, `
		SELECT r.id, r.asset_id, r.perceptual_hash, r.width, r.height, a.category = 'screenshot'
		FROM assets a
		JOIN replicas r ON r.id = a.canonical_replica_id AND r.asset_id = a.id AND r.sha256 = a.primary_sha256
		WHERE `+indexedPathFilter+`
			AND length(r.perceptual_hash) = 16
			AND (r.original_name NOT LIKE 'frame%' OR (
				lower(r.original_name) NOT GLOB 'frame[-_][0-9][0-9][0-9]*' AND
				lower(r.original_name) NOT GLOB 'frame[0-9][0-9][0-9]*'
			))
		ORDER BY r.width * r.height DESC, r.quality_score DESC, r.size_bytes DESC, a.id
	`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()

	var photos []visualPhoto
	var hashes []uint64 // contiguous for the hot pairwise comparison loop
	for rows.Next() {
		var photo visualPhoto
		if err := rows.Scan(&photo.id, &photo.assetID, &photo.hash, &photo.width, &photo.height, &photo.screenshot); err != nil {
			return nil, nil, err
		}
		hash, valid := parseDHash(photo.hash)
		// Near-flat images can match merely by sharing a background. At the
		// default distance they are within a few bits of a uniform fingerprint.
		ones := bits.OnesCount64(hash)
		if !valid || ones < 8 || ones > 56 {
			continue
		}
		photo.weak = ones <= 12 || ones >= 52
		hashes = append(hashes, hash)
		photos = append(photos, photo)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}

	var groups [][]int
	used := make([]bool, len(hashes))
	var group []int
	for i, refHash := range hashes {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		if used[i] {
			continue
		}
		group = append(group[:0], i)
		for j := i + 1; j < len(hashes); j++ {
			if j%1024 == 0 && ctx.Err() != nil {
				return nil, nil, ctx.Err()
			}
			d := bits.OnesCount64(refHash ^ hashes[j])
			if d > maxDistance || used[j] {
				continue
			}
			if !matchesGroup(photos, hashes, group, j, maxDistance) {
				continue
			}
			used[j] = true
			photos[j].distance = d
			group = append(group, j)
		}
		if len(group) > 1 {
			groups = append(groups, group)
			group = nil
		}
	}
	return photos, groups, nil
}

// Only load paths, timestamps and copy counts for actual matches. One batched
// lookup avoids per-member queries and releases SQLite during group formation.
func (db *DB) visualDetails(ctx context.Context, photos []visualPhoto, groups [][]int) ([]domain.SimilarCluster, error) {
	clusters := []domain.SimilarCluster{}
	if len(groups) == 0 {
		return clusters, nil
	}
	var ids []string
	for _, group := range groups {
		for _, idx := range group {
			ids = append(ids, photos[idx].id)
		}
	}
	raw, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	rows, err := db.sql.QueryContext(ctx, `
		SELECT r.id, r.asset_id, r.source_id, r.uri, r.original_name, r.size_bytes, r.sha256,
		       r.perceptual_hash, r.width, r.height, r.quality_score, r.status, r.discovered_at,
		       a.capture_time, a.date_source, a.date_reliable, a.category = 'screenshot',
		       (SELECT COUNT(DISTINCT c.uri) FROM replicas c
		        WHERE c.asset_id = r.asset_id AND c.status = 'active' AND c.sha256 = r.sha256),
		       (SELECT COUNT(*) FROM archived_records ar WHERE ar.asset_id = r.asset_id)
		FROM json_each(?) AS wanted
		CROSS JOIN replicas r ON r.id = wanted.value AND r.status = 'active'
		JOIN assets a ON a.id = r.asset_id AND a.canonical_replica_id = r.id AND a.primary_sha256 = r.sha256
	`, string(raw))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	type detail struct {
		member     domain.SimilarMember
		screenshot bool
	}
	byID := make(map[string]*detail, len(ids))
	for rows.Next() {
		var d detail
		m := &d.member
		r := &m.Replica
		var discovered string
		var capture sql.NullString
		var source domain.DateSource
		if err := rows.Scan(
			&r.ID, &r.AssetID, &r.SourceID, &r.URI, &r.OriginalName, &r.SizeBytes, &r.SHA256,
			&r.PerceptualHash, &r.Width, &r.Height, &r.QualityScore, &r.Status, &discovered,
			&capture, &source, &m.DateReliable, &d.screenshot, &m.CopyCount, &m.ArchiveCount,
		); err != nil {
			return nil, err
		}
		m.AssetID = r.AssetID
		r.DiscoveredAt, _ = time.Parse(time.RFC3339, discovered)
		if capture.Valid {
			if t, err := time.Parse(time.RFC3339, capture.String); err == nil && !t.IsZero() {
				m.CaptureTime = &t
			}
		}
		m.DateReliable = m.DateReliable && m.CaptureTime != nil && datePriority(source) >= datePriority(domain.DateSourceTakeout)
		byID[r.ID] = &d
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

nextGroup:
	for _, group := range groups {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		ref := photos[group[0]]
		cluster := domain.SimilarCluster{
			ClusterID:          "sim_" + ref.assetID,
			CanonicalAssetID:   ref.assetID,
			CanonicalReplicaID: ref.id,
			Members:            make([]domain.SimilarMember, 0, len(group)),
		}
		for pos, idx := range group {
			p := photos[idx]
			d := byID[p.id]
			// Skip stale groups if a scan replaced or reclassified any member.
			if d == nil || d.member.AssetID != p.assetID || d.screenshot != p.screenshot ||
				d.member.Replica.PerceptualHash != p.hash || d.member.Replica.Width != p.width || d.member.Replica.Height != p.height {
				continue nextGroup
			}
			m := d.member
			m.Distance = p.distance
			switch {
			case pos == 0:
				m.Relation = "reference"
			case possibleCompressed(cluster.Members[0], m):
				m.Relation = "possible_compressed"
			default:
				m.Relation = "visual"
			}
			cluster.MaxDistance = max(cluster.MaxDistance, m.Distance)
			cluster.Members = append(cluster.Members, m)
		}
		clusters = append(clusters, cluster)
	}
	return clusters, nil
}

func matchesGroup(photos []visualPhoto, hashes []uint64, group []int, j, maxDistance int) bool {
	candidate := &photos[j]
	if photos[group[0]].screenshot != candidate.screenshot {
		return false
	}
	for _, idx := range group {
		dist := bits.OnesCount64(hashes[idx] ^ hashes[j])
		if dist > maxDistance {
			return false
		}
		other := &photos[idx]
		// Sparse fingerprints need corroborating geometry, even for review.
		if (other.weak || candidate.weak) && (dist > 2 || !sameAspect(other.width, other.height, candidate.width, candidate.height)) {
			return false
		}
	}
	return true
}

func sameAspect(aw, ah, bw, bh int) bool {
	if aw <= 0 || ah <= 0 || bw <= 0 || bh <= 0 {
		return false
	}
	x := float64(aw) * float64(bh)
	y := float64(bw) * float64(ah)
	return math.Abs(x-y) <= 0.01*min(x, y)
}

func possibleCompressed(ref, member domain.SimilarMember) bool {
	// File dates (including day-only filename guesses) and nearby burst
	// timestamps are insufficient. Even this stricter match is just a hint.
	a, b := ref.Replica, member.Replica
	return member.Distance <= 4 && ref.DateReliable && member.DateReliable &&
		ref.CaptureTime.Equal(*member.CaptureTime) &&
		b.SizeBytes > 0 && b.SizeBytes < a.SizeBytes &&
		b.Width < a.Width && b.Height < a.Height && sameAspect(a.Width, a.Height, b.Width, b.Height)
}
