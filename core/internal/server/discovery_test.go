package server

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/albums"
	"github.com/zhoushoujianwork/rollmori/core/internal/connector"
	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	"github.com/zhoushoujianwork/rollmori/core/internal/photomodel"
	"github.com/zhoushoujianwork/rollmori/core/internal/updater"
)

// Exercise the real child/pipe protocol without installing models or using
// personal photos. Both portraits contain one shared and one distinct face.
func TestDiscoveryChild(t *testing.T) {
	if os.Getenv("HR_DISCOVERY_TEST_CHILD") != "1" {
		return
	}
	unit := func(dim, i int) []float32 { v := make([]float32, dim); v[i] = 1; return v }
	input := bufio.NewScanner(os.Stdin)
	for input.Scan() {
		var req map[string]string
		if json.Unmarshal(input.Bytes(), &req) != nil {
			os.Exit(2)
		}
		res := photomodel.Embedding{Ready: true}
		switch req["op"] {
		case "image":
			if gate := os.Getenv("HR_DISCOVERY_TEST_GATE"); gate != "" {
				for {
					if _, err := os.Stat(gate); err == nil {
						break
					}
					time.Sleep(10 * time.Millisecond)
				}
			}
			i := 0
			switch filepath.Base(req["path"]) {
			case "b.jpg":
				i = 1
			case "Screenshot_123.png":
				i = 2
			case "bad.jpg":
				res.Error = "decode"
			}
			res.Vector = unit(768, i)
			res.Faces = []albums.Face{
				{Box: [4]float64{0.1, 0.1, 0.2, 0.2}, Vector: unit(128, 0)},
				{Box: [4]float64{0.6, 0.1, 0.2, 0.2}, Vector: unit(128, i+1)},
			}
		case "text":
			switch req["text"] {
			case "海边合影", "a beach on the coast":
				res.Vector = unit(768, 1)
			case "一张照片":
				res.Vector = unit(768, 3)
			case "北极熊":
				res.Vector = unit(768, 4)
			default:
				os.Exit(3)
			}
		}
		if json.NewEncoder(os.Stdout).Encode(res) != nil {
			os.Exit(4)
		}
	}
	os.Exit(0)
}

type discoveryTest struct {
	*testing.T
	dir, index string
	handler    http.Handler
	db         *ledger.DB
}

