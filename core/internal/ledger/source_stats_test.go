package ledger

import (
	"testing"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
)

func assertSourceStats(t *testing.T, summary domain.LedgerSummary, sourceID string, want domain.SourceStats) {
	t.Helper()
	for _, s := range summary.Sources {
		if s.ID != sourceID {
			continue
		}
		if s.Stats == nil {
			t.Fatalf("source %s (%s) has nil Stats in Summary()", s.Name, s.ID)
		}
		if *s.Stats != want {
			t.Fatalf("source %s (%s) stats mismatch:\n got:  %+v\n want: %+v", s.Name, s.ID, *s.Stats, want)
		}
		return
	}
	t.Fatalf("source %s not found in summary.Sources", sourceID)
}

func assertGlobalSourceStatsInvariants(t *testing.T, summary domain.LedgerSummary) {
	t.Helper()
	var sumTotal, sumContributed, sumDuplicates int
	for _, s := range summary.Sources {
		if s.Stats == nil {
			t.Fatalf("source %s (%s) has nil Stats in Summary()", s.Name, s.ID)
		}
		sumTotal += s.Stats.TotalItems
		sumContributed += s.Stats.ContributedAssets
		sumDuplicates += s.Stats.DuplicateItems
		if s.Stats.DuplicateItems != s.Stats.TotalItems-s.Stats.ContributedAssets {
			t.Fatalf("source %s DuplicateItems=%d != TotalItems(%d)-ContributedAssets(%d)",
				s.Name, s.Stats.DuplicateItems, s.Stats.TotalItems, s.Stats.ContributedAssets)
		}
		if s.Stats.ContributedAssets > s.Stats.UniqueAssets {
			t.Fatalf("source %s ContributedAssets(%d) > UniqueAssets(%d)",
				s.Name, s.Stats.ContributedAssets, s.Stats.UniqueAssets)
		}
		if s.Stats.ExclusiveAssets > s.Stats.ContributedAssets {
			t.Fatalf("source %s ExclusiveAssets(%d) > ContributedAssets(%d)",
				s.Name, s.Stats.ExclusiveAssets, s.Stats.ContributedAssets)
		}
	}
	if sumTotal != summary.ReplicasCount {
		t.Fatalf("SUM(TotalItems)=%d != summary.ReplicasCount=%d", sumTotal, summary.ReplicasCount)
	}
	if sumContributed != summary.AssetsCount {
		t.Fatalf("SUM(ContributedAssets)=%d != summary.AssetsCount=%d", sumContributed, summary.AssetsCount)
	}
	wantDuplicates := summary.ReplicasCount - summary.AssetsCount
	if sumDuplicates != wantDuplicates {
		t.Fatalf("SUM(DuplicateItems)=%d != ReplicasCount-AssetsCount=%d", sumDuplicates, wantDuplicates)
	}
}

func TestSourceStatsEmptySourceAndListSourcesLightweight(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	emptySrc, err := db.UpsertSource("Empty Folder", domain.SourceLocal, "/photos/empty", 50)
	if err != nil {
		t.Fatal(err)
	}

	// ListSources must remain lightweight without attaching Stats.
	listed, err := db.ListSources()
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 1 || listed[0].Stats != nil {
		t.Fatalf("expected ListSources() to leave Stats nil, got %+v", listed)
	}

	summary, err := db.Summary()
	if err != nil {
		t.Fatal(err)
	}
	assertSourceStats(t, summary, emptySrc.ID, domain.SourceStats{})
	assertGlobalSourceStatsInvariants(t, summary)
}

