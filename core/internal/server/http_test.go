package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/zhoushoujianwork/homeroll/core/internal/ai"
	"github.com/zhoushoujianwork/homeroll/core/internal/connector"
	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
	"github.com/zhoushoujianwork/homeroll/core/internal/mcp"
	"github.com/zhoushoujianwork/homeroll/core/internal/planner"
	hruntime "github.com/zhoushoujianwork/homeroll/core/internal/runtime"
	"github.com/zhoushoujianwork/homeroll/core/internal/server"
	"github.com/zhoushoujianwork/homeroll/core/internal/updater"
	"github.com/zhoushoujianwork/homeroll/core/internal/version"
	"io"
	"net/url"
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
	if cfg.Configured || cfg.ScreenshotMode != "compress" || cfg.BurstMode != "best_only" || !cfg.KeepOneSource {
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
		"keep_one_source":     false,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/archive/config status=%d", resp.StatusCode)
	}
	var savedCfg domain.ArchiveConfig
	_ = json.NewDecoder(resp.Body).Decode(&savedCfg)
	_ = resp.Body.Close()
	if !savedCfg.Configured || !savedCfg.VolumeOnline || savedCfg.TargetLocation != archiveDir || savedCfg.KeepOneSource {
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

	// 9. Verify Archive Index HTTP endpoints: GET /api/archive/records, GET /api/summary, GET /api/assets?exclude_archived=1 & only_archived=1
	resp, err = http.Get(ts.URL + "/api/archive/records")
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/archive/records status=%d", resp.StatusCode)
	}
	var recordsResp struct {
		Count               int                     `json:"count"`
		ArchivedAssetsCount int                     `json:"archived_assets_count"`
		Records             []domain.ArchivedRecord `json:"records"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&recordsResp); err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if recordsResp.Count != 1 || recordsResp.ArchivedAssetsCount != 1 || len(recordsResp.Records) != 1 || !recordsResp.Records[0].Compressed {
		t.Fatalf("unexpected GET /api/archive/records response: %+v", recordsResp)
	}

	resp, err = http.Get(ts.URL + "/api/summary")
	if err != nil {
		t.Fatal(err)
	}
	var sumResp domain.LedgerSummary
	_ = json.NewDecoder(resp.Body).Decode(&sumResp)
	_ = resp.Body.Close()
	if sumResp.ArchivedAssetsCount != 1 {
		t.Fatalf("expected summary.archived_assets_count=1, got %d", sumResp.ArchivedAssetsCount)
	}

	resp, err = http.Get(ts.URL + "/api/assets?exclude_archived=1")
	if err != nil {
		t.Fatal(err)
	}
	var exclArchResp struct {
		Assets []domain.Asset `json:"assets"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&exclArchResp)
	_ = resp.Body.Close()
	if len(exclArchResp.Assets) != 0 {
		t.Fatalf("expected 0 unarchived assets with exclude_archived=1, got %+v", exclArchResp.Assets)
	}

	resp, err = http.Get(ts.URL + "/api/assets?only_archived=true")
	if err != nil {
		t.Fatal(err)
	}
	var onlyArchResp struct {
		Assets []domain.Asset `json:"assets"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&onlyArchResp)
	_ = resp.Body.Close()
	if len(onlyArchResp.Assets) != 1 || !onlyArchResp.Assets[0].Archived || onlyArchResp.Assets[0].ArchivedPath == "" {
		t.Fatalf("expected 1 archived asset with only_archived=true, got %+v", onlyArchResp.Assets)
	}
}

func TestSmartTagsSearchAndBackgroundIndexHTTP(t *testing.T) {
	tmp := t.TempDir()
	db, err := ledger.Open(filepath.Join(tmp, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	// Disable any ambient Vision helper during deterministic HTTP test unless explicitly set
	t.Setenv("HOMEROLL_VISION_HELPER", filepath.Join(tmp, "nonexistent-helper"))

	photoDir := filepath.Join(tmp, "photos")
	_ = os.MkdirAll(photoDir, 0o755)
	_ = os.WriteFile(filepath.Join(photoDir, "身份证正面.jpg"), []byte("id-card-bytes"), 0o644)
	_ = os.WriteFile(filepath.Join(photoDir, "Screenshot_20260401_发票.png"), []byte("invoice-bytes"), 0o644)
	_ = os.WriteFile(filepath.Join(photoDir, "IMG_20260501_beach.jpg"), []byte("beach-bytes"), 0o644)

	if _, err := connector.ScanLocalDirectory(db, "Photos", domain.SourceLocal, photoDir); err != nil {
		t.Fatal(err)
	}

	hub := hruntime.NewHub()
	srv := server.New(db, hub)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	postJSON := func(path string, body any) *http.Response {
		raw, _ := json.Marshal(body)
		r, err := http.Post(ts.URL+path, "application/json", bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		return r
	}

	// 1. GET /api/tags
	resp, err := http.Get(ts.URL + "/api/tags")
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/tags status=%d", resp.StatusCode)
	}
	var tagsResp struct {
		TotalTaggedAssets   int                 `json:"total_tagged_assets"`
		UntaggedLocalAssets int                 `json:"untagged_local_assets"`
		VisionAvailable     bool                `json:"vision_available"`
		Tags                []domain.TagSummary `json:"tags"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&tagsResp); err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if tagsResp.TotalTaggedAssets != 2 || len(tagsResp.Tags) < 3 {
		t.Fatalf("unexpected GET /api/tags response: %+v", tagsResp)
	}

	// 2. GET /api/assets?tag=证件
	resp, err = http.Get(ts.URL + "/api/assets?tag=%E8%AF%81%E4%BB%B6")
	if err != nil {
		t.Fatal(err)
	}
	var assetsResp struct {
		Assets []domain.Asset `json:"assets"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&assetsResp)
	_ = resp.Body.Close()
	if len(assetsResp.Assets) != 1 || assetsResp.Assets[0].OriginalName != "身份证正面.jpg" {
		t.Fatalf("expected 1 asset for tag=证件, got %+v", assetsResp.Assets)
	}
	idAssetID := assetsResp.Assets[0].ID

	// 3. POST /api/assets/tags -> add custom tag & remove
	resp = postJSON("/api/assets/tags", map[string]any{
		"asset_id": idAssetID,
		"add":      []string{"家庭必备"},
		"source":   "user",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/assets/tags status=%d", resp.StatusCode)
	}
	var tagUpdateResp struct {
		OK      bool     `json:"ok"`
		AssetID string   `json:"asset_id"`
		Tags    []string `json:"tags"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&tagUpdateResp)
	_ = resp.Body.Close()
	if !tagUpdateResp.OK || len(tagUpdateResp.Tags) != 2 {
		t.Fatalf("unexpected tag update response: %+v", tagUpdateResp)
	}

	// 4. GET /api/assets?q=家庭必备&exclude_clutter=1
	resp, err = http.Get(ts.URL + "/api/assets?q=%E5%AE%B6%E5%BA%AD%E5%BF%85%E5%A4%87&exclude_clutter=1")
	if err != nil {
		t.Fatal(err)
	}
	assetsResp.Assets = nil
	_ = json.NewDecoder(resp.Body).Decode(&assetsResp)
	_ = resp.Body.Close()
	if len(assetsResp.Assets) != 1 || assetsResp.Assets[0].ID != idAssetID {
		t.Fatalf("expected query match for custom tag, got %+v", assetsResp.Assets)
	}

	// 5. POST /api/jobs/tag-index -> 202 Accepted and completes
	resp = postJSON("/api/jobs/tag-index", map[string]any{
		"mode":  "rules",
		"limit": 50,
	})
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("expected 202 Accepted for tag-index, got %d", resp.StatusCode)
	}
	var job hruntime.ScanJob
	_ = json.NewDecoder(resp.Body).Decode(&job)
	_ = resp.Body.Close()
	if job.Kind != "tag_index" {
		t.Fatalf("unexpected job kind: %+v", job)
	}

	deadline := time.Now().Add(5 * time.Second)
	done := false
	for time.Now().Before(deadline) {
		for _, j := range hub.ListJobs() {
			if j.ID == job.ID && j.Status == hruntime.JobCompleted {
				if j.ScannedFiles != 3 || j.TaggedCount != 2 {
					t.Fatalf("unexpected completed tag_index metrics: %+v", j)
				}
				done = true
				break
			}
		}
		if done {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !done {
		t.Fatalf("tag_index job did not complete in time; jobs=%+v", hub.ListJobs())
	}

	// 6. On macOS, also test smart mode with a mock Vision helper binary verifying chunked OCR + Vision tags writeback
	if runtime.GOOS == "darwin" {
		mockBin := filepath.Join(tmp, "homeroll-vision-tagger")
		script := `#!/bin/sh
python3 -c '
import json, sys
items = json.load(sys.stdin)
out = []
for it in items:
    out.append({"asset_id": it["asset_id"], "tags": ["风景"], "ocr_snippet": "三亚海滩 2026"})
print(json.dumps(out, ensure_ascii=False))
'
`
		if err := os.WriteFile(mockBin, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("HOMEROLL_VISION_HELPER", mockBin)

		resp = postJSON("/api/jobs/tag-index", map[string]any{
			"mode":  "smart",
			"limit": 20,
		})
		if resp.StatusCode != http.StatusAccepted {
			t.Fatalf("expected 202 Accepted for smart tag-index, got %d", resp.StatusCode)
		}
		var smartJob hruntime.ScanJob
		_ = json.NewDecoder(resp.Body).Decode(&smartJob)
		_ = resp.Body.Close()

		deadline = time.Now().Add(8 * time.Second)
		smartDone := false
		for time.Now().Before(deadline) {
			for _, j := range hub.ListJobs() {
				if j.ID == smartJob.ID && j.Status == hruntime.JobCompleted {
					if j.TotalItems != 3 || j.ProcessedItems != 3 {
						t.Fatalf("unexpected smart tag_index metrics: %+v", j)
					}
					smartDone = true
					break
				}
			}
			if smartDone {
				break
			}
			time.Sleep(25 * time.Millisecond)
		}
		if !smartDone {
			t.Fatalf("smart tag_index job did not complete in time; jobs=%+v", hub.ListJobs())
		}

		// Verify OCR snippet written by Vision is searchable via GET /api/assets?q=三亚海滩
		resp, err = http.Get(ts.URL + "/api/assets?q=%E4%B8%89%E4%BA%9A%E6%B5%B7%E6%BB%A9&tag=%E9%A3%8E%E6%99%AF")
		if err != nil {
			t.Fatal(err)
		}
		assetsResp.Assets = nil
		_ = json.NewDecoder(resp.Body).Decode(&assetsResp)
		_ = resp.Body.Close()
		if len(assetsResp.Assets) != 2 {
			t.Fatalf("only the two non-screenshots should have scene tags, got %d", len(assetsResp.Assets))
		}
		for _, a := range assetsResp.Assets {
			if a.Category == domain.CategoryScreenshot {
				t.Fatal("scene tag leaked to a screenshot")
			}
		}
		matches, err := db.SearchAssets(ledger.AssetQuery{Query: "三亚海滩"})
		if err != nil || len(matches) != 3 {
			t.Fatalf("OCR should remain searchable on all three photos, got %d, %v", len(matches), err)
		}
	}
}

func TestAIHarnessHTTPEndpoints(t *testing.T) {
	tmp := t.TempDir()
	db, err := ledger.Open(filepath.Join(tmp, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	// Start a live MCP bridge socket in a short /tmp path so unix socket length fits on macOS.
	sockDir, err := os.MkdirTemp("", "hr-http-mcp-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(sockDir)

	hub := hruntime.NewHub()
	router := mcp.NewRouter(db, hub)
	sockPath := filepath.Join(sockDir, "bridge.sock")
	ln, err := router.ServeUnixSocket(sockPath)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	home := filepath.Join(tmp, "home")
	binDir := filepath.Join(home, "bin")
	_ = os.MkdirAll(binDir, 0o755)
	_ = os.WriteFile(filepath.Join(binDir, "codex"), []byte("#!/bin/sh\necho homeroll\n"), 0o755)
	coreBin := filepath.Join(home, ".local", "bin", "homeroll-core")
	_ = os.MkdirAll(filepath.Dir(coreBin), 0o755)
	_ = os.WriteFile(coreBin, []byte("#!/bin/sh\nexit 0\n"), 0o755)

	launched := false
	srv := server.New(db, hub)
	srv.SetHarnessEnv(ai.HarnessEnv{
		HomeDir:            home,
		GOOS:               "darwin",
		PathEnv:            binDir,
		BridgeSocket:       sockPath,
		CoreBinary:         coreBin,
		DisableSystemPaths: true,
		LaunchRunner: func(_ context.Context, _ string, _ ...string) error {
			launched = true
			return nil
		},
	})

	evCh, unsub := hub.Subscribe()
	defer unsub()

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. GET /api/ai/harnesses?verify=0
	resp, err := http.Get(ts.URL + "/api/ai/harnesses?verify=0")
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/ai/harnesses status=%d", resp.StatusCode)
	}
	var report ai.HarnessReport
	if err := json.NewDecoder(resp.Body).Decode(&report); err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if !report.BridgeLive || report.MCPToolCount != 34 || report.DetectedCount != 1 {
		t.Fatalf("unexpected GET /api/ai/harnesses report: %+v", report)
	}

	// 2. POST /api/ai/harnesses/install
	rawBody, _ := json.Marshal(map[string]any{"harness_id": "codex"})
	resp, err = http.Post(ts.URL+"/api/ai/harnesses/install", "application/json", bytes.NewReader(rawBody))
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/ai/harnesses/install status=%d", resp.StatusCode)
	}
	var installResp struct {
		OK        bool             `json:"ok"`
		Installed []string         `json:"installed"`
		Report    ai.HarnessReport `json:"report"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&installResp); err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if !installResp.OK || len(installResp.Installed) != 1 || installResp.Installed[0] != "codex" || installResp.Report.HealthyCount != 1 {
		t.Fatalf("unexpected install response: %+v", installResp)
	}

	// Verify SSE broadcast event "harnesses_updated"
	select {
	case ev := <-evCh:
		if ev.Type != "harnesses_updated" {
			t.Fatalf("expected SSE event harnesses_updated, got %s", ev.Type)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for harnesses_updated SSE event")
	}

	// 3. POST /api/ai/harnesses/verify
	resp, err = http.Post(ts.URL+"/api/ai/harnesses/verify", "application/json", bytes.NewReader([]byte(`{"harness_id":"all"}`)))
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/ai/harnesses/verify status=%d", resp.StatusCode)
	}
	var verifyReport ai.HarnessReport
	if err := json.NewDecoder(resp.Body).Decode(&verifyReport); err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if verifyReport.HealthyCount != 1 || verifyReport.MCPToolCount != 34 {
		t.Fatalf("unexpected verify report: %+v", verifyReport)
	}

	// 4. POST /api/ai/harnesses/launch-terminal
	launchBody, _ := json.Marshal(map[string]any{"harness_id": "codex", "prompt": "检查重复照片"})
	resp, err = http.Post(ts.URL+"/api/ai/harnesses/launch-terminal", "application/json", bytes.NewReader(launchBody))
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/ai/harnesses/launch-terminal status=%d", resp.StatusCode)
	}
	var launchRes ai.LaunchResult
	if err := json.NewDecoder(resp.Body).Decode(&launchRes); err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if !launchRes.OK || !launched || launchRes.HarnessID != "codex" || launchRes.Terminal != "Terminal.app" {
		t.Fatalf("unexpected launch response: %+v launched=%v", launchRes, launched)
	}
}

func TestAIProvidersConfigModelsAndConsoleHTTP(t *testing.T) {
	tmp := t.TempDir()
	db, err := ledger.Open(filepath.Join(tmp, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	// Mock Ollama tags server
	mockOllama := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/tags" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"models": []map[string]any{
					{"name": "qwen2.5vl:7b"},
					{"name": "llama3.2:latest"},
				},
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer mockOllama.Close()

	// Mock OpenAI-compatible server for /v1/models and /v1/chat/completions
	mockOpenAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer sk-super-secret-9999" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/v1/models":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]string{
					{"id": "qwen-vl-max-latest"},
					{"id": "qwen-plus"},
				},
			})
		case "/v1/chat/completions":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{
					{"message": map[string]any{"content": "OK · connected"}},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockOpenAI.Close()

	var openedURLs []string
	restoreOpener := ai.SetURLOpenerForTest(func(_ context.Context, targetURL string) error {
		openedURLs = append(openedURLs, targetURL)
		return nil
	})
	defer restoreOpener()

	hub := hruntime.NewHub()
	evCh, unsub := hub.Subscribe()
	defer unsub()

	srv := server.New(db, hub)
	srv.SetOllamaHost(mockOllama.URL)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	postJSON := func(path string, body any) *http.Response {
		raw, _ := json.Marshal(body)
		r, err := http.Post(ts.URL+path, "application/json", bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		return r
	}

	// 1. GET /api/ai/providers
	resp, err := http.Get(ts.URL + "/api/ai/providers")
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/ai/providers status=%d", resp.StatusCode)
	}
	var provResp struct {
		Providers []ai.AIProviderPreset `json:"providers"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&provResp); err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if len(provResp.Providers) != 9 || provResp.Providers[0].ID != "qwen" || !provResp.Providers[7].LocalDetected {
		t.Fatalf("unexpected GET /api/ai/providers response: %+v", provResp)
	}

	// 2. POST /api/ai/providers/open-console (valid provider ID + rejected file://)
	resp = postJSON("/api/ai/providers/open-console", map[string]any{"provider_id": "gemini"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/ai/providers/open-console status=%d", resp.StatusCode)
	}
	var openResp struct {
		OK         bool   `json:"ok"`
		ProviderID string `json:"provider_id"`
		URL        string `json:"url"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&openResp)
	_ = resp.Body.Close()
	if !openResp.OK || openResp.ProviderID != "gemini" || openResp.URL != "https://aistudio.google.com/apikey" || len(openedURLs) != 1 {
		t.Fatalf("unexpected open-console response: %+v opened=%+v", openResp, openedURLs)
	}

	resp = postJSON("/api/ai/providers/open-console", map[string]any{"url": "file:///etc/passwd"})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for file:// URL, got %d", resp.StatusCode)
	}
	_ = resp.Body.Close()
	if len(openedURLs) != 1 {
		t.Fatalf("rejected file:// URL must not open browser")
	}

	// 3. GET /api/ai/config (defaults)
	resp, err = http.Get(ts.URL + "/api/ai/config")
	if err != nil {
		t.Fatal(err)
	}
	var cfgResp domain.SavedAIConfig
	_ = json.NewDecoder(resp.Body).Decode(&cfgResp)
	_ = resp.Body.Close()
	if cfgResp.Configured || cfgResp.ProviderID != "ollama" {
		t.Fatalf("unexpected default GET /api/ai/config: %+v", cfgResp)
	}

	// 4. POST /api/ai/config -> saves & emits sanitized SSE (NO api_key!)
	resp = postJSON("/api/ai/config", map[string]any{
		"provider_id":     "qwen",
		"base_url":        mockOpenAI.URL + "/v1",
		"api_key":         "sk-super-secret-9999",
		"model":           "qwen-plus",
		"send_thumbnails": true,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/ai/config status=%d", resp.StatusCode)
	}
	var savedCfg domain.SavedAIConfig
	_ = json.NewDecoder(resp.Body).Decode(&savedCfg)
	_ = resp.Body.Close()
	if !savedCfg.Configured || !savedCfg.HasAPIKey || savedCfg.APIKeyMasked != "sk-su...9999" {
		t.Fatalf("unexpected saved AI config: %+v", savedCfg)
	}

	deadline := time.After(2 * time.Second)
	gotAIConfigEvent := false
	for !gotAIConfigEvent {
		select {
		case ev := <-evCh:
			if ev.Type != "ai_config_updated" {
				continue
			}
			evJSON, _ := json.Marshal(ev)
			if strings.Contains(string(evJSON), "sk-super-secret-9999") || strings.Contains(string(evJSON), `"api_key"`) {
				t.Fatalf("SSE event must NEVER leak api_key: %s", string(evJSON))
			}
			gotAIConfigEvent = true
		case <-deadline:
			t.Fatalf("timed out waiting for ai_config_updated SSE event")
		}
	}

	// 5. POST /api/ai/models -> live discovery
	resp = postJSON("/api/ai/models", map[string]any{
		"base_url": mockOpenAI.URL + "/v1",
		"api_key":  "sk-super-secret-9999",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/ai/models status=%d", resp.StatusCode)
	}
	var modelsResp struct {
		Count  int      `json:"count"`
		Models []string `json:"models"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&modelsResp)
	_ = resp.Body.Close()
	if modelsResp.Count != 2 || modelsResp.Models[0] != "qwen-plus" || modelsResp.Models[1] != "qwen-vl-max-latest" {
		t.Fatalf("unexpected POST /api/ai/models response: %+v", modelsResp)
	}

	// 6. POST /api/ai/test with save_on_success=true persists config & marks verified_at
	resp = postJSON("/api/ai/test", map[string]any{
		"provider_id":     "qwen",
		"base_url":        mockOpenAI.URL + "/v1",
		"api_key":         "sk-super-secret-9999",
		"model":           "qwen-vl-max-latest",
		"save_on_success": true,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/ai/test status=%d", resp.StatusCode)
	}
	var testResp struct {
		OK     bool                 `json:"ok"`
		Model  string               `json:"model"`
		Reply  string               `json:"reply"`
		Saved  bool                 `json:"saved"`
		Config domain.SavedAIConfig `json:"config"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&testResp)
	_ = resp.Body.Close()
	if !testResp.OK || !testResp.Saved || testResp.Reply != "OK · connected" || testResp.Config.VerifiedAt == nil || testResp.Config.Model != "qwen-vl-max-latest" {
		t.Fatalf("unexpected POST /api/ai/test response: %+v", testResp)
	}

	// Drain SSE event from save_on_success and verify no api_key leak
	select {
	case ev := <-evCh:
		evJSON, _ := json.Marshal(ev)
		if strings.Contains(string(evJSON), "sk-super-secret-9999") || strings.Contains(string(evJSON), `"api_key"`) {
			t.Fatalf("save_on_success SSE event leaked api_key: %s", string(evJSON))
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for save_on_success ai_config_updated SSE event")
	}

	// Confirm GET /api/ai/config reflects verified state
	resp, err = http.Get(ts.URL + "/api/ai/config")
	if err != nil {
		t.Fatal(err)
	}
	var finalCfg domain.SavedAIConfig
	_ = json.NewDecoder(resp.Body).Decode(&finalCfg)
	_ = resp.Body.Close()
	if finalCfg.VerifiedAt == nil || finalCfg.LastTestReply != "OK · connected" || finalCfg.Model != "qwen-vl-max-latest" {
		t.Fatalf("expected persisted verified config, got %+v", finalCfg)
	}
}

func TestUpdaterHTTPAndSSEWorkflow(t *testing.T) {
	tmp := t.TempDir()
	db, err := ledger.Open(filepath.Join(tmp, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	platform := "darwin-aarch64"
	payload := []byte("signed-http-updater-dmg-content")
	kp, err := updater.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	artPath := filepath.Join(tmp, "HomeRoll-0.9.1.dmg")
	if err := os.WriteFile(artPath, payload, 0o644); err != nil {
		t.Fatal(err)
	}
	sha, sz, sig, err := updater.SignArtifact(kp.PrivateKey, artPath, "0.9.1", 10, "release", platform)
	if err != nil {
		t.Fatal(err)
	}

	var feedSrv *httptest.Server
	feedSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest.json":
			_ = json.NewEncoder(w).Encode(updater.UpdateFeed{
				Version: "0.9.1",
				Build:   10,
				Channel: "release",
				PubDate: "2026-12-27T10:00:00Z",
				MinOS:   "13.0",
				Notes:   []string{"Signed update via HTTP test"},
				Platforms: map[string]updater.FeedPlatform{
					platform: {
						URL:       feedSrv.URL + "/HomeRoll-0.9.1.dmg",
						Size:      sz,
						SHA256:    sha,
						Signature: sig,
					},
				},
			})
		case "/HomeRoll-0.9.1.dmg":
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer feedSrv.Close()

	hub := hruntime.NewHub()
	upd := updater.NewManager(db, updater.Options{
		StagingDir: filepath.Join(tmp, "staging"),
	})
	srv := server.NewWithUpdater(db, hub, upd)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	evCh, unsub := hub.Subscribe()
	defer unsub()

	postJSON := func(path string, body any) *http.Response {
		raw, _ := json.Marshal(body)
		r, err := http.Post(ts.URL+path, "application/json", bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		return r
	}

	// 1. GET /health includes version.Version and version.BuildNumber()
	resp, err := http.Get(ts.URL + "/health")
	if err != nil {
		t.Fatal(err)
	}
	var health map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&health)
	_ = resp.Body.Close()
	if health["version"] != version.Version || int(health["build"].(float64)) != version.BuildNumber() {
		t.Fatalf("unexpected /health version/build: %+v", health)
	}

	// 2. POST /api/updater/config
	resp = postJSON("/api/updater/config", map[string]any{
		"installed_version": "0.9.0",
		"installed_build":   9,
		"channel":           "release",
		"bundle_id":         "com.homeroll.app",
		"os_version":        "14.5",
		"platform":          platform,
		"feed_url":          feedSrv.URL + "/latest.json",
		"public_key":        kp.PublicKey,
		"auto_check":        true,
		"auto_download":     false,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/updater/config status=%d", resp.StatusCode)
	}
	var cfgState updater.State
	_ = json.NewDecoder(resp.Body).Decode(&cfgState)
	_ = resp.Body.Close()
	if cfgState.FeedURL != feedSrv.URL+"/latest.json" || cfgState.BundleID != "com.homeroll.app" {
		t.Fatalf("unexpected config state: %+v", cfgState)
	}

	// Verify SSE event update_state emitted
	select {
	case ev := <-evCh:
		if ev.Type != "update_state" {
			t.Fatalf("expected update_state SSE event, got %s", ev.Type)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for update_state SSE event")
	}

	// 3. POST /api/updater/check
	resp = postJSON("/api/updater/check", map[string]any{"manual": true})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/updater/check status=%d", resp.StatusCode)
	}
	var chkState updater.State
	_ = json.NewDecoder(resp.Body).Decode(&chkState)
	_ = resp.Body.Close()
	if chkState.Phase != updater.PhaseAvailable || chkState.TargetVersion != "0.9.1" {
		t.Fatalf("expected available state, got %+v", chkState)
	}

	// 4. POST /api/updater/defer
	resp = postJSON("/api/updater/defer", map[string]any{})
	var defState updater.State
	_ = json.NewDecoder(resp.Body).Decode(&defState)
	_ = resp.Body.Close()
	if defState.DeferredVersion != "0.9.1" || defState.Phase != updater.PhaseAvailable {
		t.Fatalf("unexpected defer state: %+v", defState)
	}

	// 5. POST /api/updater/download with wait=true
	resp = postJSON("/api/updater/download", map[string]any{"wait": true})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/updater/download status=%d", resp.StatusCode)
	}
	var dlState updater.State
	_ = json.NewDecoder(resp.Body).Decode(&dlState)
	_ = resp.Body.Close()
	if dlState.Phase != updater.PhaseReady || dlState.StagedSHA256 != sha {
		t.Fatalf("expected ready state after download, got %+v", dlState)
	}

	// 6. POST /api/updater/install-on-quit
	resp = postJSON("/api/updater/install-on-quit", map[string]any{"enabled": true})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/updater/install-on-quit status=%d", resp.StatusCode)
	}
	var ioqState updater.State
	_ = json.NewDecoder(resp.Body).Decode(&ioqState)
	_ = resp.Body.Close()
	if !ioqState.InstallOnQuit {
		t.Fatalf("expected install_on_quit=true, got %+v", ioqState)
	}

	// 7. GET /api/updater/state matches
	resp, err = http.Get(ts.URL + "/api/updater/state")
	if err != nil {
		t.Fatal(err)
	}
	var curState updater.State
	_ = json.NewDecoder(resp.Body).Decode(&curState)
	_ = resp.Body.Close()
	if curState.Phase != updater.PhaseReady || !curState.InstallOnQuit {
		t.Fatalf("unexpected GET /api/updater/state: %+v", curState)
	}

	// 8. POST /api/ui/state with update_popover_open & app metadata
	resp = postJSON("/api/ui/state", map[string]any{
		"active_tab":          "family",
		"update_popover_open": true,
		"app_version":         "0.9.0",
		"app_build":           9,
		"app_channel":         "dev",
		"bundle_id":           "com.homeroll.app.dev",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/ui/state status=%d", resp.StatusCode)
	}
	var uiState hruntime.UIState
	_ = json.NewDecoder(resp.Body).Decode(&uiState)
	_ = resp.Body.Close()
	if !uiState.UpdatePopoverOpen || uiState.AppChannel != "dev" || uiState.BundleID != "com.homeroll.app.dev" || uiState.ActiveTab != "family" {
		t.Fatalf("unexpected POST /api/ui/state result: %+v", uiState)
	}

	// 9. POST /api/updater/reset-error clears error state cleanly
	_ = postJSON("/api/updater/config", map[string]any{"feed_url": "http://evil.example.com/latest.json"})
	_ = postJSON("/api/updater/check", map[string]any{"manual": true})
	resp = postJSON("/api/updater/reset-error", map[string]any{})
	var resetState updater.State
	_ = json.NewDecoder(resp.Body).Decode(&resetState)
	_ = resp.Body.Close()
	if resetState.Phase != updater.PhaseIdle || resetState.ErrorCode != "" {
		t.Fatalf("expected reset-error to clear error to idle, got %+v", resetState)
	}
}

func TestVideoStreamingAppleSessionAndOpenExternalHTTP(t *testing.T) {
	tmp := t.TempDir()
	db, err := ledger.Open(filepath.Join(tmp, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	// 1. Seed a local video file and scan it into the ledger
	videoDir := filepath.Join(tmp, "videos")
	if err := os.MkdirAll(videoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	localVideoPayload := bytes.Repeat([]byte("0123456789ABCDEF"), 4) // 64 bytes
	localVideoPath := filepath.Join(videoDir, "clip_20260401.mp4")
	if err := os.WriteFile(localVideoPath, localVideoPayload, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := connector.ScanLocalDirectory(db, "Videos", domain.SourceLocal, videoDir); err != nil {
		t.Fatal(err)
	}

	// 2. Seed two Apple Photos video records via cross-platform ingest
	if _, err := connector.IngestApplePhotosRecords(db, "Mac Apple Photos", []connector.ApplePhotoRecord{
		{
			LocalIdentifier:  "APPLE-VID-001/L0/001",
			MediaType:        "video",
			CreationDate:     "2026-04-02T12:00:00Z",
			PixelWidth:       1920,
			PixelHeight:      1080,
			OriginalFilename: "IMG_0001.MOV",
		},
		{
			LocalIdentifier:  "APPLE-VID-002/L0/001",
			MediaType:        "video",
			CreationDate:     "2026-04-03T12:00:00Z",
			PixelWidth:       1920,
			PixelHeight:      1080,
			OriginalFilename: "IMG_0002.MOV",
		},
	}); err != nil {
		t.Fatal(err)
	}

	assets, err := db.SearchAssets(ledger.AssetQuery{Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	var localRepID, appleRepID, appleRepID2 string
	for _, a := range assets {
		switch a.OriginalName {
		case "clip_20260401.mp4":
			localRepID = a.CanonicalReplicaID
		case "IMG_0001.MOV":
			appleRepID = a.CanonicalReplicaID
		case "IMG_0002.MOV":
			appleRepID2 = a.CanonicalReplicaID
		}
	}
	if localRepID == "" || appleRepID == "" || appleRepID2 == "" {
		t.Fatalf("failed to resolve seeded replica IDs: local=%q apple1=%q apple2=%q", localRepID, appleRepID, appleRepID2)
	}

	var openedPaths []string
	restoreOpen := server.SetOpenExternalFileForTest(func(_ context.Context, targetPath string) error {
		openedPaths = append(openedPaths, targetPath)
		return nil
	})
	defer restoreOpen()

	hub := hruntime.NewHub()
	srv := server.New(db, hub)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	postJSON := func(path string, body any) *http.Response {
		raw, _ := json.Marshal(body)
		r, err := http.Post(ts.URL+path, "application/json", bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		return r
	}

	// 3. Verify CORS headers allow HEAD, Range, and expose Content-Range / Accept-Ranges / Content-Length
	optReq, _ := http.NewRequest(http.MethodOptions, ts.URL+"/api/media/video", nil)
	optReq.Header.Set("Origin", "http://localhost:1420")
	optResp, err := http.DefaultClient.Do(optReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = optResp.Body.Close()
	if optResp.StatusCode != http.StatusNoContent {
		t.Fatalf("OPTIONS /api/media/video status=%d, want 204", optResp.StatusCode)
	}
	if !strings.Contains(optResp.Header.Get("Access-Control-Allow-Methods"), "HEAD") ||
		!strings.Contains(optResp.Header.Get("Access-Control-Allow-Headers"), "Range") ||
		!strings.Contains(optResp.Header.Get("Access-Control-Expose-Headers"), "Content-Range") {
		t.Fatalf("unexpected CORS headers: methods=%q allow-headers=%q expose=%q",
			optResp.Header.Get("Access-Control-Allow-Methods"),
			optResp.Header.Get("Access-Control-Allow-Headers"),
			optResp.Header.Get("Access-Control-Expose-Headers"))
	}

	// 4. GET /api/media/video with Range: bytes=0-15 -> 206 Partial Content + exact 16 bytes
	rangeReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/media/video?replica_id="+url.QueryEscape(localRepID), nil)
	rangeReq.Header.Set("Range", "bytes=0-15")
	resp, err := http.DefaultClient.Do(rangeReq)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent {
		t.Fatalf("GET Range /api/media/video status=%d, want 206 (body=%q)", resp.StatusCode, string(body))
	}
	if resp.Header.Get("Content-Type") != "video/mp4" {
		t.Fatalf("Content-Type=%q, want video/mp4", resp.Header.Get("Content-Type"))
	}
	if resp.Header.Get("Accept-Ranges") != "bytes" {
		t.Fatalf("Accept-Ranges=%q, want bytes", resp.Header.Get("Accept-Ranges"))
	}
	if resp.Header.Get("Content-Range") != "bytes 0-15/64" {
		t.Fatalf("Content-Range=%q, want bytes 0-15/64", resp.Header.Get("Content-Range"))
	}
	if !bytes.Equal(body, localVideoPayload[:16]) {
		t.Fatalf("Range body=%q, want %q", string(body), string(localVideoPayload[:16]))
	}

	// 5. HEAD /api/media/video works with Accept-Ranges and Content-Length
	headReq, _ := http.NewRequest(http.MethodHead, ts.URL+"/api/media/video?replica_id="+url.QueryEscape(localRepID), nil)
	headResp, err := http.DefaultClient.Do(headReq)
	if err != nil {
		t.Fatal(err)
	}
	headBody, _ := io.ReadAll(headResp.Body)
	_ = headResp.Body.Close()
	if headResp.StatusCode != http.StatusOK || len(headBody) != 0 || headResp.Header.Get("Accept-Ranges") != "bytes" || headResp.Header.Get("Content-Length") != "64" {
		t.Fatalf("unexpected HEAD /api/media/video: status=%d len=%d accept-ranges=%q content-length=%q",
			headResp.StatusCode, len(headBody), headResp.Header.Get("Accept-Ranges"), headResp.Header.Get("Content-Length"))
	}

	// 6. Apple Photos video BEFORE apple-session returns 404
	resp, err = http.Get(ts.URL + "/api/media/video?replica_id=" + url.QueryEscape(appleRepID))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 before apple-session init, got %d", resp.StatusCode)
	}

	// 7. POST /api/media/video/apple-session validation rejections
	exportedMOVPath := filepath.Join(tmp, "exported_apple.mov")
	applePayload := bytes.Repeat([]byte("APPLEVIDEOBYTES!"), 4) // 64 bytes
	if err := os.WriteFile(exportedMOVPath, applePayload, 0o644); err != nil {
		t.Fatal(err)
	}
	emptyFilePath := filepath.Join(tmp, "empty.mov")
	if err := os.WriteFile(emptyFilePath, nil, 0o644); err != nil {
		t.Fatal(err)
	}

	// Unknown replica -> 404
	resp = postJSON("/api/media/video/apple-session", map[string]any{
		"replica_id": "nonexistent-replica",
		"local_path": exportedMOVPath,
	})
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown replica_id, got %d", resp.StatusCode)
	}

	// Non-apple local replica -> 400
	resp = postJSON("/api/media/video/apple-session", map[string]any{
		"replica_id": localRepID,
		"local_path": exportedMOVPath,
	})
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for non-apple replica, got %d", resp.StatusCode)
	}

	// Empty file -> 400
	resp = postJSON("/api/media/video/apple-session", map[string]any{
		"replica_id": appleRepID,
		"local_path": emptyFilePath,
	})
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for 0-byte local_path, got %d", resp.StatusCode)
	}

	// Directory path -> 400
	resp = postJSON("/api/media/video/apple-session", map[string]any{
		"replica_id": appleRepID,
		"local_path": tmp,
	})
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for directory local_path, got %d", resp.StatusCode)
	}

	// 8. Valid POST /api/media/video/apple-session -> 200 OK & subsequent GET + Range works!
	resp = postJSON("/api/media/video/apple-session", map[string]any{
		"replica_id": appleRepID,
		"local_path": exportedMOVPath,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/media/video/apple-session status=%d, want 200", resp.StatusCode)
	}
	var sessionResp struct {
		OK        bool   `json:"ok"`
		ReplicaID string `json:"replica_id"`
		StreamURL string `json:"stream_url"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&sessionResp); err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	wantStreamURL := "/api/media/video?replica_id=" + url.QueryEscape(appleRepID)
	if !sessionResp.OK || sessionResp.ReplicaID != appleRepID || sessionResp.StreamURL != wantStreamURL {
		t.Fatalf("unexpected apple-session response: %+v", sessionResp)
	}

	// Full GET on Apple stream_url -> 200 OK
	resp, err = http.Get(ts.URL + sessionResp.StreamURL)
	if err != nil {
		t.Fatal(err)
	}
	fullAppleBody, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "video/quicktime" || !bytes.Equal(fullAppleBody, applePayload) {
		t.Fatalf("unexpected full Apple video GET: status=%d ct=%q len=%d", resp.StatusCode, resp.Header.Get("Content-Type"), len(fullAppleBody))
	}

	// Range GET on Apple stream_url -> 206 Partial Content
	appleRangeReq, _ := http.NewRequest(http.MethodGet, ts.URL+sessionResp.StreamURL, nil)
	appleRangeReq.Header.Set("Range", "bytes=4-19")
	resp, err = http.DefaultClient.Do(appleRangeReq)
	if err != nil {
		t.Fatal(err)
	}
	appleSlice, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent || resp.Header.Get("Content-Range") != "bytes 4-19/64" || !bytes.Equal(appleSlice, applePayload[4:20]) {
		t.Fatalf("unexpected Apple Range GET: status=%d range=%q body=%q", resp.StatusCode, resp.Header.Get("Content-Range"), string(appleSlice))
	}

	// 9. POST /api/media/open-external validation & stub invocation
	// Missing replica -> 404
	resp = postJSON("/api/media/open-external", map[string]any{"replica_id": "missing-id"})
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown replica in open-external, got %d", resp.StatusCode)
	}

	// Unregistered Apple replica without local_path -> 400
	resp = postJSON("/api/media/open-external", map[string]any{"replica_id": appleRepID2})
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for unregistered apple replica without local_path, got %d", resp.StatusCode)
	}

	// Local replica -> 200 OK
	resp = postJSON("/api/media/open-external", map[string]any{"replica_id": localRepID})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/media/open-external (local) status=%d", resp.StatusCode)
	}
	var openExtResp struct {
		OK   bool   `json:"ok"`
		Path string `json:"path"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&openExtResp)
	_ = resp.Body.Close()
	if !openExtResp.OK || openExtResp.Path != filepath.Clean(localVideoPath) {
		t.Fatalf("unexpected open-external (local) response: %+v", openExtResp)
	}

	// Registered Apple replica -> 200 OK using session path
	resp = postJSON("/api/media/open-external", map[string]any{"replica_id": appleRepID})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/media/open-external (apple session) status=%d", resp.StatusCode)
	}
	openExtResp = struct {
		OK   bool   `json:"ok"`
		Path string `json:"path"`
	}{}
	_ = json.NewDecoder(resp.Body).Decode(&openExtResp)
	_ = resp.Body.Close()
	if !openExtResp.OK || openExtResp.Path != filepath.Clean(exportedMOVPath) {
		t.Fatalf("unexpected open-external (apple session) response: %+v", openExtResp)
	}

	// Unregistered Apple replica WITH valid local_path -> 200 OK
	resp = postJSON("/api/media/open-external", map[string]any{
		"replica_id": appleRepID2,
		"local_path": exportedMOVPath,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/media/open-external (apple explicit local_path) status=%d", resp.StatusCode)
	}
	_ = resp.Body.Close()

	if len(openedPaths) != 3 ||
		openedPaths[0] != filepath.Clean(localVideoPath) ||
		openedPaths[1] != filepath.Clean(exportedMOVPath) ||
		openedPaths[2] != filepath.Clean(exportedMOVPath) {
		t.Fatalf("unexpected stub openExternalFileFn invocations: %+v", openedPaths)
	}
}

func TestBackgroundCleanupAndAIAdviseJobsHTTP(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	db, err := ledger.Open(filepath.Join(tmp, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	// Create local duplicates + archive target
	dirA := filepath.Join(tmp, "srcA")
	dirB := filepath.Join(tmp, "srcB")
	archiveDir := filepath.Join(tmp, "ArchiveDrive")
	_ = os.MkdirAll(dirA, 0o755)
	_ = os.MkdirAll(dirB, 0o755)
	_ = os.MkdirAll(archiveDir, 0o755)

	pA := filepath.Join(dirA, "IMG_20260601_090000.jpg")
	pB := filepath.Join(dirB, "IMG_20260601_copy.jpg")
	_ = os.WriteFile(pA, []byte("family-photo-payload-bytes-999"), 0o644)
	_ = os.WriteFile(pB, []byte("family-photo-payload-bytes-999"), 0o644)

	if _, err := connector.ScanLocalDirectory(db, "主库", domain.SourceLocal, dirA); err != nil {
		t.Fatal(err)
	}
	if _, err := connector.ScanLocalDirectory(db, "副本", domain.SourceYiKeImport, dirB); err != nil {
		t.Fatal(err)
	}

	// Mock OpenAI server for POST /api/jobs/ai-advise
	mockOpenAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		replyJSON := `{"summary":"已建议保留主库原图","advices":[{"cluster_id":"ast_1","recommended_keep_replica_id":"rep_1","confidence":"high","reason":"主库原图优先","suggest_trash_redundant":true}]}`
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]any{"content": replyJSON}},
			},
		})
	}))
	defer mockOpenAI.Close()

	hub := hruntime.NewHub()
	srv := server.New(db, hub)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	postJSON := func(path string, body any) *http.Response {
		raw, _ := json.Marshal(body)
		r, err := http.Post(ts.URL+path, "application/json", bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		return r
	}

	// A single-asset preview must never broaden into full-library cleanup.
	for _, args := range []map[string]any{
		{"scope": "exact", "asset_id": "ast_unknown"},
		{"scope": "similar"},
	} {
		response := postJSON("/api/cleanup/preview", args)
		var p planner.CleanupPlan
		err := json.NewDecoder(response.Body).Decode(&p)
		_ = response.Body.Close()
		if err != nil || response.StatusCode != http.StatusOK || p.TrashableCount != 0 || len(p.Groups) != 0 {
			t.Fatalf("unexpected scoped preview: %+v, err=%v", p, err)
		}
	}
	// 1. Test POST /api/jobs/ai-advise -> 202 Accepted and completes with advice_result populated
	resp := postJSON("/api/jobs/ai-advise", map[string]any{
		"base_url":        mockOpenAI.URL + "/v1",
		"api_key":         "sk-test",
		"model":           "qwen-vl-max",
		"send_thumbnails": false,
		"scope":           "exact",
		"max_distance":    8,
	})
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("POST /api/jobs/ai-advise status=%d, want 202", resp.StatusCode)
	}
	var aiJob hruntime.ScanJob
	_ = json.NewDecoder(resp.Body).Decode(&aiJob)
	_ = resp.Body.Close()
	if aiJob.Kind != "ai_advise" {
		t.Fatalf("expected kind=ai_advise, got %+v", aiJob)
	}

	deadline := time.Now().Add(5 * time.Second)
	aiDone := false
	for time.Now().Before(deadline) {
		for _, j := range hub.ListJobs() {
			if j.ID == aiJob.ID && j.Status == hruntime.JobCompleted {
				if j.AdviceResult == nil {
					t.Fatalf("expected populated advice_result, got nil")
				}
				rawAdvice, _ := json.Marshal(j.AdviceResult)
				if !strings.Contains(string(rawAdvice), `"model":"qwen-vl-max"`) || !strings.Contains(string(rawAdvice), `"suggest_trash_redundant":true`) {
					t.Fatalf("unexpected advice_result payload: %s", string(rawAdvice))
				}
				aiDone = true
				break
			}
		}
		if aiDone {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !aiDone {
		t.Fatalf("background ai_advise job did not complete in time; jobs=%+v", hub.ListJobs())
	}

	// 2. Archive to archiveDir & preview post_align with keep_one_source=false via HTTP
	plan, err := planner.BuildArchivePlanWithOptions(db, domain.SourceLocal, archiveDir, true, planner.PlanOptions{
		ScreenshotMode: "original",
		BurstMode:      "all",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := planner.ApplyLocalPlan(db, plan.ID, true); err != nil {
		t.Fatal(err)
	}

	resp = postJSON("/api/cleanup/preview", map[string]any{
		"scope":           "post_align",
		"target_location": archiveDir,
		"keep_one_source": false,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/cleanup/preview(post_align) status=%d", resp.StatusCode)
	}
	var preview planner.CleanupPlan
	_ = json.NewDecoder(resp.Body).Decode(&preview)
	_ = resp.Body.Close()
	if preview.TrashableCount != 2 || preview.KeepOneSource == nil || *preview.KeepOneSource {
		t.Fatalf("unexpected post_align preview: %+v", preview)
	}

	var items []planner.CleanupActionItem
	for _, g := range preview.Groups {
		for _, c := range g.Redundant {
			items = append(items, planner.CleanupActionItem{
				ReplicaID:       c.ReplicaID,
				KeepArchivePath: c.KeepArchivePath,
			})
		}
	}

	// 3. POST /api/jobs/cleanup without confirm -> 400
	resp = postJSON("/api/jobs/cleanup", map[string]any{
		"items":   items,
		"confirm": false,
	})
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 without confirm=true, got %d", resp.StatusCode)
	}

	// 4. POST /api/jobs/cleanup with confirm=true -> 202 Accepted and completes with trashed_count=2
	events, unsubscribe := hub.Subscribe()
	defer unsubscribe()
	resp = postJSON("/api/jobs/cleanup", map[string]any{
		"items":   items,
		"confirm": true,
		"label":   "归档后清理测试",
	})
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("POST /api/jobs/cleanup status=%d, want 202", resp.StatusCode)
	}
	var cleanJob hruntime.ScanJob
	_ = json.NewDecoder(resp.Body).Decode(&cleanJob)
	_ = resp.Body.Close()
	if cleanJob.Kind != "cleanup_trash" || cleanJob.TotalItems != 2 {
		t.Fatalf("unexpected cleanup_trash job: %+v", cleanJob)
	}

	deadline = time.Now().Add(5 * time.Second)
	cleanDone := false
	for time.Now().Before(deadline) {
		for _, j := range hub.ListJobs() {
			if j.ID == cleanJob.ID && j.Status == hruntime.JobCompleted {
				if j.TrashedCount != 2 || j.ReclaimedBytes <= 0 || j.ProcessedItems != 2 {
					t.Fatalf("unexpected completed cleanup_trash metrics: %+v", j)
				}
				cleanDone = true
				break
			}
		}
		if cleanDone {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !cleanDone {
		t.Fatalf("background cleanup_trash job did not complete in time; jobs=%+v", hub.ListJobs())
	}
	timeout := time.After(2 * time.Second)
	for {
		select {
		case ev := <-events:
			if ev.Type != "cleanup_executed" {
				continue
			}
			// Both replicas belong to the same asset. Send its ID once.
			ids, ok := ev.Payload["removed_asset_ids"].([]string)
			if !ok || len(ids) != 1 || ids[0] != preview.Groups[0].ClusterID ||
				ev.Payload["job_id"] != cleanJob.ID || ev.Payload["trashed_count"] != 2 {
				t.Fatalf("unexpected cleanup event: %+v", ev)
			}
		case <-timeout:
			t.Fatal("missing cleanup_executed event")
		}
		break
	}
	if _, err := os.Stat(pA); !os.IsNotExist(err) {
		t.Fatalf("expected pA moved to trash")
	}
	if _, err := os.Stat(pB); !os.IsNotExist(err) {
		t.Fatalf("expected pB moved to trash")
	}

	// 5. Verify CancelJob works cleanly for a larger background cleanup job
	cancelDirA := filepath.Join(tmp, "cancelA")
	cancelDirB := filepath.Join(tmp, "cancelB")
	_ = os.MkdirAll(cancelDirA, 0o755)
	_ = os.MkdirAll(cancelDirB, 0o755)
	for i := 0; i < 16; i++ {
		data := []byte("cancel-payload-" + string(rune('a'+i)))
		_ = os.WriteFile(filepath.Join(cancelDirA, "C_"+string(rune('a'+i))+".jpg"), data, 0o644)
		_ = os.WriteFile(filepath.Join(cancelDirB, "D_"+string(rune('a'+i))+".jpg"), data, 0o644)
	}
	if _, err := connector.ScanLocalDirectory(db, "CancelA", domain.SourceLocal, cancelDirA); err != nil {
		t.Fatal(err)
	}
	if _, err := connector.ScanLocalDirectory(db, "CancelB", domain.SourceYiKeImport, cancelDirB); err != nil {
		t.Fatal(err)
	}
	exactPlan, err := planner.BuildCleanupPlan(db, "exact", 8, nil)
	if err != nil {
		t.Fatal(err)
	}
	var cancelItems []planner.CleanupActionItem
	for _, g := range exactPlan.Groups {
		for _, c := range g.Redundant {
			cancelItems = append(cancelItems, planner.CleanupActionItem{
				ReplicaID:     c.ReplicaID,
				KeepReplicaID: c.KeepReplicaID,
			})
		}
	}
	resp = postJSON("/api/jobs/cleanup", map[string]any{
		"items":   cancelItems,
		"confirm": true,
	})
	var cancelJob hruntime.ScanJob
	_ = json.NewDecoder(resp.Body).Decode(&cancelJob)
	_ = resp.Body.Close()

	// Cancel immediately; job must terminate cleanly in either cancelled or completed state (never stuck running)
	_, _ = hub.CancelJob(cancelJob.ID)
	deadline = time.Now().Add(5 * time.Second)
	terminated := false
	for time.Now().Before(deadline) {
		for _, j := range hub.ListJobs() {
			if j.ID == cancelJob.ID && (j.Status == hruntime.JobCancelled || j.Status == hruntime.JobCompleted) {
				terminated = true
				break
			}
		}
		if terminated {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !terminated {
		t.Fatalf("cancelled cleanup_trash job did not terminate in time")
	}
}
