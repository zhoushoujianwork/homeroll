package ledger

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
)

func seedMultiCategoryLedger(t *testing.T) (*DB, map[string]domain.Source) {
	t.Helper()
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}

	srcLocalA, err := db.UpsertSource("Local Disk A", domain.SourceLocal, "/data/diskA", 60)
	if err != nil {
		t.Fatal(err)
	}
	srcLocalB, err := db.UpsertSource("Local Disk B", domain.SourceLocal, "/data/diskB", 50)
	if err != nil {
		t.Fatal(err)
	}
	srcLocalOverlap, err := db.UpsertSource("Local Root Overlap", domain.SourceLocal, "/data", 40)
	if err != nil {
		t.Fatal(err)
	}
	srcApple, err := db.UpsertSource("Apple Photos", domain.SourceApplePhotos, "apple-photos://library", 70)
	if err != nil {
		t.Fatal(err)
	}
	srcS3, err := db.UpsertSource("Aliyun OSS", domain.SourceS3OSS, "s3://family-bucket/photos", 30)
	if err != nil {
		t.Fatal(err)
	}

	ingest := func(item IngestItem) {
		t.Helper()
		if item.MediaType == "" {
			item.MediaType = domain.MediaPhoto
		}
		if item.DateSource == "" {
			item.DateSource = domain.DateSourceEXIF
		}
		if item.Category == "" {
			item.Category = domain.CategoryFamily
		}
		if _, _, _, err := db.UpsertAssetReplica(item); err != nil {
			t.Fatalf("UpsertAssetReplica(%s): %v", item.URI, err)
		}
	}

	// 0. Single-replica unique asset (should NOT appear in DedupeBreakdown).
	ingest(IngestItem{
		SourceID: srcLocalA.ID, URI: "/data/diskA/unique.jpg", OriginalName: "unique.jpg",
		SizeBytes: 500, SHA256: "sha_unique", QualityScore: 90,
	})

	// 1. reclaimable_local: 3 distinct eligible local copies (1000 bytes each => 2 reclaimable copies, 2000 bytes).
	for i, p := range []struct {
		srcID string
		uri   string
		q     int
	}{
		{srcLocalA.ID, "/data/diskA/trip.jpg", 100},
		{srcLocalB.ID, "/data/diskB/trip_copy1.jpg", 80},
		{srcLocalB.ID, "/data/diskB/trip_copy2.jpg", 70},
	} {
		ingest(IngestItem{
			SourceID: p.srcID, URI: p.uri, OriginalName: fmt.Sprintf("trip_%d.jpg", i),
			SizeBytes: 1000, SHA256: "sha_reclaimable", QualityScore: p.q,
		})
	}

	// 2. cloud_backed_up: 1 local + 1 S3 replica (2000 bytes => 1 extra replica, 2000 bytes).
	ingest(IngestItem{
		SourceID: srcLocalA.ID, URI: "/data/diskA/backed.jpg", OriginalName: "backed.jpg",
		SizeBytes: 2000, SHA256: "sha_cloud_backed", QualityScore: 95,
	})
	ingest(IngestItem{
		SourceID: srcS3.ID, URI: "s3://family-bucket/photos/backed.jpg", OriginalName: "backed.jpg",
		SizeBytes: 2000, SHA256: "sha_cloud_backed", QualityScore: 60,
	})

	// 3. photos_library: 1 regular local + 1 inside .photoslibrary (3000 bytes => 1 extra replica, 3000 bytes).
	ingest(IngestItem{
		SourceID: srcLocalA.ID, URI: "/data/diskA/album.jpg", OriginalName: "album.jpg",
		SizeBytes: 3000, SHA256: "sha_photos_lib", QualityScore: 85,
	})
	ingest(IngestItem{
		SourceID: srcLocalB.ID, URI: "/data/diskB/Photos Library.photoslibrary/originals/A/album.jpg", OriginalName: "album.jpg",
		SizeBytes: 3000, SHA256: "sha_photos_lib", QualityScore: 90,
	})

	// 4. sequence_frames: 2 distinct local sequence frame files (4000 bytes => 1 extra replica, 4000 bytes).
	ingest(IngestItem{
		SourceID: srcLocalA.ID, URI: "/data/diskA/timelapse/frame_001.jpg", OriginalName: "frame_001.jpg",
		SizeBytes: 4000, SHA256: "sha_seq_frame", QualityScore: 80,
	})
	ingest(IngestItem{
		SourceID: srcLocalA.ID, URI: "/data/diskA/timelapse/frame_002.jpg", OriginalName: "frame_002.jpg",
		SizeBytes: 4000, SHA256: "sha_seq_frame", QualityScore: 80,
	})

	// 5. cloud_intra_dup: 2 distinct S3 keys + 1 Apple Photos replica (5000 bytes => 2 total extra replicas, 1 extra cloud URI => 5000 bytes).
	ingest(IngestItem{
		SourceID: srcApple.ID, URI: "apple-photos://UUID-CLOUD-DUP", OriginalName: "sunset.heic",
		SizeBytes: 5000, SHA256: "sha_cloud_intra", QualityScore: 95,
	})
	ingest(IngestItem{
		SourceID: srcS3.ID, URI: "s3://family-bucket/photos/2024/sunset.heic", OriginalName: "sunset.heic",
		SizeBytes: 5000, SHA256: "sha_cloud_intra", QualityScore: 70,
	})
	ingest(IngestItem{
		SourceID: srcS3.ID, URI: "s3://family-bucket/photos/backup/sunset.heic", OriginalName: "sunset.heic",
		SizeBytes: 5000, SHA256: "sha_cloud_intra", QualityScore: 60,
	})

	// 6. same_path_overlap: exact same physical path indexed by two overlapping sources (6000 bytes => 1 extra replica, 0 bytes).
	ingest(IngestItem{
		SourceID: srcLocalA.ID, URI: "/data/diskA/overlap.jpg", OriginalName: "overlap.jpg",
		SizeBytes: 6000, SHA256: "sha_overlap", QualityScore: 85,
	})
	ingest(IngestItem{
		SourceID: srcLocalOverlap.ID, URI: "/data/diskA/overlap.jpg", OriginalName: "overlap.jpg",
		SizeBytes: 6000, SHA256: "sha_overlap", QualityScore: 85,
	})

	// 7. Trashed replica on a single-replica asset must be ignored.
	_, trashedRepID, _, err := db.UpsertAssetReplica(IngestItem{
		SourceID: srcLocalA.ID, URI: "/data/diskA/trashed_dup.jpg", OriginalName: "trashed_dup.jpg",
		SizeBytes: 7000, SHA256: "sha_trashed", MediaType: domain.MediaPhoto, DateSource: domain.DateSourceEXIF, Category: domain.CategoryFamily,
	})
	if err != nil {
		t.Fatal(err)
	}
	ingest(IngestItem{
		SourceID: srcLocalB.ID, URI: "/data/diskB/trashed_dup.jpg", OriginalName: "trashed_dup.jpg",
		SizeBytes: 7000, SHA256: "sha_trashed",
	})
	repToTrash, err := db.GetReplicaByID(trashedRepID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.MarkReplicaTrashed(repToTrash, "/tmp/trash/trashed_dup.jpg", "test"); err != nil {
		t.Fatal(err)
	}

	return db, map[string]domain.Source{
		"localA":  srcLocalA,
		"localB":  srcLocalB,
		"overlap": srcLocalOverlap,
		"apple":   srcApple,
		"s3":      srcS3,
	}
}

