package ledger

import (
	"testing"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
)

func TestSourceHealthInventory(t *testing.T) {
	db := testPhotoDB(t, ":memory:")
	first := photoSource(t, db, domain.SourceLocal, t.TempDir())
	second := photoSource(t, db, domain.SourceYiKeImport, t.TempDir())
	add := func(src, uri, sha string, size int64) string {
		return putPhoto(t, db, IngestItem{SourceID: src, URI: uri, SHA256: sha, SizeBytes: size, MediaType: domain.MediaPhoto})
	}
	shared := add(first, "a.jpg", "a", 30)
	add(first, "a2.jpg", "a", 30)
	add(second, "b.jpg", "a", 30)
	single := add(first, "c.jpg", "c", 50)
	add(first, "unarchived.jpg", "d", 75)
	local := t.TempDir()
	cloud := "s3://fixture/album"
	archive := func(id, location string, kind domain.SourceKind) {
		t.Helper()
		if err := db.UpsertArchivedRecord(domain.ArchivedRecord{AssetID: id, TargetLocation: location, TargetKind: kind, WrittenBytes: 10}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(count int, size, other int64) {
		t.Helper()
		rows, err := db.SourceHealthInventory(t.Context())
		if err != nil || len(rows) != 2 {
			t.Fatal(rows, err)
		}
		for _, r := range rows {
			switch r.SourceID {
			case first:
				if r.ArchivedAssets != count || r.ArchivedBytes != size {
					t.Fatal(r)
				}
			case second:
				if r.ArchivedBytes != other || (r.ArchivedAssets == 1) != (other > 0) {
					t.Fatal(r)
				}
			default:
				t.Fatal(r)
			}
		}
	}
	check(0, 0, 0)
	archive(shared, local, domain.SourceLocal)
	archive(shared, cloud, domain.SourceS3OSS)
	archive(single, local, domain.SourceLocal)
	check(2, 80, 30)
	cfg := domain.ArchiveConfig{TargetKind: domain.ArchiveBoth, TargetLocation: local, CloudLocation: cloud, Cloud: &domain.ArchiveCloud{Bucket: "fixture", Prefix: "album"}}
	if _, err := db.SaveArchiveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	check(1, 30, 30)
	if _, err := db.sql.Exec("UPDATE replicas SET status='trashed' WHERE source_id=?", second); err != nil {
		t.Fatal(err)
	}
	check(1, 30, 0)
	cfg.TargetLocation = t.TempDir()
	if _, err := db.SaveArchiveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	check(0, 0, 0)
}
