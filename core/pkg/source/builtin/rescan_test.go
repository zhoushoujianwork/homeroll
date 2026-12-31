package builtin

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	"github.com/zhoushoujianwork/rollmori/core/internal/scancatalog"
)

func writeTestPhoto(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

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
	candidates, err := Discover(t.Context(), scancatalog.Borrow(db), []string{root})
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
	s1, err := ScanDirectory(t.Context(), scancatalog.Borrow(db), "家庭出游", domain.SourceLocal, albumDir, nil)
	if err != nil {
		t.Fatalf("ScanLocalDirectory 1: %v", err)
	}
	if s1.MediaIndexed != 2 || s1.NewAssets != 2 || s1.SkippedUnchanged != 0 {
		t.Fatalf("unexpected first scan stats: %+v", s1)
	}

	s2, err := ScanDirectory(t.Context(), scancatalog.Borrow(db), "一刻导出", domain.SourceYiKeImport, yikeDir, nil)
	if err != nil {
		t.Fatalf("ScanLocalDirectory 2: %v", err)
	}
	if s2.DuplicateHits != 1 {
		t.Fatalf("expected 1 cross-source duplicate hit, got %+v", s2)
	}

	// 3. Incremental rescan should skip unchanged files without re-hashing
	_ = os.WriteFile(filepath.Join(albumDir, "IMG_20260205_120000.jpg"), []byte("photo-delta-new"), 0o644)
	report, err := RescanLocalSources(t.Context(), scancatalog.Borrow(db), "")
	if err != nil {
		t.Fatalf("RescanLocalSources: %v", err)
	}
	if report.SourcesRescanned != 2 || report.SkippedUnchanged != 3 || report.NewAssets != 1 {
		t.Fatalf("unexpected incremental rescan report: %+v", report)
	}

	// 4. Re-discovery must omit connected sources, including their media in a parent probe.
	candidates2, err := Discover(t.Context(), scancatalog.Borrow(db), []string{root})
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
		if _, err := ScanDirectory(t.Context(), scancatalog.Borrow(db), "Local", domain.SourceLocal, dir, nil); err == nil {
			t.Fatalf("library path accepted: %s", dir)
		}
		if _, err := ScanDirectory(t.Context(), scancatalog.Borrow(db), "Google", domain.SourceGooglePhotos, dir, nil); err == nil {
			t.Fatalf("library path accepted as Takeout: %s", dir)
		}
	}
	if sources, err := db.ListSources(); err != nil || len(sources) != 0 {
		t.Fatalf("rejected roots persisted: %v %v", sources, err)
	}
	if candidates, err := Discover(t.Context(), scancatalog.Borrow(db), append(roots, parent)); err != nil || len(candidates) > 0 {
		t.Fatalf("library reappeared: %+v %v", candidates, err)
	}
	writeTestPhoto(t, filepath.Join(parent, "visible.jpg"), "visible")
	if stats, err := ScanDirectory(t.Context(), scancatalog.Borrow(db), "Parent", domain.SourceLocal, parent, nil); err != nil || stats.MediaIndexed != 1 {
		t.Fatalf("parent scan %+v: %v", stats, err)
	}
	if stats, err := ScanDirectory(t.Context(), scancatalog.Borrow(db), "Takeout", domain.SourceGooglePhotos, parent, nil); err != nil || stats.MediaIndexed != 1 {
		t.Fatalf("takeout scan %+v: %v", stats, err)
	}
	src, err := db.UpsertSource("RollMori 原片库", domain.SourceLocal, library, 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"", src.ID} {
		report, err := RescanLocalSources(t.Context(), scancatalog.Borrow(db), id)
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

func TestRescanEqualLengthReplacement(t *testing.T) {
	for _, keepTime := range []bool{false, true} {
		if keepTime && runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
			continue
		}
		t.Run(fmt.Sprintf("preserve-mtime=%t", keepTime), func(t *testing.T) {
			root := t.TempDir()
			db, err := ledger.Open(filepath.Join(root, "db"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			catalog := scancatalog.Borrow(db)
			album, backup := filepath.Join(root, "camera"), filepath.Join(root, "backup")
			path := filepath.Join(album, "A.mp4")
			writeTestPhoto(t, path, "alpha")
			writeTestPhoto(t, filepath.Join(backup, "B.mp4"), "alpha")
			stamp := time.Unix(1700000000, 0)
			if err := os.Chtimes(path, stamp, stamp); err != nil {
				t.Fatal(err)
			}
			first, err := ScanDirectory(t.Context(), catalog, "Camera", domain.SourceLocal, album, nil)
			if err != nil {
				t.Fatal(err)
			}
			second, err := ScanDirectory(t.Context(), catalog, "Backup", domain.SourceYiKeImport, backup, nil)
			if err != nil || second.DuplicateHits != 1 {
				t.Fatal(second, err)
			}
			old, err := catalog.Assets(10)
			if err != nil || len(old) != 1 || old[0].CanonicalReplicaID == "" {
				t.Fatal(old, err)
			}
			replacement := filepath.Join(root, "replacement")
			writeTestPhoto(t, replacement, "bravo")
			if !keepTime {
				stamp = stamp.Add(time.Hour)
			}
			if err := os.Chtimes(replacement, stamp, stamp); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(replacement, path); err != nil {
				t.Fatal(err)
			}
			report, err := RescanLocalSources(t.Context(), catalog, "")
			if err != nil || len(report.Errors) > 0 || report.SkippedUnchanged != 1 || report.NewAssets != 1 {
				t.Fatalf("replacement missed: %+v %v", report, err)
			}
			if _, hash, ok := db.GetReplicaQuickCheck(first.SourceID, path); !ok || hash != fmt.Sprintf("%x", sha256.Sum256([]byte("bravo"))) {
				t.Fatalf("stale hash %q", hash)
			}
			assets, err := catalog.Assets(10)
			if err != nil || len(assets) != 2 || assets[0].CanonicalReplicaID == "" || assets[1].CanonicalReplicaID == "" || assets[0].CanonicalReplicaID == assets[1].CanonicalReplicaID {
				t.Fatalf("invalid masters %+v %v", assets, err)
			}
			retry, err := RescanLocalSources(t.Context(), catalog, "")
			if err != nil || len(retry.Errors) > 0 || retry.SkippedUnchanged != 2 || retry.NewAssets != 0 {
				t.Fatal(retry, err)
			}
		})
	}
}
