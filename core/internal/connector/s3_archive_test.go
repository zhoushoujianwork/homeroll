package connector_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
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

	"github.com/zhoushoujianwork/rollmori/core/internal/connector"
	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	hruntime "github.com/zhoushoujianwork/rollmori/core/internal/runtime"
)

func TestArchiveS3Location(t *testing.T) {
	cfg := connector.CloudSyncConfig{
		Endpoint: "https://S3.example.org:8443/", Bucket: "photos", Prefix: "family/春节/",
		Region: "auto", AccessKeyID: "key", SecretAccessKey: "secret",
	}
	location, err := connector.ArchiveS3Location(cfg)
	if err != nil || !strings.HasPrefix(location, "s3+https://s3.example.org:8443/virtual/photos/family/") || !strings.HasSuffix(location, "/homeroll-archive") {
		t.Fatalf("invalid target: %q: %v", location, err)
	}
	cfg.Endpoint, cfg.Prefix = "https://s3.example.org:8443", "family/春节"
	cfg.AccessKeyID, cfg.SecretAccessKey, cfg.Region = "", "", ""
	if same, err := connector.ArchiveS3Location(cfg); err != nil || location != same {
		t.Fatalf("equivalent profile changed identity: %q (%v)", same, err)
	}
	cfg.PathStyle = true
	if other, err := connector.ArchiveS3Location(cfg); err != nil || other == location {
		t.Fatalf("addressing style missing: %q (%v)", other, err)
	}
	for _, endpoint := range []string{"", "https://id:secret@example.com", "http://public.example", "http://localhost.example",
		"https://s3.example.com/?", "https://s3.example.com/#frag", "https://s3.example.com/bucket", "https://s3.example.com/%2e%2e"} {
		bad := cfg
		bad.Endpoint = endpoint
		if _, err := connector.ArchiveS3Location(bad); err == nil || strings.Contains(err.Error(), "secret") {
			t.Errorf("unsafe endpoint accepted or echoed: %q", endpoint)
		}
	}
	for _, prefix := range []string{"/foo", "..", ".", "dir/../foo", "family//foo", "a//", "a\\b", "%2e%2e", "a?b", "a#b", "a\nb"} {
		bad := cfg
		bad.Prefix = prefix
		if _, err := connector.ArchiveS3Location(bad); err == nil {
			t.Errorf("unsafe prefix accepted: %q", prefix)
		}
	}
}