func setupDiscovery(t *testing.T) *discoveryTest {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("mock helper uses a POSIX launcher")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	helper := filepath.Join(root, "mock-index")
	if err = os.WriteFile(helper, []byte("#!/bin/sh\nexec \"$HR_TEST_EXE\" -test.run '^TestDiscoveryChild$'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOMEROLL_PHOTO_INDEX_HELPER", helper)
	t.Setenv("HR_TEST_EXE", exe)
	t.Setenv("HR_DISCOVERY_TEST_CHILD", "1")
	db, err := ledger.Open(filepath.Join(root, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	dir := t.TempDir()
	for i, name := range []string{"a.jpg", "b.jpg", "Screenshot_123.png", "bad.jpg"} {
		if err = os.WriteFile(filepath.Join(dir, name), []byte{byte(i)}, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := connector.ScanLocalDirectory(db, "local", domain.SourceLocal, dir); err != nil {
		t.Fatal(err)
	}
	path, err := db.DiscoveryPath(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	server := NewWithUpdater(db, nil, updater.NewManager(db, updater.Options{Channel: "beta"}))
	t.Cleanup(func() { _ = server.Close() })
	return &discoveryTest{t, dir, path, server.Handler(), db}
}

func (d *discoveryTest) post(endpoint string, payload any, code int) string {
	d.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		d.Fatal(err)
	}
	req := httptest.NewRequest("POST", "/api/ai/discovery/"+endpoint, strings.NewReader(string(raw)))
	req.RemoteAddr = "127.0.0.1:12345"
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	d.handler.ServeHTTP(w, req)
	data := w.Body.String()
	if w.Code != code || strings.Contains(data, "vector") || strings.Contains(data, d.dir) || strings.Contains(data, "sha256") || w.Header().Get("Cache-Control") != "no-store" {
		d.Fatalf("%s returned %d: %s", endpoint, w.Code, data)
	}
	return data
}

type discoveryReply struct {
	ID                            string `json:"preview_id"`
	People                        []discoveryPerson
	Total, Indexed, Stored, Count int
	Items, Samples                []discoveryPhoto
	Ready, OK                     bool
}

func (d *discoveryTest) call(endpoint string, payload any) discoveryReply {
	d.Helper()
	var result discoveryReply
	if err := json.Unmarshal([]byte(d.post(endpoint, payload, 200)), &result); err != nil {
		d.Fatal(err)
	}
	return result
}
func (d *discoveryTest) confirm(e discoveryEdit) {
	d.Helper()
	p := d.call("edit", e)
	if p.ID == "" || p.Count <= 0 {
		d.Fatal(p)
	}
	req := discoveryConfirmation{ID: p.ID, Confirm: true}
	if !d.call("apply", req).OK {
		d.Fatal("edit not applied")
	}
	d.post("apply", req, 409)
}

func TestDiscoveryLifecycle(t *testing.T) {
	d := setupDiscovery(t)
	empty := struct{}{}
	if s := d.call("status", empty); !s.Ready || s.Stored != 0 || len(s.People) != 0 {
		t.Fatal(s)
	}
	d.post("preview", map[string]string{"path": d.dir}, 400)
	d.post("search", empty, 400)
	p := d.call("preview", empty)
	if p.Total != 4 || len(p.Samples) != 4 {
		t.Fatal(p)
	}
	d.post("build", discoveryConfirmation{ID: p.ID}, 400)
	d.post("build", discoveryConfirmation{ID: "bad", Confirm: true}, 409)
	if _, err := os.Stat(filepath.Dir(d.index)); !os.IsNotExist(err) {
		t.Fatal("preview wrote private data")
	}
	req := discoveryConfirmation{ID: p.ID, Confirm: true}
	stream := d.post("build", req, 200)
	if !strings.Contains(stream, `"stage":"done","total":4,"indexed":3,"skipped":1`) {
		t.Fatal(stream)
	}
	d.post("build", req, 409)
	if n := d.call("preview", empty).Total; n != 1 {
		t.Fatalf("incremental preview %d", n)
	}
	s := d.call("status", empty)
	if s.Stored != 3 || s.Indexed != 3 || len(s.People) != 3 || s.People[0].Count != 2 {
		t.Fatal(s)
	}
	who := s.People[0].ID
	search := map[string]any{"query": "海边合影", "limit": 1}
	if r := d.call("search", map[string]string{"query": "北极熊"}); r.Total != 0 || len(r.Items) != 0 {
		t.Fatal(r)
	}
	if r := d.call("search", search); r.Total != 1 || len(r.Items) != 1 || r.Items[0].Name != "b.jpg" || r.Items[0].FaceID != "" {
		t.Fatal(r)
	}
	search["person_id"] = who
	hits := d.call("search", search)
	if hits.Total != 1 || len(hits.Items) != 1 || hits.Items[0].Name != "b.jpg" || hits.Items[0].FaceID == "" {
		t.Fatal(hits)
	}
	d.post("edit", discoveryEdit{Action: "merge", Person: who, Target: s.People[1].ID}, 409)
	d.post("edit", discoveryEdit{Action: "rename", Person: who, Name: "a\nb"}, 400)
	rename := discoveryEdit{Action: "rename", Person: who, Name: "样本甲"}
	p = d.call("edit", rename)
	d.post("apply", discoveryConfirmation{ID: p.ID}, 400)
	if d.call("status", empty).People[0].Name != "" {
		t.Fatal("preview renamed group")
	}
	d.confirm(rename)
	// Release still opens a named album by ID but cannot apply a scene filter.
	d.handler = New(d.db, nil).Handler()
	d.post("search", search, 403)
	if got := d.call("search", map[string]string{"person_id": who}); got.Total != 2 {
		t.Fatal(got)
	}
	if d.call("status", empty).People[0].Name != "样本甲" {
		t.Fatal("lost name")
	}
	d.confirm(discoveryEdit{Action: "split", Person: who, Face: hits.Items[0].FaceID})
	people := d.call("status", empty).People
	if len(people) != 4 || people[0].Count != 1 {
		t.Fatal(people)
	}
	for _, person := range people {
		if person.AssetID != hits.Items[0].AssetID {
			continue
		}
		matches := d.call("search", map[string]string{"person_id": person.ID})
		if matches.Items[0].FaceID == hits.Items[0].FaceID {
			d.confirm(discoveryEdit{Action: "merge", Person: person.ID, Target: who})
		}
	}
	if d.call("status", empty).People[0].Count != 2 {
		t.Fatal("missing manual merge")
	}
	t.Setenv("HOMEROLL_PHOTO_INDEX_HELPER", filepath.Join(d.dir, "missing"))
	if d.call("search", map[string]string{"person_id": who}).Total != 2 {
		t.Fatal("offline browsing unavailable")
	}
	d.handler = NewWithUpdater(d.db, nil, updater.NewManager(d.db, updater.Options{Channel: "dev"})).Handler()
	d.post("search", search, 503)
	if err := os.Rename(d.dir, filepath.Join(filepath.Dir(d.dir), "offline")); err != nil {
		t.Fatal(err)
	}
	if s := d.call("status", empty); s.Ready || s.Indexed != 0 || s.Stored != 3 || len(s.People) != 0 {
		t.Fatal(s)
	}
	d.confirm(discoveryEdit{Action: "clear"})
	if d.call("status", empty).Stored != 0 {
		t.Fatal("clear failed")
	}
}

func TestDiscoveryStaleAndCancelled(t *testing.T) {
	d := setupDiscovery(t)
	p := d.call("preview", map[string]int{"limit": 1})
	if len(p.Samples) != 1 {
		t.Fatal(p)
	}
	if err := os.WriteFile(filepath.Join(d.dir, p.Samples[0].Name), []byte{99}, 0600); err != nil {
		t.Fatal(err)
	}
	stream := d.post("build", discoveryConfirmation{ID: p.ID, Confirm: true}, 200)
	if !strings.Contains(stream, `"stage":"done","total":1,"indexed":0,"skipped":1`) {
		t.Fatal(stream)
	}
	req := httptest.NewRequest("POST", "/api/ai/discovery/status", strings.NewReader("{}"))
	req.RemoteAddr = "[::1]:12345"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "https://example.org")
	w := httptest.NewRecorder()
	d.handler.ServeHTTP(w, req)
	if w.Code != 403 {
		t.Fatal("cross-origin access")
	}
	req.Header.Del("Origin")
	req.RemoteAddr = "192.0.2.1:12345"
	w = httptest.NewRecorder()
	d.handler.ServeHTTP(w, req)
	if w.Code != 403 {
		t.Fatal("non-local access")
	}
	ctx, cancel := context.WithCancel(context.Background())
	m, err := photomodel.Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	defer m.Close()
	if _, err := m.Infer("text", "海边合影"); err == nil {
		t.Fatal("cancelled request returned an embedding")
	}
}
