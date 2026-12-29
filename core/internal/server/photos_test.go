package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	hruntime "github.com/zhoushoujianwork/rollmori/core/internal/runtime"
	"github.com/zhoushoujianwork/rollmori/core/internal/server"
)

func TestPhotoGroupsAndBackfill(t *testing.T) {
	dir := t.TempDir()
	db, err := ledger.Open(filepath.Join(dir, "local.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	hub := hruntime.NewHub()
	handler := server.New(db, hub).Handler()
	call := func(method, path, body string, status int, out any) {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("%s returned %d: %s", path, w.Code, w.Body)
		}
		if out != nil {
			if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
				t.Fatal(err)
			}
		}
	}
	src, err := db.UpsertSource("Takeout", domain.SourceGooglePhotos, dir, 40)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "IMG_20100101.jpg")
	const sidecar = `{"photoTakenTime":{"timestamp":"1735664400"},"geoDataExif":{"latitude":22.54554,"longitude":114.0683,"altitude":22.5},"geoData":{"latitude":0,"longitude":0}}`
	for path, text := range map[string]string{file: "old", file + ".json": sidecar} {
		if err := os.WriteFile(path, []byte(text), 0400); err != nil {
			t.Fatal(err)
		}
	}
	_, _, _, err = db.UpsertAssetReplica(ledger.IngestItem{
		SourceID: src.ID, URI: file, OriginalName: filepath.Base(file), SHA256: "legacy", SizeBytes: 3, MediaType: domain.MediaPhoto, Width: 1000, Height: 600,
		CaptureTime: time.Date(2010, 1, 1, 0, 0, 0, 0, time.UTC), DateSource: domain.DateSourceFilename, DateReliable: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	var group struct {
		Dimension      string
		Total, Pending int
		Groups         []ledger.PhotoGroup
	}
	call("GET", "/api/assets/groups?dimension=year", "", 200, &group)
	if group.Total != 1 || group.Pending != 1 || group.Groups[0].Key != "2010" {
		t.Fatal(group)
	}
	call("GET", "/api/assets/groups?dimension=bogus", "", 400, nil)
	var job hruntime.ScanJob
	events, unsub := hub.Subscribe()
	defer unsub()
	call("POST", "/api/jobs/photo-metadata", "{}", http.StatusAccepted, &job)
	if job.Kind != "photo_metadata" {
		t.Fatalf("unexpected job: %+v", job)
	}
	deadline := time.After(5 * time.Second)
done:
	for {
		select {
		case ev := <-events:
			if ev.Type == "scan_completed" {
				break done
			}
			if ev.Type == "job_completed" {
				finished := ev.Payload["job"].(hruntime.ScanJob)
				if finished.Status != hruntime.JobCompleted || finished.MediaIndexed != 1 || finished.TotalItems != 1 {
					t.Fatal(finished)
				}
			}
		case <-deadline:
			t.Fatal("metadata job timed out")
		}
	}
	for path, want := range map[string]string{"day&year=2025": "2025-01-01", "month&orientation=landscape": "2025-01", "place&q=" + url.QueryEscape("深圳"): "深圳", "date_source&media_type=photo": "takeout"} {
		call("GET", "/api/assets/groups?dimension="+path+"&limit=1&offset=99", "", 200, &group)
		if group.Total != 1 || group.Pending != 0 || group.Groups[0].CoverURI != file || !strings.Contains(group.Groups[0].Key, want) {
			t.Fatalf("%s: %+v", path, group)
		}
	}
	var page struct{ Assets []domain.Asset }
	call("GET", "/api/assets?year=2025&place="+url.QueryEscape("深圳")+"&date_source=takeout", "", 200, &page)
	if len(page.Assets) != 1 {
		t.Fatal(page)
	}
	m := page.Assets[0].Metadata
	if m == nil || m.TimeBasis != "place" || m.Offset != "+08:00" || m.LocationSource != "takeout" || m.Altitude == nil || *m.Altitude != 22.5 {
		t.Fatal(m)
	}
	call("GET", "/api/assets?day=2025-01-01&offset=1", "", 200, &page)
	if len(page.Assets) != 0 {
		t.Fatal("pagination did not respect filter")
	}
	const apple = `{"source_name":"Photos","records":[{"localIdentifier":"a","creationDate":"2024-12-31T17:00:00Z","isFavorite":true,"latitude":22.54554,"longitude":114.0683,"originalFilename":"IMG.HEIC","pixelWidth":100,"pixelHeight":200}]}`
	call("POST", "/api/scan/apple-photos/ingest", apple, 200, nil)
	call("GET", "/api/assets/groups?dimension=place&day=2025-01-01", "", 200, &group)
	if len(group.Groups) != 1 || group.Total != 2 || group.Groups[0].Count != 2 {
		t.Fatal(group)
	}
	call("GET", "/api/assets?orientation=portrait&date_source=photokit", "", 200, &page)
	if len(page.Assets) != 1 || page.Assets[0].Metadata == nil || !*page.Assets[0].Metadata.Favorite {
		t.Fatal(page)
	}
	// A location removed by the user must not linger after a new PhotoKit read.
	call("POST", "/api/scan/apple-photos/ingest", strings.Replace(apple, `"latitude":22.54554,"longitude":114.0683,`, "", 1), 200, nil)
	call("GET", "/api/assets/groups?dimension=place&date_source=photokit", "", 200, &group)
	if group.Total != 1 || group.Groups[0].Key != "unknown" {
		t.Fatal(group)
	}
	for path, text := range map[string]string{file: "old", file + ".json": sidecar} {
		if b, e := os.ReadFile(path); e != nil || string(b) != text {
			t.Fatal("source changed")
		}
	}
}

func TestPhotoGroupsCountsOnly(t *testing.T) {
	dir := t.TempDir()
	db, err := ledger.Open(filepath.Join(dir, "local.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	handler := server.New(db, hruntime.NewHub()).Handler()

	localSrc, err := db.UpsertSource("Local", domain.SourceLocal, dir, 50)
	if err != nil {
		t.Fatal(err)
	}
	appleSrc, err := db.UpsertSource("Apple Photos", domain.SourceApplePhotos, "apple-photos://library", 60)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Local photo pending local metadata (2024).
	_, _, _, err = db.UpsertAssetReplica(ledger.IngestItem{
		SourceID: localSrc.ID, URI: filepath.Join(dir, "pending.jpg"), OriginalName: "pending.jpg",
		SHA256: "local-pending", SizeBytes: 100, MediaType: domain.MediaPhoto, Width: 800, Height: 600,
		CaptureTime: time.Date(2024, 5, 1, 10, 0, 0, 0, time.UTC), DateSource: domain.DateSourceEXIF, DateReliable: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	// 2. Local screenshot already metadata-indexed (2025).
	_, _, _, err = db.UpsertAssetReplica(ledger.IngestItem{
		SourceID: localSrc.ID, URI: filepath.Join(dir, "shot.png"), OriginalName: "shot.png",
		SHA256: "local-indexed", SizeBytes: 50, MediaType: domain.MediaPhoto, Width: 400, Height: 800,
		Category: domain.CategoryScreenshot, CaptureTime: time.Date(2025, 1, 2, 12, 0, 0, 0, time.UTC),
		DateSource: domain.DateSourceEXIF, DateReliable: true, Metadata: &domain.PhotoMetadata{Place: "上海"},
	})
	if err != nil {
		t.Fatal(err)
	}
	// 3. Apple Photos asset pending Apple metadata (2025).
	_, _, _, err = db.UpsertAssetReplica(ledger.IngestItem{
		SourceID: appleSrc.ID, URI: "apple-photos://asset-1", OriginalName: "IMG_0001.HEIC",
		SHA256: "apple-pending", SizeBytes: 200, MediaType: domain.MediaPhoto, Width: 1200, Height: 900,
		CaptureTime: time.Date(2025, 2, 3, 12, 0, 0, 0, time.UTC), DateSource: domain.DateSourcePhotoKit, DateReliable: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	type groupsResp struct {
		Dimension    string              `json:"dimension"`
		Groups       []ledger.PhotoGroup `json:"groups"`
		Pending      int                 `json:"pending"`
		ApplePending int                 `json:"apple_pending"`
		Total        int                 `json:"total"`
	}
	fetch := func(path string) (groupsResp, string) {
		t.Helper()
		req := httptest.NewRequest("GET", path, nil)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("%s returned %d: %s", path, w.Code, w.Body.String())
		}
		var out groupsResp
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode %s: %v", path, err)
		}
		return out, w.Body.String()
	}

	got, raw := fetch("/api/assets/groups?dimension=year&counts_only=1")
	if got.Dimension != "year" || got.Groups == nil || len(got.Groups) != 0 || got.Total != 3 || got.Pending != 1 || got.ApplePending != 1 {
		t.Fatalf("counts_only=1 unexpected response: %+v (raw=%s)", got, raw)
	}
	if !strings.Contains(raw, `"groups":[]`) {
		t.Fatalf("expected non-null empty groups array in JSON: %s", raw)
	}

	// Verify counts_only=true and filter parity with full PhotoGroups.
	filteredFast, _ := fetch("/api/assets/groups?dimension=year&counts_only=true&exclude_clutter=1&year=2025")
	filteredFull, _ := fetch("/api/assets/groups?dimension=year&exclude_clutter=1&year=2025")
	if len(filteredFast.Groups) != 0 || filteredFast.Total != 1 || filteredFast.Total != filteredFull.Total ||
		filteredFast.Pending != filteredFull.Pending || filteredFast.ApplePending != filteredFull.ApplePending {
		t.Fatalf("filtered counts_only mismatch: fast=%+v full=%+v", filteredFast, filteredFull)
	}
}
