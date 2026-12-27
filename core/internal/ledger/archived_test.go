package ledger_test

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
)

func TestArchiveIndexCRUDAndSearchFilters(t *testing.T) {
	tmp := t.TempDir()
	db, err := ledger.Open(filepath.Join(tmp, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	src, err := db.UpsertSource("Local", domain.SourceLocal, filepath.Join(tmp, "src"), 90)
	if err != nil {
		t.Fatal(err)
	}

	capTime := time.Date(2026, 4, 10, 12, 0, 0, 0, time.UTC)
	a1, r1, _, err := db.UpsertAssetReplica(ledger.IngestItem{
		SourceID:     src.ID,
		URI:          filepath.Join(tmp, "src", "IMG_001.jpg"),
		OriginalName: "IMG_001.jpg",
		SizeBytes:    2048,
		SHA256:       "1111111111111111111111111111111111111111111111111111111111111111",
		MediaType:    domain.MediaPhoto,
		CaptureTime:  capTime,
		DateSource:   domain.DateSourceEXIF,
		DateReliable: true,
		Category:     domain.CategoryFamily,
		QualityScore: 90,
	})
	if err != nil {
		t.Fatal(err)
	}
	a2, _, _, err := db.UpsertAssetReplica(ledger.IngestItem{
		SourceID:     src.ID,
		URI:          filepath.Join(tmp, "src", "IMG_002.jpg"),
		OriginalName: "IMG_002.jpg",
		SizeBytes:    4096,
		SHA256:       "2222222222222222222222222222222222222222222222222222222222222222",
		MediaType:    domain.MediaPhoto,
		CaptureTime:  capTime.Add(time.Minute),
		DateSource:   domain.DateSourceEXIF,
		DateReliable: true,
		Category:     domain.CategoryFamily,
		QualityScore: 90,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Initially 0 archived assets
	sum0, err := db.Summary()
	if err != nil {
		t.Fatal(err)
	}
	if sum0.ArchivedAssetsCount != 0 {
		t.Fatalf("expected archived_assets_count=0 initially, got %d", sum0.ArchivedAssetsCount)
	}

	// Upsert record for a1 with trailing slash in target_location to verify filepath.Clean normalization
	targetDir := filepath.Join(tmp, "MyArchive")
	t1 := time.Date(2026, 4, 15, 8, 30, 0, 0, time.UTC)
	destAbs := filepath.Join(targetDir, "FamilyArchive", "2026", "04", "IMG_001.jpg")
	if err := db.UpsertArchivedRecord(domain.ArchivedRecord{
		AssetID:        a1,
		ReplicaID:      r1,
		PrimarySHA256:  "1111111111111111111111111111111111111111111111111111111111111111",
		TargetKind:     domain.SourceLocal,
		TargetLocation: targetDir + string(filepath.Separator),
		DestRelPath:    "FamilyArchive/2026/04/IMG_001.jpg",
		DestAbsPath:    destAbs,
		Compressed:     false,
		SourceBytes:    2048,
		WrittenBytes:   2048,
		SavedBytes:     0,
		PlanID:         "pln_test1",
		ArchivedAt:     t1,
	}); err != nil {
		t.Fatalf("UpsertArchivedRecord: %v", err)
	}

	// Upsert same (asset_id, target_location) again -> must update in place without creating duplicates
	t2 := t1.Add(5 * time.Minute)
	if err := db.UpsertArchivedRecord(domain.ArchivedRecord{
		AssetID:        a1,
		ReplicaID:      r1,
		PrimarySHA256:  "1111111111111111111111111111111111111111111111111111111111111111",
		TargetKind:     domain.SourceLocal,
		TargetLocation: targetDir,
		DestRelPath:    "FamilyArchive/2026/04/IMG_001.jpg",
		DestAbsPath:    destAbs,
		Compressed:     false,
		SourceBytes:    2048,
		WrittenBytes:   2048,
		SavedBytes:     0,
		PlanID:         "pln_test2",
		ArchivedAt:     t2,
	}); err != nil {
		t.Fatalf("UpsertArchivedRecord update: %v", err)
	}

	// Check lookup maps for target (with uncleaned path)
	byID, bySHA, err := db.ListArchivedAssetIDsForTarget(targetDir + "/.")
	if err != nil {
		t.Fatalf("ListArchivedAssetIDsForTarget: %v", err)
	}
	if len(byID) != 1 || byID[a1].PlanID != "pln_test2" {
		t.Fatalf("unexpected byID map: %+v", byID)
	}
	if len(bySHA) != 1 || bySHA["1111111111111111111111111111111111111111111111111111111111111111"].AssetID != a1 {
		t.Fatalf("unexpected bySHA map: %+v", bySHA)
	}

	// Summary count
	sum1, err := db.Summary()
	if err != nil {
		t.Fatal(err)
	}
	if sum1.ArchivedAssetsCount != 1 {
		t.Fatalf("expected archived_assets_count=1, got %d", sum1.ArchivedAssetsCount)
	}

	// ListArchivedRecords filtered & unfiltered
	recs, err := db.ListArchivedRecords(targetDir, 50)
	if err != nil || len(recs) != 1 || recs[0].DestAbsPath != destAbs {
		t.Fatalf("unexpected ListArchivedRecords: err=%v recs=%+v", err, recs)
	}
	otherRecs, err := db.ListArchivedRecords(filepath.Join(tmp, "OtherTarget"), 50)
	if err != nil || len(otherRecs) != 0 {
		t.Fatalf("expected 0 records for other target, got err=%v recs=%+v", err, otherRecs)
	}

	// SearchAssets: default returns both with archived metadata populated on a1 only
	allAssets, err := db.SearchAssets(ledger.AssetQuery{Limit: 50})
	if err != nil || len(allAssets) != 2 {
		t.Fatalf("expected 2 assets, got err=%v len=%d", err, len(allAssets))
	}
	foundArchived := 0
	for _, a := range allAssets {
		if a.ID == a1 {
			if !a.Archived || a.ArchivedAt == nil || a.ArchivedPath != destAbs {
				t.Fatalf("expected archived metadata on a1, got %+v", a)
			}
			foundArchived++
		} else if a.ID == a2 {
			if a.Archived || a.ArchivedAt != nil || a.ArchivedPath != "" {
				t.Fatalf("expected unarchived metadata on a2, got %+v", a)
			}
		}
	}
	if foundArchived != 1 {
		t.Fatalf("expected 1 archived asset in default search, got %d", foundArchived)
	}

	// SearchAssets with ExcludeArchived: true -> returns only a2
	unarchived, err := db.SearchAssets(ledger.AssetQuery{ExcludeArchived: true, Limit: 50})
	if err != nil || len(unarchived) != 1 || unarchived[0].ID != a2 {
		t.Fatalf("expected only a2 with ExcludeArchived=true, got err=%v assets=%+v", err, unarchived)
	}

	// SearchAssets with OnlyArchived: true -> returns only a1
	onlyArch, err := db.SearchAssets(ledger.AssetQuery{OnlyArchived: true, Limit: 50})
	if err != nil || len(onlyArch) != 1 || onlyArch[0].ID != a1 || !onlyArch[0].Archived {
		t.Fatalf("expected only a1 with OnlyArchived=true, got err=%v assets=%+v", err, onlyArch)
	}

	// Batched GetArchivedInfoForAssets picks latest record across multiple targets
	targetDir2 := filepath.Join(tmp, "SecondArchive")
	destAbs2 := filepath.Join(targetDir2, "FamilyArchive", "2026", "04", "IMG_001.jpg")
	t3 := t2.Add(10 * time.Minute)
	if err := db.UpsertArchivedRecord(domain.ArchivedRecord{
		AssetID:        a1,
		ReplicaID:      r1,
		PrimarySHA256:  "1111111111111111111111111111111111111111111111111111111111111111",
		TargetKind:     domain.SourceLocal,
		TargetLocation: targetDir2,
		DestRelPath:    "FamilyArchive/2026/04/IMG_001.jpg",
		DestAbsPath:    destAbs2,
		PlanID:         "pln_test3",
		ArchivedAt:     t3,
	}); err != nil {
		t.Fatal(err)
	}
	// Distinct asset count is still 1
	cnt, err := db.CountArchivedAssets()
	if err != nil || cnt != 1 {
		t.Fatalf("expected distinct archived assets=1, got err=%v cnt=%d", err, cnt)
	}
	infoMap, err := db.GetArchivedInfoForAssets([]string{a1, a2, a1})
	if err != nil {
		t.Fatal(err)
	}
	if len(infoMap) != 1 || infoMap[a1].DestAbsPath != destAbs2 {
		t.Fatalf("expected latest archived record from targetDir2, got %+v", infoMap)
	}
}
