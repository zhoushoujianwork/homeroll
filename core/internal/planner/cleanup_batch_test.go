package planner_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
	"github.com/zhoushoujianwork/homeroll/core/internal/media"
	"github.com/zhoushoujianwork/homeroll/core/internal/planner"
)

func TestBuildCleanupPlanWithAssetIDs_DiscardedScopeAndGuards(t *testing.T) {
	tmp := t.TempDir()
	db, err := ledger.Open(filepath.Join(tmp, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	localDir := filepath.Join(tmp, "photos")
	archiveDir := filepath.Join(tmp, "archive")
	photoLibDir := filepath.Join(tmp, "Photos Library.photoslibrary", "originals")
	for _, d := range []string{localDir, archiveDir, photoLibDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := db.SaveArchiveConfig(domain.ArchiveConfig{
		TargetKind:     domain.SourceLocal,
		TargetLocation: archiveDir,
		ScreenshotMode: "original",
		BurstMode:      "all",
		KeepOneSource:  true,
	}); err != nil {
		t.Fatal(err)
	}

	srcLocal, err := db.UpsertSource("Local", domain.SourceLocal, localDir, 80)
	if err != nil {
		t.Fatal(err)
	}
	srcArchive, err := db.UpsertSource("Archive", domain.SourceLocal, archiveDir, 70)
	if err != nil {
		t.Fatal(err)
	}
	srcPhotoLib, err := db.UpsertSource("PhotoLib", domain.SourceLocal, photoLibDir, 60)
	if err != nil {
		t.Fatal(err)
	}

	writeAndIngest := func(srcID, path, content string, tags []string) string {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		sha, err := media.HashFileSHA256(path)
		if err != nil {
			t.Fatal(err)
		}
		assetID, _, _, err := db.UpsertAssetReplica(ledger.IngestItem{
			SourceID:     srcID,
			URI:          path,
			OriginalName: filepath.Base(path),
			SizeBytes:    int64(len(content)),
			SHA256:       sha,
			MediaType:    domain.MediaPhoto,
			DateSource:   domain.DateSourceMTime,
			Category:     domain.CategoryFamily,
			QualityScore: 80,
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(tags) > 0 {
			if _, err := db.SetAssetTags(assetID, tags, nil, "user", 1.0); err != nil {
				t.Fatal(err)
			}
		}
		return assetID
	}

	selectedA := writeAndIngest(srcLocal.ID, filepath.Join(localDir, "sel_a.jpg"), "discard-selected-a", []string{"待清理"})
	selectedB := writeAndIngest(srcLocal.ID, filepath.Join(localDir, "sel_b.jpg"), "discard-selected-b-en", []string{"discard"})
	unselectedC := writeAndIngest(srcLocal.ID, filepath.Join(localDir, "unsel_c.jpg"), "discard-unselected-c", []string{"待清理"})
	untaggedD := writeAndIngest(srcLocal.ID, filepath.Join(localDir, "untagged_d.jpg"), "not-discarded-d", nil)
	inArchive := writeAndIngest(srcArchive.ID, filepath.Join(archiveDir, "archived.jpg"), "discard-in-archive", []string{"待清理"})
	inPhotoLib := writeAndIngest(srcPhotoLib.ID, filepath.Join(photoLibDir, "lib_img.jpg"), "discard-in-photolib", []string{"待清理"})

	// 1. Unfiltered (empty AssetIDs) returns all 5 discarded assets; only the 3 safe local files are trashable.
	allPlan, err := planner.BuildCleanupPlanWithOptions(db, planner.CleanupPreviewOptions{
		Scope: "discarded",
	})
	if err != nil {
		t.Fatalf("unfiltered discarded plan: %v", err)
	}
	if allPlan.GroupCount != 5 || allPlan.TrashableCount != 3 || allPlan.SkippedOfflineCount != 2 {
		t.Fatalf("unexpected unfiltered discarded plan: groups=%d trashable=%d offline=%d", allPlan.GroupCount, allPlan.TrashableCount, allPlan.SkippedOfflineCount)
	}

	// 2. Scoped by AssetIDs: includes only requested discarded assets, excludes unselectedC & untaggedD,
	// and preserves archive target & .photoslibrary protection guards.
	scopedPlan, err := planner.BuildCleanupPlanWithOptions(db, planner.CleanupPreviewOptions{
		Scope:    "discarded",
		AssetIDs: []string{selectedA, selectedB, untaggedD, inArchive, inPhotoLib, "", "  "},
	})
	if err != nil {
		t.Fatalf("scoped discarded plan: %v", err)
	}
	if scopedPlan.GroupCount != 4 {
		t.Fatalf("expected 4 groups in scoped plan (selectedA, selectedB, inArchive, inPhotoLib), got %d", scopedPlan.GroupCount)
	}
	if scopedPlan.TrashableCount != 2 {
		t.Fatalf("expected 2 trashable items (selectedA, selectedB), got %d", scopedPlan.TrashableCount)
	}
	if scopedPlan.SkippedOfflineCount != 2 {
		t.Fatalf("expected 2 skipped protected items (inArchive, inPhotoLib), got %d", scopedPlan.SkippedOfflineCount)
	}

	actionByAsset := make(map[string]string, len(scopedPlan.Groups))
	for _, g := range scopedPlan.Groups {
		if g.ClusterID == unselectedC || g.ClusterID == untaggedD {
			t.Fatalf("unexpected asset %s in scoped discarded plan", g.ClusterID)
		}
		if len(g.Redundant) != 1 {
			t.Fatalf("expected 1 candidate for %s, got %d", g.ClusterID, len(g.Redundant))
		}
		actionByAsset[g.ClusterID] = g.Redundant[0].Action
	}
	if actionByAsset[selectedA] != "move_to_trash" || actionByAsset[selectedB] != "move_to_trash" {
		t.Fatalf("expected selected safe files to be move_to_trash, got %+v", actionByAsset)
	}
	if actionByAsset[inArchive] != "skip_unverified" {
		t.Fatalf("expected archive target file to be skip_unverified, got %q", actionByAsset[inArchive])
	}
	if actionByAsset[inPhotoLib] != "skip_unverified" {
		t.Fatalf("expected .photoslibrary file to be skip_unverified, got %q", actionByAsset[inPhotoLib])
	}
}

func TestBuildCleanupPlanWithAssetIDs_ExactDuplicateScope(t *testing.T) {
	tmp := t.TempDir()
	db, err := ledger.Open(filepath.Join(tmp, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	dirA := filepath.Join(tmp, "dirA")
	dirB := filepath.Join(tmp, "dirB")
	if err := os.MkdirAll(dirA, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dirB, 0o755); err != nil {
		t.Fatal(err)
	}

	srcA, err := db.UpsertSource("Main", domain.SourceLocal, dirA, 90)
	if err != nil {
		t.Fatal(err)
	}
	srcB, err := db.UpsertSource("Copy", domain.SourceLocal, dirB, 50)
	if err != nil {
		t.Fatal(err)
	}

	addDupCluster := func(name, content string) string {
		p1 := filepath.Join(dirA, name)
		p2 := filepath.Join(dirB, name)
		if err := os.WriteFile(p1, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p2, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		sha, err := media.HashFileSHA256(p1)
		if err != nil {
			t.Fatal(err)
		}
		aid1, _, _, err := db.UpsertAssetReplica(ledger.IngestItem{
			SourceID:     srcA.ID,
			URI:          p1,
			OriginalName: name,
			SizeBytes:    int64(len(content)),
			SHA256:       sha,
			MediaType:    domain.MediaPhoto,
			DateSource:   domain.DateSourceMTime,
			Category:     domain.CategoryFamily,
			QualityScore: 90,
		})
		if err != nil {
			t.Fatal(err)
		}
		aid2, _, _, err := db.UpsertAssetReplica(ledger.IngestItem{
			SourceID:     srcB.ID,
			URI:          p2,
			OriginalName: name,
			SizeBytes:    int64(len(content)),
			SHA256:       sha,
			MediaType:    domain.MediaPhoto,
			DateSource:   domain.DateSourceMTime,
			Category:     domain.CategoryFamily,
			QualityScore: 70,
		})
		if err != nil {
			t.Fatal(err)
		}
		if aid1 != aid2 {
			t.Fatalf("expected duplicate pair to share asset ID, got %s vs %s", aid1, aid2)
		}
		return aid1
	}

	cluster1 := addDupCluster("dup1.jpg", "exact-cluster-1-payload")
	cluster2 := addDupCluster("dup2.jpg", "exact-cluster-2-payload")
	cluster3 := addDupCluster("dup3.jpg", "exact-cluster-3-payload")

	// 1. Unfiltered returns all 3 clusters.
	allPlan, err := planner.BuildCleanupPlanWithOptions(db, planner.CleanupPreviewOptions{
		Scope: "exact",
	})
	if err != nil {
		t.Fatal(err)
	}
	if allPlan.GroupCount != 3 || allPlan.TrashableCount != 3 {
		t.Fatalf("expected 3 exact clusters, got groups=%d trashable=%d", allPlan.GroupCount, allPlan.TrashableCount)
	}

	// 2. Scoped exact, all, and everything filter exact clusters strictly to selected AssetIDs.
	for _, scope := range []string{"exact", "all", "everything"} {
		plan, err := planner.BuildCleanupPlanWithOptions(db, planner.CleanupPreviewOptions{
			Scope:    scope,
			AssetIDs: []string{cluster1, cluster3, "", "ast_missing"},
		})
		if err != nil {
			t.Fatalf("scope=%s: %v", scope, err)
		}
		if plan.GroupCount != 2 || plan.TrashableCount != 2 {
			t.Fatalf("scope=%s: expected 2 exact groups & 2 trashable, got groups=%d trashable=%d", scope, plan.GroupCount, plan.TrashableCount)
		}
		got := map[string]bool{}
		for _, g := range plan.Groups {
			got[g.ClusterID] = true
		}
		if !got[cluster1] || !got[cluster3] || got[cluster2] {
			t.Fatalf("scope=%s: unexpected cluster set %+v", scope, got)
		}
	}
}
