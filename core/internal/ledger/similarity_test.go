package ledger

import (
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
)

func TestSimilarityNoChaining(t *testing.T) {
	db := testPhotoDB(t, ":memory:")
	src := photoSource(t, db, domain.SourceLocal, t.TempDir())
	// The high-quality center matches both endpoints individually. The
	// endpoints are two bits apart, so even a star centered there is unsafe.
	for i, h := range []string{
		"5a2d49381e04bfde", "5a2d49381e04bfdf", "5a2d49381e04bfdc",
		"5a2d49381e04bfd8", "A5D2B6C7E1FB4021", "gggggggggggggggg", "fff", "",
	} {
		putPhoto(t, db, IngestItem{SourceID: src, URI: "/test/" + h, SHA256: fmt.Sprint(i),
			MediaType: domain.MediaPhoto, PerceptualHash: h, QualityScore: 100 - i, SizeBytes: int64(20 + i)})
	}
	groups, err := db.ListSimilarClusters(1)
	if err != nil || len(groups) != 2 {
		t.Fatalf("similarity: %+v %v", groups, err)
	}
	if groups[0].ClusterID == groups[1].ClusterID {
		t.Fatal("groups sharing a hash prefix must still have distinct IDs")
	}
	for i, g := range groups {
		if len(g.Members) != 2 || g.MaxDistance != 1 || g.ReclaimableSize != 0 ||
			g.Members[0].Relation != "reference" || g.Members[0].Distance != 0 ||
			g.Members[1].Relation != "visual" || g.Members[1].Distance != 1 ||
			g.Members[0].IsRecommended || g.Members[1].IsRecommended ||
			g.Members[0].Replica.SHA256 != fmt.Sprint(i*2) || g.Members[1].Replica.SHA256 != fmt.Sprint(i*2+1) {
			t.Fatalf("unexpected group: %+v", g)
		}
	}
	again, err := db.ListSimilarClusters(1)
	if err != nil || !reflect.DeepEqual(groups, again) {
		t.Fatalf("unstable groups: %+v %v", again, err)
	}
	// At the maximal distance an invalid hash must still never join.
	groups, err = db.ListSimilarClusters(64)
	if err != nil || len(groups) != 1 || len(groups[0].Members) != 5 || groups[0].MaxDistance != 64 {
		t.Fatalf("malformed hash or uppercase hex mishandled: %+v %v", groups, err)
	}
}

func TestSimilarityWeakFingerprints(t *testing.T) {
	db := testPhotoDB(t, ":memory:")
	src := photoSource(t, db, domain.SourceLocal, t.TempDir())
	for i, tc := range []struct {
		hash     string
		width    int
		category domain.AssetCategory
	}{
		{"0000000000000000", 400, ""},
		{"0000000000000000", 400, ""},
		{"0000000000000001", 400, ""},
		{"ffffffffffffffff", 400, ""},
		{"ffffffffffffffff", 400, ""},
		{"0c0c0c0c00000000", 400, ""},
		{"0c0c0c0c00000001", 400, ""},
		{"0c0c0c0c00000007", 400, ""},
		{"0c0c0c0c00000000", 300, ""},
		{"0c0c0c0c00000000", 400, domain.CategoryScreenshot},
	} {
		putPhoto(t, db, IngestItem{SourceID: src, URI: fmt.Sprintf("/test/%d", i), SHA256: fmt.Sprint(i),
			MediaType: domain.MediaPhoto, PerceptualHash: tc.hash, Width: tc.width, Height: 300,
			Category: tc.category, QualityScore: 100 - i})
	}
	groups, err := db.ListSimilarClusters(8)
	if err != nil || len(groups) != 1 || len(groups[0].Members) != 2 ||
		groups[0].Members[0].Replica.SHA256 != "5" || groups[0].Members[1].Replica.SHA256 != "6" {
		t.Fatalf("weak matches: %+v %v", groups, err)
	}
}