func TestDedupeBreakdownAllSixCategoriesAndReconciliation(t *testing.T) {
	db, sources := seedMultiCategoryLedger(t)
	defer db.Close()

	summary, err := db.Summary()
	if err != nil {
		t.Fatalf("Summary() error: %v", err)
	}
	if summary.DedupeBreakdown == nil {
		t.Fatalf("Summary().DedupeBreakdown is nil")
	}

	bd, err := db.DedupeBreakdown("")
	if err != nil {
		t.Fatalf("DedupeBreakdown() error: %v", err)
	}

	// 6 multi-replica assets total:
	// reclaimable_local: 3 reps (extra 2, copies 2, bytes 2000)
	// cloud_backed_up:   2 reps (extra 1, bytes 2000)
	// photos_library:    2 reps (extra 1, bytes 3000)
	// sequence_frames:   2 reps (extra 1, bytes 4000)
	// cloud_intra_dup:   3 reps (extra 2, bytes 5000)
	// same_path_overlap: 2 reps (extra 1, bytes 0)
	// Total multi assets = 6, total extra replicas = 2+1+1+1+2+1 = 8
	if bd.TotalMultiAssets != 6 {
		t.Fatalf("TotalMultiAssets = %d, want 6", bd.TotalMultiAssets)
	}
	if bd.TotalExtraReplicas != 8 {
		t.Fatalf("TotalExtraReplicas = %d, want 8", bd.TotalExtraReplicas)
	}
	if bd.TotalExtraReplicas != summary.ReplicasCount-summary.AssetsCount {
		t.Fatalf("reconciliation mismatch: TotalExtraReplicas=%d != ReplicasCount(%d)-AssetsCount(%d)",
			bd.TotalExtraReplicas, summary.ReplicasCount, summary.AssetsCount)
	}

	// Reclaimable must match summary.LocalDuplicateGroups & summary.ReclaimableByte
	if bd.ReclaimableGroups != 1 || bd.ReclaimableGroups != summary.LocalDuplicateGroups {
		t.Fatalf("ReclaimableGroups=%d, summary.LocalDuplicateGroups=%d, want 1", bd.ReclaimableGroups, summary.LocalDuplicateGroups)
	}
	if bd.ReclaimableCopies != 2 {
		t.Fatalf("ReclaimableCopies=%d, want 2", bd.ReclaimableCopies)
	}
	if bd.ReclaimableBytes != 2000 || bd.ReclaimableBytes != summary.ReclaimableByte {
		t.Fatalf("ReclaimableBytes=%d, summary.ReclaimableByte=%d, want 2000", bd.ReclaimableBytes, summary.ReclaimableByte)
	}
	if bd.CloudBackedGroups != 1 {
		t.Fatalf("CloudBackedGroups=%d, want 1", bd.CloudBackedGroups)
	}
	// Protected = photos_library(1, extra 1, 3000) + sequence_frames(1, extra 1, 4000) + cloud_intra_dup(1, extra 2, 5000)
	if bd.ProtectedGroups != 3 || bd.ProtectedReplicas != 4 || bd.ProtectedBytes != 12000 {
		t.Fatalf("Protected = (%d groups, %d replicas, %d bytes), want (3, 4, 12000)",
			bd.ProtectedGroups, bd.ProtectedReplicas, bd.ProtectedBytes)
	}
	if bd.OverlapGroups != 1 || bd.OverlapReplicas != 1 {
		t.Fatalf("Overlap = (%d groups, %d replicas), want (1, 1)", bd.OverlapGroups, bd.OverlapReplicas)
	}

	// Verify fixed stable 6-category ordering and exact sum reconciliation
	wantOrder := []string{
		DedupeCatReclaimableLocal,
		DedupeCatCloudBackedUp,
		DedupeCatPhotosLibrary,
		DedupeCatCloudIntraDup,
		DedupeCatSequenceFrames,
		DedupeCatSamePathOverlap,
	}
	if len(bd.Categories) != len(wantOrder) {
		t.Fatalf("len(Categories) = %d, want %d", len(bd.Categories), len(wantOrder))
	}
	sumGroups := 0
	sumExtra := 0
	for i, key := range wantOrder {
		c := bd.Categories[i]
		if c.Key != key {
			t.Fatalf("Categories[%d].Key = %q, want %q", i, c.Key, key)
		}
		if c.Actionable != (key == DedupeCatReclaimableLocal) {
			t.Fatalf("Categories[%d] (%s) Actionable=%v", i, key, c.Actionable)
		}
		sumGroups += c.Groups
		sumExtra += c.ExtraReplicas
	}
	if sumGroups != bd.TotalMultiAssets || sumExtra != bd.TotalExtraReplicas {
		t.Fatalf("category sums (%d, %d) != totals (%d, %d)", sumGroups, sumExtra, bd.TotalMultiAssets, bd.TotalExtraReplicas)
	}

	// Verify summary.DedupeBreakdown matches standalone call
	if summary.DedupeBreakdown.TotalMultiAssets != bd.TotalMultiAssets ||
		summary.DedupeBreakdown.ReclaimableBytes != bd.ReclaimableBytes ||
		summary.DedupeBreakdown.CloudBackedGroups != bd.CloudBackedGroups {
		t.Fatalf("summary.DedupeBreakdown mismatch: %+v vs %+v", summary.DedupeBreakdown, bd)
	}

	// Source-filtered breakdown: S3 source participates in cloud_backed_up and cloud_intra_dup only
	s3BD, err := db.DedupeBreakdown(sources["s3"].ID)
	if err != nil {
		t.Fatalf("DedupeBreakdown(s3) error: %v", err)
	}
	if s3BD.TotalMultiAssets != 2 || s3BD.CloudBackedGroups != 1 || s3BD.ProtectedGroups != 1 || s3BD.ReclaimableGroups != 0 {
		t.Fatalf("unexpected S3 breakdown: %+v", s3BD)
	}

	// Source-filtered breakdown: overlap source participates in same_path_overlap only
	ovBD, err := db.DedupeBreakdown(sources["overlap"].ID)
	if err != nil {
		t.Fatalf("DedupeBreakdown(overlap) error: %v", err)
	}
	if ovBD.TotalMultiAssets != 1 || ovBD.OverlapGroups != 1 || ovBD.OverlapReplicas != 1 {
		t.Fatalf("unexpected overlap breakdown: %+v", ovBD)
	}
}

