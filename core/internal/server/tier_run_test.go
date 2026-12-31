package server

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	"github.com/zhoushoujianwork/rollmori/core/internal/media"
	"github.com/zhoushoujianwork/rollmori/core/internal/planner"
	hruntime "github.com/zhoushoujianwork/rollmori/core/internal/runtime"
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
	if err = os.Mkdir(filepath.Join(tmp, "a", "HomeRoll-Originals"), 0700); err != nil {
		t.Fatal(err)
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
	if preview.Safety != nil || len(preview.Items) != 1 || len(preview.Items[0].Targets) != 3 || preview.ID == "" {
		t.Fatalf("%+v", preview)
	}
	paths := preview.Items[0].Targets
	for i, dir := range []string{"RollMori-Transit", "HomeRoll-Originals", "RollMori-Originals"} {
		if filepath.Base(filepath.Dir(filepath.Dir(paths[i]))) != dir {
			t.Fatalf("target %d: expected %q in %q", i, dir, paths[i])
		}
	}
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
	if preview.Safety == nil || preview.Safety.Unverified != (tierSafetyTotal{1, 8}) || preview.Safety.Verified.Count != 0 || preview.ID != "" {
		t.Fatalf("non-independent peer: %+v", preview.Safety)
	}
	if err = os.Remove(paths[2]); err != nil {
		t.Fatal(err)
	}
	post("run/preview", req, 200, &preview)
	if preview.Safety == nil || preview.Safety.Missing != (tierSafetyTotal{1, 8}) || preview.Safety.Unverified.Count != 0 || preview.ID != "" ||
		len(preview.Safety.Examples) != 1 || preview.Safety.Examples[0] != (tierSafetyExample{file, "missing"}) {
		t.Fatalf("missing peer: %+v", preview.Safety)
	}
	// A disconnected destination invalidates the entire preview.
	offline := filepath.Join(tmp, "detached")
	if err := os.Rename(filepath.Join(tmp, "b"), offline); err != nil {
		t.Fatal(err)
	}
	post("run/preview", req, 409, nil)
	if err := os.Rename(offline, filepath.Join(tmp, "b")); err != nil {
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

func TestOnlyBottomPeers(t *testing.T) {
	tmp := t.TempDir()
	db, err := ledger.Open(filepath.Join(tmp, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := Server{db: db}
	for _, name := range []string{"mac", "disk"} {
		dir := filepath.Join(tmp, name)
		if err = os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		src, err := db.UpsertSource(name, domain.SourceLocal, dir, 1)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, name+".jpg")
		if err = os.WriteFile(path, []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
		hash, e := media.HashFileSHA256(path)
		if e != nil {
			t.Fatal(e)
		}
		if _, _, _, e = db.UpsertAssetReplica(ledger.IngestItem{SourceID: src.ID, URI: path, OriginalName: filepath.Base(path), SizeBytes: int64(len(name)), SHA256: hash, MediaType: domain.MediaPhoto}); e != nil {
			t.Fatal(e)
		}
	}
	state, err := s.loadTierState()
	if err != nil {
		t.Fatal(err)
	}
	state.Layout.Levels = [][]string{{}, state.Layout.Levels[0]}
	if err = validateTierLayout(state.Nodes, state.Layout); err != nil {
		t.Fatal(err)
	}
	plan, err := s.planTierRun(t.Context(), state, "copy")
	if err != nil || len(plan.Items) != 2 {
		t.Fatal(err, plan)
	}
	for _, it := range plan.Items {
		if len(it.Targets) != 1 || tierUnder(filepath.Dir(it.Source), it.Targets[0]) {
			t.Fatal("invalid peer routing")
		}
		if err = s.executeTierItem(t.Context(), it); err != nil {
			t.Fatal(err)
		}
	}
	for _, action := range []string{"copy", "release"} {
		plan, err = s.planTierRun(t.Context(), state, action)
		if err != nil || len(plan.Items) > 0 {
			t.Fatal("peer copies must remain in place", err, plan)
		}
	}
}

func TestTierDefaultDirectoryCompatibility(t *testing.T) {
	root := t.TempDir()
	for _, suffix := range []string{"Originals", "Transit"} {
		current, old := filepath.Join(root, "RollMori-"+suffix), filepath.Join(root, "HomeRoll-"+suffix)
		if got := planner.TierDefaultDir(root, suffix); got != current {
			t.Fatal(got)
		}
		for _, dir := range []string{old, current} {
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			if got := planner.TierDefaultDir(root, suffix); got != old {
				t.Fatal(got)
			}
			if ledger.IsTierOriginalPath(filepath.Join(dir, "ab", "photo.jpg")) != (suffix == "Originals") {
				t.Fatal(dir)
			}
		}
	}
	if ledger.IsTierOriginalPath(filepath.Join(root, "RollMori-Originals-copy", "photo.jpg")) {
		t.Fatal("similar directory was mistaken for managed originals")
	}
}

// Use only a disposable directory on another filesystem, never a real library.
func TestTierSafetyAcrossVolumes(t *testing.T) {
	root := os.Getenv("HOMEROLL_TEST_SECOND_VOLUME")
	if root == "" {
		t.Skip("requires disposable second filesystem")
	}
	peer, err := os.MkdirTemp(root, "tier-safety-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(peer)
	f := newAutoFixture(t, 3)
	if err := os.Mkdir(f.cfg.TargetLocation, 0700); err != nil {
		t.Fatal(err)
	}
	state, err := f.loadTierState()
	if err != nil {
		t.Fatal(err)
	}
	state.Layout.Release[state.Layout.Levels[0][0]] = "after"
	state.Nodes = append(state.Nodes, tierNode{ID: "peer", Kind: "local", Location: peer, CanTarget: true, Online: true})
	state.Layout.Levels[1] = append(state.Layout.Levels[1], "peer")
	cp, err := f.planTierRun(t.Context(), state, "copy")
	if err != nil || len(cp.Items) != 3 || cp.Safety != nil {
		t.Fatal(cp, err)
	}
	for _, item := range cp.Items {
		if err := f.executeTierItem(t.Context(), item); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Remove(cp.Items[1].Targets[1]); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cp.Items[2].Targets[1], []byte("different!"), 0600); err != nil {
		t.Fatal(err)
	}
	b, err := f.planTierRun(t.Context(), state, "release")
	if err != nil || b.ID == "" || len(b.Items) != 1 || b.Items[0].Source != cp.Items[0].Source || b.Safety == nil {
		t.Fatal(b, err)
	}
	want := tierSafetyTotal{1, 10}
	if b.Safety.Verified != want || b.Safety.Unverified != want || b.Safety.Missing != want || b.Safety.PendingCloud.Count != 0 || len(b.Safety.Examples) != 2 {
		t.Fatal(b.Safety)
	}
	for _, item := range cp.Items {
		if hash, err := media.HashFileSHA256(item.Source); err != nil || hash != item.op.SHA256 {
			t.Fatal("preview changed original", err)
		}
	}
}
