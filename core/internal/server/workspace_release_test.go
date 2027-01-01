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

	"github.com/zhoushoujianwork/rollmori/core/internal/connector"
	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
)

func TestWorkspaceTransitPaths(t *testing.T) {
	root, sha := t.TempDir(), strings.Repeat("a", 64)
	for _, dir := range []string{"RollMori-Transit", "HomeRoll-Transit"} {
		path := filepath.Join(root, dir, "aa", sha+".JPG")
		if !workspaceTransitPath(root, path, sha) {
			t.Fatal(path)
		}
		for _, bad := range []string{path + ".png", filepath.Join(root, sha+".JPG"), filepath.Join(root, dir, "aa", "edit.jpg"),
			filepath.Join(root, "RollMori-Originals", "aa", sha+".JPG"), filepath.Join(root, dir, "bb", sha+".JPG")} {
			if workspaceTransitPath(root, bad, sha) {
				t.Fatal(bad)
			}
		}
	}
}

func TestWorkspaceReleaseNeedsPeers(t *testing.T) {
	f, state, _ := workFixture(t, 1)
	if err := os.Mkdir(f.cfg.TargetLocation, 0700); err != nil {
		t.Fatal(err)
	}
	var p tierBatch
	f.call(workPreview, autoBody{"revision": state.Revision, "action": "workspace_release"}, 200, &p)
	if p.ID != "" || len(p.Items) != 0 || len(p.Warnings) == 0 {
		t.Fatal(p)
	}
}

