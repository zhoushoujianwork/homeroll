package connector_test

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/connector"
	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	"github.com/zhoushoujianwork/rollmori/core/internal/media"
)

func encodeSamplePNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x % 256), G: uint8(y % 256), B: 90, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestFetchS3Thumbnail_CloudThumbColdSafetyOSSResizeAndS3Fallback(t *testing.T) {
	t.Run("prefers_standard_cloud_thumb_even_for_deep_cold_archive", func(t *testing.T) {
		sha := "1111111111111111111111111111111111111111111111111111111111111111"
		thumbBytes := []byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10, 0x4a, 0x46, 0x49, 0x46, 0xff, 0xd9}
		var origGets atomic.Int32
		client := &http.Client{
			Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if r.URL.Path == "/family/homeroll-thumbs/"+sha+".jpg" {
					if !strings.HasPrefix(r.Header.Get("Authorization"), "OSS4-HMAC-SHA256 ") {
						t.Errorf("expected OSS4 auth on thumb fetch, got %q", r.Header.Get("Authorization"))
					}
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Type": []string{"image/jpeg"}},
						Body:       io.NopCloser(bytes.NewReader(thumbBytes)),
					}, nil
				}
				origGets.Add(1)
				return &http.Response{StatusCode: http.StatusForbidden, Body: io.NopCloser(strings.NewReader(""))}, nil
			}),
		}

		cfg := connector.CloudSyncConfig{
			Endpoint:        "https://oss-cn-shanghai.aliyuncs.com",
			Region:          "oss-cn-shanghai",
			Bucket:          "my-bucket",
			Prefix:          "family",
			AccessKeyID:     "ak",
			SecretAccessKey: "sk",
			HTTPClient:      client,
		}
		data, ct, src, err := connector.FetchS3Thumbnail(context.Background(), cfg, "family/homeroll-archive/2020/old.jpg", sha, "DeepColdArchive", "")
		if err != nil {
			t.Fatalf("FetchS3Thumbnail: %v", err)
		}
		if src != "cloud-thumb" || ct != "image/jpeg" || !bytes.Equal(data, thumbBytes) {
			t.Fatalf("unexpected thumb result: src=%q ct=%q len=%d", src, ct, len(data))
		}
		if origGets.Load() != 0 {
			t.Fatalf("must not fetch DeepColdArchive original when cloud-thumb exists")
		}
	})

	t.Run("blocks_unrestored_cold_archive_when_no_cloud_thumb", func(t *testing.T) {
		sha := "2222222222222222222222222222222222222222222222222222222222222222"
		var origGets atomic.Int32
		client := &http.Client{
			Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if strings.Contains(r.URL.Path, "/homeroll-thumbs/") {
					return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader(""))}, nil
				}
				origGets.Add(1)
				return &http.Response{StatusCode: http.StatusForbidden, Body: io.NopCloser(strings.NewReader(""))}, nil
			}),
		}
		cfg := connector.CloudSyncConfig{
			Endpoint:        "https://oss-cn-shanghai.aliyuncs.com",
			Region:          "oss-cn-shanghai",
			Bucket:          "my-bucket",
			AccessKeyID:     "ak",
			SecretAccessKey: "sk",
			HTTPClient:      client,
		}
		_, _, _, err := connector.FetchS3Thumbnail(context.Background(), cfg, "archive/cold.jpg", sha, "ColdArchive", `ongoing-request="true"`)
		if !errors.Is(err, connector.ErrColdArchiveNotRestored) {
			t.Fatalf("expected ErrColdArchiveNotRestored, got %v", err)
		}
		if origGets.Load() != 0 {
			t.Fatalf("expected 0 GET calls on ColdArchive object, got %d", origGets.Load())
		}
	})

	t.Run("aliyun_oss_uses_x_oss_process_resize", func(t *testing.T) {
		var sawProcess, sawAuth string
		client := &http.Client{
			Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if strings.Contains(r.URL.Path, "/homeroll-thumbs/") {
					return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader(""))}, nil
				}
				sawProcess = r.URL.Query().Get("x-oss-process")
				sawAuth = r.Header.Get("Authorization")
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"image/jpeg"}},
					Body:       io.NopCloser(bytes.NewReader([]byte{0xff, 0xd8, 0xff, 0xd9})),
				}, nil
			}),
		}
		cfg := connector.CloudSyncConfig{
			Endpoint:        "https://oss-cn-hangzhou.aliyuncs.com",
			Region:          "oss-cn-hangzhou",
			Bucket:          "family-oss",
			AccessKeyID:     "ak",
			SecretAccessKey: "sk",
			HTTPClient:      client,
		}
		data, ct, src, err := connector.FetchS3Thumbnail(context.Background(), cfg, "2026/photo.jpg", "", "Standard", "")
		if err != nil {
			t.Fatalf("FetchS3Thumbnail oss-resize: %v", err)
		}
		if src != "oss-resize" || ct != "image/jpeg" || len(data) != 4 {
			t.Fatalf("unexpected result: src=%q ct=%q len=%d", src, ct, len(data))
		}
		if sawProcess != "image/resize,l_480,m_lfit/auto-orient,1/format,jpg/quality,q_75" {
			t.Fatalf("unexpected x-oss-process: %q", sawProcess)
		}
		if !strings.HasPrefix(sawAuth, "OSS4-HMAC-SHA256 ") {
			t.Fatalf("expected OSS4 signing, got %q", sawAuth)
		}
	})

	t.Run("non_aliyun_s3_falls_back_to_bounded_get_and_local_compress", func(t *testing.T) {
		pngBytes := encodeSamplePNG(t, 900, 600)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.Contains(r.URL.Path, "/homeroll-thumbs/") {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes)
		}))
		defer srv.Close()

		cfg := connector.CloudSyncConfig{
			Endpoint:        srv.URL,
			Region:          "us-east-1",
			Bucket:          "minio-bucket",
			PathStyle:       true,
			AccessKeyID:     "ak",
			SecretAccessKey: "sk",
			HTTPClient:      srv.Client(),
		}
		data, ct, src, err := connector.FetchS3Thumbnail(context.Background(), cfg, "2026/sample.png", "", "IA", "")
		if err != nil {
			t.Fatalf("FetchS3Thumbnail s3 fallback: %v", err)
		}
		if ct != "image/jpeg" || src != "oss-resize" {
			t.Fatalf("unexpected ct/src: %q / %q", ct, src)
		}
		imgCfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
		if err != nil || imgCfg.Width != 480 || imgCfg.Height != 320 {
			t.Fatalf("expected resized 480x320 jpeg, got %+v err=%v", imgCfg, err)
		}
	})
}

