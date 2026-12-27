package planner_test

import (
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

func TestAlignedPlanCompressScreenshotAndBestOnlyBurst(t *testing.T) {
	tmp := t.TempDir()
	db, err := ledger.Open(filepath.Join(tmp, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	srcDir := filepath.Join(tmp, "photos")
	archiveDir := filepath.Join(tmp, "aligned_archive")
	_ = os.MkdirAll(srcDir, 0o755)

	// Save an archive config so MarkArchiveAligned updates last_plan_id
	if _, err := db.SaveArchiveConfig(domain.ArchiveConfig{
		TargetKind:        domain.SourceLocal,
		TargetLocation:    archiveDir,
		VolumeName:        "TestDisk",
		ScreenshotMode:    "compress",
		ScreenshotQuality: 78,
		ScreenshotMaxEdge: 1920,
		BurstMode:         "best_only",
	}); err != nil {
		t.Fatal(err)
	}

	// 1. Create a large 2400x1400 textured PNG screenshot (realistic Retina capture size)
	ssPath := filepath.Join(srcDir, "Screenshot_20250901_120000.png")
	ssImg := image.NewRGBA(image.Rect(0, 0, 2400, 1400))
	var seed uint32 = 0x9e3779b9
	for y := 0; y < 1400; y++ {
		for x := 0; x < 2400; x++ {
			seed ^= seed << 13
			seed ^= seed >> 17
			seed ^= seed << 5
			n := uint8(seed & 0x1f)
			ssImg.SetRGBA(x, y, color.RGBA{
				R: uint8((x*180)/2400) + n,
				G: uint8((y*170)/1400) + (n >> 1),
				B: uint8(((x+y)*90)/3800) + n,
				A: 255,
			})
		}
	}
	ssFile, _ := os.Create(ssPath)
	_ = png.Encode(ssFile, ssImg)
	_ = ssFile.Close()

	// 2. Create 3 burst shots (consecutively numbered within 2s, shot 2 is highest quality/largest)
	b1 := filepath.Join(srcDir, "IMG_3001.jpg")
	b2 := filepath.Join(srcDir, "IMG_3002.jpg")
	b3 := filepath.Join(srcDir, "IMG_3003.jpg")
	for _, spec := range []struct {
		path string
		w, h int
		q    int
	}{
		{b1, 400, 300, 60},
		{b2, 800, 600, 95},
		{b3, 400, 300, 65},
	} {
		f, _ := os.Create(spec.path)
		_ = jpeg.Encode(f, makeTestImage(spec.w, spec.h), &jpeg.Options{Quality: spec.q})
		_ = f.Close()
	}

	srcLocal, err := db.UpsertSource("Local", domain.SourceLocal, srcDir, 90)
	if err != nil {
		t.Fatal(err)
	}
	srcApple, err := db.UpsertSource("Apple", domain.SourceApplePhotos, "apple-photos://library", 80)
	if err != nil {
		t.Fatal(err)
	}

	capTime := time.Date(2025, 9, 1, 12, 0, 0, 0, time.UTC)
	ssInfo, _ := os.Stat(ssPath)
	_, _, _, err = db.UpsertAssetReplica(ledger.IngestItem{
		SourceID:     srcLocal.ID,
		URI:          ssPath,
		OriginalName: filepath.Base(ssPath),
		SizeBytes:    ssInfo.Size(),
		SHA256:       "aaaa000000000000000000000000000000000000000000000000000000000001",
		Width:        2400,
		Height:       1400,
		MediaType:    domain.MediaPhoto,
		CaptureTime:  capTime,
		DateSource:   domain.DateSourceFilename,
		DateReliable: true,
		Category:     domain.CategoryScreenshot,
		QualityScore: 80,
	})
	if err != nil {
		t.Fatal(err)
	}

	for idx, spec := range []struct {
		path string
		sha  string
		w, h int
		qual int
	}{
		{b1, "bbbb000000000000000000000000000000000000000000000000000000000001", 400, 300, 70},
		{b2, "bbbb000000000000000000000000000000000000000000000000000000000002", 800, 600, 95},
		{b3, "bbbb000000000000000000000000000000000000000000000000000000000003", 400, 300, 75},
	} {
		st, _ := os.Stat(spec.path)
		_, _, _, err = db.UpsertAssetReplica(ledger.IngestItem{
			SourceID:     srcLocal.ID,
			URI:          spec.path,
			OriginalName: filepath.Base(spec.path),
			SizeBytes:    st.Size(),
			SHA256:       spec.sha,
			Width:        spec.w,
			Height:       spec.h,
			MediaType:    domain.MediaPhoto,
			CaptureTime:  capTime.Add(time.Duration(idx) * time.Second),
			DateSource:   domain.DateSourceEXIF,
			DateReliable: true,
			BurstID:      "BURST_ALIGN_1",
			Category:     domain.CategoryFamily,
			QualityScore: spec.qual,
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	// 3. Remote non-local asset (must increment SkippedNonLocal cleanly without adding Errors)
	_, _, _, err = db.UpsertAssetReplica(ledger.IngestItem{
		SourceID:     srcApple.ID,
		URI:          "apple-photos://asset/remote1",
		OriginalName: "IMG_REMOTE.HEIC",
		SizeBytes:    500000,
		SHA256:       "cccc000000000000000000000000000000000000000000000000000000000001",
		MediaType:    domain.MediaPhoto,
		CaptureTime:  capTime,
		DateSource:   domain.DateSourceEXIF,
		DateReliable: true,
		Category:     domain.CategoryFamily,
		QualityScore: 80,
	})
	if err != nil {
		t.Fatal(err)
	}

	plan, err := planner.BuildArchivePlanWithOptions(db, domain.SourceLocal, archiveDir, true, planner.PlanOptions{
		ScreenshotMode:    "compress",
		ScreenshotQuality: 78,
		ScreenshotMaxEdge: 1920,
		BurstMode:         "best_only",
	})
	if err != nil {
		t.Fatalf("BuildArchivePlanWithOptions: %v", err)
	}
	if plan.CompressCount != 1 || plan.BurstSkippedCount != 2 || plan.CopyCount != 2 || plan.EstimatedSavedBytes <= 0 {
		t.Fatalf("unexpected aligned plan summary: compress=%d burstSkip=%d copy=%d saved=%d",
			plan.CompressCount, plan.BurstSkippedCount, plan.CopyCount, plan.EstimatedSavedBytes)
	}
	var foundCompressRel string
	for _, it := range plan.Items {
		if it.Action == domain.ActionArchiveCompress {
			foundCompressRel = it.TargetRelPath
		}
	}
	if !strings.HasPrefix(foundCompressRel, "Screenshots/2025/09/") || !strings.HasSuffix(foundCompressRel, ".jpg") {
		t.Fatalf("unexpected compressed screenshot target_rel_path: %q", foundCompressRel)
	}

	// Execute with progress callback
	progressCalls := 0
	res1, err := planner.ApplyLocalPlanWithProgress(context.Background(), db, plan.ID, true, func(p planner.ApplyProgress) {
		progressCalls++
	})
	if err != nil {
		t.Fatalf("ApplyLocalPlanWithProgress: %v", err)
	}
	if progressCalls == 0 {
		t.Fatalf("expected progress callback to be called")
	}
	if res1.CopiedCount != 1 || res1.CompressedCount != 1 || res1.SkippedBurst != 2 || res1.SkippedNonLocal != 1 || len(res1.Errors) != 0 {
		t.Fatalf("unexpected apply result: %+v", res1)
	}
	if res1.BytesSaved <= 0 {
		t.Fatalf("expected positive bytes_saved from PNG screenshot compression, got %d", res1.BytesSaved)
	}

	// Verify compressed JPEG exists and was resized to 1920 max edge
	outJPEG := filepath.Join(archiveDir, filepath.FromSlash(foundCompressRel))
	fOut, err := os.Open(outJPEG)
	if err != nil {
		t.Fatalf("expected compressed screenshot at %s: %v", outJPEG, err)
	}
	decImg, fmtName, err := image.Decode(fOut)
	_ = fOut.Close()
	if err != nil || fmtName != "jpeg" || decImg.Bounds().Dx() != 1920 {
		t.Fatalf("unexpected compressed output: fmt=%s bounds=%v err=%v", fmtName, decImg.Bounds(), err)
	}

	// Verify MarkArchiveAligned persisted last_plan_id
	cfgAfter, err := db.GetArchiveConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfgAfter.LastPlanID != plan.ID || cfgAfter.LastAlignedAt == nil {
		t.Fatalf("expected archive config last_plan_id=%s, got %+v", plan.ID, cfgAfter)
	}

	// Second apply must be 100% idempotent
	res2, err := planner.ApplyLocalPlanWithProgress(context.Background(), db, plan.ID, true, nil)
	if err != nil {
		t.Fatalf("second idempotent apply: %v", err)
	}
	if res2.CopiedCount != 0 || res2.CompressedCount != 0 || res2.SkippedExisting != 2 || res2.SkippedBurst != 2 || res2.SkippedNonLocal != 1 {
		t.Fatalf("unexpected idempotent re-apply result: %+v", res2)
	}

	// Cancelled context must abort immediately
	cancelCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := planner.ApplyLocalPlanWithProgress(cancelCtx, db, plan.ID, true, nil); err == nil {
		t.Fatalf("expected cancelled context error")
	}
}
