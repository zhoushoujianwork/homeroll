package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
)

func tiersFixture(t *testing.T) *autoFixture {
	f := newAutoFixture(t, 1)
	srv := &Server{db: f.db, mux: http.NewServeMux()}
	srv.tierRoutes()
	return &autoFixture{Server: srv, t: t, source: f.source, cfg: f.cfg}
}

func TestTierPreviewApplyPersistence(t *testing.T) {
	f := tiersFixture(t)
	var state tierState
	f.call("archive/tiers", nil, 200, &state)
	if len(state.Nodes) != 2 || state.Nodes[0].Count != 1 || !state.Nodes[0].CanRelease || state.Nodes[1].CanRelease || len(state.Layout.Levels[1]) != 1 {
		t.Fatal(state)
	}
	source := state.Layout.Levels[0][0]
	target := state.Layout.Levels[1][0]
	draft := tierLayout{Levels: state.Layout.Levels, Release: map[string]string{source: "30"}}
	req := autoBody{"layout": draft, "revision": state.Revision}
	var p struct {
		tierState
		ID string `json:"preview_id"`
	}
	f.call("archive/tiers/preview", req, 200, &p)
	if p.ID == "" || p.Layout.Release[target] != "keep" || p.Layout.Release[source] != "30" {
		t.Fatal(p)
	}
	if _, ok, e := f.db.GetSetting(tierSetting); ok || e != nil {
		t.Fatal("preview wrote settings")
	}
	apply := autoBody{"preview_id": p.ID, "confirm": false}
	f.call("archive/tiers/apply", apply, 400, nil)
	apply["confirm"] = true
	f.archiveScope.Lock()
	f.call("archive/tiers/apply", apply, 409, nil)
	f.archiveScope.Unlock()
	f.call("archive/tiers/apply", apply, 200, &state)
	f.call("archive/tiers/apply", apply, 409, nil)
	f.call("archive/tiers/preview", req, 409, nil)
	fresh, err := (&Server{db: f.db}).loadTierState()
	if err != nil || fresh.Layout.Release[source] != "30" || fresh.Revision != state.Revision {
		t.Fatal(fresh, err)
	}
	if _, err := os.Stat(f.photo(0)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(f.cfg.TargetLocation); !os.IsNotExist(err) {
		t.Fatal("tier save materialized a folder")
	}
	cfg, err := f.db.GetArchiveConfig()
	if err != nil || !sameArchiveSettings(cfg, f.cfg) {
		t.Fatal("legacy archive settings changed", err)
	}
	req["revision"] = fresh.Revision
	f.call("archive/tiers/preview", req, 200, &p)
	if _, err := f.db.UpsertSource("new", domain.SourceLocal, t.TempDir(), 10); err != nil {
		t.Fatal(err)
	}
	f.call("archive/tiers/apply", autoBody{"preview_id": p.ID, "confirm": true}, 409, nil)
	f.call("archive/tiers", nil, 200, &fresh)
	if len(fresh.Nodes) != 3 || fresh.Layout.Release[source] != "keep" || len(fresh.Warnings) == 0 {
		t.Fatal(fresh)
	}
}

func TestTierLayoutGuard(t *testing.T) {
	nodes := []tierNode{{ID: "source", Kind: "local", CanRelease: true, CanTarget: true}, {ID: "cloud", Kind: "s3-oss", CanTarget: true}, {ID: "photos", Kind: "apple-photos"}}
	good := [][]string{{"photos"}, {"source"}, {"cloud"}}
	for _, policy := range []string{"after", "30", "90", "365", "keep"} {
		if err := validateTierLayout(nodes, tierLayout{Levels: good, Release: map[string]string{"source": policy}}); err != nil {
			t.Fatal(err)
		}
	}
	for _, bad := range []tierLayout{
		{Levels: [][]string{{"source", "photos"}, {}}},
		{Levels: [][]string{{"source"}, {"cloud"}}},
		{Levels: [][]string{{"source", "photos"}, {"cloud", "source"}}},
		{Levels: [][]string{{"photos"}, {"cloud"}, {"source"}}},
		{Levels: [][]string{{"source"}, {"cloud", "photos"}}},
		{Levels: good, Release: map[string]string{"source": "1"}},
		{Levels: good, Release: map[string]string{"photos": "after"}},
		{Levels: good, Release: map[string]string{"ghost": "keep"}},
		{Levels: [][]string{{"photos", "cloud"}, {"source"}}, Release: map[string]string{"source": "after"}},
	} {
		if validateTierLayout(nodes, bad) == nil {
			t.Fatal("accepted", bad)
		}
	}
	if tierLocalPath(filepath.Join(t.TempDir(), "Unsafe.photoslibrary", "Originals")) {
		t.Fatal("library exposed")
	}
}

func TestTierCloudDedupAndSecurity(t *testing.T) {
	f := tiersFixture(t)
	cloud := &domain.ArchiveCloud{Bucket: "my-bucket", Region: "oss-cn-shanghai", Endpoint: "https://oss-cn-shanghai.aliyuncs.com"}
	cfg := f.cfg
	cfg.Cloud = cloud
	cfg.TargetKind = domain.ArchiveBoth
	if err := validateDestinations(&cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.SaveArchiveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	src, err := f.db.UpsertSource("OSS", domain.SourceS3OSS, "s3://my-bucket/", 5)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.db.UpsertSource("s3://key:secret@host/", domain.SourceS3OSS, "s3://key:secret@host/path?token=secret", 5); err != nil {
		t.Fatal(err)
	}
	state, err := f.loadTierState()
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Nodes) != 4 || len(state.Layout.Levels[1]) != 2 || state.Layout.Levels[1][0] != src.ID {
		t.Fatal(state)
	}
	encoded, _ := json.Marshal(state)
	if strings.Contains(string(encoded), "secret") {
		t.Fatal("URL leaked secret")
	}
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/api/archive/tiers", nil)
	f.Handler().ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal(w.Code)
	}
}
