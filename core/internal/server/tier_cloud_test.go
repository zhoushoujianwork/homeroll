package server

import (
	"fmt"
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
)

// Exercise the public endpoints with an isolated vault, isolated Trash and
// mock OSS. No request or credential may escape the fixture.
func TestTierCloudReleaseHTTP(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	f := newAutoFixture(t, 1)
	var heads, gets atomic.Int32
	var ready, bad atomic.Bool
	expires := time.Now().Add(time.Hour).UTC().Format(http.TimeFormat)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/photos/family/one.jpg" || r.Header.Get("Authorization") == "" {
			t.Error("unexpected request")
			w.WriteHeader(403)
			return
		}
		w.Header().Set("X-Oss-Storage-Class", "DeepColdArchive")
		if ready.Load() {
			w.Header().Set("X-Oss-Restore", `ongoing-request="false", expiry-date="`+expires+`"`)
		}
		w.Header().Set("ETag", `"abcd-2"`)
		w.Header().Set("Content-Length", "10")
		switch r.Method {
		case "HEAD":
			heads.Add(1)
		case "GET":
			if r.Header.Get("If-Match") != `"abcd-2"` {
				t.Error("missing version precondition")
			}
			gets.Add(1)
			if bad.Load() {
				fmt.Fprint(w, "different!")
			} else {
				fmt.Fprint(w, "original 0")
			}
		default:
			t.Error("unexpected method", r.Method)
		}
	}))
	defer srv.Close()
	vault := &connector.S3SecretStore{StorePath: filepath.Join(t.TempDir(), "mock.json")}
	f.SetS3SecretStoreForTest(vault)
	cred := connector.S3StoredCredential{Endpoint: srv.URL, Bucket: "photos", Region: "oss-cn-shanghai", Prefix: "family", PathStyle: true, AccessKeyID: "fixture-access-id", SecretAccessKey: "fixture-secret-key"}
	if _, e := vault.Save(cred); e != nil {
		t.Fatal(e)
	}
	cfg := f.cfg
	cfg.Cloud = &domain.ArchiveCloud{Endpoint: srv.URL, Bucket: cred.Bucket, Region: cred.Region, Prefix: cred.Prefix, PathStyle: true}
	cfg.TargetKind = domain.ArchiveBoth
	if e := os.Mkdir(cfg.TargetLocation, 0700); e != nil {
		t.Fatal(e)
	}
	if e := validateDestinations(&cfg); e != nil {
		t.Fatal(e)
	}
	if _, e := f.db.SaveArchiveConfig(cfg); e != nil {
		t.Fatal(e)
	}
	reps, e := f.db.ListActiveLocalReplicasForAlignment()
	if e != nil || len(reps) != 1 {
		t.Fatal(e)
	}
	r := reps[0]
	state, e := f.loadTierState()
	if e != nil {
		t.Fatal(e)
	}
	state.Layout.Release[r.SourceID] = "after"
	var p tierBatch
	f.call("archive/tiers/preview", autoBody{"layout": state.Layout, "revision": state.Revision}, 200, &p)
	f.call("archive/tiers/apply", autoBody{"preview_id": p.ID, "confirm": true}, 200, &state)
	plan := func(action string) tierBatch {
		var b tierBatch
		f.call("archive/tiers/run/preview", autoBody{"action": action, "revision": state.Revision}, 200, &b)
		return b
	}
	apply := func(id string, consent bool, status int) int {
		var result struct {
			Completed int
			Warnings  []string
		}
		f.call("archive/tiers/run/apply", autoBody{"preview_id": id, "confirm": true, "confirm_downloads": consent}, status, &result)
		return result.Completed
	}
	if b := plan("release"); b.Cloud == nil || b.Cloud.LocalMissing != 1 || heads.Load() != 0 {
		t.Fatalf("local first: %+v", b)
	}
	cp := plan("copy")
	if len(cp.Items) != 1 || apply(cp.ID, false, 200) != 1 {
		t.Fatal("copy", cp)
	}
	if b := plan("release"); b.Cloud.Unmapped != 1 || heads.Load() != 0 {
		t.Fatal(b)
	}
	rec := domain.ArchivedRecord{AssetID: r.AssetID, ReplicaID: r.ID, PrimarySHA256: r.SHA256, TargetLocation: cfg.CloudLocation, TargetKind: domain.SourceS3OSS, DestAbsPath: "s3://photos/family/one.jpg", DestRelPath: "one.jpg", SourceBytes: r.SizeBytes, WrittenBytes: r.SizeBytes}
	if e := f.db.UpsertArchivedRecord(rec); e != nil {
		t.Fatal(e)
	}
	if b := plan("release"); b.Safety == nil || b.Safety.Unverified != (tierSafetyTotal{1, 10}) || b.Cloud.Blocked != 1 || len(b.Items) > 0 || b.ID != "" || heads.Load() != 1 || gets.Load() != 0 {
		t.Fatal("frozen", b, heads.Load())
	}
	ready.Store(true)
	// Same-size changes on either side must be caught before any cloud request.
	for _, file := range []string{r.URI, cp.Items[0].Targets[0]} {
		if err := os.WriteFile(file, []byte("different!"), 0600); err != nil {
			t.Fatal(err)
		}
		b := plan("release")
		if b.ID != "" || len(b.Items) != 0 || b.Safety == nil || b.Safety.Unverified != (tierSafetyTotal{1, 10}) ||
			b.Safety.PendingCloud.Count != 0 || b.Safety.Verified.Count != 0 || len(b.Safety.Examples) != 1 ||
			b.Safety.Examples[0] != (tierSafetyExample{r.URI, "unverified"}) || heads.Load() != 1 || gets.Load() != 0 {
			t.Fatal("changed file accepted", file, b)
		}
		if err := os.WriteFile(file, []byte("original 0"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	b := plan("release")
	if b.Safety == nil || b.Safety.PendingCloud != (tierSafetyTotal{1, 10}) || b.Safety.Verified.Count != 0 ||
		len(b.Safety.Examples) != 0 || b.Safety.Unverified.Count != 0 || gets.Load() != 0 {
		t.Fatal("conditional read counted as verified", b)
	}
	if len(b.Items) != 1 || b.Cloud.DownloadBytes != 10 || b.Cloud.Ready != 1 || b.Items[0].RestoreExpires == "" || b.Items[0].CloudURI != rec.DestAbsPath {
		t.Fatal(b)
	}
	apply(b.ID, false, 409)
	if gets.Load() != 0 {
		t.Fatal("unconfirmed GET")
	}
	bad.Store(true)
	if apply(b.ID, true, 200) != 0 || gets.Load() != 1 {
		t.Fatal("bad hash accepted")
	}
	if _, e := os.Stat(r.URI); e != nil {
		t.Fatal("lost source")
	}
	apply(b.ID, true, 409)
	bad.Store(false)
	b = plan("release")
	rec.Compressed = true
	if e = f.db.UpsertArchivedRecord(rec); e != nil {
		t.Fatal(e)
	}
	if apply(b.ID, true, 200) != 0 || gets.Load() != 1 {
		t.Fatal("mapping changed but downloaded")
	}
	rec.Compressed = false
	if e = f.db.UpsertArchivedRecord(rec); e != nil {
		t.Fatal(e)
	}
	b = plan("release")
	if apply(b.ID, true, 200) != 1 || gets.Load() != 2 {
		t.Fatal("expected one authorized move")
	}
	if _, e = os.Stat(r.URI); !os.IsNotExist(e) {
		t.Fatal("source not trashed")
	}
	if data, e := os.ReadFile(cp.Items[0].Targets[0]); e != nil || string(data) != "original 0" {
		t.Fatal("local backup lost")
	}
}

func TestTierCloudBlockedPagination(t *testing.T) {
	f := newAutoFixture(t, 21)
	cfg := f.cfg
	cfg.Cloud = &domain.ArchiveCloud{Endpoint: "https://oss-cn-shanghai.aliyuncs.com", Bucket: "photos"}
	cfg.TargetKind = domain.ArchiveBoth
	if e := os.Mkdir(cfg.TargetLocation, 0700); e != nil {
		t.Fatal(e)
	}
	if e := validateDestinations(&cfg); e != nil {
		t.Fatal(e)
	}
	if _, e := f.db.SaveArchiveConfig(cfg); e != nil {
		t.Fatal(e)
	}
	st, e := f.loadTierState()
	if e != nil {
		t.Fatal(e)
	}
	st.Layout.Release[st.Layout.Levels[0][0]] = "after"
	for offset, want := range map[int]int{0: 20, 20: 1} {
		b, e := f.planTierPage(t.Context(), st, "release", offset)
		if b.Safety == nil || b.Safety.Missing.Count != want || len(b.Safety.Examples) != min(want, 5) || b.Safety.Unverified.Count != 0 {
			t.Fatal("wrong page totals", b.Safety)
		}
		if e != nil || b.Cloud == nil || b.Cloud.LocalMissing != want || len(b.Items) != 0 || (offset == 0) != (b.NextOffset == 20) {
			t.Fatal(b, e)
		}
	}
	if _, e = f.planTierPage(t.Context(), st, "release", -1); e == nil {
		t.Fatal("negative offset")
	}
}

func TestTierCloudRecordScope(t *testing.T) {
	d := connector.CloudSyncConfig{Bucket: "bucket", Prefix: "family"}
	item := tierRunItem{asset: "id", Bytes: 10}
	item.op.SHA256 = strings.Repeat("a", 64)
	rec := domain.ArchivedRecord{TargetLocation: "location", TargetKind: domain.SourceS3OSS, AssetID: "id", PrimarySHA256: item.op.SHA256, SourceBytes: 10, WrittenBytes: 10, DestRelPath: "one.jpg"}
	for _, uri := range []string{"s3://bucket/family/one.jpg", "s3://bucket/family/homeroll-archive/one.jpg", "s3://bucket/family2/one.jpg", "s3://other/family/one.jpg", "s3://bucket/family/other.jpg"} {
		rec.DestAbsPath = uri
		_, ok := tierCloudKey(d, "location", rec, item)
		if ok != (strings.HasPrefix(uri, "s3://bucket/family/") && strings.HasSuffix(uri, "/one.jpg")) {
			t.Error(uri)
		}
	}
}
