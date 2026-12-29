package server

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
	hruntime "github.com/zhoushoujianwork/homeroll/core/internal/runtime"
)

func TestLivePhotoGallery(t *testing.T) {
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	db, err := ledger.Open(":memory:")
	check(err)
	defer db.Close()
	src, err := db.UpsertSource("a", domain.SourceLocal, dir, 100)
	check(err)
	other, err := db.UpsertSource("b", domain.SourceLocal, filepath.Join(dir, "other"), 100)
	check(err)
	const token = "test-live-device"
	_, err = db.CreateMobileDevice("phone", "", "", "", "ios", "1", token)
	check(err)
	srv := New(db, hruntime.NewHub())
	defer srv.Close()
	count := 0
	add := func(source, group, role, name string, kind domain.MediaType) string {
		t.Helper()
		count++
		path := filepath.Join(dir, name)
		check(os.WriteFile(path, []byte(name), 0600))
		id, _, _, e := db.UpsertAssetReplica(ledger.IngestItem{
			SourceID: source, URI: path, OriginalName: name, SizeBytes: int64(len(name)), SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(name))),
			MediaType: kind, Category: domain.CategoryFamily, PairGroup: group, PairRole: role, CaptureTime: time.Date(2025, 4, count, 0, 0, 0, 0, time.UTC),
		})
		check(e)
		return id
	}
	add(src.ID, "lp_orphan", "live_video", "orphan.mov", domain.MediaVideo)
	add(src.ID, "same", "primary", "same.jpg", domain.MediaPhoto)
	add(src.ID, "same", "live_video", "same.mov", domain.MediaVideo)
	add(src.ID, "lp_split", "primary", "split.jpg", domain.MediaPhoto)
	add(other.ID, "lp_split", "live_video", "split.mov", domain.MediaVideo)
	add(src.ID, "lp_wrong", "still_image", "wrong.jpg", domain.MediaPhoto)
	add(src.ID, "lp_wrong", "motion_companion", "wrong.mov", domain.MediaVideo)
	add(src.ID, "lp_many", "primary", "many.jpg", domain.MediaPhoto)
	add(src.ID, "lp_many", "live_video", "many.mov", domain.MediaVideo)
	add(src.ID, "lp_many", "live_video", "many2.mov", domain.MediaVideo)
	photo := add(src.ID, "lp_verified", "primary", "still.jpg", domain.MediaPhoto)
	companion := add(src.ID, "lp_verified", "live_video", "different.mov", domain.MediaVideo)
	get := func(h http.Handler, path string, v any) {
		t.Helper()
		req := httptest.NewRequest("GET", path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Fatalf("%s %d %s", path, rec.Code, rec.Body.String())
		}
		check(json.Unmarshal(rec.Body.Bytes(), v))
	}
	desktop, mobile := srv.Handler(), srv.MobileHandler()
	var page struct {
		Assets []domain.Asset `json:"assets"`
	}
	get(desktop, "/api/assets", &page)
	if len(page.Assets) != count || page.Assets[0].ID != companion || page.Assets[1].LiveVideoID != "" {
		t.Fatal("unprojected resources changed")
	}
	get(desktop, "/api/assets?collapse_live=1&limit=1&source_id="+src.ID, &page)
	if len(page.Assets) != 1 || page.Assets[0].ID != photo || page.Assets[0].LiveVideoID != companion {
		t.Fatalf("wrong first page %+v", page)
	}
	var totals struct {
		Total int `json:"total"`
	}
	for _, suffix := range []string{"", "&counts_only=1"} {
		get(desktop, "/api/assets/groups?collapse_live=1&dimension=media_type"+suffix, &totals)
		if totals.Total != count-1 {
			t.Fatalf("groups total %d", totals.Total)
		}
	}
	var list struct {
		Total  int                `json:"total"`
		Photos []mobilePhotoEntry `json:"photos"`
	}
	get(mobile, "/api/v1/mobile/photos?limit=1", &list)
	path := "/api/v1/mobile/video/" + companion
	if list.Total != count-1 || len(list.Photos) != 1 || list.Photos[0].ID != photo || list.Photos[0].VideoURL != path || list.Photos[0].PairRole != "primary" {
		t.Fatalf("wrong mobile page %+v", list)
	}
	get(mobile, "/api/v1/mobile/photos?offset=1", &list)
	if len(list.Photos) != count-2 {
		t.Fatal("pagination omitted a standalone asset")
	}
	for _, item := range list.Photos {
		if item.ID == photo || item.ID == companion {
			t.Fatal("duplicate companion in pagination")
		}
	}
	req := httptest.NewRequest("GET", path, nil)
	rec := httptest.NewRecorder()
	mobile.ServeHTTP(rec, req)
	if rec.Code != 401 {
		t.Fatal("unauthenticated playback")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Range", "bytes=0-3")
	rec = httptest.NewRecorder()
	mobile.ServeHTTP(rec, req)
	if rec.Code != 206 || rec.Body.String() != "diff" {
		t.Fatalf("companion playback %d", rec.Code)
	}
	check(os.Rename(filepath.Join(dir, "different.mov"), filepath.Join(dir, "offline.mov")))
	list.Photos = nil
	get(mobile, "/api/v1/mobile/photos?limit=1", &list)
	if len(list.Photos) != 1 || list.Photos[0].VideoURL != "" {
		t.Fatal("advertised missing local video")
	}

	// Same-name local exports are independent until the native reader verifies
	// both embedded content identifiers. A stale path cannot establish a pair.
	exports, err := db.LiveExports(t.Context(), src.ID)
	check(err)
	if len(exports) != 1 {
		t.Fatalf("expected one name-only candidate, got %d", len(exports))
	}
	candidate := exports[0]
	stale := candidate
	stale.MoviePath += ".missing"
	check(db.RecordLiveExport(t.Context(), stale))
	verifyCount := func(want int) {
		t.Helper()
		got, err := db.CountAssets(ledger.AssetQuery{CollapseLive: true})
		check(err)
		if got != want {
			t.Fatalf("got %d photos, want %d", got, want)
		}
	}
	verifyCount(count - 1)
	check(db.RecordLiveExport(t.Context(), candidate))
	verifyCount(count - 2)
	get(mobile, "/api/v1/mobile/photos", &list)
	for _, item := range list.Photos {
		if item.ID == candidate.Photo && item.VideoURL == "/api/v1/mobile/video/"+candidate.Movie && item.PairRole == "primary" {
			return
		}
	}
	t.Fatal("verified export missing from mobile gallery")
}
