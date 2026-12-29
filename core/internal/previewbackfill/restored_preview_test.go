package previewbackfill

import (
	"bytes"
	"crypto/md5"
	"fmt"
	"image"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/connector"
	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
)

func TestRestoredPreviewSingleObject(t *testing.T) {
	temp := t.TempDir()
	for _, k := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(k, temp)
	}
	var img bytes.Buffer
	if e := jpeg.Encode(&img, image.NewRGBA(image.Rect(0, 0, 64, 64)), nil); e != nil {
		t.Fatal(e)
	}
	etag := fmt.Sprintf("%x", md5.Sum(img.Bytes()))
	const key = "home/photos/照片 + 1.jpg"
	id := source(ledger.ColdPreviewSource{Key: key, Etag: etag, Size: int64(img.Len())}).id()
	var mode atomic.Value
	var gets, puts, heads atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			t.Error("unsigned request")
		}
		if r.URL.Path == "/photos/home/homeroll-thumbs/by-key-v1/"+id+".jpg" {
			if r.Method == "HEAD" {
				w.WriteHeader(404)
				return
			}
			if r.Method != "PUT" || r.Header.Get("If-None-Match") != "*" {
				t.Error("unexpected publish request")
			}
			puts.Add(1)
			return
		}
		if r.URL.Path != "/photos/"+key || r.URL.RawQuery != "" {
			t.Error("unexpected object or restore request")
			w.WriteHeader(400)
			return
		}
		w.Header().Set("Content-Length", fmt.Sprint(img.Len()))
		w.Header().Set("ETag", `"`+strings.ToUpper(etag)+`"`)
		switch r.Method {
		case "HEAD":
			heads.Add(1)
			expiry := time.Now().Add(time.Hour)
			switch mode.Load() {
			case "pending":
				w.Header().Set("x-oss-restore", `ongoing-request="true"`)
				return
			case "missing":
				return
			case "expired":
				expiry = time.Now().Add(-time.Hour)
			case "changed":
				w.Header().Set("ETag", strings.Repeat("f", 32))
			case "wrong-size":
				w.Header().Set("Content-Length", "1")
			}
			w.Header().Set("x-oss-restore", `ongoing-request="false", expiry-date="`+expiry.UTC().Format(http.TimeFormat)+`"`)
		case "GET":
			if r.Header.Get("If-Match") != `"`+strings.ToUpper(etag)+`"` {
				t.Error("GET not pinned")
			}
			gets.Add(1)
			if mode.Load() == "corrupt" {
				w.Write(make([]byte, img.Len()))
				return
			}
			w.Write(img.Bytes())
		default:
			t.Error("mutated original")
		}
	}))
	defer srv.Close()
	db, e := ledger.Open(":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	cloud := domain.ArchiveCloud{Endpoint: srv.URL, PathStyle: true, Bucket: "photos", Prefix: "home", Region: "us-east-1"}
	loc, e := connector.ArchiveS3Location(connector.CloudSyncConfig{Endpoint: srv.URL, PathStyle: true, Bucket: "photos", Prefix: "home", Region: "us-east-1"})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.SaveArchiveConfig(domain.ArchiveConfig{TargetKind: domain.SourceS3OSS, Cloud: &cloud, CloudLocation: loc}); e != nil {
		t.Fatal(e)
	}
	store := &connector.S3SecretStore{StorePath: filepath.Join(temp, "test.json")}
	if _, e = store.Save(connector.S3StoredCredential{Endpoint: srv.URL, PathStyle: true, Bucket: "photos", Prefix: "home", Region: "us-east-1", AccessKeyID: "example-id", SecretAccessKey: "example-secret"}); e != nil {
		t.Fatal(e)
	}
	start := time.Now()
	src, e := db.UpsertSource("s3", domain.SourceS3OSS, "s3://photos/home", 50)
	if e != nil {
		t.Fatal(e)
	}
	item := ledger.IngestItem{SourceID: src.ID, URI: "s3://photos/" + key, OriginalName: "test.jpg", SHA256: hash(img.Bytes()), MD5: etag, SizeBytes: int64(img.Len()), MediaType: domain.MediaPhoto, StorageClass: "DeepColdArchive"}
	asset, _, _, e := db.UpsertAssetReplica(item)
	if e != nil {
		t.Fatal(e)
	}
	var st Status
	report := func(s Status) { st = s }
	run := func() error { return PreviewRestoredWithStore(t.Context(), db, store, nil, asset, report) }
	if run() == nil || heads.Load() != 0 {
		t.Fatal("unbound source accepted")
	}
	if e = db.MarkS3Index(src.ID, loc, start, cloud); e != nil {
		t.Fatal(e)
	}
	for _, state := range []string{"missing", "pending", "expired", "changed", "wrong-size"} {
		mode.Store(state)
		if run() == nil || gets.Load() != 0 {
			t.Fatalf("unexpected download for %s", state)
		}
	}
	mode.Store("corrupt")
	if run() == nil || gets.Load() != 1 {
		t.Fatal("corrupt object should fail MD5 check", heads.Load(), gets.Load())
	}
	mode.Store("ok")
	if e = run(); e != nil {
		t.Fatal(e)
	}
	if gets.Load() != 2 || puts.Load() != 0 || st.State != "ready" || st.Generated != 1 {
		t.Fatal("invalid preview", st)
	}
	entries, e := os.ReadDir(filepath.Join(temp, "hr-preview-"+st.PlanID))
	if e != nil || len(entries) != 2 {
		t.Fatal("stage must contain only plan and JPEG", e)
	}
	if left, _ := filepath.Glob(filepath.Join(temp, "hr-restored-original-*")); len(left) != 0 {
		t.Fatal("original retained")
	}
	if e = Publish(t.Context(), db, store, nil, st, report); e != nil || puts.Load() != 1 {
		t.Fatal("publish", e)
	}
	local, e := db.UpsertSource("test", domain.SourceLocal, temp, 50)
	if e != nil {
		t.Fatal(e)
	}
	item.SourceID = local.ID
	item.URI = filepath.Join(temp, "local.jpg")
	_, rid, _, e := db.UpsertAssetReplica(item)
	if e != nil {
		t.Fatal(e)
	}
	rep, e := db.GetReplicaByID(rid)
	if e != nil {
		t.Fatal(e)
	}
	log, e := db.MarkReplicaTrashed(rep, "trash", "test")
	if e != nil {
		t.Fatal(e)
	}
	if e = db.SetDeletionScope(log.ID, "cloud_archive"); e != nil {
		t.Fatal(e)
	}
	if run() == nil || gets.Load() != 2 {
		t.Fatal("deleted asset downloaded")
	}
	if Publish(t.Context(), db, store, nil, st, report) == nil || puts.Load() != 1 {
		t.Fatal("deleted asset published")
	}
}