func TestListDedupeInsights(t *testing.T) {
	db, sources := seedMultiCategoryLedger(t)
	defer db.Close()

	// All non-reclaimable insights: should return 5 items ordered by extra_bytes DESC
	// (cloud_intra_dup: 5000, sequence_frames: 4000, photos_library: 3000, cloud_backed_up: 2000, same_path_overlap: 0)
	allItems, err := db.ListDedupeInsights("all", "", 60)
	if err != nil {
		t.Fatalf("ListDedupeInsights(all) error: %v", err)
	}
	if len(allItems) != 5 {
		t.Fatalf("len(allItems) = %d, want 5", len(allItems))
	}
	wantCats := []string{
		DedupeCatCloudIntraDup,
		DedupeCatSequenceFrames,
		DedupeCatPhotosLibrary,
		DedupeCatCloudBackedUp,
		DedupeCatSamePathOverlap,
	}
	for i, wantCat := range wantCats {
		it := allItems[i]
		if it.Category != wantCat {
			t.Fatalf("allItems[%d].Category = %q, want %q", i, it.Category, wantCat)
		}
		if it.Category == DedupeCatReclaimableLocal {
			t.Fatalf("ListDedupeInsights must never return reclaimable_local")
		}
		if len(it.Replicas) != it.ReplicaCount || len(it.Replicas) < 2 {
			t.Fatalf("item %s replicas mismatch: len=%d replica_count=%d", it.AssetID, len(it.Replicas), it.ReplicaCount)
		}
		if it.CanonicalID == "" || it.Replicas[0].ID != it.CanonicalID {
			t.Fatalf("item %s canonical replica not ordered first: canonical=%q first=%q", it.AssetID, it.CanonicalID, it.Replicas[0].ID)
		}
		if it.OriginalName == "" || it.Reason == "" {
			t.Fatalf("item %s missing OriginalName or Reason: %+v", it.AssetID, it)
		}
	}

	// Category filter for each non-reclaimable category
	for _, cat := range wantCats {
		items, err := db.ListDedupeInsights(cat, "", 10)
		if err != nil {
			t.Fatalf("ListDedupeInsights(%s) error: %v", cat, err)
		}
		if len(items) != 1 || items[0].Category != cat {
			t.Fatalf("ListDedupeInsights(%s) got %d items: %+v", cat, len(items), items)
		}
		if cat == DedupeCatCloudBackedUp || cat == DedupeCatCloudIntraDup {
			reason := items[0].Reason
			for _, required := range []string{"索引关联", "未逐字节核验", "只读"} {
				if !strings.Contains(reason, required) {
					t.Errorf("%s reason %q lacks %q", cat, reason, required)
				}
			}
			for _, claim := range []string{"相同内容", "已备份", "容灾备份", "同一存储桶"} {
				if strings.Contains(reason, claim) {
					t.Errorf("%s reason %q makes unsupported claim %q", cat, reason, claim)
				}
			}
		}
	}

	// Requesting reclaimable_local or unknown category returns empty non-nil slice
	for _, bad := range []string{DedupeCatReclaimableLocal, "nonexistent"} {
		items, err := db.ListDedupeInsights(bad, "", 10)
		if err != nil {
			t.Fatalf("ListDedupeInsights(%s) unexpected error: %v", bad, err)
		}
		if items == nil || len(items) != 0 {
			t.Fatalf("ListDedupeInsights(%s) = %#v, want empty non-nil slice", bad, items)
		}
	}

	// Source filter + limit
	s3Items, err := db.ListDedupeInsights("", sources["s3"].ID, 1)
	if err != nil {
		t.Fatalf("ListDedupeInsights(s3, limit=1) error: %v", err)
	}
	if len(s3Items) != 1 || s3Items[0].Category != DedupeCatCloudIntraDup {
		t.Fatalf("expected top S3 insight to be cloud_intra_dup, got %+v", s3Items)
	}
}

