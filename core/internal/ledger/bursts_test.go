package ledger_test

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
)

func TestBurstStackAutoGrouping(t *testing.T) {
	tmp := t.TempDir()
	db, err := ledger.Open(filepath.Join(tmp, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	src, err := db.UpsertSource("Mac 苹果相册", domain.SourceApplePhotos, "apple-photos://system-library", 80)
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 6, 15, 10, 0, 0, 0, time.UTC)

	// 1. Native iPhone burst_id sequence (3 shots)
	for i := 0; i < 3; i++ {
		_, _, _, err := db.UpsertAssetReplica(ledger.IngestItem{
			SourceID:     src.ID,
			URI:          "apple-photos://BURST-A-" + string(rune('1'+i)),
			OriginalName: "IMG_100" + string(rune('1'+i)) + ".HEIC",
			SizeBytes:    int64(2_000_000 + i*200_000),
			SHA256:       "sha_burst_a_" + string(rune('1'+i)),
			MediaType:    domain.MediaPhoto,
			CaptureTime:  t0.Add(time.Duration(i) * time.Second),
			DateSource:   domain.DateSourceEXIF,
			DateReliable: true,
			BurstID:      "IPHONE-BURST-UUID-01",
			Category:     domain.CategoryFamily,
			QualityScore: 50 + i*2,
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	// 2. Rapid camera sequence without burst_id (2 shots within 2s: IMG_9478 -> IMG_9479)
	t1 := t0.Add(2 * time.Hour)
	for i := 0; i < 2; i++ {
		_, _, _, err := db.UpsertAssetReplica(ledger.IngestItem{
			SourceID:     src.ID,
			URI:          "apple-photos://SEQ-B-" + string(rune('1'+i)),
			OriginalName: "IMG_947" + string(rune('8'+i)) + ".HEIC",
			SizeBytes:    int64(3_000_000 - i*500_000),
			SHA256:       "sha_seq_b_" + string(rune('1'+i)),
			MediaType:    domain.MediaPhoto,
			CaptureTime:  t1.Add(time.Duration(i*2) * time.Second),
			DateSource:   domain.DateSourceEXIF,
			DateReliable: true,
			Category:     domain.CategoryFamily,
			QualityScore: 60 - i*5,
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	// 3. Unrelated standalone photo 1 hour later
	_, _, _, err = db.UpsertAssetReplica(ledger.IngestItem{
		SourceID:     src.ID,
		URI:          "apple-photos://SOLO-1",
		OriginalName: "IMG_9999.HEIC",
		SizeBytes:    1_500_000,
		SHA256:       "sha_solo_1",
		MediaType:    domain.MediaPhoto,
		CaptureTime:  t1.Add(time.Hour),
		DateSource:   domain.DateSourceEXIF,
		DateReliable: true,
		Category:     domain.CategoryFamily,
		QualityScore: 55,
	})
	if err != nil {
		t.Fatal(err)
	}

	stacks, err := db.ListBurstStacks(8, 14)
	if err != nil {
		t.Fatalf("ListBurstStacks: %v", err)
	}
	if len(stacks) != 2 {
		t.Fatalf("expected 2 burst stacks (3-shot iPhone burst + 2-shot rapid seq), got %d: %+v", len(stacks), stacks)
	}
	counts := map[int]bool{}
	for _, st := range stacks {
		counts[st.Count] = true
		if st.CoverAssetID == "" || st.CoverReplicaID == "" {
			t.Fatalf("stack missing cover: %+v", st)
		}
	}
	if !counts[3] || !counts[2] {
		t.Fatalf("expected stacks of size 3 and 2, got %+v", stacks)
	}
}
