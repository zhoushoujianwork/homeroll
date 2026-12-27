package ledger

import (
	"testing"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
)

func TestOverlapAndProtectedCopies(t *testing.T) {
	db := testPhotoDB(t, ":memory:")
	first := photoSource(t, db, domain.SourceLocal, "/photos")
	second := photoSource(t, db, domain.SourceLocal, "/photos/album")
	put := func(source, path string, quality int) string {
		t.Helper()
		return putPhoto(t, db, IngestItem{SourceID: source, URI: path, SHA256: "same", SizeBytes: 21, QualityScore: quality, MediaType: domain.MediaPhoto})
	}
	id := put(first, "/photos/album/a", 50)
	put(second, "/photos/album/a", 60)
	for _, path := range []string{"/photos/x.PHOTOSLibrary/file", "/photos/y.aplibrary/file", "/photos/z.photolibrary/file", "s3://media/one", "apple-photos://asset/a", `D:\Photos\a.migratedphotolibrary\a`} {
		put(first, path, 100)
	}
	check := func(n int) []domain.DedupeCluster {
		t.Helper()
		groups, err := db.ListDuplicateClusters()
		if err != nil || len(groups) != n {
			t.Fatalf("wrong locations %+v %v", groups, err)
		}
		summary, err := db.Summary()
		if err != nil || summary.DuplicateGroups != n || summary.LocalDuplicateGroups != n || summary.ReclaimableByte != int64(n*21) {
			t.Fatalf("bad summary %+v %v", summary, err)
		}
		selected, err := db.ListDuplicateClustersForAsset(id)
		if err != nil || len(selected) != n {
			t.Fatalf("bad preview %+v %v", selected, err)
		}
		if other, err := db.ListDuplicateClustersForAsset("other"); err != nil || len(other) != 0 {
			t.Fatal(other, err)
		}
		return groups
	}
	check(0)
	put(second, "/photos/album/b", 75)
	group := check(1)[0]
	if group.ReplicaCount != 2 || len(group.Replicas) != 2 || group.CanonicalID != group.Replicas[0].ID || group.Replicas[0].URI != "/photos/album/b" || group.ReclaimableSize != 21 {
		t.Fatalf("unexpected selection %+v", group)
	}
	trace, err := db.CopyLocations(t.Context(), id)
	if err != nil || len(trace.Copies) != 8 {
		t.Fatal(trace, err)
	}
	log, err := db.MarkReplicaTrashed(group.Replicas[1], "/trash/a", "test")
	if err != nil {
		t.Fatal(err)
	}
	check(0)
	loc, err := db.CopyLocations(t.Context(), id)
	if err != nil || len(loc.Copies) != 7 {
		t.Fatal(loc, err)
	}
	if _, err := db.MarkCleanupLogRestored(log.ID); err != nil {
		t.Fatal(err)
	}
	check(1)
}

func TestNumberedFramesRemainVisibleButDoNotCountAsReclaimable(t *testing.T) {
	db := testPhotoDB(t, ":memory:")
	src := photoSource(t, db, domain.SourceLocal, "/project")
	var id string
	for _, name := range []string{"frame_000267.jpg", "FRAME-1000.png", "frame200.exr", "cover.jpg"} {
		id = putPhoto(t, db, IngestItem{SourceID: src, URI: "/project/" + name, OriginalName: name, SHA256: "same", SizeBytes: 4, MediaType: domain.MediaPhoto})
	}
	trace, err := db.CopyLocations(t.Context(), id)
	if err != nil || len(trace.Copies) != 4 {
		t.Fatal(trace, err)
	}
	summary, err := db.Summary()
	if err != nil || summary.LocalDuplicateGroups != 0 || summary.ReclaimableByte != 0 {
		t.Fatal(summary, err)
	}
	if groups, err := db.ListDuplicateClustersForAsset(id); err != nil || len(groups) != 0 {
		t.Fatal(groups, err)
	}
	putPhoto(t, db, IngestItem{SourceID: src, URI: "/project/framed.jpg", OriginalName: "framed.jpg", SHA256: "same", SizeBytes: 4, MediaType: domain.MediaPhoto})
	if groups, err := db.ListDuplicateClusters(); err != nil || len(groups) != 1 || groups[0].ReplicaCount != 2 || groups[0].ReclaimableSize != 4 {
		t.Fatal(groups, err)
	}
}
