package connector

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
)

func writeTestPhoto(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestScanLocalSkipsPhotoLibrariesAndNestedChildSources(t *testing.T) {
	db, err := ledger.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	picturesRoot := t.TempDir()
	inboxChild := filepath.Join(picturesRoot, "HomeRoll Mobile Inbox", "iPhone 17")
	browseChild := filepath.Join(picturesRoot, "照片浏览库")
	photosLibOrig := filepath.Join(picturesRoot, "Photos Library.photoslibrary", "originals", "A")
	photosLibDeriv := filepath.Join(picturesRoot, "Photos Library.photoslibrary", "resources", "derivatives", "A")

	writeTestPhoto(t, filepath.Join(picturesRoot, "standalone.jpg"), "standalone-photo-bytes")
	writeTestPhoto(t, filepath.Join(inboxChild, "2026-12", "IMG_9360.JPG"), "mobile-sync-photo-1")
	writeTestPhoto(t, filepath.Join(browseChild, "2025", "IMG_2025.jpg"), "browse-lib-photo-1")
	writeTestPhoto(t, filepath.Join(photosLibOrig, "ORIG_1.jpeg"), "photos-lib-orig-bytes")
	writeTestPhoto(t, filepath.Join(photosLibDeriv, "ORIG_1_1_105_c.jpeg"), "photos-lib-deriv-bytes")

	// 1. Connect child sources first (matching real usage: mobile inbox + photo browse dir).
	if _, err := ScanLocalDirectory(db, "手机直传 · iPhone 17", domain.SourceLocal, inboxChild); err != nil {
		t.Fatal(err)
	}
	if _, err := ScanLocalDirectory(db, "图片 / 照片浏览库", domain.SourceLocal, browseChild); err != nil {
		t.Fatal(err)
	}

	// 2. Connect parent Pictures folder: must skip both child sources AND .photoslibrary.
	parentStats, err := ScanLocalDirectory(db, "本机图片目录 (Pictures)", domain.SourceLocal, picturesRoot)
	if err != nil {
		t.Fatal(err)
	}
	if parentStats.MediaIndexed != 1 || parentStats.NewAssets != 1 || parentStats.DuplicateHits != 0 {
		t.Fatalf("expected parent to index only standalone.jpg, got %+v", parentStats)
	}

	// 3. Simulate a new photo arriving via phone sync, then rescanning parent Pictures.
	writeTestPhoto(t, filepath.Join(inboxChild, "2026-12", "IMG_9361.JPG"), "mobile-sync-photo-2")
	if _, err := ScanLocalDirectory(db, "手机直传 · iPhone 17", domain.SourceLocal, inboxChild); err != nil {
		t.Fatal(err)
	}
	parentRescan, err := ScanLocalDirectory(db, "本机图片目录 (Pictures)", domain.SourceLocal, picturesRoot)
	if err != nil {
		t.Fatal(err)
	}
	if parentRescan.MediaIndexed != 1 || parentRescan.DuplicateHits != 0 {
		t.Fatalf("parent rescan must not create overlap duplicates for newly synced mobile photo: %+v", parentRescan)
	}

	sum, err := db.Summary()
	if err != nil {
		t.Fatal(err)
	}
	if sum.AssetsCount != 4 || sum.ReplicasCount != 4 {
		t.Fatalf("expected 4 unique assets and 4 replicas (zero overlap, zero photoslibrary), got assets=%d replicas=%d", sum.AssetsCount, sum.ReplicasCount)
	}
	if sum.DedupeBreakdown == nil || sum.DedupeBreakdown.OverlapGroups != 0 || sum.DedupeBreakdown.ProtectedGroups != 0 {
		t.Fatalf("expected zero overlap and zero photoslibrary protected groups, got %+v", sum.DedupeBreakdown)
	}
}

func TestScanLocalPrunesStalePhotosLibraryAndOverlapReplicasReadOnly(t *testing.T) {
	db, err := ledger.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	picturesRoot := t.TempDir()
	inboxChild := filepath.Join(picturesRoot, "HomeRoll Mobile Inbox", "iPhone 17")
	standalonePath := filepath.Join(picturesRoot, "family.jpg")
	mobilePhotoPath := filepath.Join(inboxChild, "IMG_9374.JPG")
	derivPath := filepath.Join(picturesRoot, "Photos Library.photoslibrary", "resources", "derivatives", "9", "thumb_1_105_c.jpeg")

	writeTestPhoto(t, standalonePath, "family-real-photo")
	writeTestPhoto(t, mobilePhotoPath, "mobile-real-photo")
	writeTestPhoto(t, derivPath, "apple-deriv-cache")

	parentSrc, err := db.UpsertSource("Pictures", domain.SourceLocal, picturesRoot, 60)
	if err != nil {
		t.Fatal(err)
	}
	childSrc, err := db.UpsertSource("手机直传 · iPhone 17", domain.SourceLocal, inboxChild, 65)
	if err != nil {
		t.Fatal(err)
	}

	// Seed legacy polluted replicas in parentSrc (as indexed by older HomeRoll builds).
	if _, _, _, err := db.UpsertAssetReplica(ledger.IngestItem{
		SourceID: parentSrc.ID, URI: derivPath, OriginalName: "thumb_1_105_c.jpeg",
		SizeBytes: int64(len("apple-deriv-cache")), SHA256: "sha_deriv_only", MediaType: domain.MediaPhoto,
		PerceptualHash: "5a2d49381e04bfde", QualityScore: 50,
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := db.UpsertAssetReplica(ledger.IngestItem{
		SourceID: childSrc.ID, URI: mobilePhotoPath, OriginalName: "IMG_9374.JPG",
		SizeBytes: int64(len("mobile-real-photo")), SHA256: "sha_mobile_shared", MediaType: domain.MediaPhoto,
		PerceptualHash: "5a2d49381e04bfde", QualityScore: 70,
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := db.UpsertAssetReplica(ledger.IngestItem{
		SourceID: parentSrc.ID, URI: mobilePhotoPath, OriginalName: "IMG_9374.JPG",
		SizeBytes: int64(len("mobile-real-photo")), SHA256: "sha_mobile_shared", MediaType: domain.MediaPhoto,
		PerceptualHash: "5a2d49381e04bfde", QualityScore: 60,
	}); err != nil {
		t.Fatal(err)
	}

	// Before rescan: ListSimilarClusters must already ignore the .photoslibrary derivative.
	similarBefore, err := db.ListSimilarClusters(8)
	if err != nil {
		t.Fatal(err)
	}
	if len(similarBefore) != 0 {
		t.Fatalf("expected ListSimilarClusters to ignore .photoslibrary derivative, got %d groups", len(similarBefore))
	}

	// Rescan parent Pictures: must prune stale .photoslibrary + child overlap replicas from SQLite ONLY.
	if _, err := ScanLocalDirectory(db, "Pictures", domain.SourceLocal, picturesRoot); err != nil {
		t.Fatal(err)
	}

	// Verify disk files were NEVER modified or deleted (read-only invariant).
	for _, p := range []string{standalonePath, mobilePhotoPath, derivPath} {
		if _, statErr := os.Stat(p); statErr != nil {
			t.Fatalf("expected file on disk to stay untouched: %s (%v)", p, statErr)
		}
	}

	sum, err := db.Summary()
	if err != nil {
		t.Fatal(err)
	}
	// Expected: 2 assets (family.jpg in Pictures + IMG_9374.JPG in iPhone 17), 2 replicas, 0 overlaps.
	if sum.AssetsCount != 2 || sum.ReplicasCount != 2 {
		t.Fatalf("expected 2 clean assets and 2 replicas after prune, got assets=%d replicas=%d", sum.AssetsCount, sum.ReplicasCount)
	}
	if sum.DedupeBreakdown == nil || sum.DedupeBreakdown.TotalExtraReplicas != 0 {
		t.Fatalf("expected zero stale duplicates after prune, got %+v", sum.DedupeBreakdown)
	}
}
