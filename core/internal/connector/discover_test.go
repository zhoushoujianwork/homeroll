package connector

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
)

func TestDiscoverLocalIncrementalRescanAndDelete(t *testing.T) {
	tmp := t.TempDir()
	db, err := ledger.Open(filepath.Join(tmp, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	// Create 3 realistic subdirectories under a test root
	root := filepath.Join(tmp, "scanroot")
	albumDir := filepath.Join(root, "2026家庭出游")
	yikeDir := filepath.Join(root, "一刻相册导出")
	takeoutDir := filepath.Join(root, "Takeout")
	_ = os.MkdirAll(albumDir, 0o755)
	_ = os.MkdirAll(yikeDir, 0o755)
	_ = os.MkdirAll(takeoutDir, 0o755)

	_ = os.WriteFile(filepath.Join(albumDir, "IMG_20260201_100000.jpg"), []byte("photo-alpha-content"), 0o644)
	_ = os.WriteFile(filepath.Join(albumDir, "IMG_20260202_100000.heic"), []byte("photo-beta-content"), 0o644)
	_ = os.WriteFile(filepath.Join(yikeDir, "IMG_20260201_100000.jpg"), []byte("photo-alpha-content"), 0o644)
	_ = os.WriteFile(filepath.Join(takeoutDir, "IMG_20260303.jpg"), []byte("photo-gamma"), 0o644)
	_ = os.WriteFile(filepath.Join(takeoutDir, "IMG_20260303.jpg.supplemental-metadata.json"), []byte(`{"photoTakenTime":{"timestamp":"1772524800"}}`), 0o644)

	// 1. Discover candidates
	candidates, err := DiscoverLocalCandidates(db, []string{root})
	if err != nil {
		t.Fatalf("DiscoverLocalCandidates: %v", err)
	}
	foundKinds := map[domain.SourceKind]bool{}
	for _, c := range candidates {
		foundKinds[c.Kind] = true
	}
	if !foundKinds[domain.SourceLocal] || !foundKinds[domain.SourceYiKeImport] || !foundKinds[domain.SourceGooglePhotos] {
		t.Fatalf("expected local, yike-import, and google-photos candidates, got %+v", candidates)
	}

	// 2. Scan albumDir and yikeDir
	s1, err := ScanLocalDirectory(db, "家庭出游", domain.SourceLocal, albumDir)
	if err != nil {
		t.Fatalf("ScanLocalDirectory 1: %v", err)
	}
	if s1.MediaIndexed != 2 || s1.NewAssets != 2 || s1.SkippedUnchanged != 0 {
		t.Fatalf("unexpected first scan stats: %+v", s1)
	}

	s2, err := ScanLocalDirectory(db, "一刻导出", domain.SourceYiKeImport, yikeDir)
	if err != nil {
		t.Fatalf("ScanLocalDirectory 2: %v", err)
	}
	if s2.DuplicateHits != 1 {
		t.Fatalf("expected 1 cross-source duplicate hit, got %+v", s2)
	}

	// 3. Incremental rescan should skip unchanged files without re-hashing
	_ = os.WriteFile(filepath.Join(albumDir, "IMG_20260205_120000.jpg"), []byte("photo-delta-new"), 0o644)
	report, err := RescanLocalSources(db, "")
	if err != nil {
		t.Fatalf("RescanLocalSources: %v", err)
	}
	if report.SourcesRescanned != 2 || report.SkippedUnchanged != 3 || report.NewAssets != 1 {
		t.Fatalf("unexpected incremental rescan report: %+v", report)
	}

	// 4. Re-discovery must omit connected sources, including their media in a parent probe.
	candidates2, err := DiscoverLocalCandidates(db, []string{root})
	if err != nil {
		t.Fatalf("DiscoverLocalCandidates 2: %v", err)
	}
	for _, c := range candidates2 {
		if c.Path == albumDir || c.Path == yikeDir || c.AlreadyConnected || c.MediaCount != 1 || len(c.SampleNames) != 1 || c.SampleNames[0] != "IMG_20260303.jpg" {
			t.Fatalf("connected media leaked into candidate %+v", c)
		}
	}
	if len(candidates2) == 0 {
		t.Fatal("unconnected Takeout folder disappeared")
	}

	// 5. DeleteSource removes only index rows (never files) and cleans up orphan assets while keeping shared assets
	remRep, remOrphans, err := db.DeleteSource(s1.SourceID)
	if err != nil {
		t.Fatalf("DeleteSource: %v", err)
	}
	if remRep != 3 || remOrphans != 2 {
		t.Fatalf("expected 3 replicas removed and 2 orphan assets removed (1 shared with yike), got rep=%d orphans=%d", remRep, remOrphans)
	}
	if _, statErr := os.Stat(filepath.Join(albumDir, "IMG_20260201_100000.jpg")); statErr != nil {
		t.Fatalf("DeleteSource MUST NOT touch user files on disk: %v", statErr)
	}
}

func TestIngestApplePhotosBatchPerformance(t *testing.T) {
	tmp := t.TempDir()
	db, err := ledger.Open(filepath.Join(tmp, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	const n = 2000
	recs := make([]ApplePhotoRecord, 0, n)
	for i := 0; i < n; i++ {
		recs = append(recs, ApplePhotoRecord{
			LocalIdentifier:  fmt.Sprintf("PH-UUID-%06d/L0/001", i),
			MediaType:        "photo",
			CreationDate:     "2026-06-15T10:00:00Z",
			PixelWidth:       4032,
			PixelHeight:      3024,
			OriginalFilename: fmt.Sprintf("IMG_%04d.HEIC", i),
		})
	}
	start := time.Now()
	stats, err := IngestApplePhotosRecords(db, "Mac 苹果相册", recs)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("IngestApplePhotosRecords: %v", err)
	}
	if stats.MediaIndexed != n || stats.NewAssets != n {
		t.Fatalf("expected %d indexed/new, got %+v", n, stats)
	}
	if elapsed > 3*time.Second {
		t.Fatalf("batch ingest of %d Apple Photos took too long: %v", n, elapsed)
	}
}
