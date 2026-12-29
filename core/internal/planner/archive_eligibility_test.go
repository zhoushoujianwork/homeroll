package planner_test

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	"github.com/zhoushoujianwork/rollmori/core/internal/planner"
)

func TestArchiveEligibilityForLegacyLibraryPaths(t *testing.T) {
	db, err := ledger.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	root := t.TempDir()
	src, err := db.UpsertSource("Local", domain.SourceLocal, root, 1)
	if err != nil {
		t.Fatal(err)
	}
	lib := filepath.Join(root, "Old.photoslibrary")
	if err := os.Mkdir(lib, 0700); err != nil {
		t.Fatal(err)
	}
	// Seed old ledger entries directly: modern directory scans skip these packages.
	add := func(dir, name, data string, quality int) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if name != "missing.jpg" {
			if err := os.WriteFile(path, []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
		}
		_, _, _, err := db.UpsertAssetReplica(ledger.IngestItem{
			SourceID: src.ID, URI: path, OriginalName: name, MediaType: domain.MediaPhoto, Category: domain.CategoryFamily,
			SizeBytes: int64(len(data)), SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(data))), QualityScore: quality,
		})
		if err != nil {
			t.Fatal(err)
		}
		return path
	}
	add(lib, "internal.jpg", "protected", 100)
	add(root, "missing.jpg", "missing", 10)
	unavailable := 2
	alias := filepath.Join(root, "alias")
	if err := os.Symlink(lib, alias); err == nil {
		add(alias, "hidden.jpg", "hidden", 10)
		unavailable++
	} else {
		t.Logf("directory symlinks unavailable: %v", err)
	}
	add(lib, "master.jpg", "shared", 100)
	fallback := add(root, "export.jpg", "shared", 1)
	normal := add(root, "normal.jpg", "normal", 10)
	const bytes = int64(len("shared") + len("normal"))
	for _, kind := range []domain.SourceKind{domain.SourceLocal, domain.ArchiveBoth} {
		t.Run(string(kind), func(t *testing.T) {
			cfg := domain.ArchiveConfig{TargetKind: kind, TargetLocation: t.TempDir(), CloudLocation: "s3+https://example/bucket/archive", BurstMode: "all", ScreenshotMode: "original"}
			plans, err := planner.BuildArchiveTargets(db, cfg)
			want := 1
			if kind == domain.ArchiveBoth {
				want++
			}
			if err != nil || len(plans) != want {
				t.Fatalf("got %d plans, want %d: %v", len(plans), want, err)
			}
			for _, p := range plans {
				if p.CopyCount != 2 || p.NonLocalCount != unavailable || p.EstimatedWriteBytes != bytes {
					t.Errorf("%s: copies=%d unavailable=%d bytes=%d", p.TargetKind, p.CopyCount, p.NonLocalCount, p.EstimatedWriteBytes)
				}
				for _, item := range p.Items {
					if item.TargetRelPath != "" && item.SourceURI != fallback && item.SourceURI != normal {
						t.Errorf("ineligible path selected: %s", item.SourceURI)
					}
				}
			}
			work, pending, minRequired := planner.AutoPlan(plans[0])
			if pending != 2 || len(work.Items) != 2 || minRequired != work.Items[0].SizeBytes || work.TotalCopyBytes != bytes {
				t.Errorf("automatic plan: pending=%d selected=%d minRequired=%d totalBytes=%d", pending, len(work.Items), minRequired, work.TotalCopyBytes)
			}
			res, err := planner.ApplyLocalTarget(context.Background(), db, plans[0], true, nil)
			if err != nil || len(res.Errors) != 0 || res.SkippedNonLocal != unavailable || res.CopiedCount != 2 || res.BytesWritten != bytes {
				t.Errorf("local apply: %+v, %v", res, err)
			}
		})
	}
}
