package ledger

import (
	"path/filepath"
	"testing"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
)

func TestLibrarySummaryAndProtection(t *testing.T) {
	db, rep, _, path, digest := libraryFixture(t)
	before, err := db.Summary()
	if err != nil || before.Library != (domain.LibrarySummary{Path: filepath.Dir(path)}) {
		t.Fatalf("unexpected empty collection %+v %v", before.Library, err)
	}
	if err := db.RegisterLibraryOriginal(rep, path, digest); err != nil {
		t.Fatal(err)
	}
	sum, err := db.Summary()
	if err != nil || sum.Library.SourceID == "" {
		t.Fatalf("missing source %+v %v", sum.Library, err)
	}
	source := sum.Library.SourceID
	for _, i := range []IngestItem{
		{SourceID: source, URI: path + ".copy", SHA256: digest, SizeBytes: rep.SizeBytes, MediaType: domain.MediaVideo},
		{SourceID: source, URI: path + ".raw", SHA256: "raw", SizeBytes: 10, MediaType: domain.MediaRAW},
		{SourceID: source, URI: path + ".360", SHA256: "pano", SizeBytes: 15, MediaType: domain.MediaPanorama360},
		{SourceID: source, URI: path + ".deleted", SHA256: "deleted", SizeBytes: 20, MediaType: domain.MediaPhoto},
	} {
		if _, _, _, err := db.UpsertAssetReplica(i); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.sql.Exec("UPDATE replicas SET status='trashed' WHERE sha256='deleted'"); err != nil {
		t.Fatal(err)
	}
	if r, a, err := db.DeleteSource(source); err == nil || r != 0 || a != 0 {
		t.Fatalf("library removable: %d %d %v", r, a, err)
	}
	sum, err = db.Summary()
	if err != nil || sum.Library != (domain.LibrarySummary{Path: filepath.Dir(path), SourceID: source, Photos: 2, Videos: 1, Bytes: 25 + rep.SizeBytes}) {
		t.Fatalf("incorrect library stats %+v %v", sum.Library, err)
	}
	if got, err := db.CountAssets(AssetQuery{SourceID: "@library"}); err != nil || got != 3 {
		t.Fatalf("library count %d %v", got, err)
	}
	if got, err := db.CountAssets(AssetQuery{SourceID: "@cloud-only"}); err != nil || got != 0 {
		t.Fatalf("cloud-only count %d %v", got, err)
	}
	if got, err := db.CountAssets(AssetQuery{SourceID: "@external"}); err != nil || got != 0 {
		t.Fatalf("external count %d %v", got, err)
	}
}

func TestLibraryScopeKinds(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	add := func(kind domain.SourceKind, uri, digest string) {
		t.Helper()
		src, e := db.UpsertSource("RollMori 原片库", kind, uri, 50)
		if e != nil {
			t.Fatal(e)
		}
		if _, _, _, e = db.UpsertAssetReplica(IngestItem{SourceID: src.ID, URI: uri, SHA256: digest, SizeBytes: 10, MediaType: domain.MediaPhoto}); e != nil {
			t.Fatal(e)
		}
	}
	add(domain.SourceS3OSS, "s3://bucket/apple", "apple")
	add(domain.SourceApplePhotos, "apple-photos://image", "apple")
	add(domain.SourceGooglePhotos, "google-photos://image", "online")
	add(domain.SourceGooglePhotos, "/Takeout/local", "takeout")
	add(domain.SourceYiKeImport, "/yike/local", "yike")
	add(domain.SourceS3OSS, "s3://bucket/remote", "remote")
	add(domain.SourceLocal, "device://laptop/image", "remote")
	add(domain.SourceS3OSS, "s3://bucket/old", "old")
	add(domain.SourceLocal, "/old.jpg", "old")
	if _, err := db.sql.Exec("UPDATE replicas SET status='trashed' WHERE uri='/old.jpg'"); err != nil {
		t.Fatal(err)
	}
	for sid, want := range map[string][]string{"@library": {}, "@external": {"apple", "takeout", "yike"}, "@cloud-only": {"online", "remote", "old"}} {
		list, err := db.SearchAssets(AssetQuery{SourceID: sid})
		if err != nil || len(list) != len(want) {
			t.Fatalf("scope %s: %+v %v", sid, list, err)
		}
		set := map[string]bool{}
		for _, a := range list {
			set[a.PrimarySHA256] = true
		}
		for _, key := range want {
			if !set[key] {
				t.Fatalf("missing %s in %s", key, sid)
			}
		}
	}
}