func archiveFixture(t *testing.T, server *httptest.Server, data ...[]byte) (*ledger.DB, domain.SyncPlan, connector.CloudSyncConfig) {
	t.Helper()
	tmp := t.TempDir()
	db, err := ledger.Open(filepath.Join(tmp, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	source, err := db.UpsertSource("Camera", domain.SourceLocal, tmp, 100)
	if err != nil {
		t.Fatal(err)
	}
	cfg := connector.CloudSyncConfig{Endpoint: server.URL, Bucket: "photos", Prefix: "ours/",
		AccessKeyID: "test-id", SecretAccessKey: "test-secret", PathStyle: true, HTTPClient: server.Client()}
	location, err := connector.ArchiveS3Location(cfg)
	if err != nil {
		t.Fatal(err)
	}
	plan := domain.SyncPlan{ID: "plan", TargetKind: domain.SourceS3OSS, TargetLocation: location}
	for i, payload := range data {
		src := filepath.Join(tmp, fmt.Sprintf("frame%d.png", i))
		if err := os.WriteFile(src, payload, 0600); err != nil {
			t.Fatal(err)
		}
		hash := sha256.Sum256(payload)
		id, rep, _, err := db.UpsertAssetReplica(ledger.IngestItem{
			SourceID: source.ID, URI: src, OriginalName: filepath.Base(src), SizeBytes: int64(len(payload)),
			SHA256: hex.EncodeToString(hash[:]), MediaType: domain.MediaPhoto, Category: domain.CategoryFamily,
		})
		if err != nil {
			t.Fatal(err)
		}
		plan.Items = append(plan.Items, domain.SyncPlanItem{
			Action: domain.ActionArchiveCopy, AssetID: id, ReplicaID: rep, SourceURI: src,
			TargetRelPath: "FamilyArchive/2026/12/照片 1+.png", SizeBytes: int64(len(payload)),
		})
	}
	return db, plan, cfg
}

func TestArchiveToS3VerifiedPartialRetry(t *testing.T) {
	var first = []byte("first frame")
	var second = []byte("second frame")
	var imageData bytes.Buffer
	if err := png.Encode(&imageData, image.NewRGBA(image.Rect(0, 0, 80, 40))); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	objects := map[string][]byte{}
	var putCount, attempts, readbacks int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=test-id/") ||
			!strings.HasPrefix(r.URL.Path, "/photos/ours/homeroll-archive/") || r.URL.RawQuery != "" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
		}
		if strings.HasSuffix(r.URL.Path, ".png") && !strings.Contains(r.RequestURI, "%201%2B") {
			t.Errorf("unescaped path %s", r.RequestURI)
		}
		body, exists := objects[r.URL.Path]
		switch r.Method {
		case http.MethodHead:
			if !exists {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Length", fmt.Sprint(len(body)))
			if bytes.Equal(body, first) {
				digest := sha256.Sum256(body)
				w.Header().Set("x-amz-checksum-sha256", base64.StdEncoding.EncodeToString(digest[:]))
			}
		case http.MethodGet:
			readbacks++
			w.Write(body)
		case http.MethodPut:
			attempts++
			if r.Header.Get("If-None-Match") != "*" || exists {
				t.Error("unsafe overwrite")
			}
			data, err := io.ReadAll(r.Body)
			hash := sha256.Sum256(data)
			if err != nil || int64(len(data)) != r.ContentLength || hex.EncodeToString(hash[:]) != r.Header.Get("x-amz-content-sha256") {
				t.Error("unsigned or incomplete payload")
			}
			if attempts == 2 {
				http.Error(w, "test-id test-secret", http.StatusServiceUnavailable)
				return
			}
			if strings.HasSuffix(r.URL.Path, ".jpg") && !bytes.HasPrefix(data, []byte{0xff, 0xd8}) {
				t.Error("expected compressed screenshot")
			}
			putCount++
			objects[r.URL.Path] = data
		default:
			t.Errorf("unexpected method %s", r.Method)
		}
	}))
	defer server.Close()
	db, plan, cfg := archiveFixture(t, server, first, second, imageData.Bytes())
	plan.Items[2].Action = domain.ActionArchiveCompress
	plan.Items[2].TargetRelPath = "Screenshots/shot.jpg"
	plan.Items = append(plan.Items,
		domain.SyncPlanItem{Action: domain.ActionSkipBurst},
		domain.SyncPlanItem{Action: domain.ActionSkipScreenshot},
		domain.SyncPlanItem{Action: domain.ActionSkipArchived},
		domain.SyncPlanItem{Action: domain.ActionArchiveCopy, SourceURI: "apple-photos://123"},
	)
	ctx := context.Background()
	res, err := connector.ArchiveToS3(ctx, db, plan, cfg, true, nil)
	if err == nil || res.CopiedCount != 1 || len(res.Errors) != 1 || strings.Contains(fmt.Sprint(res, err), "test-") {
		t.Fatalf("unexpected partial result: %+v (%v)", res, err)
	}
	recs, _, _ := db.ListArchivedAssetIDsForTarget(plan.TargetLocation)
	if len(recs) != 1 || recs[plan.Items[0].AssetID].PlanID != plan.ID {
		t.Fatal("incorrect partial archive index")
	}
	var done int
	res, err = connector.ArchiveToS3(ctx, db, plan, cfg, true, func(n int, _ string, _ domain.ApplyResult) { done = n })
	if err != nil || res.CopiedCount != 1 || res.CompressedCount != 1 || res.SkippedExisting != 1 ||
		res.SkippedArchived != 1 || res.SkippedBurst != 1 || res.SkippedNonLocal != 1 || done != len(plan.Items) {
		t.Fatalf("unexpected retry result: %+v (%v)", res, err)
	}
	recs, _, err = db.ListArchivedAssetIDsForTarget(plan.TargetLocation)
	if err != nil || len(recs) != 3 || !recs[plan.Items[2].AssetID].Compressed {
		t.Fatalf("missing archive entries: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if putCount != 3 || len(objects) != 3 || readbacks != 2 {
		t.Fatalf("puts=%d, objects=%d, readbacks=%d", putCount, len(objects), readbacks)
	}
}

func TestArchiveToS3RefusesStaleAndUnconfirmedWrites(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		http.Error(w, "unexpected request", 500)
	}))
	defer server.Close()
	db, plan, cfg := archiveFixture(t, server, []byte("original"))
	other := cfg
	other.Prefix = "wrong"
	missing := cfg
	missing.SecretAccessKey = ""
	check := func(profile connector.CloudSyncConfig, confirm bool) {
		t.Helper()
		if _, err := connector.ArchiveToS3(context.Background(), db, plan, profile, confirm, nil); err == nil {
			t.Fatal("unsafe request accepted")
		}
	}
	check(cfg, false)
	check(other, true)
	check(missing, true)
	if err := os.WriteFile(plan.Items[0].SourceURI, []byte("modified"), 0600); err != nil {
		t.Fatal(err)
	}
	check(cfg, true)
	if requests.Load() != 0 {
		t.Fatal("network used for invalid preview")
	}
}

