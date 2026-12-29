package ledger

import (
	"context"
	"database/sql"
	"math/bits"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
)

var reCameraSeq = regexp.MustCompile(`^(.*?)(\d{3,6})$`)

type burstRow struct {
	asset          domain.Asset
	perceptualHash string
	qualityScore   int
}

func extractCameraSeq(filename string) (prefix string, num int, ok bool) {
	base := filepath.Base(filename)
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	m := reCameraSeq.FindStringSubmatch(stem)
	if len(m) != 3 {
		return "", 0, false
	}
	n, err := strconv.Atoi(m[2])
	if err != nil {
		return "", 0, false
	}
	return strings.ToLower(m[1]), n, true
}

// A day-only timestamp can put thousands of frames in one time window.
// Decode their comparison keys once, outside both pairwise passes.
type burstKey struct {
	hash        uint64
	validHash   bool
	folder      string
	prefix      string
	sequence    int
	hasSequence bool
}

func comparisonKey(row *burstRow) burstKey {
	var key burstKey
	key.hash, key.validHash = parseDHash(row.perceptualHash)
	uri := row.asset.CanonicalURI
	switch {
	case strings.HasPrefix(uri, "apple-photos://"):
		key.folder = "apple-photos://"
	case !strings.Contains(uri, "://"):
		key.folder = filepath.Dir(uri)
	}
	if key.folder != "" && row.asset.CaptureTime != nil {
		key.prefix, key.sequence, key.hasSequence = extractCameraSeq(row.asset.OriginalName)
	}
	return key
}

func (a *burstKey) matches(b *burstKey, distance int) bool {
	return a.validHash && b.validHash && bits.OnesCount64(a.hash^b.hash) <= distance
}

// ListBurstStacks automatically groups burst photo sequences into collapsible Apple-Photos-style stacks:
// 1. Native iPhone / camera burst_id metadata
// 2. Rapid capture sequences (within windowSeconds) with visual similarity (dHash) or consecutive camera sequence numbers
// 3. Same-folder, same-day visually similar takes (dHash <= 10) for exported camera/library photos
func (db *DB) ListBurstStacks(windowSeconds int, maxDistance int) ([]domain.BurstStack, error) {
	return db.ListBurstStacksContext(context.Background(), windowSeconds, maxDistance)
}

func (db *DB) ListBurstStacksContext(ctx context.Context, windowSeconds int, maxDistance int) ([]domain.BurstStack, error) {
	return db.listBurstStacks(ctx, windowSeconds, maxDistance, "", nil)
}

// Include the original camera metadata for released frames that can still
// be uploaded from the selected local archive. Never read their old paths.
func (db *DB) ListArchiveBurstStacks(target string, released map[string]bool) ([]domain.BurstStack, error) {
	return db.listBurstStacks(context.Background(), 8, 14, normalizeTargetLocation(target), released)
}

