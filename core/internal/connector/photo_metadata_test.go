package connector

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
	"github.com/zhoushoujianwork/homeroll/core/internal/media"
)

func TestMetadataSkipsLinksButRetriesOfflineFiles(t *testing.T) {
	dir, outside := t.TempDir(), t.TempDir()
	db, err := ledger.Open(filepath.Join(outside, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	name := "IMG_20250102.jpg"
	path := filepath.Join(dir, name)
	target := filepath.Join(outside, "elsewhere.jpg")
	if err := os.WriteFile(target, []byte("outside"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Skipf("cannot create test symlink: %v", err)
	}
	stats, err := ScanLocalDirectory(db, "local", domain.SourceLocal, dir)
	if err != nil || stats.MediaIndexed != 0 {
		t.Fatalf("local scan followed a link: %+v %v", stats, err)
	}
	if g, err := ScanGoogleTakeoutDirectory(db, "Google", dir); err != nil || g.MediaIndexed != 0 {
		t.Fatalf("Google scan followed a link: %+v %v", g, err)
	}
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	// Use the same length and hash for the replacement to exercise the
	// incremental check even if the file appears to be unchanged.
	replacement := make([]byte, info.Size())
	tmp := filepath.Join(outside, "replacement.jpg")
	if err := os.WriteFile(tmp, replacement, 0600); err != nil {
		t.Fatal(err)
	}
	sha, err := media.HashFileSHA256(tmp)
	if err != nil {
		t.Fatal(err)
	}
	for file, hash := range map[string]string{name: sha, "offline.jpg": "missing"} {
		_, _, _, err := db.UpsertAssetReplica(ledger.IngestItem{
			SourceID: stats.SourceID, URI: filepath.Join(dir, file), OriginalName: file,
			SizeBytes: info.Size(), SHA256: hash, MediaType: domain.MediaPhoto,
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, want := range []int{2, 1} {
		p, err := BackfillPhotoMetadata(context.Background(), db, func(MetadataProgress) {})
		if err != nil || p.Total != want || p.Processed != want || p.Indexed != 0 {
			t.Fatalf("want %d pending: %+v %v", want, p, err)
		}
	}
	pending, err := db.PendingPhotoMetadata("", 10)
	if err != nil || len(pending) != 1 || filepath.Base(pending[0].URI) != "offline.jpg" {
		t.Fatalf("unexpected retry queue: %+v %v", pending, err)
	}
	if err := os.Rename(path, filepath.Join(outside, "old-link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, path); err != nil {
		t.Fatal(err)
	}
	stats, err = ScanLocalDirectory(db, "local", domain.SourceLocal, dir)
	if err != nil || stats.MediaIndexed != 1 || stats.SkippedUnchanged != 0 {
		t.Fatalf("replacement not indexed: %+v %v", stats, err)
	}
	if _, _, ok := db.GetReplicaQuickCheck(stats.SourceID, path); !ok {
		t.Fatal("replacement still marked as link")
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != "outside" {
		t.Fatal("target changed")
	}
}
