package server

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	hruntime "github.com/zhoushoujianwork/rollmori/core/internal/runtime"
)

func TestPhotoCatalogScopes(t *testing.T) {
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	db, err := ledger.Open(filepath.Join(t.TempDir(), "ledger.db"))
	check(err)
	defer db.Close()
	srv := New(db, hruntime.NewHub())
	defer srv.Close()
	h := srv.Handler()
	get := func(path string, dst any) {
		t.Helper()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
		check(json.Unmarshal(w.Body.Bytes(), dst))
	}
	var summary struct {
		Library *domain.LibrarySummary `json:"library"`
	}
	get("/api/summary", &summary)
	root, err := db.LibraryRoot()
	check(err)
	if summary.Library == nil || summary.Library.Path != root || summary.Library.SourceID != "" {
		t.Fatalf("empty collection %+v", summary.Library)
	}
	check(os.Mkdir(root, 0700))
	cloud, err := db.UpsertSource("Cloud", domain.SourceS3OSS, "s3://family", 50)
	check(err)
	external, err := db.UpsertSource("Disk", domain.SourceLocal, t.TempDir(), 60)
	check(err)
	add := func(src domain.Source, name, key, group, role string) domain.Replica {
		t.Helper()
		kind := domain.MediaPhoto
		if role == "live_video" {
			kind = domain.MediaVideo
		}
		_, rid, _, err := db.UpsertAssetReplica(ledger.IngestItem{SourceID: src.ID, URI: src.Location + "/" + name, OriginalName: name, SizeBytes: int64(len(key)), SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(key))), MediaType: kind, PairGroup: group, PairRole: role})
		check(err)
		rep, err := db.GetReplicaByID(rid)
		check(err)
		return rep
	}
	keep := func(rep domain.Replica, body string) {
		t.Helper()
		file := filepath.Join(root, rep.OriginalName)
		check(os.WriteFile(file, []byte(body), 0600))
		check(db.RegisterLibraryOriginal(rep, file, rep.SHA256))
	}
	// The first pair shares a cloud source, but only the still is
	// stored in the app. The cloud-only companion must remain visible.
	photo := add(cloud, "trip.jpg", "p", "lp_trip", "primary")
	movie := add(cloud, "trip.mov", "m", "lp_trip", "live_video")
	keep(photo, "p")
	add(external, "trip.jpg", "p", "lp_trip", "primary")
	// A second complete Live Photo resides in all three sources.
	still := add(cloud, "trip2.jpg", "p2", "lp_trip2", "primary")
	live := add(cloud, "trip2.mov", "m2", "lp_trip2", "live_video")
	keep(still, "p2")
	keep(live, "m2")
	add(external, "trip2.jpg", "p2", "lp_trip2", "primary")
	add(external, "trip2-copy.jpg", "p2", "lp_trip2", "primary")
	add(external, "trip2.mov", "m2", "lp_trip2", "live_video")
	add(cloud, "other.jpg", "other", "", "")
	for _, tc := range []struct {
		source string
		total  int
		pair   bool
	}{
		{"@library", 2, true}, {"@external", 2, true}, {"@cloud-only", 1, false}, {cloud.ID, 2, true},
	} {
		params := "?collapse_live=1&q=trip&source_id=" + tc.source
		for _, suffix := range []string{"", "&counts_only=1"} {
			var groups struct {
				Total int `json:"total"`
			}
			get("/api/assets/groups"+params+"&dimension=media_type"+suffix, &groups)
			if groups.Total != tc.total {
				t.Fatalf("scope %s: grouped count=%d", tc.source, groups.Total)
			}
		}
		seen := map[string]string{}
		for offset := 0; offset <= tc.total; offset++ {
			var page struct {
				Assets []domain.Asset `json:"assets"`
			}
			get(fmt.Sprintf("/api/assets%s&limit=1&offset=%d", params, offset), &page)
			if offset == tc.total && len(page.Assets) == 0 {
				break
			}
			if len(page.Assets) != 1 || offset == tc.total {
				t.Fatalf("scope %s offset %d: %+v", tc.source, offset, page)
			}
			a := page.Assets[0]
			seen[a.ID] = a.LiveVideoID
		}
		if len(seen) != tc.total || tc.pair && seen[still.AssetID] != live.AssetID {
			t.Fatalf("scope %s: %+v", tc.source, seen)
		}
		if tc.source == "@cloud-only" {
			if _, ok := seen[movie.AssetID]; !ok {
				t.Fatal("unpaired cloud-only companion missing")
			}
		}
	}
}
