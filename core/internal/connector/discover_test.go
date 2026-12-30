package connector

import (
	"fmt"

	"path/filepath"
	"testing"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
)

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