// Only use a loopback OSS fixture, isolated vault and private Trash.
func TestWorkspaceReleaseCloud(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	f := newAutoFixture(t, 2)
	var gets atomic.Int32
	var wrong atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" || (r.Method != "HEAD" && r.Method != "GET") {
			t.Error(r.Method)
			w.WriteHeader(403)
			return
		}
		w.Header().Set("X-Oss-Storage-Class", "Standard")
		w.Header().Set("ETag", `"v1"`)
		w.Header().Set("Content-Length", "10")
		if r.Method == "GET" {
			gets.Add(1)
			if r.Header.Get("If-Match") != `"v1"` {
				t.Error("unconditional GET")
			}
			if wrong.Load() {
				fmt.Fprint(w, "different!")
			} else {
				fmt.Fprint(w, "original "+strings.TrimSuffix(filepath.Base(r.URL.Path), ".jpg"))
			}
		}
	}))
	defer srv.Close()
	vault := &connector.S3SecretStore{StorePath: filepath.Join(t.TempDir(), "mock.json")}
	f.SetS3SecretStoreForTest(vault)
	cred := connector.S3StoredCredential{Endpoint: srv.URL, Bucket: "photos", Region: "oss-cn-shanghai", Prefix: "family", PathStyle: true, AccessKeyID: "fixture", SecretAccessKey: "fixture-key"}
	if _, err := vault.Save(cred); err != nil {
		t.Fatal(err)
	}
	cfg := f.cfg
	cfg.Cloud = &domain.ArchiveCloud{Endpoint: srv.URL, Bucket: cred.Bucket, Region: cred.Region, Prefix: cred.Prefix, PathStyle: true}
	cfg.TargetKind = domain.ArchiveBoth
	if err := os.Mkdir(cfg.TargetLocation, 0700); err != nil {
		t.Fatal(err)
	}
	if err := validateDestinations(&cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.SaveArchiveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	reps, err := f.db.ListActiveLocalReplicasForAlignment()
	if err != nil || len(reps) != 2 {
		t.Fatal(err)
	}
	ssd, err := f.db.UpsertSource("SSD", domain.SourceLocal, t.TempDir(), 1)
	if err != nil {
		t.Fatal(err)
	}
	var state tierState
	f.call("archive/tiers", nil, 200, &state)
	draft := tierLayout{Levels: [][]string{{reps[0].SourceID}, {ssd.ID}, state.Layout.Levels[1]}, Workspace: ssd.ID, Release: map[string]string{ssd.ID: "keep"}}
	var layout tierBatch
	f.call("archive/tiers/preview", autoBody{"revision": state.Revision, "layout": draft}, 200, &layout)
	f.call("archive/tiers/apply", autoBody{"preview_id": layout.ID, "confirm": true}, 200, &state)
	plan := func(action string) tierBatch {
		t.Helper()
		var p tierBatch
		f.call(workPreview, autoBody{"revision": state.Revision, "action": action}, 200, &p)
		return p
	}
	apply := func(id string, sel []int, consent bool, code, count int) {
		t.Helper()
		var res struct {
			Completed int
			Warnings  []string
		}
		f.call(workApply, autoBody{"preview_id": id, "confirm": true, "selected_indices": sel, "confirm_downloads": consent}, code, &res)
		if res.Completed != count {
			t.Fatal(res)
		}
	}
	apply(plan("stage").ID, []int{0, 1}, false, 200, 2)
	var album workspacePage
	f.call("archive/workspace", nil, 200, &album)
	if len(album.Items) != 2 {
		t.Fatal(album)
	}
	// Mark only one item. The other was archived manually and must stay put.
	mark := func(row workspaceItem, ready bool) {
		t.Helper()
		if err := f.db.MarkWorkspace(t.Context(), ssd.ID, row.AssetID, row.SHA256, row.ReplicaID, ready); err != nil {
			t.Fatal(err)
		}
	}
	first := album.Items[0]
	mark(first, true)
	if p := plan("workspace_release"); p.ID != "" || p.Cloud.LocalMissing != 1 {
		t.Fatal(p)
	}
	apply(plan("finish").ID, []int{0, 1}, false, 200, 2)
	for _, r := range reps {
		name := strings.TrimPrefix(filepath.Base(r.URI), "photo_")
		err := f.db.UpsertArchivedRecord(domain.ArchivedRecord{AssetID: r.AssetID, ReplicaID: r.ID, PrimarySHA256: r.SHA256, TargetLocation: cfg.CloudLocation, TargetKind: domain.SourceS3OSS, DestAbsPath: "s3://photos/family/" + name, DestRelPath: name, SourceBytes: r.SizeBytes, WrittenBytes: r.SizeBytes})
		if err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(first.Source)
	if err != nil {
		t.Fatal(err)
	}
	ordinary := filepath.Join(ssd.Location, "edited.jpg")
	if err := os.WriteFile(ordinary, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := f.db.UpsertAssetReplica(ledger.IngestItem{SourceID: ssd.ID, URI: ordinary, OriginalName: "edited.jpg", SizeBytes: first.Bytes, SHA256: first.SHA256}); err != nil {
		t.Fatal(err)
	}
	if p := plan("release"); p.ID != "" {
		t.Fatal(p)
	}
	p := plan("workspace_release")
	if len(p.Items) != 1 || p.Items[0].Source != first.Source || p.Cloud.Ready != 1 {
		t.Fatal(p)
	}
	f.call(workApply, autoBody{"preview_id": p.ID, "confirm_downloads": true, "selected_indices": []int{0}}, 409, nil)
	apply(p.ID, nil, true, 400, 0)
	apply(p.ID, []int{0, 0}, true, 400, 0)
	apply(p.ID, []int{1}, true, 400, 0)
	apply(p.ID, []int{0}, false, 409, 0)
	target := p.Items[0].Targets[0]
	if err := os.WriteFile(target, []byte("different!"), 0600); err != nil {
		t.Fatal(err)
	}
	apply(p.ID, []int{0}, true, 409, 0)
	if err := os.WriteFile(target, data, 0600); err != nil {
		t.Fatal(err)
	}
	p = plan("workspace_release")
	mark(first, false)
	apply(p.ID, []int{0}, true, 409, 0)
	if gets.Load() != 0 {
		t.Fatal("implicit download")
	}
	mark(first, true)
	mark(album.Items[1], true)
	p = plan("workspace_release")
	if len(p.Items) != 2 {
		t.Fatal(p)
	}
	wrong.Store(true)
	apply(p.ID, []int{0}, true, 200, 0)
	if _, err := os.Stat(first.Source); err != nil {
		t.Fatal(err)
	}
	wrong.Store(false)
	p = plan("workspace_release")
	apply(p.ID, []int{0}, true, 200, 1)
	apply(p.ID, []int{0}, true, 409, 0)
	if gets.Load() != 2 {
		t.Fatalf("unexpected downloads: %d", gets.Load())
	}
	if _, err := os.Stat(first.Source); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	for _, path := range []string{ordinary, album.Items[1].Source, reps[0].URI, reps[1].URI, p.Items[0].Targets[0]} {
		if _, err := os.Stat(path); err != nil {
			t.Fatal(err)
		}
	}
	logs, err := f.db.ListCleanupLogs(10)
	if err != nil || len(logs) != 1 || logs[0].OriginalURI != first.Source || logs[0].BatchID == "" {
		t.Fatal(logs, err)
	}
	if b, err := os.ReadFile(logs[0].TrashedURI); err != nil || string(b) != string(data) {
		t.Fatal(err)
	}
}
