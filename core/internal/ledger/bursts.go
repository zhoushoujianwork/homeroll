package ledger

import (
	"database/sql"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
	"github.com/zhoushoujianwork/homeroll/core/internal/media"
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

func sameFolder(uriA, uriB string) bool {
	if strings.HasPrefix(uriA, "apple-photos://") && strings.HasPrefix(uriB, "apple-photos://") {
		return true
	}
	if strings.Contains(uriA, "://") || strings.Contains(uriB, "://") {
		return false
	}
	return filepath.Dir(uriA) == filepath.Dir(uriB)
}

func sameCalendarDay(a, b *time.Time) bool {
	if a == nil || b == nil {
		return false
	}
	ay, am, ad := a.UTC().Date()
	by, bm, bd := b.UTC().Date()
	return ay == by && am == bm && ad == bd
}

// ListBurstStacks automatically groups burst photo sequences into collapsible Apple-Photos-style stacks:
// 1. Native iPhone / camera burst_id metadata
// 2. Rapid capture sequences (within windowSeconds) with visual similarity (dHash) or consecutive camera sequence numbers
// 3. Same-folder, same-day visually similar takes (dHash <= 10) for exported camera/library photos
func (db *DB) ListBurstStacks(windowSeconds int, maxDistance int) ([]domain.BurstStack, error) {
	if windowSeconds <= 0 {
		windowSeconds = 8
	}
	if maxDistance <= 0 {
		maxDistance = 14
	}

	rows, err := db.sql.Query(`
		SELECT a.id, a.family_id, a.owner_member_id, a.media_type, a.capture_time, a.date_source, a.date_reliable,
		       a.pair_group, a.pair_role, COALESCE(a.burst_id, ''), a.category, a.canonical_replica_id, a.primary_sha256,
		       COALESCE(r.original_name, ''), COALESCE(r.uri, ''), COALESCE(r.size_bytes, 0),
		       COALESCE(r.width, 0), COALESCE(r.height, 0), a.created_at,
		       COALESCE(r.perceptual_hash, ''), COALESCE(r.quality_score, 0)
		FROM assets a
		JOIN replicas r ON r.id = a.canonical_replica_id AND r.status = 'active'
		WHERE a.media_type IN ('photo', 'raw')
		  AND a.category != 'screenshot'
		ORDER BY COALESCE(a.capture_time, a.created_at) ASC
	`)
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
	byBurstID := map[string]int{}
	for i, it := range items {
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
		ti := items[i].asset.CaptureTime
		if ti == nil {
			continue
		}
		for j := i + 1; j < n; j++ {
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
			// 2a. Visual similarity within burst window
			if len(items[i].perceptualHash) == 16 && len(items[j].perceptualHash) == 16 {
				if d, err := media.HammingDistanceHex(items[i].perceptualHash, items[j].perceptualHash); err == nil && d <= maxDistance {
					union(i, j, "连拍相似组图")
					continue
				}
			}
			// 2b. Consecutive camera sequence numbers within 5s in the same source/folder
			if diff <= seqDur && sameFolder(items[i].asset.CanonicalURI, items[j].asset.CanonicalURI) {
				p1, n1, ok1 := extractCameraSeq(items[i].asset.OriginalName)
				p2, n2, ok2 := extractCameraSeq(items[j].asset.OriginalName)
				if ok1 && ok2 && p1 == p2 && n2 > n1 && (n2-n1) <= 3 {
					union(i, j, "快速连拍序列")
				}
			}
		}
	}

	// Signal 3: Same-folder + same-day visually similar takes (dHash <= 10) for local exported libraries
	folderBuckets := map[string][]int{}
	for i, it := range items {
		if len(it.perceptualHash) != 16 || strings.Contains(it.asset.CanonicalURI, "://") {
			continue
		}
		dayKey := ""
		if it.asset.CaptureTime != nil {
			dayKey = it.asset.CaptureTime.UTC().Format("2006-01-02")
		}
		key := filepath.Dir(it.asset.CanonicalURI) + "|" + dayKey
		folderBuckets[key] = append(folderBuckets[key], i)
	}
	for _, idxs := range folderBuckets {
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
				if items[ia].asset.CaptureTime != nil && items[ib].asset.CaptureTime != nil &&
					!sameCalendarDay(items[ia].asset.CaptureTime, items[ib].asset.CaptureTime) {
					continue
				}
				if d, err := media.HammingDistanceHex(items[ia].perceptualHash, items[ib].perceptualHash); err == nil && d <= 10 {
					union(ia, ib, "同场景连拍组图")
				}
			}
		}
	}

	groups := map[int][]burstRow{}
	for i := 0; i < n; i++ {
		r := find(i)
		groups[r] = append(groups[r], items[i])
	}

	stacks := []domain.BurstStack{}
	for rootIdx, list := range groups {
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
	return stacks, nil
}
