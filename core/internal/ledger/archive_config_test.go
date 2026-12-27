package ledger_test

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
)

func TestArchiveConfigPersistenceAndStats(t *testing.T) {
	tmp := t.TempDir()
	db, err := ledger.Open(filepath.Join(tmp, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	// 1. Default config before any row is saved
	defCfg, err := db.GetArchiveConfig()
	if err != nil {
		t.Fatalf("GetArchiveConfig default: %v", err)
	}
	if defCfg.Configured || defCfg.TargetKind != domain.SourceLocal ||
		defCfg.ScreenshotMode != "compress" || defCfg.ScreenshotQuality != 78 ||
		defCfg.ScreenshotMaxEdge != 1920 || defCfg.BurstMode != "best_only" || !defCfg.KeepOneSource {
		t.Fatalf("unexpected default archive config: %+v", defCfg)
	}

	// Add a screenshot asset to verify live screenshot stats & savings estimate
	src, err := db.UpsertSource("Mac", domain.SourceLocal, tmp, 80)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := db.UpsertAssetReplica(ledger.IngestItem{
		SourceID:     src.ID,
		URI:          filepath.Join(tmp, "Screenshot_1.png"),
		OriginalName: "Screenshot_1.png",
		SizeBytes:    1_000_000,
		SHA256:       "aaaa1111bbbb2222cccc3333dddd4444eeee5555ffff6666aaaa1111bbbb2222",
		MediaType:    domain.MediaPhoto,
		CaptureTime:  time.Now().UTC(),
		DateSource:   domain.DateSourceMTime,
		Category:     domain.CategoryScreenshot,
		QualityScore: 80,
	}); err != nil {
		t.Fatal(err)
	}

	// 2. Save config with out-of-range quality to verify clamping & persisting keep_one_source=false
	saved, err := db.SaveArchiveConfig(domain.ArchiveConfig{
		TargetKind:        domain.SourceLocal,
		TargetLocation:    "/Volumes/Backup/HomeRoll-Archive",
		VolumeName:        "Backup",
		ScreenshotMode:    "compress",
		ScreenshotQuality: 30, // should clamp to 55
		ScreenshotMaxEdge: 2560,
		BurstMode:         "best_only",
		KeepOneSource:     false,
	})
	if err != nil {
		t.Fatalf("SaveArchiveConfig: %v", err)
	}
	if !saved.Configured || saved.ScreenshotQuality != 55 || saved.ScreenshotMaxEdge != 2560 || saved.VolumeName != "Backup" || saved.KeepOneSource {
		t.Fatalf("unexpected saved config: %+v", saved)
	}
	if saved.ScreenshotCount != 1 || saved.ScreenshotBytes != 1_000_000 || saved.EstimatedScreenshotSavings != 720_000 {
		t.Fatalf("unexpected live screenshot stats: count=%d bytes=%d est=%d", saved.ScreenshotCount, saved.ScreenshotBytes, saved.EstimatedScreenshotSavings)
	}

	// 3. MarkArchiveAligned updates last_aligned_at & last_plan_id
	if err := db.MarkArchiveAligned("pln_abc123"); err != nil {
		t.Fatalf("MarkArchiveAligned: %v", err)
	}
	afterAlign, err := db.GetArchiveConfig()
	if err != nil {
		t.Fatal(err)
	}
	if afterAlign.LastPlanID != "pln_abc123" || afterAlign.LastAlignedAt == nil {
		t.Fatalf("expected last_plan_id & last_aligned_at set, got %+v", afterAlign)
	}

	// 4. Switching screenshot_mode to "original" zeroes estimated savings while preserving last_plan_id & persisting keep_one_source=true
	updated, err := db.SaveArchiveConfig(domain.ArchiveConfig{
		TargetKind:        domain.SourceLocal,
		TargetLocation:    afterAlign.TargetLocation,
		VolumeName:        afterAlign.VolumeName,
		ScreenshotMode:    "original",
		ScreenshotQuality: 120, // should clamp to 95
		ScreenshotMaxEdge: 0,
		BurstMode:         "all",
		KeepOneSource:     true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.ScreenshotQuality != 95 || updated.ScreenshotMaxEdge != 0 || updated.BurstMode != "all" ||
		updated.EstimatedScreenshotSavings != 0 || updated.LastPlanID != "pln_abc123" || !updated.KeepOneSource {
		t.Fatalf("unexpected updated config: %+v", updated)
	}
}