func TestSourceStatsMultiSourceRescanTrashRestoreAndDelete(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	srcA, err := db.UpsertSource("Local A", domain.SourceLocal, "/photos/a", 80)
	if err != nil {
		t.Fatal(err)
	}
	srcB, err := db.UpsertSource("Local B", domain.SourceLocal, "/photos/b", 60)
	if err != nil {
		t.Fatal(err)
	}
	srcC, err := db.UpsertSource("OSS Cloud C", domain.SourceS3OSS, "s3://family-bucket/photos", 40)
	if err != nil {
		t.Fatal(err)
	}
	srcEmpty, err := db.UpsertSource("Empty D", domain.SourceLocal, "/photos/empty", 20)
	if err != nil {
		t.Fatal(err)
	}

	baseTime := time.Date(2025, 5, 1, 10, 0, 0, 0, time.UTC)
	ingest := func(sourceID, uri, name, sha string, size int64, quality int) (string, string) {
		t.Helper()
		aid, rid, _, err := db.UpsertAssetReplica(IngestItem{
			SourceID:     sourceID,
			URI:          uri,
			OriginalName: name,
			SizeBytes:    size,
			SHA256:       sha,
			MediaType:    domain.MediaPhoto,
			CaptureTime:  baseTime,
			DateSource:   domain.DateSourceEXIF,
			DateReliable: true,
			Category:     domain.CategoryFamily,
			QualityScore: quality,
		})
		if err != nil {
			t.Fatalf("UpsertAssetReplica(%s, %s): %v", sourceID, uri, err)
		}
		return aid, rid
	}

	// Source A: assets 1 (exclusive), 2 (shared with B), 3 (shared with C)
	ingest(srcA.ID, "/photos/a/IMG_001.jpg", "IMG_001.jpg", "sha-1", 1000, 90)
	_, repA2ID := ingest(srcA.ID, "/photos/a/IMG_002.jpg", "IMG_002.jpg", "sha-2", 2000, 90)
	ingest(srcA.ID, "/photos/a/IMG_003.jpg", "IMG_003.jpg", "sha-3", 3000, 90)

	// Source B: overlaps A (asset 2), new asset 4 + intra-source duplicate of asset 4, new asset 5 (later shared with C)
	ingest(srcB.ID, "/photos/b/IMG_002.jpg", "IMG_002.jpg", "sha-2", 2000, 80)
	ingest(srcB.ID, "/photos/b/IMG_004.jpg", "IMG_004.jpg", "sha-4", 4000, 80)
	ingest(srcB.ID, "/photos/b/copy/IMG_004.jpg", "IMG_004.jpg", "sha-4", 4000, 75)
	ingest(srcB.ID, "/photos/b/IMG_005.jpg", "IMG_005.jpg", "sha-5", 5000, 80)

	// Source C (S3/OSS): overlaps A (asset 3) & B (asset 5), cloud-only asset 6 + intra-source dup, cloud-only asset 7
	ingest(srcC.ID, "s3://family-bucket/photos/IMG_003.jpg", "IMG_003.jpg", "sha-3", 3000, 70)
	ingest(srcC.ID, "s3://family-bucket/photos/IMG_005.jpg", "IMG_005.jpg", "sha-5", 5000, 70)
	ingest(srcC.ID, "s3://family-bucket/photos/IMG_006.jpg", "IMG_006.jpg", "sha-6", 6000, 70)
	ingest(srcC.ID, "s3://family-bucket/photos/dup/IMG_006.jpg", "IMG_006.jpg", "sha-6", 6000, 65)
	ingest(srcC.ID, "s3://family-bucket/photos/IMG_007.jpg", "IMG_007.jpg", "sha-7", 7000, 70)

	wantInitialA := domain.SourceStats{
		TotalItems:        3,
		UniqueAssets:      3,
		ContributedAssets: 3,
		DuplicateItems:    0,
		ExclusiveAssets:   1, // sha-1
		TotalBytes:        6000,
	}
	wantInitialB := domain.SourceStats{
		TotalItems:        4,
		UniqueAssets:      3, // sha-2, sha-4, sha-5
		ContributedAssets: 2, // sha-4, sha-5
		DuplicateItems:    2, // sha-2 (cross-source) + copy of sha-4 (intra-source)
		ExclusiveAssets:   1, // sha-4
		TotalBytes:        15000,
	}
	wantInitialC := domain.SourceStats{
		TotalItems:        5,
		UniqueAssets:      4, // sha-3, sha-5, sha-6, sha-7
		ContributedAssets: 2, // sha-6, sha-7
		DuplicateItems:    3, // sha-3, sha-5, dup of sha-6
		ExclusiveAssets:   2, // sha-6, sha-7
		TotalBytes:        27000,
	}

	summary, err := db.Summary()
	if err != nil {
		t.Fatal(err)
	}
	if summary.AssetsCount != 7 || summary.ReplicasCount != 12 {
		t.Fatalf("unexpected global counts: assets=%d replicas=%d", summary.AssetsCount, summary.ReplicasCount)
	}
	assertSourceStats(t, summary, srcA.ID, wantInitialA)
	assertSourceStats(t, summary, srcB.ID, wantInitialB)
	assertSourceStats(t, summary, srcC.ID, wantInitialC)
	assertSourceStats(t, summary, srcEmpty.ID, domain.SourceStats{})
	assertGlobalSourceStatsInvariants(t, summary)

	// 1. Rescanning / re-upserting an existing replica in source A must preserve A's ContributedAssets (rowid stability).
	_, rescanRepA2ID := ingest(srcA.ID, "/photos/a/IMG_002.jpg", "IMG_002.jpg", "sha-2", 2000, 95)
	if rescanRepA2ID != repA2ID {
		t.Fatalf("expected rescan to update existing replica %s in-place, got %s", repA2ID, rescanRepA2ID)
	}
	summaryAfterRescan, err := db.Summary()
	if err != nil {
		t.Fatal(err)
	}
	assertSourceStats(t, summaryAfterRescan, srcA.ID, wantInitialA)
	assertSourceStats(t, summaryAfterRescan, srcB.ID, wantInitialB)
	assertSourceStats(t, summaryAfterRescan, srcC.ID, wantInitialC)
	assertGlobalSourceStatsInvariants(t, summaryAfterRescan)

	// 2. Trashing source A's replica of sha-2 must re-attribute sha-2 to source B (both Contributed and Exclusive).
	repA2, err := db.GetReplicaByID(repA2ID)
	if err != nil {
		t.Fatal(err)
	}
	cleanupLog, err := db.MarkReplicaTrashed(repA2, "/photos/.HomeRoll-Trash/IMG_002.jpg", "test trash")
	if err != nil {
		t.Fatal(err)
	}

	summaryAfterTrash, err := db.Summary()
	if err != nil {
		t.Fatal(err)
	}
	assertSourceStats(t, summaryAfterTrash, srcA.ID, domain.SourceStats{
		TotalItems:        2,
		UniqueAssets:      2,
		ContributedAssets: 2,
		DuplicateItems:    0,
		ExclusiveAssets:   1, // sha-1
		TotalBytes:        4000,
	})
	assertSourceStats(t, summaryAfterTrash, srcB.ID, domain.SourceStats{
		TotalItems:        4,
		UniqueAssets:      3,
		ContributedAssets: 3, // sha-2 re-attributed to B, plus sha-4, sha-5
		DuplicateItems:    1, // only intra-source copy of sha-4
		ExclusiveAssets:   2, // sha-2 and sha-4
		TotalBytes:        15000,
	})
	assertSourceStats(t, summaryAfterTrash, srcC.ID, wantInitialC)
	assertGlobalSourceStatsInvariants(t, summaryAfterTrash)

	// 3. Restoring cleanup log must restore original rowid-based attribution to source A.
	if _, err := db.MarkCleanupLogRestored(cleanupLog.ID); err != nil {
		t.Fatal(err)
	}
	summaryAfterRestore, err := db.Summary()
	if err != nil {
		t.Fatal(err)
	}
	assertSourceStats(t, summaryAfterRestore, srcA.ID, wantInitialA)
	assertSourceStats(t, summaryAfterRestore, srcB.ID, wantInitialB)
	assertSourceStats(t, summaryAfterRestore, srcC.ID, wantInitialC)
	assertGlobalSourceStatsInvariants(t, summaryAfterRestore)

	// 4. Deleting source A removes orphan sha-1 and re-attributes sha-2 -> B and sha-3 -> C.
	removedReplicas, removedOrphans, err := db.DeleteSource(srcA.ID)
	if err != nil {
		t.Fatal(err)
	}
	if removedReplicas != 3 || removedOrphans != 1 {
		t.Fatalf("unexpected DeleteSource result: removedReplicas=%d removedOrphans=%d", removedReplicas, removedOrphans)
	}

	summaryAfterDelete, err := db.Summary()
	if err != nil {
		t.Fatal(err)
	}
	if summaryAfterDelete.AssetsCount != 6 || summaryAfterDelete.ReplicasCount != 9 {
		t.Fatalf("unexpected counts after deleting A: assets=%d replicas=%d",
			summaryAfterDelete.AssetsCount, summaryAfterDelete.ReplicasCount)
	}
	assertSourceStats(t, summaryAfterDelete, srcB.ID, domain.SourceStats{
		TotalItems:        4,
		UniqueAssets:      3,
		ContributedAssets: 3, // sha-2, sha-4, sha-5
		DuplicateItems:    1, // intra-source copy of sha-4
		ExclusiveAssets:   2, // sha-2, sha-4
		TotalBytes:        15000,
	})
	assertSourceStats(t, summaryAfterDelete, srcC.ID, domain.SourceStats{
		TotalItems:        5,
		UniqueAssets:      4,
		ContributedAssets: 3, // sha-3 (re-attributed from A), sha-6, sha-7
		DuplicateItems:    2, // sha-5 (owned by B) + dup of sha-6
		ExclusiveAssets:   3, // sha-3, sha-6, sha-7
		TotalBytes:        27000,
	})
	assertSourceStats(t, summaryAfterDelete, srcEmpty.ID, domain.SourceStats{})
	assertGlobalSourceStatsInvariants(t, summaryAfterDelete)
}
