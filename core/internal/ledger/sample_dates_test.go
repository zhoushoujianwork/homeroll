package ledger

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
)

func TestSampleDateCandidatesSpreadAndPagination(t *testing.T) {
	db := testPhotoDB(t, ":memory:")
	root := t.TempDir()
	src := photoSource(t, db, domain.SourceLocal, root)
	byDay := map[string]int{}
	start := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	for day := 0; day < 9; day++ {
		// Most photos belong to a single burst. UTC midnight also falls within
		// one local day, so the Explore day facet must be used for grouping.
		n := 1
		if day == 8 {
			n = 26
		}
		for i := 0; i < n; i++ {
			name := fmt.Sprintf("%02d-%02d.jpg", day, i)
			taken := start.AddDate(0, 0, day)
			local := taken.Format("2006-01-02T15:04:05")
			if i > 0 {
				taken = taken.Add(-time.Hour)
			}
			id := putPhoto(t, db, IngestItem{SourceID: src, URI: filepath.Join(root, name), OriginalName: name, SHA256: name, SizeBytes: 30,
				MediaType: domain.MediaPhoto, CaptureTime: taken, DateSource: domain.DateSourceEXIF, DateReliable: true,
				Metadata: &domain.PhotoMetadata{LocalTime: local, Camera: "Camera"}})
			byDay[id] = day
		}
	}
	read := func(limit, offset int) []PhotoCandidate {
		t.Helper()
		page, err := db.SampleDateCandidates(t.Context(), limit, offset)
		if err != nil {
			t.Fatal(err)
		}
		return page
	}
	all := read(60, 0)
	if len(all) != len(byDay) {
		t.Fatalf("got %d photos want %d", len(all), len(byDay))
	}
	for i, want := range []int{8, 0, 4, 6, 2, 7, 5, 3, 1} {
		if day := byDay[all[i].AssetID]; day != want {
			t.Fatalf("position %d got day %d want %d", i, day, want)
		}
	}
	for _, photo := range all {
		if _, ok := byDay[photo.AssetID]; !ok {
			t.Fatal("unexpected or duplicate ID")
		}
		delete(byDay, photo.AssetID)
	}
	for _, limit := range []int{1, 6, 12, 24} {
		for offset := 0; offset <= len(all); offset += limit {
			if got := read(limit, offset); !slices.Equal(got, all[offset:min(len(all), offset+limit+1)]) {
				t.Fatalf("unstable page at %d with limit %d", offset, limit)
			}
		}
	}
	if got := read(6, len(all)+5); len(got) != 0 {
		t.Fatal("empty page fell back to recent photos")
	}
}

func TestSampleDateCandidateScope(t *testing.T) {
	db := testPhotoDB(t, ":memory:")
	root := t.TempDir()
	local := photoSource(t, db, domain.SourceLocal, root)
	base := func(name string) IngestItem {
		return IngestItem{SourceID: local, URI: filepath.Join(root, name), OriginalName: name, SHA256: name, SizeBytes: 123, MediaType: domain.MediaPhoto,
			CaptureTime: time.Date(2025, 1, 3, 1, 2, 3, 0, time.UTC), DateSource: domain.DateSourceEXIF, DateReliable: true, Metadata: &domain.PhotoMetadata{Camera: "Camera"}}
	}
	for i, modify := range []func(*IngestItem){
		func(x *IngestItem) { x.Metadata = nil },
		func(x *IngestItem) { x.Metadata.Camera = " \t " },
		func(x *IngestItem) { x.Metadata.LocalTime = "bad date" },
		func(x *IngestItem) { x.CaptureTime = time.Time{} },
		func(x *IngestItem) { x.Category = domain.CategoryScreenshot },
		func(x *IngestItem) { x.OriginalName = "Screen Shot 01.png" },
		func(x *IngestItem) { x.URI = filepath.Join(root, "微信截图.jpg") },
		func(x *IngestItem) { x.MediaType = domain.MediaVideo },
		func(x *IngestItem) { x.SizeBytes = 0 },
		func(x *IngestItem) { x.URI = "relative.jpg" },
		func(x *IngestItem) { x.URI = filepath.Join(root, "Library.photoslibrary", "private.jpg") },
		func(x *IngestItem) { x.URI = "https://example.org/photo.jpg" },
		func(x *IngestItem) { x.SourceID = photoSource(t, db, domain.SourceS3OSS, root) },
		func(x *IngestItem) { x.SourceID = photoSource(t, db, domain.SourceApplePhotos, root) },
		func(x *IngestItem) { x.SourceID = photoSource(t, db, domain.SourceGooglePhotos, "https://example.org") },
	} {
		x := base(fmt.Sprintf("%d.jpg", i))
		modify(&x)
		putPhoto(t, db, x)
	}
	id := putPhoto(t, db, base("deleted.jpg"))
	if _, err := db.sql.Exec("UPDATE replicas SET status='trashed' WHERE asset_id=?", id); err != nil {
		t.Fatal(err)
	}
	id = putPhoto(t, db, base("changed.jpg"))
	if _, err := db.sql.Exec("UPDATE replicas SET sha256='different' WHERE asset_id=?", id); err != nil {
		t.Fatal(err)
	}
	if got, err := db.SampleDateCandidates(t.Context(), 6, 0); err != nil || len(got) != 0 {
		t.Fatalf("ineligible rows %v: %v", got, err)
	}
	for _, kind := range []domain.SourceKind{domain.SourceLocal, domain.SourceGooglePhotos, domain.SourceYiKeImport} {
		x := base(string(kind) + ".jpg")
		x.SourceID = photoSource(t, db, kind, root)
		putPhoto(t, db, x)
		x.URI = filepath.Join(root, "best", x.OriginalName)
		x.QualityScore = 99
		putPhoto(t, db, x)
	}
	got, err := db.SampleDateCandidates(t.Context(), 6, 0)
	if err != nil || len(got) != 3 {
		t.Fatalf("bad local sample %v %v", got, err)
	}
	for _, c := range got {
		if !c.Camera || c.Path != filepath.Join(root, "best", c.Name) {
			t.Fatal("wrong replica")
		}
		expected, err := db.PhotoCandidates(t.Context(), []string{c.AssetID}, 1)
		if err != nil || len(expected) != 1 || expected[0] != c {
			t.Fatalf("scope drift %v", err)
		}
	}
	for _, page := range [][2]int{{0, 0}, {61, 0}, {6, -1}} {
		if _, err := db.SampleDateCandidates(t.Context(), page[0], page[1]); err == nil {
			t.Fatal("invalid page")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := db.SampleDateCandidates(ctx, 6, 0); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation %v", err)
	}
}
