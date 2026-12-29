package planner_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	"github.com/zhoushoujianwork/rollmori/core/internal/planner"
)

func TestArchiveTrialSelectionAndLimits(t *testing.T) {
	dir := t.TempDir()
	db, err := ledger.Open(filepath.Join(dir, "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	src, err := db.UpsertSource("Photos", domain.SourceLocal, dir, 80)
	if err != nil {
		t.Fatal(err)
	}

	// Sparse fixtures exercise the actual source-byte limit without reading
	// their contents or creating a destination during the dry run.
	const mib = 1 << 20
	date := time.Date(2026, 5, 20, 0, 0, 0, 0, time.UTC)
	add := func(name string, size int64, kind domain.MediaType, category domain.AssetCategory) {
		t.Helper()
		path := filepath.Join(dir, name)
		if name != "missing.jpg" {
			if err := os.WriteFile(path, nil, 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Truncate(path, size); err != nil {
				t.Fatal(err)
			}
		}
		date = date.Add(-24 * time.Hour)
		_, _, _, err := db.UpsertAssetReplica(ledger.IngestItem{
			SourceID: src.ID, URI: path, OriginalName: name, SizeBytes: size, SHA256: fmt.Sprintf("%064x", date.Unix()),
			MediaType: kind, Category: category, CaptureTime: date, DateSource: domain.DateSourceEXIF,
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	add("missing.jpg", mib, domain.MediaPhoto, domain.CategoryFamily)
	add("movie.mp4", mib, domain.MediaVideo, domain.CategoryFamily)
	add("raw.dng", mib, domain.MediaRAW, domain.CategoryFamily)
	add("receipt.png", mib, domain.MediaPhoto, domain.CategoryNonPhoto)
	add("oversize.jpg", 101*mib, domain.MediaPhoto, domain.CategoryFamily)
	add("a.png", 80*mib, domain.MediaPhoto, domain.CategoryScreenshot)
	add("b.jpg", 21*mib, domain.MediaPhoto, domain.CategoryFamily)
	add("c.jpg", 20*mib, domain.MediaPhoto, domain.CategoryFamily)
	for i := 0; i < 12; i++ {
		add(fmt.Sprintf("image%d.jpg", i), mib, domain.MediaPhoto, domain.CategoryFamily)
	}

	cfg := domain.ArchiveConfig{TargetKind: domain.SourceLocal, TargetLocation: filepath.Join(dir, "out"), BurstMode: "all", ScreenshotMode: "compress"}
	trial := func() domain.SyncPlan {
		t.Helper()
		plans, err := planner.BuildLocalArchiveTrial(db, cfg)
		if err != nil || len(plans) != 1 {
			t.Fatal(plans, err)
		}
		p := plans[0]
		if p.TotalItems != len(p.Items) || p.TotalItems != p.CopyCount+p.CompressCount || p.SkipCount+p.NonLocalCount+p.QuarantineCount+p.AlreadyArchivedCount+p.BurstSkippedCount != 0 {
			t.Fatal(p)
		}
		return p
	}
	p := trial()
	if p.TotalItems != 2 || p.CopyCount != 1 || p.CompressCount != 1 || p.TotalCopyBytes != 20*mib ||
		p.EstimatedWriteBytes != 40*mib || p.EstimatedSavedBytes != 60*mib ||
		filepath.Base(p.Items[0].SourceURI) != "a.png" || filepath.Base(p.Items[1].SourceURI) != "c.jpg" {
		t.Fatal(p)
	}
	cfg.ScreenshotMode = "skip"
	p = trial()
	if p.TotalItems != 10 || p.CopyCount != 10 || p.TotalCopyBytes != 49*mib || p.EstimatedWriteBytes != 49*mib {
		t.Fatal(p)
	}
	if _, err := os.Stat(cfg.TargetLocation); !os.IsNotExist(err) {
		t.Fatalf("preview created a destination: %v", err)
	}
	for _, k := range []domain.SourceKind{domain.ArchiveBoth, domain.SourceS3OSS} {
		cfg.TargetKind = k
		if _, err := planner.BuildLocalArchiveTrial(db, cfg); err == nil {
			t.Fatalf("trial accepted %v", k)
		}
	}
}

func TestArchiveCancelReportsCurrentFileAndPreservesCompletedWrites(t *testing.T) {
	db, _ := cleanupPairs(t)
	cfg := domain.ArchiveConfig{TargetKind: domain.SourceLocal, TargetLocation: t.TempDir(), BurstMode: "all", ScreenshotMode: "original"}
	plans, err := planner.BuildLocalArchiveTrial(db, cfg)
	if err != nil || len(plans) != 1 || plans[0].TotalItems != 2 {
		t.Fatal(plans, err)
	}
	plan := plans[0]
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var last planner.ApplyProgress
	res, err := planner.ApplyLocalTarget(ctx, db, plan, true, func(p planner.ApplyProgress) {
		last = p
		if p.CurrentFile == filepath.Base(plan.Items[1].SourceURI) && p.ProcessedItems == 1 {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) || res.CopiedCount != 1 || res.Status != "cancelled" ||
		last.CurrentFile != "" || last.ProcessedItems != 1 || last.CopiedCount != 1 {
		t.Fatal(res, last, err)
	}
	retry, err := planner.BuildLocalArchiveTrial(db, cfg)
	if err != nil || len(retry) != 1 || retry[0].TotalItems != 1 || retry[0].Items[0].AssetID != plan.Items[1].AssetID {
		t.Fatal(retry, err)
	}
}