func TestArchiveToS3_PreviewFirstAndStorageClassTiering(t *testing.T) {
	cacheDir := t.TempDir()
	restoreCache := media.SetCloudThumbCacheDirForTest(cacheDir)
	defer restoreCache()

	png1 := encodeSamplePNG(t, 800, 600) // old photo -> auto_by_age -> ColdArchive
	png2 := encodeSamplePNG(t, 640, 480) // new photo -> auto_by_age -> Standard

	var mu sync.Mutex
	objects := map[string][]byte{}
	storageHeaders := map[string]string{}
	signedHeaderSeen := map[string]string{}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		body, exists := objects[r.URL.Path]
		switch r.Method {
		case http.MethodHead:
			if !exists {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			sum := md5.Sum(body)
			w.Header().Set("Content-Length", fmt.Sprint(len(body)))
			w.Header().Set("ETag", `"`+hex.EncodeToString(sum[:])+`"`)
			if sc := storageHeaders[r.URL.Path]; sc != "" {
				w.Header().Set("x-amz-storage-class", sc)
			}
		case http.MethodPut:
			data, _ := io.ReadAll(r.Body)
			objects[r.URL.Path] = data
			storageHeaders[r.URL.Path] = r.Header.Get("x-amz-storage-class")
			signedHeaderSeen[r.URL.Path] = r.Header.Get("Authorization")
		default:
			t.Errorf("unexpected method %s %s", r.Method, r.URL.Path)
		}
	}))
	defer srv.Close()

	tmp := t.TempDir()
	db, err := ledger.Open(filepath.Join(tmp, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	src, err := db.UpsertSource("Cam", domain.SourceLocal, tmp, 100)
	if err != nil {
		t.Fatal(err)
	}
	oldPath := filepath.Join(tmp, "old.png")
	newPath := filepath.Join(tmp, "new.png")
	if err := os.WriteFile(oldPath, png1, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(newPath, png2, 0o600); err != nil {
		t.Fatal(err)
	}

	h1 := sha256.Sum256(png1)
	h2 := sha256.Sum256(png2)
	sha1 := hex.EncodeToString(h1[:])
	sha2 := hex.EncodeToString(h2[:])

	aid1, rid1, _, err := db.UpsertAssetReplica(ledger.IngestItem{
		SourceID: src.ID, URI: oldPath, OriginalName: "old.png", SizeBytes: int64(len(png1)),
		SHA256: sha1, MediaType: domain.MediaPhoto, Category: domain.CategoryFamily,
		CaptureTime: time.Now().UTC().AddDate(-4, 0, 0), DateSource: domain.DateSourceEXIF, DateReliable: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	aid2, rid2, _, err := db.UpsertAssetReplica(ledger.IngestItem{
		SourceID: src.ID, URI: newPath, OriginalName: "new.png", SizeBytes: int64(len(png2)),
		SHA256: sha2, MediaType: domain.MediaPhoto, Category: domain.CategoryFamily,
		CaptureTime: time.Now().UTC().Add(-24 * time.Hour), DateSource: domain.DateSourceEXIF, DateReliable: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	reqLocal := true
	cfg := connector.CloudSyncConfig{
		Endpoint:                srv.URL,
		Region:                  "us-east-1",
		Bucket:                  "family-tier",
		Prefix:                  "ours",
		PathStyle:               true,
		AccessKeyID:             "ak",
		SecretAccessKey:         "sk",
		DefaultStorageClass:     "auto_by_age",
		RequireLocalPreview:     &reqLocal,
		UploadStandardThumbnail: true,
		LifecycleRules: []domain.CloudTierRule{
			{AfterDays: 365, StorageClass: "Archive"},
			{AfterDays: 1095, StorageClass: "ColdArchive"},
		},
		HTTPClient: srv.Client(),
	}
	loc, err := connector.ArchiveS3Location(cfg)
	if err != nil {
		t.Fatal(err)
	}
	plan := domain.SyncPlan{
		ID:             "plan_tier",
		TargetKind:     domain.SourceS3OSS,
		TargetLocation: loc,
		Items: []domain.SyncPlanItem{
			{Action: domain.ActionArchiveCopy, AssetID: aid1, ReplicaID: rid1, SourceURI: oldPath, TargetRelPath: "2022/old.png", SizeBytes: int64(len(png1))},
			{Action: domain.ActionArchiveCopy, AssetID: aid2, ReplicaID: rid2, SourceURI: newPath, TargetRelPath: "2026/new.png", SizeBytes: int64(len(png2))},
		},
	}

	res, err := connector.ArchiveToS3(context.Background(), db, plan, cfg, true, nil)
	if err != nil || res.CopiedCount != 2 {
		t.Fatalf("ArchiveToS3 failed: res=%+v err=%v", res, err)
	}

	// Verify local previews were generated before upload.
	if !media.HasCachedCloudPreview(sha1) || !media.HasCachedCloudPreview(sha2) {
		t.Fatalf("expected both local previews cached: sha1=%v sha2=%v", media.HasCachedCloudPreview(sha1), media.HasCachedCloudPreview(sha2))
	}

	// Verify Standard-tier thumbnails were uploaded under ours/homeroll-thumbs/<sha>.jpg with NO cold storage class!
	mu.Lock()
	thumb1Key := "/family-tier/ours/homeroll-thumbs/" + sha1 + ".jpg"
	thumb2Key := "/family-tier/ours/homeroll-thumbs/" + sha2 + ".jpg"
	if len(objects[thumb1Key]) == 0 || storageHeaders[thumb1Key] != "" {
		t.Fatalf("expected Standard-tier thumb1 uploaded without cold class, len=%d class=%q", len(objects[thumb1Key]), storageHeaders[thumb1Key])
	}
	if len(objects[thumb2Key]) == 0 || storageHeaders[thumb2Key] != "" {
		t.Fatalf("expected Standard-tier thumb2 uploaded without cold class, len=%d class=%q", len(objects[thumb2Key]), storageHeaders[thumb2Key])
	}
	// Verify old photo uploaded as ColdArchive with x-amz-storage-class signed in SigV4.
	oldObjKey := "/family-tier/ours/homeroll-archive/2022/old_" + sha1[:16] + ".png"
	newObjKey := "/family-tier/ours/homeroll-archive/2026/new_" + sha2[:16] + ".png"
	if storageHeaders[oldObjKey] != "ColdArchive" {
		t.Fatalf("expected ColdArchive for 4-year-old photo, got %q", storageHeaders[oldObjKey])
	}
	if !strings.Contains(signedHeaderSeen[oldObjKey], "x-amz-storage-class") {
		t.Fatalf("expected x-amz-storage-class in AWS4 SignedHeaders, got %q", signedHeaderSeen[oldObjKey])
	}
	if storageHeaders[newObjKey] != "" {
		t.Fatalf("expected Standard (no storage class header) for recent photo, got %q", storageHeaders[newObjKey])
	}
	mu.Unlock()

	// Verify StorageClass persisted in archived_records.
	recs, _, err := db.ListArchivedAssetIDsForTarget(loc)
	if err != nil {
		t.Fatal(err)
	}
	if recs[aid1].StorageClass != "ColdArchive" || recs[aid2].StorageClass != "Standard" {
		t.Fatalf("unexpected archived_records storage classes: aid1=%q aid2=%q", recs[aid1].StorageClass, recs[aid2].StorageClass)
	}
}

func TestArchiveToS3_AliyunOSSV4StorageClassHeader(t *testing.T) {
	cacheDir := t.TempDir()
	restoreCache := media.SetCloudThumbCacheDirForTest(cacheDir)
	defer restoreCache()

	pngBytes := encodeSamplePNG(t, 400, 300)
	var putOSSClass, putAuth string
	var headCalls int

	client := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			switch r.Method {
			case http.MethodHead:
				headCalls++
				if headCalls == 1 {
					return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader(""))}, nil
				}
				sum := md5.Sum(pngBytes)
				return &http.Response{
					StatusCode: http.StatusOK,
					Header: http.Header{
						"Content-Length":      []string{fmt.Sprint(len(pngBytes))},
						"Etag":                []string{`"` + hex.EncodeToString(sum[:]) + `"`},
						"X-Oss-Storage-Class": []string{"DeepColdArchive"},
					},
					ContentLength: int64(len(pngBytes)),
					Body:          io.NopCloser(strings.NewReader("")),
				}, nil
			case http.MethodPut:
				_, _ = io.Copy(io.Discard, r.Body)
				putOSSClass = r.Header.Get("x-oss-storage-class")
				putAuth = r.Header.Get("Authorization")
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(""))}, nil
			default:
				return &http.Response{StatusCode: http.StatusMethodNotAllowed, Body: io.NopCloser(strings.NewReader(""))}, nil
			}
		}),
	}

	tmp := t.TempDir()
	db, err := ledger.Open(filepath.Join(tmp, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	src, _ := db.UpsertSource("Local", domain.SourceLocal, tmp, 100)
	imgPath := filepath.Join(tmp, "frame.png")
	_ = os.WriteFile(imgPath, pngBytes, 0o600)
	h := sha256.Sum256(pngBytes)
	aid, rid, _, _ := db.UpsertAssetReplica(ledger.IngestItem{
		SourceID: src.ID, URI: imgPath, OriginalName: "frame.png", SizeBytes: int64(len(pngBytes)),
		SHA256: hex.EncodeToString(h[:]), MediaType: domain.MediaPhoto, Category: domain.CategoryFamily,
	})

	cfg := connector.CloudSyncConfig{
		Endpoint:            "https://oss-cn-shanghai.aliyuncs.com",
		Region:              "oss-cn-shanghai",
		Bucket:              "oss-cold-test",
		AccessKeyID:         "ak",
		SecretAccessKey:     "sk",
		DefaultStorageClass: "DeepColdArchive",
		HTTPClient:          client,
	}
	loc, _ := connector.ArchiveS3Location(cfg)
	plan := domain.SyncPlan{
		ID: "p_oss", TargetKind: domain.SourceS3OSS, TargetLocation: loc,
		Items: []domain.SyncPlanItem{{Action: domain.ActionArchiveCopy, AssetID: aid, ReplicaID: rid, SourceURI: imgPath, TargetRelPath: "2026/frame.png", SizeBytes: int64(len(pngBytes))}},
	}
	if _, err := connector.ArchiveToS3(context.Background(), db, plan, cfg, true, nil); err != nil {
		t.Fatalf("ArchiveToS3 aliyun: %v", err)
	}
	if putOSSClass != "DeepColdArchive" {
		t.Fatalf("expected x-oss-storage-class=DeepColdArchive, got %q", putOSSClass)
	}
	if !strings.HasPrefix(putAuth, "OSS4-HMAC-SHA256 ") {
		t.Fatalf("expected OSS4-HMAC-SHA256 on Aliyun PUT, got %q", putAuth)
	}
}

func TestLifecycleValidationBuildGetPut(t *testing.T) {
	// Valid rules (even unsorted input) produce billing warnings.
	warnings, err := connector.ValidateLifecycleRules([]domain.CloudTierRule{
		{AfterDays: 1095, StorageClass: "DeepColdArchive"},
		{AfterDays: 30, StorageClass: "IA"},
		{AfterDays: 365, StorageClass: "Archive"},
	})
	if err != nil {
		t.Fatalf("ValidateLifecycleRules valid: %v", err)
	}
	if len(warnings) < 3 {
		t.Fatalf("expected IA/Archive/DeepColdArchive billing warnings, got %v", warnings)
	}

	// Invalid cases.
	for _, bad := range [][]domain.CloudTierRule{
		{{AfterDays: 0, StorageClass: "IA"}},
		{{AfterDays: 30, StorageClass: "Standard"}},
		{{AfterDays: 30, StorageClass: "IA"}, {AfterDays: 60, StorageClass: "IA"}},
		{{AfterDays: 90, StorageClass: "IA"}, {AfterDays: 30, StorageClass: "Archive"}},
		{{AfterDays: 365, StorageClass: "Archive"}, {AfterDays: 365, StorageClass: "ColdArchive"}},
	} {
		if _, err := connector.ValidateLifecycleRules(bad); err == nil {
			t.Errorf("expected ValidateLifecycleRules to reject %+v", bad)
		}
	}

	// GET 404 returns empty slice, nil error.
	srv404 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv404.Close()
	cfg404 := connector.CloudSyncConfig{
		Endpoint: srv404.URL, Bucket: "empty-bucket", PathStyle: true,
		AccessKeyID: "ak", SecretAccessKey: "sk", HTTPClient: srv404.Client(),
	}
	if rules, err := connector.GetS3BucketLifecycle(context.Background(), cfg404); err != nil || len(rules) != 0 {
		t.Fatalf("expected empty slice on 404, got rules=%+v err=%v", rules, err)
	}

	// GET existing external + old RollMori rule -> BuildS3LifecycleXML preserves external untouched
	// and replaces RollMori rule scoped strictly to family/homeroll-archive/ (never homeroll-thumbs/).
	var capturedPutBody, capturedPutMD5, capturedPutAuth string
	ossClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.RawQuery != "lifecycle" {
				t.Errorf("expected ?lifecycle query, got %q", r.URL.RawQuery)
			}
			switch r.Method {
			case http.MethodGet:
				xmlResp := `<?xml version="1.0" encoding="UTF-8"?>
<LifecycleConfiguration>
  <Rule>
    <ID>corp-logs-expire</ID>
    <Prefix>logs/</Prefix>
    <Status>Enabled</Status>
    <Expiration><Days>90</Days></Expiration>
  </Rule>
  <Rule>
    <ID>homeroll-lifecycle-archive</ID>
    <Prefix>family/homeroll-archive/</Prefix>
    <Status>Enabled</Status>
    <Transition><Days>180</Days><StorageClass>IA</StorageClass></Transition>
  </Rule>
</LifecycleConfiguration>`
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(xmlResp))}, nil
			case http.MethodPut:
				raw, _ := io.ReadAll(r.Body)
				capturedPutBody = string(raw)
				capturedPutMD5 = r.Header.Get("Content-MD5")
				capturedPutAuth = r.Header.Get("Authorization")
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(""))}, nil
			default:
				return &http.Response{StatusCode: http.StatusMethodNotAllowed, Body: io.NopCloser(strings.NewReader(""))}, nil
			}
		}),
	}
	ossCfg := connector.CloudSyncConfig{
		Endpoint: "https://oss-cn-shanghai.aliyuncs.com", Region: "oss-cn-shanghai",
		Bucket: "my-family", Prefix: "family", AccessKeyID: "ak", SecretAccessKey: "sk", HTTPClient: ossClient,
	}
	remoteRules, err := connector.GetS3BucketLifecycle(context.Background(), ossCfg)
	if err != nil || len(remoteRules) != 2 {
		t.Fatalf("GetS3BucketLifecycle: rules=%+v err=%v", remoteRules, err)
	}
	if remoteRules[0].ManagedByHomeRoll || !remoteRules[1].ManagedByHomeRoll {
		t.Fatalf("unexpected ManagedByHomeRoll flags: %+v", remoteRules)
	}

	builtXML, err := connector.BuildS3LifecycleXML(remoteRules, []domain.CloudTierRule{
		{AfterDays: 365, StorageClass: "Archive"},
		{AfterDays: 1095, StorageClass: "DeepColdArchive"},
	}, connector.ArchivePrefix(ossCfg))
	if err != nil {
		t.Fatalf("BuildS3LifecycleXML: %v", err)
	}
	if !strings.Contains(builtXML, "<ID>corp-logs-expire</ID>") || !strings.Contains(builtXML, "<Expiration><Days>90</Days></Expiration>") {
		t.Fatalf("external rule not preserved intact:\n%s", builtXML)
	}
	if strings.Count(builtXML, "homeroll-lifecycle-archive") != 1 {
		t.Fatalf("expected exactly one homeroll-lifecycle-archive rule:\n%s", builtXML)
	}
	if !strings.Contains(builtXML, "<Prefix>family/homeroll-archive/</Prefix>") {
		t.Fatalf("expected scoped archive prefix:\n%s", builtXML)
	}
	if strings.Contains(builtXML, "homeroll-thumbs") || strings.Contains(builtXML, "homeroll-sync") {
		t.Fatalf("lifecycle XML must never touch homeroll-thumbs or homeroll-sync:\n%s", builtXML)
	}

	if err := connector.PutS3BucketLifecycle(context.Background(), ossCfg, builtXML); err != nil {
		t.Fatalf("PutS3BucketLifecycle: %v", err)
	}
	wantSum := md5.Sum([]byte(builtXML))
	if capturedPutMD5 != base64.StdEncoding.EncodeToString(wantSum[:]) {
		t.Fatalf("Content-MD5 mismatch: got %q", capturedPutMD5)
	}
	if !strings.HasPrefix(capturedPutAuth, "OSS4-HMAC-SHA256 ") || capturedPutBody != builtXML {
		t.Fatalf("unexpected PUT auth/body: auth=%q", capturedPutAuth)
	}
}

