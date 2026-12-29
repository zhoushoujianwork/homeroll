package server

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
	"github.com/zhoushoujianwork/homeroll/core/internal/media"
	hruntime "github.com/zhoushoujianwork/homeroll/core/internal/runtime"
)

func TestTierRunThroughHTTP(t *testing.T) {
	t.Setenv("HOMEROLL_MOBILE_ADDR", "off")
	tmp := t.TempDir()
	db, err := ledger.Open(filepath.Join(tmp, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var ids []string
	for _, name := range []string{"input", "stage", "a", "b"} {
		path := filepath.Join(tmp, name)
		if err = os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
		src, e := db.UpsertSource(name, domain.SourceLocal, path, 1)
		if e != nil {
			t.Fatal(e)
		}
		ids = append(ids, src.ID)
	}
	file := filepath.Join(tmp, "input", "sample.jpg")
	if err = os.WriteFile(file, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	sha, err := media.HashFileSHA256(file)
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, err = db.UpsertAssetReplica(ledger.IngestItem{SourceID: ids[0], URI: file, OriginalName: "sample.jpg", SHA256: sha, SizeBytes: 8, MediaType: domain.MediaPhoto, DateSource: domain.DateSourceMTime, Category: domain.CategoryFamily})
	if err != nil {
		t.Fatal(err)
	}
	s := New(db, hruntime.NewHub())
	defer s.Close()
	post := func(route string, body any, status int, out any) {
		t.Helper()
		data, _ := json.Marshal(body)
		r := httptest.NewRequest("POST", "/api/archive/tiers/"+route, bytes.NewReader(data))
		r.RemoteAddr = "127.0.0.1:1234"
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s: %d %s", route, w.Code, w.Body.String())
		}
		if out != nil {
			if err = json.Unmarshal(w.Body.Bytes(), out); err != nil {
				t.Fatal(err)
			}
		}
	}
	state, err := s.loadTierState()
	if err != nil {
		t.Fatal(err)
	}
	layout := tierLayout{Levels: [][]string{ids[:1], ids[1:2], ids[2:]}, Release: map[string]string{ids[0]: "after"}}
	var preview tierBatch
	post("preview", map[string]any{"revision": state.Revision, "layout": layout}, 200, &preview)
	post("apply", map[string]any{"preview_id": preview.ID, "confirm": true}, 200, &state)
	req := map[string]string{"revision": state.Revision, "action": "copy"}
	post("run/preview", req, 200, &preview)
	if len(preview.Items) != 1 || len(preview.Items[0].Targets) != 3 || preview.ID == "" {
		t.Fatalf("%+v", preview)
	}
	paths := preview.Items[0].Targets
	post("run/apply", map[string]any{"preview_id": preview.ID}, 409, nil)
	for _, p := range paths {
		if _, e := os.Stat(p); !os.IsNotExist(e) {
			t.Fatal("preview wrote files")
		}
	}
	apply := map[string]any{"preview_id": preview.ID, "confirm": true}
	var result struct {
		Completed int
		Warnings  []string
	}
	post("run/apply", apply, 200, &result)
	if result.Completed != 1 {
		t.Fatalf("%+v", result)
	}
	post("run/apply", apply, 409, nil)
	for _, p := range append(paths, file) {
		if h, e := media.HashFileSHA256(p); e != nil || h != sha {
			t.Fatal(p, e)
		}
	}
	post("run/preview", req, 200, &preview)
	if len(preview.Items) != 0 {
		t.Fatal("second run should have nothing to copy")
	}
	req["action"] = "release"
	post("run/preview", req, 200, &preview)
	if len(preview.Items) != 0 || len(preview.Warnings) == 0 {
		t.Fatal("two folders on one filesystem cannot prove independent backup")
	}
	if err = os.Remove(paths[2]); err != nil {
		t.Fatal(err)
	}
	req["action"] = "copy"
	post("run/preview", req, 200, &preview)
	if len(preview.Items) != 1 {
		t.Fatal("missing replica not discovered")
	}
	if err = os.WriteFile(file, []byte("modified"), 0600); err != nil {
		t.Fatal(err)
	}
	post("run/apply", map[string]any{"preview_id": preview.ID, "confirm": true}, 200, &result)
	if result.Completed != 0 || len(result.Warnings) == 0 {
		t.Fatal("stale source accepted")
	}
	if _, err = os.Stat(paths[2]); !os.IsNotExist(err) {
		t.Fatal("wrote modified file")
	}
}
func TestTierAgeBoundary(t *testing.T) {
	now := time.Now()
	for _, policy := range []string{"keep", "invalid", "90", "365"} {
		if tierDue(policy, now.AddDate(0, 0, -30), now) {
			t.Fatal(policy)
		}
	}
	if !tierDue("30", now.AddDate(0, 0, -30), now) || tierDue("30", now, now) || !tierDue("after", now, now) {
		t.Fatal("retention")
	}
}
