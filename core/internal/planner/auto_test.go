package planner

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
)

func TestAutoArchiveScope(t *testing.T) {
	db, err := ledger.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	root := t.TempDir()
	source := filepath.Join(root, "photos")
	target := filepath.Join(root, "archive")
	if err := os.Mkdir(source, 0700); err != nil {
		t.Fatal(err)
	}
	first, err := db.UpsertSource("a", domain.SourceLocal, source, 1)
	if err != nil {
		t.Fatal(err)
	}
	cfg := domain.ArchiveConfig{Configured: true, TargetKind: domain.SourceLocal, TargetLocation: target}
	scope, err := InspectAutoScope(db, cfg)
	if err != nil || scope.Volume == "" || scope.Sources == "" {
		t.Fatal("valid new folder", err)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatal("preview created archive")
	}
	if err := os.Mkdir(target, 0700); err != nil {
		t.Fatal(err)
	}
	if err := db.MarkSourceScanned(first.ID); err != nil {
		t.Fatal(err)
	}
	if next, err := InspectAutoScope(db, cfg); err != nil || next != scope {
		t.Fatal("creating destination or rescanning changed scope", err)
	}
	if _, err := db.UpsertSource("b", domain.SourceLocal, filepath.Join(root, "other"), 1); err != nil {
		t.Fatal(err)
	}
	if next, err := InspectAutoScope(db, cfg); err != nil || next.Sources == scope.Sources || next.Volume != scope.Volume {
		t.Fatal("source addition failed to invalidate approval", err)
	}
	for _, loc := range []string{root, source, filepath.Join(source, "new"), filepath.Join(root, "test.photoslibrary", "new"), ".", ""} {
		cfg.TargetLocation = loc
		if _, err := InspectAutoScope(db, cfg); !errors.Is(err, errAutoTarget) {
			t.Errorf("unsafe target %q: %v", loc, err)
		}
	}
	cfg.TargetLocation = filepath.Join(root, "redirected")
	if os.Symlink(source, cfg.TargetLocation) == nil {
		if _, err := InspectAutoScope(db, cfg); err == nil {
			t.Fatal("symlink accepted")
		}
	}
	cfg.TargetLocation = target
	cfg.TargetKind = domain.ArchiveBoth
	if _, err := InspectAutoScope(db, cfg); err == nil {
		t.Fatal("cloud approved")
	}
}

func TestAutoBatch(t *testing.T) {
	root := t.TempDir()
	item := func(i int) domain.SyncPlanItem {
		name := fmt.Sprintf("photo-%d.jpg", i)
		return domain.SyncPlanItem{Action: domain.ActionArchiveCopy, SourceURI: filepath.Join(root, name), TargetRelPath: name, ReplicaID: name, SizeBytes: 1 << 20}
	}
	plan := domain.SyncPlan{ID: "test", TargetKind: domain.SourceLocal, TargetLocation: root}
	for i := 0; i < 66; i++ {
		plan.Items = append(plan.Items, item(i))
	}
	plan.Items[0].Action = domain.ActionSkipArchived
	plan.Items[1].SourceURI = "apple-photos://library/a"
	plan.Items[2].TargetRelPath = "../unsafe.jpg"
	plan.Items[3].Action = domain.ActionSkipBurst
	plan.Items[4].Action = domain.ActionArchiveCompress
	plan.Items[4].EstimatedBytes = 256 << 10
	plan.Items[5].Action = domain.ActionQuarantine
	batch, pending, bytes := AutoBatch(plan, 0)
	if pending != 62 || batch.TotalItems != 32 || batch.CopyCount != 30 || batch.QuarantineCount != 1 || batch.CompressCount != 1 || bytes != 32<<20 || batch.EstimatedSavedBytes != 768<<10 || batch.ID != plan.ID {
		t.Fatal(pending, batch.TotalItems, bytes)
	}
	batch.Items[0].ReplicaID = "changed"
	if plan.Items[4].ReplicaID == "changed" {
		t.Fatal("batch aliased full preview")
	}
	plan.Items[6].SizeBytes = 700 << 20
	batch, _, bytes = AutoBatch(plan, 0)
	if batch.TotalItems != 2 || bytes != 2<<20 {
		t.Fatal(batch.TotalItems, bytes)
	}
	batch, _, bytes = AutoBatch(plan, 2)
	if batch.TotalItems != 1 || bytes != 700<<20 || batch.Items[0].ReplicaID != plan.Items[6].ReplicaID {
		t.Fatal("large file must progress alone")
	}
	batch, _, _ = AutoBatch(plan, 62)
	if batch.TotalItems != 2 {
		t.Fatal("cursor failed to wrap")
	}
}

func TestAutoReserveAfterStaging(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source.jpg")
	contents := []byte("original data")
	if err := os.WriteFile(source, contents, 0600); err != nil {
		t.Fatal(err)
	}
	sha := fmt.Sprintf("%x", sha256.Sum256(contents))
	rep := domain.Replica{Status: "active", URI: source, SizeBytes: int64(len(contents)), SHA256: sha}
	item := domain.SyncPlanItem{Action: domain.ActionArchiveCopy, TargetRelPath: "original.jpg", SizeBytes: rep.SizeBytes}
	dest := filepath.Join(root, "original.jpg")
	const reserve = 50_000_000_000
	for _, tc := range []struct {
		online   bool
		free     int64
		expected error
	}{
		{false, reserve + 1000, ErrAutoOffline}, {true, reserve - 1, ErrAutoLowSpace}, {true, reserve, nil},
	} {
		ctx := WithAutoReserve(context.Background(), reserve, func(path string) (bool, int64, int64) {
			if path != root {
				t.Fatal(path)
			}
			return tc.online, tc.free, 0
		})
		_, err := writeLocalArchive(ctx, root, dest, item, rep)
		if !errors.Is(err, tc.expected) {
			t.Fatalf("%v, want %v", err, tc.expected)
		}
		if tc.expected != nil {
			if files, err := os.ReadDir(root); err != nil || len(files) != 1 || files[0].Name() != "source.jpg" {
				t.Fatal("archive published or temporary file left on disk", err)
			}
		}
	}
	for _, p := range []string{source, dest} {
		if v, err := os.ReadFile(p); err != nil || string(v) != string(contents) {
			t.Fatal("unexpected file contents", err)
		}
	}
}