func TestRestoreS3ObjectXMLAndStatusHandling(t *testing.T) {
	cases := []struct {
		name            string
		storageClass    string
		tier            string
		days            int
		status          int
		wantAlready     bool
		wantContains    []string
		wantNotContains []string
	}{
		{
			name:            "archive_omits_job_parameters",
			storageClass:    "Archive",
			tier:            "Bulk",
			days:            5,
			status:          http.StatusAccepted,
			wantAlready:     false,
			wantContains:    []string{"<Days>5</Days>"},
			wantNotContains: []string{"<JobParameters>"},
		},
		{
			name:         "cold_archive_bulk",
			storageClass: "ColdArchive",
			tier:         "Bulk",
			days:         7,
			status:       http.StatusAccepted,
			wantAlready:  false,
			wantContains: []string{"<Days>7</Days>", "<JobParameters>", "<Tier>Bulk</Tier>"},
		},
		{
			name:            "deep_cold_archive_normalizes_bulk_to_standard",
			storageClass:    "DeepColdArchive",
			tier:            "Bulk",
			days:            3,
			status:          http.StatusOK,
			wantAlready:     true,
			wantContains:    []string{"<Days>3</Days>", "<Tier>Standard</Tier>"},
			wantNotContains: []string{"<Tier>Bulk</Tier>"},
		},
		{
			name:         "deep_cold_archive_expedited",
			storageClass: "DeepColdArchive",
			tier:         "Expedited",
			days:         10,
			status:       http.StatusAccepted,
			wantAlready:  false,
			wantContains: []string{"<Days>10</Days>", "<Tier>Expedited</Tier>"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotBody, gotQuery, gotAuth, gotMD5 string
			client := &http.Client{
				Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
					if r.Method != http.MethodPost {
						t.Errorf("expected POST, got %s", r.Method)
					}
					raw, _ := io.ReadAll(r.Body)
					gotBody = string(raw)
					gotQuery = r.URL.RawQuery
					gotAuth = r.Header.Get("Authorization")
					gotMD5 = r.Header.Get("Content-MD5")
					return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(""))}, nil
				}),
			}
			cfg := connector.CloudSyncConfig{
				Endpoint: "https://oss-cn-shanghai.aliyuncs.com", Region: "oss-cn-shanghai",
				Bucket: "family-archive", AccessKeyID: "ak", SecretAccessKey: "sk", HTTPClient: client,
			}
			already, err := connector.RestoreS3Object(context.Background(), cfg, "2022/photo.jpg", tc.storageClass, tc.tier, tc.days)
			if err != nil {
				t.Fatalf("RestoreS3Object: %v", err)
			}
			if already != tc.wantAlready {
				t.Fatalf("alreadyRestored=%v, want %v", already, tc.wantAlready)
			}
			if gotQuery != "restore" || !strings.HasPrefix(gotAuth, "OSS4-HMAC-SHA256 ") || gotMD5 == "" {
				t.Fatalf("unexpected request metadata: query=%q auth=%q md5=%q", gotQuery, gotAuth, gotMD5)
			}
			for _, sub := range tc.wantContains {
				if !strings.Contains(gotBody, sub) {
					t.Errorf("expected XML to contain %q, got:\n%s", sub, gotBody)
				}
			}
			for _, sub := range tc.wantNotContains {
				if strings.Contains(gotBody, sub) {
					t.Errorf("expected XML NOT to contain %q, got:\n%s", sub, gotBody)
				}
			}
		})
	}

	// Archive rejects days > 7.
	if _, _, _, err := connector.BuildRestoreObjectXML("Archive", "Standard", 8); err == nil {
		t.Fatalf("expected Archive days=8 to fail validation")
	}
}