func TestSimilarityPossibleCompression(t *testing.T) {
	taken := time.Date(2026, 5, 21, 13, 37, 42, 0, time.UTC)
	for _, tc := range []struct {
		name         string
		modify       func(*IngestItem)
		want         string
		dateReliable bool
	}{
		{"matching capture", nil, "possible_compressed", true},
		{"rounding", func(b *IngestItem) { b.Width++ }, "possible_compressed", true},
		{"different capture", func(b *IngestItem) { b.CaptureTime = taken.Add(time.Second) }, "visual", true},
		{"filename", func(b *IngestItem) { b.DateSource = domain.DateSourceFilename }, "visual", false},
		{"mtime", func(b *IngestItem) { b.DateSource = domain.DateSourceMTime }, "visual", false},
		{"unreliable date", func(b *IngestItem) { b.DateReliable = false }, "visual", false},
		{"missing date", func(b *IngestItem) { b.CaptureTime = time.Time{} }, "visual", false},
		{"missing size", func(b *IngestItem) { b.SizeBytes = 0 }, "visual", true},
		{"larger file", func(b *IngestItem) { b.SizeBytes = 2200 }, "visual", true},
		{"changed aspect", func(b *IngestItem) { b.Width = 1600 }, "visual", true},
		{"no dimensions", func(b *IngestItem) { b.Width = 0 }, "visual", true},
		{"same pixels", func(b *IngestItem) { b.Width, b.Height, b.QualityScore = 4000, 3000, 5 }, "visual", true},
		{"weak similarity", func(b *IngestItem) { b.PerceptualHash = "5a2d49381e04bfc1" }, "visual", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testPhotoDB(t, ":memory:")
			src := photoSource(t, db, domain.SourceLocal, t.TempDir())
			a := IngestItem{SourceID: src, URI: "/test/hi", SHA256: "a", MediaType: domain.MediaPhoto,
				PerceptualHash: "5a2d49381e04bfde", Width: 4000, Height: 3000, SizeBytes: 2000, QualityScore: 10,
				DateSource: domain.DateSourceEXIF, DateReliable: true, CaptureTime: taken}
			b := IngestItem{SourceID: src, URI: "/test/lo", SHA256: "b", MediaType: domain.MediaPhoto,
				PerceptualHash: "5a2d49381e04bfdf", Width: 2000, Height: 1500, SizeBytes: 1000, QualityScore: 50,
				DateSource: domain.DateSourceTakeout, DateReliable: true, CaptureTime: taken}
			if tc.modify != nil {
				tc.modify(&b)
			}
			putPhoto(t, db, b)
			refID := putPhoto(t, db, a)
			groups, err := db.ListSimilarClusters(8)
			if err != nil || len(groups) != 1 || len(groups[0].Members) != 2 {
				t.Fatalf("similarity: %+v %v", groups, err)
			}
			ref, got := groups[0].Members[0], groups[0].Members[1]
			if ref.AssetID != refID || ref.CaptureTime == nil || !ref.CaptureTime.Equal(taken) ||
				got.Relation != tc.want || got.DateReliable != tc.dateReliable ||
				got.IsRecommended || ref.IsRecommended || groups[0].ReclaimableSize != 0 {
				t.Fatalf("unexpected comparison: %+v", groups[0])
			}
		})
	}
}

func TestSimilarityCountCopiesAndArchives(t *testing.T) {
	db := testPhotoDB(t, ":memory:")
	src := photoSource(t, db, domain.SourceLocal, "/test")
	other := photoSource(t, db, domain.SourceLocal, "/test/other")
	item := IngestItem{SourceID: src, URI: "/test/other/a.jpg", SHA256: "a",
		MediaType: domain.MediaPhoto, PerceptualHash: "5a2d49381e04bfde", QualityScore: 50}
	id := putPhoto(t, db, item)
	item.SourceID = other
	item.QualityScore--
	putPhoto(t, db, item) // overlapping source indexes the same URI
	item.URI = "/test/other/copy.jpg"
	putPhoto(t, db, item)
	item.URI = "/test/other/inactive.jpg"
	putPhoto(t, db, item)
	if _, err := db.sql.Exec("UPDATE replicas SET status='trashed' WHERE uri = ?", item.URI); err != nil {
		t.Fatal(err)
	}
	item.URI = "/test/other/stale.jpg"
	putPhoto(t, db, item)
	if _, err := db.sql.Exec("UPDATE replicas SET sha256='changed' WHERE uri = ?", item.URI); err != nil {
		t.Fatal(err)
	}
	item.URI, item.SHA256 = "/test/other/lookalike.jpg", "b"
	putPhoto(t, db, item)
	for _, target := range []string{"/offline", "/other-archive"} {
		if err := db.UpsertArchivedRecord(domain.ArchivedRecord{AssetID: id, TargetLocation: target}); err != nil {
			t.Fatal(err)
		}
	}
	groups, err := db.ListSimilarClusters(8)
	if err != nil || len(groups) != 1 || len(groups[0].Members) != 2 {
		t.Fatalf("similarity: %+v %v", groups, err)
	}
	ref, m := groups[0].Members[0], groups[0].Members[1]
	if ref.CopyCount != 2 || ref.ArchiveCount != 2 || m.CopyCount != 1 || m.ArchiveCount != 0 || m.Relation != "visual" {
		t.Fatalf("unexpected counts: %+v", groups[0])
	}
}

func TestSimilaritySkipsReplacedReplica(t *testing.T) {
	db := testPhotoDB(t, ":memory:")
	src := photoSource(t, db, domain.SourceLocal, t.TempDir())
	var photos []visualPhoto
	for _, name := range []string{"left", "right"} {
		item := IngestItem{SourceID: src, URI: "/test/" + name, SHA256: name,
			MediaType: domain.MediaPhoto, PerceptualHash: "5a2d49381e04bfde"}
		assetID, replicaID, _, err := db.UpsertAssetReplica(item)
		if err != nil {
			t.Fatal(err)
		}
		photos = append(photos, visualPhoto{id: replicaID, assetID: assetID, hash: item.PerceptualHash})
	}
	// A scan reuses the path and replica ID after grouping but before reading
	// details. A replacement with even the same dHash is a different asset.
	putPhoto(t, db, IngestItem{SourceID: src, URI: "/test/right", SHA256: "replacement",
		MediaType: domain.MediaPhoto, PerceptualHash: "5a2d49381e04bfde"})
	if groups, err := db.visualDetails(t.Context(), photos, [][]int{{0, 1}}); err != nil || len(groups) != 0 {
		t.Fatalf("stale comparison: %+v %v", groups, err)
	}
	if groups, err := db.ListSimilarClusters(8); err != nil || len(groups) != 1 || len(groups[0].Members) != 2 {
		t.Fatalf("replacement should only appear once: %+v %v", groups, err)
	}
}
