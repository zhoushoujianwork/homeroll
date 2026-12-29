package server_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
	"github.com/zhoushoujianwork/homeroll/core/internal/media"
	hruntime "github.com/zhoushoujianwork/homeroll/core/internal/runtime"
	"github.com/zhoushoujianwork/homeroll/core/internal/server"
)

func makePNGBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x % 255), G: uint8(y % 255), B: 180, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func postJSON(t *testing.T, handler http.Handler, path string, body any, origin string) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func TestServerS3PreviewCachePairGroupBudgetAndColdBlocking(t *testing.T) {
	cacheDir := t.TempDir()
	restoreCache := media.SetCloudThumbCacheDirForTest(cacheDir)
	defer restoreCache()

	tmp := t.TempDir()
	db, err := ledger.Open(filepath.Join(tmp, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	pngBytes := makePNGBytes(t, 600, 400)
	var s3Fetches atomic.Int32
	s3Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/homeroll-thumbs/") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		s3Fetches.Add(1)
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngBytes)
	}))
	defer s3Srv.Close()

	hub := hruntime.NewHub()
	srv := server.New(db, hub)
	srv.SetS3PreviewHTTPClientForTest(s3Srv.Client())
	h := srv.Handler()

	// Create local + S3 sources.
	localSrc, _ := db.UpsertSource("LocalCam", domain.SourceLocal, tmp, 100)
	s3Src, _ := db.UpsertSource("OSS", domain.SourceS3OSS, "s3://fam-bucket/", 50)

	// 1) Local companion JPEG + cloud-only RAW sharing the same pair_group -> 0 cloud traffic!
	compPath := filepath.Join(tmp, "IMG_1001.png")
	_ = os.WriteFile(compPath, pngBytes, 0o600)
	hComp := sha256.Sum256(pngBytes)
	_, _, _, _ = db.UpsertAssetReplica(ledger.IngestItem{
		SourceID: localSrc.ID, URI: compPath, OriginalName: "IMG_1001.png", SizeBytes: int64(len(pngBytes)),
		SHA256: hex.EncodeToString(hComp[:]), MediaType: domain.MediaPhoto, PairGroup: "pair_img_1001", PairRole: "jpeg", Category: domain.CategoryFamily,
	})
	rawSHA := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	_, rawCloudRepID, _, _ := db.UpsertAssetReplica(ledger.IngestItem{
		SourceID: s3Src.ID, URI: "s3://fam-bucket/2026/IMG_1001.ARW", OriginalName: "IMG_1001.ARW", SizeBytes: 25000000,
		SHA256: rawSHA, MediaType: domain.MediaRAW, PairGroup: "pair_img_1001", PairRole: "raw", Category: domain.CategoryFamily,
		StorageClass: "DeepColdArchive",
	})

	// 2) Standard cloud-only photo (on-demand fetch + disk cache).
	stdSHA := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	_, stdRepID, _, _ := db.UpsertAssetReplica(ledger.IngestItem{
		SourceID: s3Src.ID, URI: "s3://fam-bucket/2026/cloud_std.png", OriginalName: "cloud_std.png", SizeBytes: int64(len(pngBytes)),
		SHA256: stdSHA, MediaType: domain.MediaPhoto, Category: domain.CategoryFamily, StorageClass: "Standard",
	})

	// 3) Second Standard cloud-only photo (used to test budget exceeded).
	std2SHA := "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
	_, std2RepID, _, _ := db.UpsertAssetReplica(ledger.IngestItem{
		SourceID: s3Src.ID, URI: "s3://fam-bucket/2026/cloud_std2.png", OriginalName: "cloud_std2.png", SizeBytes: int64(len(pngBytes)),
		SHA256: std2SHA, MediaType: domain.MediaPhoto, Category: domain.CategoryFamily, StorageClass: "Standard",
	})

	// 4) Un-restored DeepColdArchive cloud-only photo.
	coldSHA := "dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd"
	_, coldRepID, _, _ := db.UpsertAssetReplica(ledger.IngestItem{
		SourceID: s3Src.ID, URI: "s3://fam-bucket/2020/cold_only.jpg", OriginalName: "cold_only.jpg", SizeBytes: 4000000,
		SHA256: coldSHA, MediaType: domain.MediaPhoto, Category: domain.CategoryFamily, StorageClass: "DeepColdArchive",
	})

	// Pair-group companion serves cloud RAW with ZERO cloud traffic even when preview is disabled!
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/media/file?replica_id="+rawCloudRepID, nil))
	if rec.Code != http.StatusOK || rec.Header().Get("X-HomeRoll-Preview-Source") != "pair-companion" {
		t.Fatalf("expected pair-companion 200, got code=%d src=%q", rec.Code, rec.Header().Get("X-HomeRoll-Preview-Source"))
	}
	if s3Fetches.Load() != 0 {
		t.Fatalf("expected 0 cloud fetches for pair-companion")
	}

	// Disabled cloud preview blocks Standard cloud-only photo.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/media/file?replica_id="+stdRepID, nil))
	if rec.Code != http.StatusNotFound || rec.Header().Get("X-HomeRoll-Preview-Blocked") != "disabled" {
		t.Fatalf("expected disabled 404, got code=%d hdr=%q", rec.Code, rec.Header().Get("X-HomeRoll-Preview-Blocked"))
	}

	// Untrusted origin rejected on POST /api/s3/preview/settings and /api/jobs/s3/warmup-previews.
	if r := postJSON(t, h, "/api/s3/preview/settings", map[string]any{"enabled": true}, "https://evil.example"); r.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for untrusted origin on /api/s3/, got %d", r.Code)
	}
	if r := postJSON(t, h, "/api/jobs/s3/warmup-previews", map[string]any{"mode": "local_only"}, "https://evil.example"); r.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for untrusted origin on /api/jobs/s3/, got %d", r.Code)
	}

	// Enable cloud preview with a tight 100-byte budget to test fetch -> cache -> budget_exceeded!
	pathStyle := true
	setRec := postJSON(t, h, "/api/s3/preview/settings", map[string]any{
		"enabled":           true,
		"budget_bytes":      100,
		"endpoint":          s3Srv.URL,
		"bucket":            "fam-bucket",
		"path_style":        pathStyle,
		"access_key_id":     "secret-ak",
		"secret_access_key": "secret-sk",
	}, "http://localhost:1420")
	if setRec.Code != http.StatusOK {
		t.Fatalf("preview settings failed: %d %s", setRec.Code, setRec.Body.String())
	}
	if strings.Contains(setRec.Body.String(), "secret-ak") || strings.Contains(setRec.Body.String(), "secret-sk") {
		t.Fatalf("credentials leaked in preview status response: %s", setRec.Body.String())
	}

	// Fetch Standard photo -> fetched once from S3, saved to disk cache!
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/media/file?replica_id="+stdRepID, nil))
	if rec.Code != http.StatusOK || rec.Header().Get("X-HomeRoll-Preview-Source") != "oss-resize" {
		t.Fatalf("expected oss-resize 200, got code=%d src=%q", rec.Code, rec.Header().Get("X-HomeRoll-Preview-Source"))
	}
	if s3Fetches.Load() != 1 {
		t.Fatalf("expected 1 s3 fetch, got %d", s3Fetches.Load())
	}

	// Second request for SAME photo serves from local-cache even though budget is now exceeded!
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/media/file?replica_id="+stdRepID, nil))
	if rec.Code != http.StatusOK || rec.Header().Get("X-HomeRoll-Preview-Source") != "local-cache" {
		t.Fatalf("expected local-cache 200, got code=%d src=%q", rec.Code, rec.Header().Get("X-HomeRoll-Preview-Source"))
	}
	if s3Fetches.Load() != 1 {
		t.Fatalf("expected still 1 s3 fetch after cache hit, got %d", s3Fetches.Load())
	}

	// Different uncached photo is blocked by budget_exceeded!
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/media/file?replica_id="+std2RepID, nil))
	if rec.Code != http.StatusNotFound || rec.Header().Get("X-HomeRoll-Preview-Blocked") != "budget_exceeded" {
		t.Fatalf("expected budget_exceeded 404, got code=%d hdr=%q", rec.Code, rec.Header().Get("X-HomeRoll-Preview-Blocked"))
	}

	// Increase budget and verify DeepColdArchive is blocked with cold_archive (0 fetches!).
	_ = postJSON(t, h, "/api/s3/preview/settings", map[string]any{"budget_mb": 50}, "")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/media/file?replica_id="+coldRepID, nil))
	if rec.Code != http.StatusNotFound || rec.Header().Get("X-HomeRoll-Preview-Blocked") != "cold_archive" {
		t.Fatalf("expected cold_archive 404, got code=%d hdr=%q", rec.Code, rec.Header().Get("X-HomeRoll-Preview-Blocked"))
	}
	if s3Fetches.Load() != 1 {
		t.Fatalf("cold archive request must not fetch original object")
	}

	// GET /api/assets exposes storage_class and preview_cached!
	assetsRec := httptest.NewRecorder()
	h.ServeHTTP(assetsRec, httptest.NewRequest(http.MethodGet, "/api/assets?limit=20", nil))
	if assetsRec.Code != http.StatusOK {
		t.Fatalf("GET /api/assets failed: %d", assetsRec.Code)
	}
	var assetsResp struct {
		Assets []domain.Asset `json:"assets"`
	}
	if err := json.Unmarshal(assetsRec.Body.Bytes(), &assetsResp); err != nil {
		t.Fatal(err)
	}
	var foundCachedStd, foundCold bool
	for _, a := range assetsResp.Assets {
		if a.PrimarySHA256 == stdSHA && a.StorageClass == "Standard" && a.PreviewCached {
			foundCachedStd = true
		}
		if a.PrimarySHA256 == coldSHA && a.StorageClass == "DeepColdArchive" && !a.PreviewCached {
			foundCold = true
		}
	}
	if !foundCachedStd || !foundCold {
		t.Fatalf("expected storage_class & preview_cached on /api/assets, got %+v", assetsResp.Assets)
	}

	// GET /api/s3/preview/status reflects cache hit + fetched count and no secrets.
	stRec := httptest.NewRecorder()
	h.ServeHTTP(stRec, httptest.NewRequest(http.MethodGet, "/api/s3/preview/status", nil))
	var st server.CloudPreviewStatus
	if err := json.Unmarshal(stRec.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if !st.Enabled || !st.HasCredentials || st.FetchedCount != 1 || st.CacheHits != 1 || st.CacheFiles < 1 {
		t.Fatalf("unexpected preview status: %+v", st)
	}
}

