package ledger

import (
	"fmt"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
)

// A reproducible synthetic library with duplicate replicas, distinct hashes,
// and repeated camera timestamps as seen with date-only filename imports.
func queryFixture(t testing.TB, n int) *DB {
	t.Helper()
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	src, err := db.UpsertSource("synthetic", domain.SourceLocal, "/test", 50)
	if err != nil {
		t.Fatal(err)
	}
	rng := rand.New(rand.NewPCG(4, 5))
	start := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	err = db.WithIngestBatch(func(ingest IngestFunc) error {
		for i := 0; i < n; i++ {
			name := fmt.Sprintf("IMG_%06d.jpg", i)
			item := IngestItem{SourceID: src.ID, OriginalName: name, URI: "/test/" + name, SHA256: fmt.Sprintf("sha-%06d", i),
				PerceptualHash: fmt.Sprintf("%016x", rng.Uint64()), SizeBytes: int64(3_000_000 + i), MediaType: domain.MediaPhoto,
				CaptureTime: start.AddDate(0, 0, i/100), DateSource: domain.DateSourceFilename, DateReliable: true, QualityScore: 50}
			if _, _, _, err := ingest(item); err != nil {
				return err
			}
			if i%3 == 0 {
				item.URI = "/test/copy/" + name
				item.QualityScore--
				if _, _, _, err := ingest(item); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return db
}

func BenchmarkLibraryQueries(b *testing.B) {
	db := queryFixture(b, 3000)
	for _, tc := range []struct {
		name string
		run  func() error
	}{
		{"Summary", func() error { _, err := db.Summary(); return err }},
		{"Duplicates", func() error { _, err := db.ListDuplicateClusters(); return err }},
		{"Similar", func() error { _, err := db.ListSimilarClusters(8); return err }},
		{"Bursts", func() error { _, err := db.ListBurstStacks(8, 14); return err }},
	} {
		b.Run(tc.name, func(b *testing.B) {
			for b.Loop() {
				if err := tc.run(); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func TestSummaryMatchesActiveDuplicateDetails(t *testing.T) {
	db := queryFixture(t, 10)
	check := func(count int) []domain.DedupeCluster {
		t.Helper()
		s, err := db.Summary()
		if err != nil {
			t.Fatal(err)
		}
		groups, err := db.ListDuplicateClusters()
		if err != nil {
			t.Fatal(err)
		}
		var reclaim int64
		for _, g := range groups {
			if g.ReplicaCount != 2 || len(g.Replicas) != 2 || g.Replicas[0].ID != g.CanonicalID ||
				g.Replicas[1].SizeBytes != g.ReclaimableSize || g.Replicas[1].AssetID != g.AssetID {
				t.Fatalf("bad duplicate group: %+v", g)
			}
			reclaim += g.ReclaimableSize
		}
		if len(groups) != count || s.DuplicateGroups != count || s.ReclaimableByte != reclaim {
			t.Fatalf("expected %d groups and %d reclaimable bytes: %+v", count, reclaim, s)
		}
		return groups
	}
	groups := check(4)
	for i, g := range groups {
		if _, err := db.MarkReplicaTrashed(g.Replicas[1], "/test/trash", "test"); err != nil {
			t.Fatal(err)
		}
		check(3 - i)
	}
}

func TestSimilarityTransitiveDistanceAndMalformedHashes(t *testing.T) {
	db := testPhotoDB(t, ":memory:")
	src := photoSource(t, db, domain.SourceLocal, t.TempDir())
	for i, h := range []string{"0000000000000000", "0000000000000001", "0000000000000003", "FFFFFFFFFFFFFFFF", "gggggggggggggggg", "fff", ""} {
		putPhoto(t, db, IngestItem{SourceID: src, URI: "/test/" + h, SHA256: fmt.Sprint(i),
			MediaType: domain.MediaPhoto, PerceptualHash: h, QualityScore: 100 - i, SizeBytes: int64(20 + i)})
	}
	groups, err := db.ListSimilarClusters(1)
	if err != nil || len(groups) != 1 {
		t.Fatalf("similarity: %+v %v", groups, err)
	}
	g := groups[0]
	if len(g.Members) != 3 || g.MaxDistance != 2 || g.ReclaimableSize != 43 || !g.Members[0].IsRecommended ||
		g.Members[0].Distance != 0 || g.Members[1].Distance != 1 || g.Members[2].Distance != 2 {
		t.Fatalf("unexpected connected component: %+v", g)
	}
	// At the maximal distance an invalid hash must still never join.
	groups, err = db.ListSimilarClusters(64)
	if err != nil || len(groups) != 1 || len(groups[0].Members) != 4 || groups[0].MaxDistance != 64 {
		t.Fatalf("malformed hash or uppercase hex mishandled: %+v %v", groups, err)
	}
}

func TestBurstHashAndSequenceFallback(t *testing.T) {
	db := testPhotoDB(t, ":memory:")
	src := photoSource(t, db, domain.SourceLocal, t.TempDir())
	start := time.Date(2025, 1, 1, 9, 0, 0, 0, time.UTC)
	for i, tc := range []struct {
		name, hash string
		delta      time.Duration
	}{
		{"IMG_001.jpg", "yyyyyyyyyyyyyyyy", 0},
		{"img_002.jpg", "xxxxxxxxxxxxxxxx", time.Second},
		{"IMG_020.jpg", "0000000000000000", 2 * time.Second},
		{"IMG_025.jpg", "000000000000000F", time.Hour},
		{"IMG_027.jpg", "000000000000000F", 24 * time.Hour},
	} {
		putPhoto(t, db, IngestItem{SourceID: src, URI: "/test/" + tc.name, OriginalName: tc.name, SHA256: fmt.Sprint(i),
			MediaType: domain.MediaPhoto, PerceptualHash: tc.hash, CaptureTime: start.Add(tc.delta), QualityScore: 100 - i, SizeBytes: int64(20 + i)})
	}
	stacks, err := db.ListBurstStacks(8, 64)
	if err != nil || len(stacks) != 2 || stacks[0].Reason != "同场景连拍组图" || stacks[1].Reason != "快速连拍序列" ||
		stacks[0].Count != 2 || stacks[1].Count != 2 || stacks[0].ReclaimableSize != 23 || stacks[1].ReclaimableSize != 21 {
		t.Fatalf("unexpected stacks: %+v %v", stacks, err)
	}
}
