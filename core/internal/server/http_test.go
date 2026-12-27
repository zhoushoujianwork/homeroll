package server_test

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/zhoushoujianwork/homeroll/core/internal/connector"
	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
	hruntime "github.com/zhoushoujianwork/homeroll/core/internal/runtime"
	"github.com/zhoushoujianwork/homeroll/core/internal/server"
)

func TestAlignedStorageHTTPWorkflow(t *testing.T) {
	tmp := t.TempDir()
	db, err := ledger.Open(filepath.Join(tmp, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	hub := hruntime.NewHub()
	srv := server.New(db, hub)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. GET /api/storage/volumes
	resp, err := http.Get(ts.URL + "/api/storage/volumes")
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/storage/volumes status=%d", resp.StatusCode)
	}
	var volBody struct {
		Count   int                    `json:"count"`
		Volumes []domain.StorageVolume `json:"volumes"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&volBody); err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()

	// 2. GET /api/archive/config -> defaults
	resp, err = http.Get(ts.URL + "/api/archive/config")
	if err != nil {
		t.Fatal(err)
	}
	var cfg domain.ArchiveConfig
	_ = json.NewDecoder(resp.Body).Decode(&cfg)
	_ = resp.Body.Close()
	if cfg.Configured || cfg.ScreenshotMode != "compress" || cfg.BurstMode != "best_only" {
		t.Fatalf("unexpected default archive config: %+v", cfg)
	}

	// 3. POST /api/archive/config -> save target location
	archiveDir := filepath.Join(tmp, "HomeRoll-Archive")
	postJSON := func(path string, body any) *http.Response {
		raw, _ := json.Marshal(body)
		r, err := http.Post(ts.URL+path, "application/json", bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		return r
	}

	resp = postJSON("/api/archive/config", map[string]any{
		"target_kind":         "local",
		"target_location":     archiveDir,
		"volume_name":         "TempDisk",
		"screenshot_mode":     "compress",
		"screenshot_quality":  78,
		"screenshot_max_edge": 1920,
		"burst_mode":          "best_only",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/archive/config status=%d", resp.StatusCode)
	}
	var savedCfg domain.ArchiveConfig
	_ = json.NewDecoder(resp.Body).Decode(&savedCfg)
	_ = resp.Body.Close()
	if !savedCfg.Configured || !savedCfg.VolumeOnline || savedCfg.TargetLocation != archiveDir {
		t.Fatalf("unexpected saved archive config: %+v", savedCfg)
	}

	// 4. Scan a small local folder containing a real textured PNG screenshot
	photoDir := filepath.Join(tmp, "src")
	_ = os.MkdirAll(photoDir, 0o755)
	ssPath := filepath.Join(photoDir, "Screenshot_20260401_100000.png")
	f, _ := os.Create(ssPath)
	img := image.NewRGBA(image.Rect(0, 0, 2000, 1200))
	var seed uint32 = 0x517cc1b7
	for y := 0; y < 1200; y++ {
		for x := 0; x < 2000; x++ {
			seed ^= seed << 13
			seed ^= seed >> 17
			seed ^= seed << 5
			n := uint8(seed & 0x1f)
			img.SetRGBA(x, y, color.RGBA{R: uint8((x*180)/2000) + n, G: uint8((y*170)/1200) + (n >> 1), B: 120 + n, A: 255})
		}
	}
	_ = png.Encode(f, img)
	_ = f.Close()
	if _, err := connector.ScanLocalDirectory(db, "Src", domain.SourceLocal, photoDir); err != nil {
		t.Fatal(err)
	}

	// 5. POST /api/plans/preview with aligned options
	resp = postJSON("/api/plans/preview", map[string]any{
		"target_kind":         "local",
		"target_location":     archiveDir,
		"persist":             true,
		"screenshot_mode":     "compress",
		"screenshot_quality":  78,
		"screenshot_max_edge": 1920,
		"burst_mode":          "best_only",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/plans/preview status=%d", resp.StatusCode)
	}
	var plan domain.SyncPlan
	_ = json.NewDecoder(resp.Body).Decode(&plan)
	_ = resp.Body.Close()
	if plan.CompressCount != 1 {
		t.Fatalf("expected compress_count=1, got %+v", plan)
	}

	// 6. POST /api/jobs/apply-plan without confirm must fail 400
	resp = postJSON("/api/jobs/apply-plan", map[string]any{
		"plan_id": plan.ID,
		"confirm": false,
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 without confirm=true, got %d", resp.StatusCode)
	}
	_ = resp.Body.Close()

	// 7. POST /api/jobs/apply-plan with confirm=true returns 202 Accepted and completes
	resp = postJSON("/api/jobs/apply-plan", map[string]any{
		"plan_id": plan.ID,
		"confirm": true,
	})
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("expected 202 Accepted, got %d", resp.StatusCode)
	}
	var startedJob hruntime.ScanJob
	_ = json.NewDecoder(resp.Body).Decode(&startedJob)
	_ = resp.Body.Close()
	if startedJob.Kind != "archive_align" || startedJob.PlanID != plan.ID {
		t.Fatalf("unexpected apply job: %+v", startedJob)
	}

	// Wait briefly for background alignment job to complete
	deadline := time.Now().Add(5 * time.Second)
	completed := false
	for time.Now().Before(deadline) {
		for _, j := range hub.ListJobs() {
			if j.ID == startedJob.ID && j.Status == hruntime.JobCompleted {
				if j.CompressedCount != 1 || j.BytesSaved <= 0 {
					t.Fatalf("unexpected completed align job metrics: %+v", j)
				}
				completed = true
				break
			}
		}
		if completed {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !completed {
		t.Fatalf("background archive_align job did not complete in time; jobs=%+v", hub.ListJobs())
	}

	// 8. POST /api/cleanup/preview with scope=bursts and window=10
	resp = postJSON("/api/cleanup/preview", map[string]any{
		"scope":  "bursts",
		"window": 10,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/cleanup/preview status=%d", resp.StatusCode)
	}
	_ = resp.Body.Close()
}