func TestServerLifecyclePreviewBlockWarmupApplyAndRestore(t *testing.T) {
	cacheDir := t.TempDir()
	restoreCache := media.SetCloudThumbCacheDirForTest(cacheDir)
	defer restoreCache()

	tmp := t.TempDir()
	db, err := ledger.Open(filepath.Join(tmp, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	pngBytes := makePNGBytes(t, 480, 320)
	var lifecyclePuts atomic.Int32
	var restorePosts atomic.Int32
	var lastPutXML string

	s3Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.RawQuery == "lifecycle":
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?>
<LifecycleConfiguration>
  <Rule>
    <ID>external-backup-rule</ID>
    <Prefix>other/</Prefix>
    <Status>Enabled</Status>
    <Expiration><Days>365</Days></Expiration>
  </Rule>
</LifecycleConfiguration>`))
		case r.Method == http.MethodPut && r.URL.RawQuery == "lifecycle":
			lifecyclePuts.Add(1)
			raw, _ := io.ReadAll(r.Body)
			lastPutXML = string(raw)
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPost && r.URL.RawQuery == "restore":
			restorePosts.Add(1)
			if strings.Contains(r.URL.Path, "already.jpg") {
				w.WriteHeader(http.StatusOK)
				return
			}
			w.WriteHeader(http.StatusAccepted)
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/homeroll-thumbs/"):
			w.WriteHeader(http.StatusNotFound)
		case r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer s3Srv.Close()

	hub := hruntime.NewHub()
	srv := server.New(db, hub)
	srv.SetS3PreviewHTTPClientForTest(s3Srv.Client())
	h := srv.Handler()

	// Save archive config pointing at test bucket.
	saveCfg := postJSON(t, h, "/api/archive/config", map[string]any{
		"target_kind": "s3-oss",
		"cloud": map[string]any{
			"endpoint":              s3Srv.URL,
			"region":                "us-east-1",
			"bucket":                "fam-lifecycle",
			"prefix":                "family",
			"path_style":            true,
			"default_storage_class": "Standard",
		},
	}, "")
	if saveCfg.Code != http.StatusOK {
		t.Fatalf("save archive config failed: %d %s", saveCfg.Code, saveCfg.Body.String())
	}

	s3Src, _ := db.UpsertSource("OSS", domain.SourceS3OSS, "s3://fam-lifecycle/", 50)
	stdSHA := "1234567890abcdef1234567890abcdef1234567890abcdef1234567890abcdef"
	_, _, _, _ = db.UpsertAssetReplica(ledger.IngestItem{
		SourceID: s3Src.ID, URI: "s3://fam-lifecycle/family/homeroll-archive/std.png", OriginalName: "std.png",
		SizeBytes: int64(len(pngBytes)), SHA256: stdSHA, MediaType: domain.MediaPhoto, Category: domain.CategoryFamily,
		StorageClass: "Standard",
	})
	coldAsset1, coldRep1, _, _ := db.UpsertAssetReplica(ledger.IngestItem{
		SourceID: s3Src.ID, URI: "s3://fam-lifecycle/family/homeroll-archive/thaw.jpg", OriginalName: "thaw.jpg",
		SizeBytes: 5000000, SHA256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		MediaType: domain.MediaPhoto, Category: domain.CategoryFamily, StorageClass: "DeepColdArchive",
	})
	coldAsset2, coldRep2, _, _ := db.UpsertAssetReplica(ledger.IngestItem{
		SourceID: s3Src.ID, URI: "s3://fam-lifecycle/family/homeroll-archive/already.jpg", OriginalName: "already.jpg",
		SizeBytes: 3000000, SHA256: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		MediaType: domain.MediaPhoto, Category: domain.CategoryFamily, StorageClass: "ColdArchive",
	})

	// 1. Inspect lifecycle: returns external rule + coverage counts (1 missing standard, 2 missing cold).
	inspRec := postJSON(t, h, "/api/s3/lifecycle/inspect", map[string]any{
		"access_key_id":     "ak",
		"secret_access_key": "sk",
	}, "")
	if inspRec.Code != http.StatusOK {
		t.Fatalf("inspect failed: %d %s", inspRec.Code, inspRec.Body.String())
	}
	var insp server.S3LifecycleInspectResult
	_ = json.Unmarshal(inspRec.Body.Bytes(), &insp)
	if !insp.RemoteInspected || len(insp.ExternalRules) != 1 || insp.MissingPreviewStandardCount != 1 || insp.MissingPreviewColdCount != 2 {
		t.Fatalf("unexpected inspect result: %+v", insp)
	}

	// 2. Preview lifecycle with require_local_preview=true -> BLOCKED because 1 Standard photo lacks preview!
	rules := []domain.CloudTierRule{
		{AfterDays: 365, StorageClass: "Archive"},
		{AfterDays: 1095, StorageClass: "DeepColdArchive"},
	}
	prevRec := postJSON(t, h, "/api/s3/lifecycle/preview", map[string]any{
		"access_key_id":         "ak",
		"secret_access_key":     "sk",
		"rules":                 rules,
		"require_local_preview": true,
	}, "")
	if prevRec.Code != http.StatusOK {
		t.Fatalf("preview failed: %d %s", prevRec.Code, prevRec.Body.String())
	}
	var prev server.S3LifecyclePreviewResult
	_ = json.Unmarshal(prevRec.Body.Bytes(), &prev)
	if !prev.BlockedByMissingLocalPreview || prev.MissingPreviewStandardCount != 1 {
		t.Fatalf("expected preview to be blocked by missing local preview: %+v", prev)
	}

	// 3. Apply while blocked MUST fail with 409 Conflict and issue 0 PUTs!
	applyBlocked := postJSON(t, h, "/api/s3/lifecycle/apply", map[string]any{
		"preview_id":        prev.PreviewID,
		"confirm":           true,
		"access_key_id":     "ak",
		"secret_access_key": "sk",
	}, "")
	if applyBlocked.Code != http.StatusConflict || lifecyclePuts.Load() != 0 {
		t.Fatalf("expected 409 conflict & 0 PUTs, got code=%d puts=%d", applyBlocked.Code, lifecyclePuts.Load())
	}

	// 4. Warm up Standard cloud previews via background job (must skip ColdArchive/DeepColdArchive!).
	warmRec := postJSON(t, h, "/api/jobs/s3/warmup-previews", map[string]any{
		"mode":              "standard_cloud",
		"bucket":            "fam-lifecycle",
		"access_key_id":     "ak",
		"secret_access_key": "sk",
	}, "")
	if warmRec.Code != http.StatusAccepted {
		t.Fatalf("warmup job start failed: %d %s", warmRec.Code, warmRec.Body.String())
	}
	var warmJob hruntime.ScanJob
	_ = json.Unmarshal(warmRec.Body.Bytes(), &warmJob)

	// Wait for warmup job to complete.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		jobs := hub.ListJobs()
		done := false
		for _, j := range jobs {
			if j.ID == warmJob.ID && j.Status != hruntime.JobRunning {
				if j.Status != hruntime.JobCompleted || j.CopiedCount != 1 || j.SkippedCount != 2 {
					t.Fatalf("unexpected warmup job completion: %+v", j)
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
	if !media.HasCachedCloudPreview(stdSHA) {
		t.Fatalf("expected standard cloud photo preview cached after warmup")
	}

	// 5. Re-preview lifecycle -> no longer blocked -> apply succeeds and updates archive_config!
	prevRec2 := postJSON(t, h, "/api/s3/lifecycle/preview", map[string]any{
		"access_key_id":         "ak",
		"secret_access_key":     "sk",
		"rules":                 rules,
		"require_local_preview": true,
	}, "")
	var prev2 server.S3LifecyclePreviewResult
	_ = json.Unmarshal(prevRec2.Body.Bytes(), &prev2)
	if prev2.BlockedByMissingLocalPreview || prev2.MissingPreviewStandardCount != 0 {
		t.Fatalf("expected unblocked preview after warmup: %+v", prev2)
	}

	applyOK := postJSON(t, h, "/api/s3/lifecycle/apply", map[string]any{
		"preview_id":        prev2.PreviewID,
		"confirm":           true,
		"access_key_id":     "ak",
		"secret_access_key": "sk",
	}, "")
	if applyOK.Code != http.StatusOK || lifecyclePuts.Load() != 1 {
		t.Fatalf("expected apply 200 & 1 PUT, got code=%d puts=%d body=%s", applyOK.Code, lifecyclePuts.Load(), applyOK.Body.String())
	}
	if !strings.Contains(lastPutXML, "external-backup-rule") || !strings.Contains(lastPutXML, "<Prefix>family/homeroll-archive/</Prefix>") {
		t.Fatalf("unexpected PUT lifecycle XML:\n%s", lastPutXML)
	}
	savedArch, err := db.GetArchiveConfig()
	if err != nil || savedArch.Cloud == nil || len(savedArch.Cloud.LifecycleRules) != 2 {
		t.Fatalf("expected lifecycle rules persisted in archive_config, got %+v (%v)", savedArch.Cloud, err)
	}

	// 6. Restore preview + apply!
	rstPrevRec := postJSON(t, h, "/api/s3/restore/preview", map[string]any{
		"asset_ids": []string{coldAsset1, coldAsset2},
		"tier":      "Bulk",
		"days":      3,
	}, "")
	if rstPrevRec.Code != http.StatusOK {
		t.Fatalf("restore preview failed: %d %s", rstPrevRec.Code, rstPrevRec.Body.String())
	}
	var rstPrev server.S3RestorePreviewResult
	_ = json.Unmarshal(rstPrevRec.Body.Bytes(), &rstPrev)
	if rstPrev.Count != 2 || rstPrev.TotalBytes != 8000000 || rstPrev.PreviewID == "" || rstPrev.EstimatedHours != "48h" || len(rstPrev.Warnings) == 0 {
		t.Fatalf("unexpected restore preview: %+v", rstPrev)
	}

	rstApplyRec := postJSON(t, h, "/api/s3/restore/apply", map[string]any{
		"preview_id":        rstPrev.PreviewID,
		"confirm":           true,
		"access_key_id":     "ak",
		"secret_access_key": "sk",
	}, "")
	if rstApplyRec.Code != http.StatusOK {
		t.Fatalf("restore apply failed: %d %s", rstApplyRec.Code, rstApplyRec.Body.String())
	}
	var rstApply struct {
		RequestedCount       int      `json:"requested_count"`
		AlreadyRestoredCount int      `json:"already_restored_count"`
		Errors               []string `json:"errors"`
	}
	_ = json.Unmarshal(rstApplyRec.Body.Bytes(), &rstApply)
	if rstApply.RequestedCount != 1 || rstApply.AlreadyRestoredCount != 1 || len(rstApply.Errors) != 0 || restorePosts.Load() != 2 {
		t.Fatalf("unexpected restore apply result: %+v posts=%d", rstApply, restorePosts.Load())
	}

	// Verify restore_status persisted on replicas in SQLite!
	r1, _ := db.GetReplicaByID(coldRep1)
	r2, _ := db.GetReplicaByID(coldRep2)
	if !strings.Contains(r1.RestoreStatus, `ongoing-request="true"`) || !strings.Contains(r2.RestoreStatus, `ongoing-request="false"`) {
		t.Fatalf("unexpected persisted restore statuses: r1=%q r2=%q", r1.RestoreStatus, r2.RestoreStatus)
	}
}

func TestServerLocalWarmupAndArchiveCloudEquality(t *testing.T) {
	cacheDir := t.TempDir()
	restoreCache := media.SetCloudThumbCacheDirForTest(cacheDir)
	defer restoreCache()

	tmp := t.TempDir()
	db, err := ledger.Open(filepath.Join(tmp, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	hub := hruntime.NewHub()
	srv := server.New(db, hub)
	h := srv.Handler()

	// Add a local photo and run local_only warmup (0 cloud traffic).
	localSrc, _ := db.UpsertSource("Local", domain.SourceLocal, tmp, 100)
	pngBytes := makePNGBytes(t, 640, 480)
	imgPath := filepath.Join(tmp, "local_warm.png")
	_ = os.WriteFile(imgPath, pngBytes, 0o600)
	sum := sha256.Sum256(pngBytes)
	localSHA := hex.EncodeToString(sum[:])
	_, _, _, _ = db.UpsertAssetReplica(ledger.IngestItem{
		SourceID: localSrc.ID, URI: imgPath, OriginalName: "local_warm.png", SizeBytes: int64(len(pngBytes)),
		SHA256: localSHA, MediaType: domain.MediaPhoto, Category: domain.CategoryFamily,
	})

	warmRec := postJSON(t, h, "/api/jobs/s3/warmup-previews", map[string]any{"mode": "local_only"}, "")
	if warmRec.Code != http.StatusAccepted {
		t.Fatalf("local warmup failed: %d %s", warmRec.Code, warmRec.Body.String())
	}
	var job hruntime.ScanJob
	_ = json.Unmarshal(warmRec.Body.Bytes(), &job)
	if job.Kind != "s3_preview_warmup" {
		t.Fatalf("unexpected warmup job kind %q", job.Kind)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		done := false
		for _, j := range hub.ListJobs() {
			if j.ID == job.ID && j.Status != hruntime.JobRunning {
				if j.Status != hruntime.JobCompleted || j.CopiedCount != 1 {
					t.Fatalf("unexpected local warmup job: %+v", j)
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
	if !media.HasCachedCloudPreview(localSHA) {
		t.Fatalf("expected local photo preview cached after local_only warmup")
	}

	// Verify ArchiveCloud settings equality treats RequireLocalPreview nil == true and empty == nil LifecycleRules.
	reqTrue := true
	saveRec := postJSON(t, h, "/api/archive/config", map[string]any{
		"target_kind": "s3-oss",
		"cloud": map[string]any{
			"endpoint":              "https://oss-cn-hangzhou.aliyuncs.com",
			"region":                "oss-cn-hangzhou",
			"bucket":                "eq-bucket",
			"prefix":                "fam",
			"path_style":            false,
			"default_storage_class": "Standard",
			"require_local_preview": reqTrue,
			"lifecycle_rules":       []domain.CloudTierRule{},
		},
	}, "")
	if saveRec.Code != http.StatusOK {
		t.Fatalf("save archive config: %d %s", saveRec.Code, saveRec.Body.String())
	}
	var saved domain.ArchiveConfig
	_ = json.Unmarshal(saveRec.Body.Bytes(), &saved)

	// Send preview with RequireLocalPreview=nil, DefaultStorageClass="", LifecycleRules=nil -> must match (200, not 409)!
	saved.Cloud.RequireLocalPreview = nil
	saved.Cloud.DefaultStorageClass = ""
	saved.Cloud.LifecycleRules = nil
	prevRec := postJSON(t, h, "/api/archive/preview", map[string]any{"config": saved}, "")
	if prevRec.Code != http.StatusOK {
		t.Fatalf("expected archive preview 200 for equivalent ArchiveCloud settings, got %d %s", prevRec.Code, prevRec.Body.String())
	}
}
