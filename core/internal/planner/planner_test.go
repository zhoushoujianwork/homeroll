package planner_test

import (
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/zhoushoujianwork/homeroll/core/internal/connector"
	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
	"github.com/zhoushoujianwork/homeroll/core/internal/planner"
)

func TestMultiSourceScanDedupeAndPlan(t *testing.T) {
	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "ledger.db")
	db, err := ledger.Open(dbPath)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	macDir := filepath.Join(tmp, "mac_export")
	yikeDir := filepath.Join(tmp, "yike_export")
	_ = os.MkdirAll(macDir, 0o755)
	_ = os.MkdirAll(yikeDir, 0o755)

	sharedBytes := []byte("exact-same-family-photo-payload-2025")
	if err := os.WriteFile(filepath.Join(macDir, "IMG_20250412_120000.HEIC"), sharedBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(macDir, "Screenshot_20250413.png"), []byte("screen-capture-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Duplicate copy in YiKe export with less reliable filename
	if err := os.WriteFile(filepath.Join(yikeDir, "yike_backup_copy.jpg"), sharedBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	// Unique YiKe video
	if err := os.WriteFile(filepath.Join(yikeDir, "VID_20240101_090000.MP4"), []byte("family-video-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}

	s1, err := connector.ScanLocalDirectory(db, "Mac Archive", domain.SourceLocal, macDir)
	if err != nil {
		t.Fatalf("scan macDir: %v", err)
	}
	if s1.MediaIndexed != 2 || s1.NewAssets != 2 {
		t.Fatalf("unexpected mac scan stats: %+v", s1)
	}

	s2, err := connector.ScanLocalDirectory(db, "YiKe Export", domain.SourceYiKeImport, yikeDir)
	if err != nil {
		t.Fatalf("scan yikeDir: %v", err)
	}
	if s2.MediaIndexed != 2 || s2.DuplicateHits != 1 || s2.NewAssets != 1 {
		t.Fatalf("unexpected yike scan stats: %+v", s2)
	}

	clusters, err := db.ListDuplicateClusters()
	if err != nil {
		t.Fatalf("list clusters: %v", err)
	}
	if len(clusters) != 1 || clusters[0].ReplicaCount != 2 {
		t.Fatalf("expected 1 duplicate cluster with 2 replicas, got: %+v", clusters)
	}
	// Canonical master must be the higher-priority Mac Archive copy.
	canonical, err := db.GetReplicaByID(clusters[0].CanonicalID)
	if err != nil {
		t.Fatalf("get canonical: %v", err)
	}
	if canonical.OriginalName != "IMG_20250412_120000.HEIC" {
		t.Fatalf("expected canonical master to be Mac HEIC, got %s", canonical.OriginalName)
	}

	plan, err := planner.BuildArchivePlan(db, domain.SourceGooglePhotos, "GooglePhotos/Family", true)
	if err != nil {
		t.Fatalf("build plan: %v", err)
	}
	if plan.CopyCount != 2 || plan.QuarantineCount != 1 || plan.SkipCount != 1 {
		t.Fatalf("unexpected plan counts: copy=%d quarantine=%d skip=%d", plan.CopyCount, plan.QuarantineCount, plan.SkipCount)
	}
}

func makeTestImage(w, h int) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r := uint8((x * 220) / w)
			g := uint8((y * 190) / h)
			b := uint8(((w - x) * 170) / w)
			if y > h/2 && x > w/3 && x < (2*w)/3 {
				r, g, b = 30, 110, 60
			}
			img.SetRGBA(x, y, color.RGBA{R: r, G: g, B: b, A: 255})
		}
	}
	return img
}

func TestVisualSimilarityAndIdempotentApplyPlan(t *testing.T) {
	tmp := t.TempDir()
	db, err := ledger.Open(filepath.Join(tmp, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	macDir := filepath.Join(tmp, "mac")
	yikeDir := filepath.Join(tmp, "yike")
	archiveDir := filepath.Join(tmp, "archive_out")
	_ = os.MkdirAll(macDir, 0o755)
	_ = os.MkdirAll(yikeDir, 0o755)

	// High-res original PNG in Mac source
	fHi, _ := os.Create(filepath.Join(macDir, "IMG_20250808_100000.png"))
	_ = png.Encode(fHi, makeTestImage(640, 480))
	_ = fHi.Close()

	// Compressed smaller JPEG of the same scene in YiKe source (different SHA-256, same visual dHash)
	fLo, _ := os.Create(filepath.Join(yikeDir, "yike_compressed.jpg"))
	_ = jpeg.Encode(fLo, makeTestImage(240, 180), &jpeg.Options{Quality: 50})
	_ = fLo.Close()

	if _, err := connector.ScanLocalDirectory(db, "Mac", domain.SourceLocal, macDir); err != nil {
		t.Fatal(err)
	}
	if _, err := connector.ScanLocalDirectory(db, "YiKe", domain.SourceYiKeImport, yikeDir); err != nil {
		t.Fatal(err)
	}

	simClusters, err := db.ListSimilarClusters(8)
	if err != nil {
		t.Fatalf("ListSimilarClusters: %v", err)
	}
	if len(simClusters) != 1 || len(simClusters[0].Members) != 2 {
		t.Fatalf("expected 1 visual similar cluster with 2 members, got %+v", simClusters)
	}
	if simClusters[0].Members[0].Replica.OriginalName != "IMG_20250808_100000.png" {
		t.Fatalf("expected high-res Mac PNG to win as recommended master, got %s", simClusters[0].Members[0].Replica.OriginalName)
	}

	plan, err := planner.BuildArchivePlan(db, domain.SourceLocal, archiveDir, true)
	if err != nil {
		t.Fatal(err)
	}

	// Must refuse without confirm=true
	if _, err := planner.ApplyLocalPlan(db, plan.ID, false); err == nil {
		t.Fatalf("expected error when confirm=false")
	}

	// First apply copies files
	res1, err := planner.ApplyLocalPlan(db, plan.ID, true)
	if err != nil {
		t.Fatalf("first apply failed: %v", err)
	}
	if res1.CopiedCount != 2 || res1.SkippedExisting != 0 {
		t.Fatalf("unexpected first apply result: %+v", res1)
	}

	// Second apply must be 100% idempotent (skip already existing identical files)
	res2, err := planner.ApplyLocalPlan(db, plan.ID, true)
	if err != nil {
		t.Fatalf("second apply failed: %v", err)
	}
	if res2.CopiedCount != 0 || res2.SkippedExisting != 2 {
		t.Fatalf("expected idempotent second apply to skip 2 existing files, got %+v", res2)
	}
}
