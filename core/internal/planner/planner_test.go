package planner_test

import (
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