func TestArchiveToS3RejectsWrongContentAndRedirect(t *testing.T) {
	for _, mode := range []string{"collision", "corrupt upload", "redirect"} {
		t.Run(mode, func(t *testing.T) {
			var puts atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/other" {
					t.Error("followed redirect")
				}
				if mode == "redirect" {
					http.Redirect(w, r, "/other", http.StatusTemporaryRedirect)
					return
				}
				switch r.Method {
				case http.MethodHead:
					if mode == "corrupt upload" && puts.Load() == 0 {
						w.WriteHeader(http.StatusNotFound)
						return
					}
					w.Header().Set("Content-Length", "4")
				case http.MethodPut:
					puts.Add(1)
					io.Copy(io.Discard, r.Body)
				case http.MethodGet:
					io.WriteString(w, "fake")
				}
			}))
			defer srv.Close()
			db, plan, cfg := archiveFixture(t, srv, []byte("real"))
			_, err := connector.ArchiveToS3(context.Background(), db, plan, cfg, true, nil)
			n, _ := db.CountArchivedAssets()
			if err == nil || n != 0 || (mode == "corrupt upload") != (puts.Load() == 1) {
				t.Fatalf("%s: %v, records=%d, PUTs=%d", mode, err, n, puts.Load())
			}
		})
	}
}

func TestArchiveToS3Cancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		io.Copy(io.Discard, r.Body)
		cancel()
		<-r.Context().Done()
	}))
	defer server.Close()
	db, plan, cfg := archiveFixture(t, server, []byte("frame"))
	res, err := connector.ArchiveToS3(ctx, db, plan, cfg, true, nil)
	n, _ := db.CountArchivedAssets()
	if !errors.Is(err, context.Canceled) || res.Status != "cancelled" || n != 0 {
		t.Fatalf("cancel result: %+v (%v), records=%d", res, err, n)
	}
}

func TestSharedCloudProfileIsolation(t *testing.T) {
	var redirected atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/other" {
			redirected.Store(true)
			return
		}
		if r.Method == http.MethodPut {
			if r.URL.Path != "/photos/ours/homeroll-sync/devices/mac.json" {
				t.Errorf("snapshot outside shared metadata namespace: %q", r.URL.Path)
			}
			http.Redirect(w, r, "/other", http.StatusTemporaryRedirect)
			return
		}
		http.Error(w, "test-id test-secret", http.StatusForbidden)
	}))
	defer server.Close()
	db, _, cfg := archiveFixture(t, server)
	cfg.DeviceName = "mac"
	for _, action := range []string{"push", "pull"} {
		_, err := connector.SyncWithS3Cloud(context.Background(), db, action, cfg)
		if err == nil || strings.Contains(err.Error(), "test-") || redirected.Load() {
			t.Fatalf("unsafe snapshot %s: %v", action, err)
		}
	}
}

func TestArchiveToS3AdaptiveParallel(t *testing.T) {
	var mu sync.Mutex
	objects := map[string][]byte{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		body, exists := objects[r.URL.Path]
		mu.Unlock()
		switch r.Method {
		case http.MethodHead:
			if !exists {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			digest := sha256.Sum256(body)
			w.Header().Set("Content-Length", fmt.Sprint(len(body)))
			w.Header().Set("x-amz-checksum-sha256", base64.StdEncoding.EncodeToString(digest[:]))
		case http.MethodPut:
			data, err := io.ReadAll(r.Body)
			if err != nil {
				http.Error(w, "read error", 500)
				return
			}
			mu.Lock()
			objects[r.URL.Path] = data
			mu.Unlock()
		}
	}))
	defer server.Close()

	payloads := make([][]byte, 8)
	for i := range payloads {
		payloads[i] = []byte(fmt.Sprintf("parallel-s3-payload-%02d", i))
	}
	db, plan, cfg := archiveFixture(t, server, payloads...)
	lim := hruntime.NewAdaptiveLimiter(hruntime.AdaptiveOptions{
		Kind:       hruntime.WorkloadCloudS3,
		TotalItems: len(plan.Items),
		ProbeSystem: func() hruntime.SystemMetrics {
			return hruntime.SystemMetrics{NumCPU: 8, LoadRatio: 0.1, BatteryPercent: -1}
		},
	})
	ctx := hruntime.WithAdaptiveLimiter(context.Background(), lim)

	var maxProcessed int
	res, err := connector.ArchiveToS3(ctx, db, plan, cfg, true, func(n int, _ string, _ domain.ApplyResult) {
		if n > maxProcessed {
			maxProcessed = n
		}
	})
	if err != nil {
		t.Fatalf("ArchiveToS3 parallel: %v", err)
	}
	if res.CopiedCount != 8 || maxProcessed != 8 || len(res.Errors) != 0 {
		t.Fatalf("unexpected parallel S3 result: res=%+v maxProcessed=%d", res, maxProcessed)
	}
	recs, _, err := db.ListArchivedAssetIDsForTarget(plan.TargetLocation)
	if err != nil || len(recs) != 8 {
		t.Fatalf("expected 8 archived S3 records, got %d (%v)", len(recs), err)
	}
}
