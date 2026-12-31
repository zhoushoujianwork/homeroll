package ledger

import (
	"path/filepath"
	"testing"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
)

func TestLocalVersionMigrationAndRescan(t *testing.T) {
	path := filepath.Join(t.TempDir(), "index.db")
	db := testPhotoDB(t, path)
	item := IngestItem{SourceID: photoSource(t, db, domain.SourceLocal, "/photos"),
		URI: "/photos/a.jpg", SizeBytes: 10, SHA256: "a", MD5: "old", MediaType: domain.MediaPhoto}
	old := putPhoto(t, db, item)
	if _, err := db.sql.Exec("DROP TRIGGER reselect_previous_canonical; ALTER TABLE replicas DROP COLUMN local_version"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	db = testPhotoDB(t, path)
	matches := func(size int64, version string) bool {
		return db.LocalReplicaUnchanged(item.SourceID, item.URI, size, version)
	}
	if matches(10, "") || matches(10, "v1") {
		t.Fatal("reused an unversioned legacy hash")
	}
	item.LocalVersion = "v1"
	if putPhoto(t, db, item) != old || !matches(10, "v1") || matches(11, "v1") || matches(10, "v2") {
		t.Fatal("expected an exact size and version match")
	}
	item.LocalVersion, item.SHA256, item.MD5 = "v2", "b", ""
	next := putPhoto(t, db, item)
	if old == next || matches(10, "v1") || !matches(10, "v2") {
		t.Fatal("same size replacement reused stale hash")
	}
	var canonical, md5 string
	if err := db.sql.QueryRow("SELECT canonical_replica_id FROM assets WHERE id=?", old).Scan(&canonical); err != nil || canonical != "" {
		t.Fatalf("orphaned asset lost or refers to replacement: %q, %v", canonical, err)
	}
	if err := db.sql.QueryRow("SELECT md5 FROM replicas WHERE asset_id=?", next).Scan(&md5); err != nil || md5 != "" {
		t.Fatalf("stale md5: %q, %v", md5, err)
	}
	for _, update := range []string{"metadata_indexed=-1", "metadata_indexed=1, sha256=''", "sha256='b', status='trashed'"} {
		if _, err := db.sql.Exec("UPDATE replicas SET " + update); err != nil || matches(10, "v2") {
			t.Fatalf("unsafe reuse after %s: %v", update, err)
		}
	}
	item.SHA256 = "c"
	if _, _, _, err := db.UpsertAssetReplica(item); err == nil {
		t.Fatal("reused a trashed replica")
	}
	var count int
	if err := db.sql.QueryRow("SELECT count(*) FROM assets").Scan(&count); err != nil || count != 2 {
		t.Fatalf("unexpected assets after conflict: %d, %v", count, err)
	}
}

func TestLocalVersionBatchReselectsCanonical(t *testing.T) {
	db := testPhotoDB(t, ":memory:")
	item := IngestItem{SourceID: photoSource(t, db, domain.SourceLocal, "/photos"),
		URI: "/photos/a.jpg", SizeBytes: 10, SHA256: "a", LocalVersion: "v1", QualityScore: 90}
	var old, backup string
	err := db.WithIngestBatch(func(ingest IngestFunc) error {
		var err error
		old, _, _, err = ingest(item)
		if err != nil {
			return err
		}
		second := item
		second.URI, second.QualityScore = "/photos/b.jpg", 50
		_, backup, _, err = ingest(second)
		return err
	})
	if err != nil || !db.LocalReplicaUnchanged(item.SourceID, item.URI, 10, "v1") {
		t.Fatalf("batch did not store version: %v", err)
	}
	item.SHA256, item.LocalVersion = "b", "v2"
	putPhoto(t, db, item)
	var canonical string
	if err := db.sql.QueryRow("SELECT canonical_replica_id FROM assets WHERE id=?", old).Scan(&canonical); err != nil || canonical != backup {
		t.Fatalf("canonical %q want %q: %v", canonical, backup, err)
	}
}
