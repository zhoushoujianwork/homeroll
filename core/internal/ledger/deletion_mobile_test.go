package ledger

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
)

func TestMobileDeletionMarkMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	family, _, err := db.DefaultFamilyInfo()
	if err != nil {
		t.Fatal(err)
	}
	src, err := db.UpsertSource("photos", domain.SourceLocal, t.TempDir(), 50)
	if err != nil {
		t.Fatal(err)
	}
	sha := strings.Repeat("ab", 32)
	_, rid, _, err := db.UpsertAssetReplica(IngestItem{SourceID: src.ID, URI: filepath.Join(src.Location, "photo.jpg"), OriginalName: "photo.jpg", MediaType: domain.MediaPhoto, SizeBytes: 3, SHA256: sha})
	if err != nil {
		t.Fatal(err)
	}
	rep, err := db.GetReplicaByID(rid)
	if err != nil {
		t.Fatal(err)
	}
	log, err := db.MarkReplicaTrashed(rep, "trash", "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SetDeletionScope(log.ID, "all_archives"); err != nil {
		t.Fatal(err)
	}
	// Simulate an existing desktop ledger with scope events predating family IDs.
	if _, err := db.sql.Exec("DROP INDEX deletion_events_digest; ALTER TABLE archive_deletion_events DROP COLUMN family_id"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	for i := 0; i < 2; i++ {
		db, err = Open(path)
		if err != nil {
			t.Fatal(err)
		}
		marks, err := db.MobileDeletionSnapshot(t.Context(), family)
		if err != nil || !slices.Equal(marks.Local, []string{sha}) || !slices.Equal(marks.Cloud, []string{sha}) {
			t.Fatal(marks, err)
		}
		blocked, err := db.MobileLocalMarked(t.Context(), family, sha)
		if err != nil || !blocked {
			t.Fatal(blocked, err)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