func TestRestoreForbidden(t *testing.T) {
	const oss = "https://oss-cn-shanghai.aliyuncs.com"
	for _, tc := range []struct{ endpoint, code, want string }{
		{oss, "AccessDenied", "oss:RestoreObject"},
		{"https://s3.example.com", "AccessDenied", "s3:RestoreObject"},
		{oss, "SignatureDoesNotMatch", "SignatureDoesNotMatch"},
		{oss, "InvalidAccessKeyId", "InvalidAccessKeyId"},
		{oss, "RequestTimeTooSkewed", "RequestTimeTooSkewed"},
		{oss, "secret", "HTTP 403"},
		{oss, "<", "HTTP 403"},
	} {
		cfg := connector.CloudSyncConfig{Endpoint: tc.endpoint, Bucket: "family-archive", AccessKeyID: "ak", SecretAccessKey: "sk",
			HTTPClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if tc.endpoint == oss && !strings.Contains(r.Header.Get("Authorization"), "/cn-shanghai/oss/") {
					t.Error("unexpected OSS signing region")
				}
				body := "<Error><Code>" + tc.code + "</Code><Message>secret</Message></Error>"
				return &http.Response{StatusCode: 403, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}}
		already, err := connector.RestoreS3Object(context.Background(), cfg, "视频/活动.mp4", "DeepColdArchive", "Standard", 3)
		if already || err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "secret") || (tc.code != "AccessDenied" && strings.Contains(err.Error(), ":RestoreObject")) {
			t.Errorf("%s: %v", tc.code, err)
		}
	}
}
