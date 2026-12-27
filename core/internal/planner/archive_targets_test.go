package planner_test

import (
	"context"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhoushoujianwork/homeroll/core/internal/connector"
	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
	"github.com/zhoushoujianwork/homeroll/core/internal/planner"
)

func TestDualArchiveUsesSingleLocalReplicaForRemoteMaster(t *testing.T) {
	dir := t.TempDir()
	db, err := ledger.Open(filepath.Join(dir, "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	source := filepath.Join(dir, "src")
	if err := os.Mkdir(source, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(source, "IMG_20250101_200000.jpg")
	if err := os.WriteFile(path, []byte("album"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := connector.ScanLocalDirectory(db, "Mac", domain.SourceLocal, source); err != nil {
		t.Fatal(err)
	}
	assets, err := db.ListAssets(10)
	if err != nil || len(assets) != 1 {
		t.Fatal(assets, err)
	}
	src, err := db.UpsertSource("Other", domain.SourceApplePhotos, "apple-photos://library", 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, hash := range []string{assets[0].PrimarySHA256, strings.Repeat("a", 64)} {
		if _, _, _, err := db.UpsertAssetReplica(ledger.IngestItem{SourceID: src.ID, URI: "apple-photos://" + hash, OriginalName: "remote.jpg", SizeBytes: 5, SHA256: hash, QualityScore: 10000, MediaType: domain.MediaPhoto, Category: domain.CategoryFamily}); err != nil {
			t.Fatal(err)
		}
	}
	assets, err = db.ListAssets(10)
	if err != nil || len(assets) != 2 || !strings.HasPrefix(assets[0].CanonicalURI, "apple-photos://") || !strings.HasPrefix(assets[1].CanonicalURI, "apple-photos://") {
		t.Fatal("expected two remote masters", assets, err)
	}
	plans, err := planner.BuildArchiveTargets(db, domain.ArchiveConfig{TargetKind: domain.ArchiveBoth, TargetLocation: t.TempDir(), CloudLocation: "s3+https://example/path/mybucket/homeroll-archive", BurstMode: "all", ScreenshotMode: "original"})
	if err != nil || len(plans) != 2 {
		t.Fatal(plans, err)
	}
	for _, p := range plans {
		if p.CopyCount != 1 || p.NonLocalCount != 1 || p.TotalItems != 2 {
			t.Fatalf("wrong target selection %+v", p)
		}
		for _, item := range p.Items {
			if item.TargetRelPath != "" && item.SourceURI != path {
				t.Fatalf("unexpected source %+v", item)
			}
		}
	}
	got, err := planner.ApplyLocalTarget(context.Background(), db, plans[0], true, nil)
	if err != nil || got.CopiedCount != 1 || got.SkippedNonLocal != 1 || len(got.Errors) > 0 {
		t.Fatal(got, err)
	}
}

func TestArchiveScreenshotCollisionAndChangedSource(t *testing.T) {
	dir := t.TempDir()
	db, err := ledger.Open(filepath.Join(dir, "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for i, sub := range []string{"first", "other"} {
		folder := filepath.Join(dir, "src", sub)
		if err := os.MkdirAll(folder, 0700); err != nil {
			t.Fatal(err)
		}
		f, err := os.Create(filepath.Join(folder, "Screenshot_20250101_120000.png"))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, makeTestImage(150+i, 70)); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := connector.ScanLocalDirectory(db, "Mac", domain.SourceLocal, filepath.Join(dir, "src")); err != nil {
		t.Fatal(err)
	}
	cfg := domain.ArchiveConfig{TargetKind: domain.SourceLocal, TargetLocation: t.TempDir(), BurstMode: "all", ScreenshotMode: "compress"}
	plans, err := planner.BuildArchiveTargets(db, cfg)
	if err != nil || len(plans) != 1 || plans[0].CompressCount != 2 {
		t.Fatal(plans, err)
	}
	dest := filepath.Join(cfg.TargetLocation, plans[0].Items[0].TargetRelPath)
	if err := os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dest, []byte("previous"), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := planner.ApplyLocalTarget(context.Background(), db, plans[0], true, nil)
	if err != nil || got.CompressedCount != 2 || got.SkippedExisting != 0 || len(got.Errors) > 0 {
		t.Fatal(got, err)
	}
	records, err := db.ListArchivedRecords(cfg.TargetLocation, 10)
	if err != nil || len(records) != 2 || records[0].DestAbsPath == records[1].DestAbsPath {
		t.Fatal(records, err)
	}
	if b, err := os.ReadFile(dest); err != nil || string(b) != "previous" {
		t.Fatal("existing file replaced", err)
	}
	got, err = planner.ApplyLocalTarget(context.Background(), db, plans[0], true, nil)
	if err != nil || got.SkippedExisting != 2 || got.BytesWritten != 0 {
		t.Fatal(got, err)
	}
	cfg.TargetLocation = t.TempDir()
	cfg.ScreenshotMode = "original"
	plans, err = planner.BuildArchiveTargets(db, cfg)
	if err != nil {
		t.Fatal(err)
	}
	item := plans[0].Items[0]
	if err := os.WriteFile(item.SourceURI, make([]byte, item.SizeBytes), 0600); err != nil {
		t.Fatal(err)
	}
	got, err = planner.ApplyLocalTarget(context.Background(), db, plans[0], true, nil)
	if err != nil || got.CopiedCount != 1 || len(got.Errors) != 1 {
		t.Fatal(got, err)
	}
}

func TestCloudAndDualModesBlockOldArchiveCleanup(t *testing.T) {
	db, _ := cleanupPairs(t)
	cfg, err := db.SaveArchiveConfig(domain.ArchiveConfig{TargetKind: domain.SourceLocal, TargetLocation: t.TempDir(), BurstMode: "all", ScreenshotMode: "original", KeepOneSource: true})
	if err != nil {
		t.Fatal(err)
	}
	plans, err := planner.BuildArchiveTargets(db, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := planner.ApplyLocalTarget(context.Background(), db, plans[0], true, nil); err != nil || got.CopiedCount != 2 {
		t.Fatal(got, err)
	}
	preview, err := planner.BuildPostAlignCleanupPlan(db, "", nil)
	if err != nil || preview.TrashableCount != 2 {
		t.Fatal(preview, err)
	}
	cand := preview.Groups[0].Redundant[0]
	item := planner.CleanupActionItem{ReplicaID: cand.ReplicaID, KeepReplicaID: cand.KeepReplicaID, KeepArchivePath: cand.KeepArchivePath, ClusterKind: "post_align"}
	cfg.Cloud = &domain.ArchiveCloud{Endpoint: "https://example.org", Bucket: "test"}
	cfg.CloudLocation = "s3+https://example.org/virtual/test/homeroll-archive"
	for _, kind := range []domain.SourceKind{domain.ArchiveBoth, domain.SourceS3OSS} {
		cfg.TargetKind = kind
		if _, err := db.SaveArchiveConfig(cfg); err != nil {
			t.Fatal(err)
		}
		if _, err := planner.BuildPostAlignCleanupPlan(db, cfg.TargetLocation, nil); err == nil {
			t.Fatal("accepted cleanup for", kind)
		}
		expectSkipped(t, db, item)
		archiveOnly := item
		archiveOnly.KeepReplicaID = ""
		expectSkipped(t, db, archiveOnly)
	}
}