func TestDedupeBreakdownScalePerformance(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping 46k-replica scale test in -short mode")
	}
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	srcLocal, err := db.UpsertSource("Big Local", domain.SourceLocal, "/big/local", 60)
	if err != nil {
		t.Fatal(err)
	}
	srcCloud, err := db.UpsertSource("Big Cloud", domain.SourceS3OSS, "s3://big/photos", 30)
	if err != nil {
		t.Fatal(err)
	}
	famID, memID, err := db.EnsureDefaultFamily()
	if err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC().Format(time.RFC3339)
	const uniqueCount = 30000
	const multiCount = 8000 // 8000 * 2 = 16000 replicas => 46,000 replicas total

	err = db.WithBatchTx(func() error {
		stmtA, err := db.sql.Prepare(`INSERT INTO assets(id, family_id, owner_member_id, media_type, date_source, category, canonical_replica_id, primary_sha256, created_at) VALUES(?, ?, ?, 'photo', 'exif', 'family', ?, ?, ?)`)
		if err != nil {
			return err
		}
		defer stmtA.Close()
		stmtR, err := db.sql.Prepare(`INSERT INTO replicas(id, asset_id, source_id, uri, original_name, size_bytes, sha256, quality_score, status, discovered_at) VALUES(?, ?, ?, ?, ?, ?, ?, 80, 'active', ?)`)
		if err != nil {
			return err
		}
		defer stmtR.Close()

		for i := 0; i < uniqueCount; i++ {
			aid := fmt.Sprintf("ast_u_%06d", i)
			rid := fmt.Sprintf("rep_u_%06d", i)
			sha := fmt.Sprintf("sha_u_%06d", i)
			if _, err := stmtA.Exec(aid, famID, memID, rid, sha, now); err != nil {
				return err
			}
			if _, err := stmtR.Exec(rid, aid, srcLocal.ID, fmt.Sprintf("/big/local/u_%06d.jpg", i), fmt.Sprintf("u_%06d.jpg", i), 2048, sha, now); err != nil {
				return err
			}
		}
		for i := 0; i < multiCount; i++ {
			aid := fmt.Sprintf("ast_m_%06d", i)
			rid1 := fmt.Sprintf("rep_m1_%06d", i)
			rid2 := fmt.Sprintf("rep_m2_%06d", i)
			sha := fmt.Sprintf("sha_m_%06d", i)
			if _, err := stmtA.Exec(aid, famID, memID, rid1, sha, now); err != nil {
				return err
			}
			if _, err := stmtR.Exec(rid1, aid, srcLocal.ID, fmt.Sprintf("/big/local/m_%06d.jpg", i), fmt.Sprintf("m_%06d.jpg", i), 4096, sha, now); err != nil {
				return err
			}
			if i%2 == 0 {
				if _, err := stmtR.Exec(rid2, aid, srcCloud.ID, fmt.Sprintf("s3://big/photos/m_%06d.jpg", i), fmt.Sprintf("m_%06d.jpg", i), 4096, sha, now); err != nil {
					return err
				}
			} else {
				if _, err := stmtR.Exec(rid2, aid, srcLocal.ID, fmt.Sprintf("/big/local/copy/m_%06d.jpg", i), fmt.Sprintf("m_%06d.jpg", i), 4096, sha, now); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("seed 46k replicas: %v", err)
	}

	t0 := time.Now()
	bd, err := db.DedupeBreakdown("")
	bdDur := time.Since(t0)
	if err != nil {
		t.Fatalf("DedupeBreakdown() error: %v", err)
	}
	if bd.TotalMultiAssets != multiCount || bd.ReclaimableGroups != multiCount/2 || bd.CloudBackedGroups != multiCount/2 {
		t.Fatalf("unexpected scale breakdown: %+v", bd)
	}

	t1 := time.Now()
	insights, err := db.ListDedupeInsights("all", "", 60)
	insDur := time.Since(t1)
	if err != nil {
		t.Fatalf("ListDedupeInsights() error: %v", err)
	}
	if len(insights) != 60 {
		t.Fatalf("expected 60 insights, got %d", len(insights))
	}
	t.Logf("46k-replica performance: DedupeBreakdown=%v, ListDedupeInsights=%v", bdDur, insDur)
}