func (db *DB) listBurstStacks(ctx context.Context, windowSeconds, maxDistance int, target string, released map[string]bool) ([]domain.BurstStack, error) {
	if windowSeconds <= 0 {
		windowSeconds = 8
	}
	if maxDistance <= 0 {
		maxDistance = 14
	}

	join := ` JOIN replicas r ON r.id = a.canonical_replica_id AND r.status = 'active' `
	var args []any
	if len(released) > 0 {
		join = ` LEFT JOIN archived_records ar ON ar.asset_id=a.id AND ar.target_location=? AND ar.target_kind='local'
             JOIN replicas r ON r.id=COALESCE(NULLIF(a.canonical_replica_id,''),ar.replica_id) AND r.asset_id=a.id `
		args = append(args, target)
	}
	rows, err := db.sql.QueryContext(ctx, `
		SELECT a.id, a.family_id, a.owner_member_id, a.media_type, a.capture_time, a.date_source, a.date_reliable,
		       a.pair_group, a.pair_role, COALESCE(a.burst_id, ''), a.category, a.canonical_replica_id, a.primary_sha256,
		       COALESCE(r.original_name, ''), COALESCE(r.uri, ''), COALESCE(r.size_bytes, 0),
		       COALESCE(r.width, 0), COALESCE(r.height, 0), a.created_at,
		       COALESCE(r.perceptual_hash, ''), COALESCE(r.quality_score, 0)
		FROM assets a
		`+join+`
		WHERE a.media_type IN ('photo', 'raw')
		  AND a.category != 'screenshot'
		ORDER BY COALESCE(a.capture_time, a.created_at) ASC
	`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var items []burstRow
	for rows.Next() {
		var row burstRow
		var capStr sql.NullString
		var relInt int
		var createdStr string
		if err := rows.Scan(
			&row.asset.ID, &row.asset.FamilyID, &row.asset.OwnerMemberID, &row.asset.MediaType, &capStr,
			&row.asset.DateSource, &relInt, &row.asset.PairGroup, &row.asset.PairRole, &row.asset.BurstID,
			&row.asset.Category, &row.asset.CanonicalReplicaID, &row.asset.PrimarySHA256,
			&row.asset.OriginalName, &row.asset.CanonicalURI, &row.asset.SizeBytes,
			&row.asset.Width, &row.asset.Height, &createdStr,
			&row.perceptualHash, &row.qualityScore,
		); err != nil {
			return nil, err
		}
		if row.asset.CanonicalReplicaID == "" && !released[row.asset.ID] {
			continue
		}
		row.asset.DateReliable = relInt == 1
		if capStr.Valid && capStr.String != "" {
			t, _ := time.Parse(time.RFC3339, capStr.String)
			row.asset.CaptureTime = &t
		}
		row.asset.CreatedAt, _ = time.Parse(time.RFC3339, createdStr)
		items = append(items, row)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	n := len(items)
	if n < 2 {
		return []domain.BurstStack{}, nil
	}

	parent := make([]int, n)
	reasonByRoot := make([]string, n)
	for i := range parent {
		parent[i] = i
	}
	var find func(int) int
	find = func(x int) int {
		for parent[x] != x {
			parent[x] = parent[parent[x]]
			x = parent[x]
		}
		return x
	}
	union := func(a, b int, reason string) {
		ra, rb := find(a), find(b)
		if ra != rb {
			parent[rb] = ra
			if reasonByRoot[ra] == "" {
				reasonByRoot[ra] = reason
			}
		}
	}

	// Signal 1: Exact native burst_id (iPhone PhotoKit burstIdentifier or BURST filename)
	keys := make([]burstKey, n)
	byBurstID := map[string]int{}
	for i := range items {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		it := &items[i]
		keys[i] = comparisonKey(it)
		if it.asset.BurstID == "" {
			continue
		}
		if prevIdx, ok := byBurstID[it.asset.BurstID]; ok {
			union(prevIdx, i, "iPhone / 相机连拍组")
		} else {
			byBurstID[it.asset.BurstID] = i
		}
	}

	// Signal 2: Rapid chronological sequence (<= windowSeconds) with visual similarity or consecutive camera numbering
	winDur := time.Duration(windowSeconds) * time.Second
	seqDur := time.Duration(5) * time.Second
	if seqDur > winDur {
		seqDur = winDur
	}
	for i := 0; i < n; i++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		ti := items[i].asset.CaptureTime
		if ti == nil {
			continue
		}
		for j := i + 1; j < n; j++ {
			if j%1024 == 0 && ctx.Err() != nil {
				return nil, ctx.Err()
			}
			tj := items[j].asset.CaptureTime
			if tj == nil {
				continue
			}
			diff := tj.Sub(*ti)
			if diff > winDur {
				break
			}
			if items[i].asset.MediaType != items[j].asset.MediaType {
				continue
			}
			a, b := &keys[i], &keys[j]
			if a.matches(b, maxDistance) {
				union(i, j, "连拍相似组图")
			} else if diff <= seqDur && a.hasSequence && b.hasSequence &&
				a.folder == b.folder && a.prefix == b.prefix &&
				b.sequence > a.sequence && b.sequence-a.sequence <= 3 {
				union(i, j, "快速连拍序列")
			}
		}
	}

	// Signal 3: Same-folder + same-day visually similar takes (dHash <= 10) for local exported libraries
	folderBuckets := map[string][]int{}
	for i := range items {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		it := &items[i]
		// Preserve the original 400-row bucket cutoff, including malformed
		// 16-byte fingerprints that never produce a visual match.
		if len(it.perceptualHash) != 16 || strings.Contains(it.asset.CanonicalURI, "://") {
			continue
		}
		dayKey := ""
		if it.asset.CaptureTime != nil {
			dayKey = it.asset.CaptureTime.UTC().Format("2006-01-02")
		}
		key := keys[i].folder + "|" + dayKey
		folderBuckets[key] = append(folderBuckets[key], i)
	}
	for _, idxs := range folderBuckets {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if len(idxs) < 2 || len(idxs) > 400 {
			continue
		}
		for a := 0; a < len(idxs); a++ {
			ia := idxs[a]
			for b := a + 1; b < len(idxs); b++ {
				ib := idxs[b]
				if items[ia].asset.MediaType != items[ib].asset.MediaType {
					continue
				}
				if keys[ia].matches(&keys[ib], 10) {
					union(ia, ib, "同场景连拍组图")
				}
			}
		}
	}

	groups := map[int][]burstRow{}
	for i := 0; i < n; i++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		r := find(i)
		groups[r] = append(groups[r], items[i])
	}

	stacks := []domain.BurstStack{}
	for rootIdx, list := range groups {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if len(list) < 2 {
			continue
		}
		// Pick best cover shot (highest quality score -> resolution -> largest file size = sharpest take)
		best := list[0]
		for _, cand := range list[1:] {
			if cand.qualityScore != best.qualityScore {
				if cand.qualityScore > best.qualityScore {
					best = cand
				}
				continue
			}
			pixC := cand.asset.Width * cand.asset.Height
			pixB := best.asset.Width * best.asset.Height
			if pixC != pixB {
				if pixC > pixB {
					best = cand
				}
				continue
			}
			if cand.asset.SizeBytes > best.asset.SizeBytes {
				best = cand
			}
		}

		// Order frames inside stack chronologically (cover first if timestamps equal)
		sort.Slice(list, func(i, j int) bool {
			ti, tj := list[i].asset.CaptureTime, list[j].asset.CaptureTime
			if ti != nil && tj != nil && !ti.Equal(*tj) {
				return ti.Before(*tj)
			}
			return list[i].asset.OriginalName < list[j].asset.OriginalName
		})

		var startT, endT *time.Time
		var reclaim int64
		assets := make([]domain.Asset, 0, len(list))
		for _, item := range list {
			assets = append(assets, item.asset)
			if item.asset.ID != best.asset.ID {
				reclaim += item.asset.SizeBytes
			}
			if item.asset.CaptureTime != nil {
				t := *item.asset.CaptureTime
				if startT == nil || t.Before(*startT) {
					cp := t
					startT = &cp
				}
				if endT == nil || t.After(*endT) {
					cp := t
					endT = &cp
				}
			}
		}
		span := 0
		if startT != nil && endT != nil {
			span = int(endT.Sub(*startT).Seconds())
		}
		reason := reasonByRoot[rootIdx]
		if reason == "" {
			reason = "连拍组图"
		}
		stacks = append(stacks, domain.BurstStack{
			StackID:         "bst_" + best.asset.ID,
			CoverAssetID:    best.asset.ID,
			CoverReplicaID:  best.asset.CanonicalReplicaID,
			Count:           len(assets),
			StartTime:       startT,
			EndTime:         endT,
			SpanSeconds:     span,
			Reason:          reason,
			ReclaimableSize: reclaim,
			Assets:          assets,
		})
	}

	sort.Slice(stacks, func(i, j int) bool {
		ti, tj := stacks[i].StartTime, stacks[j].StartTime
		if ti != nil && tj != nil && !ti.Equal(*tj) {
			return ti.After(*tj)
		}
		return stacks[i].Count > stacks[j].Count
	})
	if len(stacks) > 0 {
		assetIDs := make([]string, 0, len(stacks)*2)
		for i := range stacks {
			for j := range stacks[i].Assets {
				assetIDs = append(assetIDs, stacks[i].Assets[j].ID)
			}
		}
		copies := make(map[string][]domain.CopySite)
		if provMap, err := db.getProvenanceForAssets(assetIDs, copies); err == nil {
			for i := range stacks {
				for j := range stacks[i].Assets {
					stacks[i].Assets[j].CopyLocations = copies[stacks[i].Assets[j].ID]
					if origins := provMap[stacks[i].Assets[j].ID]; len(origins) > 0 {
						stacks[i].Assets[j].Origins = origins
						stacks[i].Assets[j].SourceID = origins[0].SourceID
						stacks[i].Assets[j].SourceName = origins[0].SourceName
						stacks[i].Assets[j].SourceKind = origins[0].SourceKind
						stacks[i].Assets[j].OriginDir = origins[0].OriginDir
					}
				}
			}
		}
	}
	return stacks, nil
}
