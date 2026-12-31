package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
)

func TestSourceHealthHTTP(t *testing.T) {
	db, err := ledger.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	srv := NewDesktopServer(db, nil, nil)
	defer srv.Close()
	get := func() map[string]string {
		t.Helper()
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/sources/health", nil))
		if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" || strings.Contains(w.Body.String(), "private") {
			t.Fatal(w.Code, w.Body.String())
		}
		var reply struct {
			Sources []map[string]any `json:"sources"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil || reply.Sources == nil {
			t.Fatal(w.Body.String(), err)
		}
		states := map[string]string{}
		for _, r := range reply.Sources {
			if len(r) != 4 || r["archived_assets"] != float64(0) || r["archived_bytes"] != float64(0) {
				t.Fatal(r)
			}
			states[r["source_id"].(string)] = r["state"].(string)
		}
		return states
	}
	if len(get()) != 0 {
		t.Fatal("non-empty ledger")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "private")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "photo.jpg"), []byte("unindexed"), 0600); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{}
	add := func(kind domain.SourceKind, path, state string) string {
		t.Helper()
		src, err := db.UpsertSource("private", kind, path, 60)
		if err != nil {
			t.Fatal(err)
		}
		want[src.ID] = state
		return src.ID
	}
	local := add(domain.SourceLocal, path, "online")
	add(domain.SourceGooglePhotos, dir, "online")
	add(domain.SourceYiKeImport, dir, "online")
	add(domain.SourceGooglePhotos, "google-photos://private", "managed")
	add(domain.SourceS3OSS, "s3://private/bucket", "managed")
	add(domain.SourceApplePhotos, path, "managed")
	add(domain.SourceLocal, "relative", "unknown")
	check := func() {
		t.Helper()
		got := get()
		if len(got) != len(want) {
			t.Fatal(got)
		}
		for id, state := range want {
			if got[id] != state {
				t.Fatalf("expected %s for %s, got %v", state, id, got)
			}
		}
	}
	check()
	if err := os.Rename(path, path+".offline"); err != nil {
		t.Fatal(err)
	}
	want[local] = "offline"
	check()
	if err := os.Rename(path+".offline", path); err != nil {
		t.Fatal(err)
	}
	want[local] = "online"
	check()
	src, err := db.GetSourceByID(local)
	if err != nil || src.LastScanAt != nil {
		t.Fatal(src.LastScanAt, err)
	}
	if rows, err := db.ListAssets(1); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/api/sources/health", nil)
	r.Header.Set("Origin", "https://example.invalid")
	srv.Handler().ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatal(w.Code)
	}
}

func TestSourceHealthBlockedProbe(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	var calls atomic.Int32
	p := sourceProbes{slots: make(chan struct{}, 2), check: func(path string) string {
		if filepath.Base(path) == "blocked" {
			calls.Add(1)
			<-release
		}
		return "online"
	}}
	root := t.TempDir()
	rows := []ledger.SourceHealthEntry{
		{Kind: domain.SourceLocal, Location: filepath.Join(root, "blocked")},
		{Kind: domain.SourceLocal, Location: root},
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	got := p.inspect(ctx, rows)
	if got[0].State != "unknown" || got[1].State != "online" {
		t.Fatal(got)
	}
	for range 5 {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		got = p.inspect(ctx, rows)
		cancel()
		if got[0].State != "unknown" || got[1].State != "online" || calls.Load() != 1 {
			t.Fatal(got, calls.Load())
		}
	}
}

func TestSourceHealthDenied(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0); err != nil {
		t.Skip(err)
	}
	defer os.Chmod(dir, 0700)
	if f, err := os.Open(dir); err == nil {
		f.Close()
		t.Skip("test user can access mode 000")
	}
	if got := probeDirectory(dir); got != "denied" {
		t.Fatal(got)
	}
}
