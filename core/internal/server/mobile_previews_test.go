package server_test

import (
	"crypto/md5"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/connector"
	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	"github.com/zhoushoujianwork/rollmori/core/internal/previewbackfill"
	hruntime "github.com/zhoushoujianwork/rollmori/core/internal/runtime"
	"github.com/zhoushoujianwork/rollmori/core/internal/server"
)

func TestMobilePreviewBackfill(t *testing.T) {
	dir := t.TempDir()
	for _, key := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(key, dir)
	}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	db, err := ledger.Open(filepath.Join(dir, "fixture.db"))
	check(err)
	defer db.Close()
	data := makePNGBytes(t, 700, 500)
	localPath := filepath.Join(dir, "test.png")
	check(os.WriteFile(localPath, data, 0600))
	key := "family/2025/test.png"
	md := fmt.Sprintf("%x", md5.Sum(data))
	id := fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%s\n%d\n%s", key, len(data), md))))
	var calls atomic.Int32
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		if r.URL.Path != "/photos/family/homeroll-thumbs/by-key-v1/"+id+".jpg" || r.Header.Get("Authorization") == "" {
			t.Error("unexpected destination or unsigned request")
		}
		if n == 1 && r.Method == "HEAD" {
			w.WriteHeader(404)
			return
		}
		if n != 2 || r.Method != "PUT" || r.Header.Get("If-None-Match") != "*" || r.Header.Get("x-amz-storage-class") != "STANDARD" {
			t.Error("expected conditional standard PUT")
		}
		dims, e := jpeg.DecodeConfig(r.Body)
		if e != nil || max(dims.Width, dims.Height) > 560 {
			t.Error("invalid preview JPEG")
		}
	}))
	defer remote.Close()
	cfg := connector.CloudSyncConfig{Endpoint: remote.URL, Region: "test", Bucket: "photos", Prefix: "family", PathStyle: true}
	loc, err := connector.ArchiveS3Location(cfg)
	check(err)
	_, err = db.SaveArchiveConfig(domain.ArchiveConfig{TargetKind: domain.SourceS3OSS, Cloud: &domain.ArchiveCloud{Endpoint: remote.URL, Region: "test", Bucket: "photos", Prefix: "family", PathStyle: true}, CloudLocation: loc})
	check(err)
	local, err := db.UpsertSource("local", domain.SourceLocal, dir, 100)
	check(err)
	cloud, err := db.UpsertSource("cloud", domain.SourceS3OSS, "s3://photos/", 50)
	check(err)
	row := ledger.IngestItem{SourceID: local.ID, URI: localPath, OriginalName: "test.png", SizeBytes: int64(len(data)), SHA256: fmt.Sprintf("%x", sha256.Sum256(data)), MD5: md, MediaType: domain.MediaPhoto, Category: domain.CategoryFamily}
	_, _, _, err = db.UpsertAssetReplica(row)
	check(err)
	row.SourceID = cloud.ID
	row.URI = "s3://photos/" + key
	row.StorageClass = "DeepColdArchive"
	asset, rep, _, err := db.UpsertAssetReplica(row)
	check(err)
	check(db.UpsertArchivedRecord(domain.ArchivedRecord{AssetID: asset, ReplicaID: rep, TargetKind: domain.SourceS3OSS, TargetLocation: loc, DestAbsPath: row.URI}))
	store := &connector.S3SecretStore{StorePath: filepath.Join(dir, "store.json")}
	_, err = store.Save(connector.S3StoredCredential{Endpoint: remote.URL, Region: "test", Bucket: "photos", Prefix: "family", PathStyle: true, AccessKeyID: "fixture-id", SecretAccessKey: "fixture-secret"})
	check(err)
	srv := server.New(db, hruntime.NewHub())
	defer srv.Close()
	srv.SetS3SecretStoreForTest(store)
	srv.SetS3PreviewHTTPClientForTest(remote.Client())
	h := srv.Handler()
	const base = "/api/s3/mobile-previews/"
	post := func(path string, body any, want int) {
		t.Helper()
		res := postJSON(t, h, base+path, body, "")
		if res.Code != want {
			t.Fatalf("%s: %d %s", path, res.Code, res.Body.String())
		}
	}
	poll := func(state string) previewbackfill.Status {
		t.Helper()
		var st previewbackfill.Status
		for range 500 {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest("GET", base+"status", nil))
			check(json.Unmarshal(rec.Body.Bytes(), &st))
			if st.State == state {
				return st
			}
			if st.State == "failed" {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("expected %s, got %+v", state, st)
		return st
	}
	poll("idle")
	post("preview", map[string]any{"restored_asset_id": asset}, 400)
	post("preview", map[string]any{"confirm_download": true}, 400)
	post("preview", map[string]any{"publish_when_ready": true}, 400)
	post("preview", map[string]any{"publish_when_ready": true, "target": "photos/other"}, 409)
	post("preview", map[string]any{"publish_when_ready": true, "target": "photos/family", "restored_asset_id": asset, "confirm_download": true}, 400)
	poll("idle")
	post("preview", map[string]any{"publish_when_ready": true, "target": "photos/family"}, 202)
	auto := poll("completed")
	if auto.Published != 1 || auto.Target != "photos/family" || auto.Generated != 1 || calls.Load() != 2 {
		t.Fatalf("unexpected automatic publication %+v", auto)
	}
	post("apply", map[string]any{"confirm": true, "plan_id": auto.PlanID}, 409)
	calls.Store(0)
	post("preview", struct{}{}, 202)
	st := poll("ready")
	if st.Generated != 1 || st.Target != "photos/family" || st.Bytes == 0 {
		t.Fatalf("unexpected ready status %+v", st)
	}
	post("apply", map[string]any{"plan_id": st.PlanID}, 400)
	post("apply", map[string]any{"plan_id": "wrong", "confirm": true}, 409)
	if calls.Load() != 0 {
		t.Fatal("network before confirmation")
	}
	apply := map[string]any{"plan_id": st.PlanID, "confirm": true}
	post("apply", apply, 202)
	if poll("completed").Published != 1 || calls.Load() != 2 {
		t.Fatal("wrong published count")
	}
	post("apply", apply, 409)
	post("preview", struct{}{}, 202)
	st = poll("ready")
	check(os.WriteFile(filepath.Join(dir, "hr-preview-"+st.PlanID, id+".jpg"), data, 0600))
	post("apply", map[string]any{"plan_id": st.PlanID, "confirm": true}, 202)
	poll("failed")
	if calls.Load() != 2 {
		t.Fatal("published changed plan")
	}
}
