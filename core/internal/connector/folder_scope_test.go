package connector

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
)

func TestDiscoveryExcludesManagedAndConnectedTrees(t *testing.T) {
	parent := t.TempDir()
	db, err := ledger.Open(filepath.Join(parent, "profile", "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	library, err := db.LibraryRoot()
	if err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(parent, "自定义备份盘")
	connected := filepath.Join(parent, "已接入")
	if _, err := db.SaveArchiveConfig(domain.ArchiveConfig{TargetKind: domain.ArchiveBoth, TargetLocation: archive, CloudLocation: "s3://example", Cloud: &domain.ArchiveCloud{Bucket: "example"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.UpsertSource("Photos", domain.SourceLocal, connected, 60); err != nil {
		t.Fatal(err)
	}

	roots := []string{parent}
	for _, dir := range []string{archive, library, connected, filepath.Join(parent, "HomeRoll-Archive"), filepath.Join(parent, "legacy", "FamilyArchive"), filepath.Join(parent, "RollMori-Archive"), filepath.Join(parent, "HomeRoll-Originals"), filepath.Join(parent, "RollMori-Originals")} {
		child := filepath.Join(dir, "2026")
		writeTestPhoto(t, filepath.Join(child, "secret.jpg"), "private")
		writeTestPhoto(t, filepath.Join(child, "secret.jpg.json"), "{}")
		roots = append(roots, dir, child)
	}
	// No media or sidecars outside the excluded subtrees. Parent candidates
	// must disappear as well, rather than leaking counts or sample names.
	got, err := DiscoverLocalCandidates(db, roots)
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("unexpected discovery: %+v %v", got, err)
	}

	for _, dir := range []string{archive + "-extra", connected + "-extra", library + "-extra"} {
		writeTestPhoto(t, filepath.Join(dir, "public.jpg"), "ok")
		got, err = DiscoverLocalCandidates(db, []string{dir})
		if err != nil || len(got) != 1 || got[0].Path != dir || got[0].MediaCount != 1 {
			t.Fatalf("sibling missing: %+v %v", got, err)
		}
	}
	got, err = DiscoverLocalCandidates(db, []string{parent})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, c := range got {
		if c.Kind != domain.SourceLocal || c.MediaCount != len(c.SampleNames) || c.TotalBytes != int64(c.MediaCount*2) {
			t.Fatalf("wrong counts: %+v", c)
		}
		if c.Path == parent {
			found = true
			if c.MediaCount != 3 {
				t.Fatalf("parent counts: %+v", c)
			}
		}
	}
	if !found {
		t.Fatal("parent should retain non-excluded media")
	}
	if sources, err := db.ListSources(); err != nil || len(sources) != 1 || sources[0].Location != connected {
		t.Fatal("discovery modified sources", sources, err)
	}
	if cfg, err := db.GetArchiveConfig(); err != nil || cfg.TargetLocation != archive {
		t.Fatal("discovery modified settings", err)
	}
}

func TestLibraryCannotBeScannedOrRediscovered(t *testing.T) {
	parent := t.TempDir()
	db, err := ledger.Open(filepath.Join(parent, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	library, err := db.LibraryRoot()
	if err != nil {
		t.Fatal(err)
	}
	child := filepath.Join(library, "旅行")
	path := filepath.Join(child, "original.mp4")
	writeTestPhoto(t, path, "private")
	roots := []string{library, child}
	if link := filepath.Join(parent, "alias"); os.Symlink(child, link) == nil {
		roots = append(roots, link)
		if err := os.Symlink(path, filepath.Join(parent, "alias.jpg")); err != nil {
			t.Fatal(err)
		}
	}
	for _, dir := range roots {
		if _, err := ScanLocalDirectory(db, "Local", domain.SourceLocal, dir); err == nil {
			t.Fatalf("library path accepted: %s", dir)
		}
		if _, err := ScanGoogleTakeoutDirectory(db, "Google", dir); err == nil {
			t.Fatalf("library path accepted as Takeout: %s", dir)
		}
	}
	if sources, err := db.ListSources(); err != nil || len(sources) != 0 {
		t.Fatalf("rejected roots persisted: %v %v", sources, err)
	}
	if candidates, err := DiscoverLocalCandidates(db, append(roots, parent)); err != nil || len(candidates) > 0 {
		t.Fatalf("library reappeared: %+v %v", candidates, err)
	}
	writeTestPhoto(t, filepath.Join(parent, "visible.jpg"), "visible")
	if stats, err := ScanLocalDirectory(db, "Parent", domain.SourceLocal, parent); err != nil || stats.MediaIndexed != 1 {
		t.Fatalf("parent scan %+v: %v", stats, err)
	}
	if stats, err := ScanGoogleTakeoutDirectory(db, "Takeout", parent); err != nil || stats.MediaIndexed != 1 {
		t.Fatalf("takeout scan %+v: %v", stats, err)
	}
	src, err := db.UpsertSource("RollMori 原片库", domain.SourceLocal, library, 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"", src.ID} {
		report, err := RescanLocalSources(db, id)
		if err != nil || len(report.Errors) > 0 {
			t.Fatal(report, err)
		}
		for _, stats := range report.PerSource {
			if stats.SourceID == src.ID || stats.MediaIndexed != 1 {
				t.Fatal("unexpected rescan", stats)
			}
		}
	}
	if raw, err := os.ReadFile(path); err != nil || string(raw) != "private" {
		t.Fatal("library original mutated")
	}
}

func TestDiscoveryResolvesConnectedAndArchiveAliases(t *testing.T) {
	parent := t.TempDir()
	db, err := ledger.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, name := range []string{"connected", "backup"} {
		root := filepath.Join(parent, name)
		writeTestPhoto(t, filepath.Join(root, "2026", "preview.jpg"), "secret")
		alias := filepath.Join(parent, name+"-alias")
		if err := os.Symlink(root, alias); err != nil {
			t.Skip(err)
		}
		if name == "connected" {
			_, err = db.UpsertSource("Alias", domain.SourceLocal, alias, 60)
		} else {
			_, err = db.SaveArchiveConfig(domain.ArchiveConfig{TargetKind: domain.SourceLocal, TargetLocation: alias})
		}
		if err != nil {
			t.Fatal(err)
		}
		if got, err := DiscoverLocalCandidates(db, []string{root, alias, filepath.Join(root, "2026"), parent}); err != nil || len(got) != 0 {
			t.Fatalf("aliased path discovered: %v %v", got, err)
		}
	}
}
