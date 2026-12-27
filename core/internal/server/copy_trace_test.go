package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
	"github.com/zhoushoujianwork/homeroll/core/internal/media"
	"github.com/zhoushoujianwork/homeroll/core/internal/server"
)

func TestAssetCopyTraceVerifiesOnlyMatchingLocations(t *testing.T) {
	dir := t.TempDir()
	db, err := ledger.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	src, err := db.UpsertSource("first", domain.SourceLocal, dir, 80)
	if err != nil {
		t.Fatal(err)
	}
	file := func(name, data string) string {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	first := file("one.jpg", "original")
	sha, err := media.HashFileSHA256(first)
	if err != nil {
		t.Fatal(err)
	}
	put := func(uri, digest string) string {
		t.Helper()
		id, _, _, err := db.UpsertAssetReplica(ledger.IngestItem{SourceID: src.ID, URI: uri,
			OriginalName: filepath.Base(uri), SizeBytes: 8, MediaType: domain.MediaPhoto, SHA256: digest, PerceptualHash: "5522552255225522"})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	id := put(first, sha)
	put(file("two.jpg", "modified"), sha)
	put(filepath.Join(dir, "missing.jpg"), sha)
	put("apple-photos://id", sha)
	put(file("different.jpg", "unrelated"), "different")
	for name, compressed := range map[string]bool{"full.jpg": false, "compressed.jpg": true, "wrong.jpg": false} {
		path := file(name, "original")
		if name == "wrong.jpg" {
			file(name, "replaced")
		}
		err := db.UpsertArchivedRecord(domain.ArchivedRecord{AssetID: id, PrimarySHA256: sha,
			TargetLocation: path, DestAbsPath: path, WrittenBytes: 8, Compressed: compressed})
		if err != nil {
			t.Fatal(err)
		}
	}
	handler := server.New(db, nil).Handler()
	get := func(key string, origin string, code int) ledger.CopyTrace {
		t.Helper()
		req := httptest.NewRequest("GET", "/api/assets/"+key+"/copies", nil)
		req.Header.Set("Origin", origin)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != code || rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%d %s", rec.Code, rec.Body.String())
		}
		var out ledger.CopyTrace
		if code == http.StatusOK {
			if strings.Contains(rec.Body.String(), sha) {
				t.Fatal("leaked internal digest")
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
				t.Fatal(err)
			}
		}
		return out
	}
	get("missing", "", 404)
	get(id, "https://other.invalid", 403)
	out := get(id, "tauri://localhost", 200)
	if out.AssetID != id || len(out.Copies) != 4 || len(out.Archives) != 3 {
		t.Fatalf("%+v", out)
	}
	for _, c := range out.Copies {
		want := map[string]string{"one.jpg": "verified", "two.jpg": "changed", "missing.jpg": "unavailable", "id": "unverified"}[c.OriginalName]
		if c.SourceName != "first" || c.Status != want {
			t.Fatalf("wrong copy %+v", c)
		}
	}
	for _, a := range out.Archives {
		want := map[string]string{"full.jpg": "verified", "compressed.jpg": "unverified", "wrong.jpg": "changed"}[filepath.Base(a.URI)]
		if a.Status != want {
			t.Fatalf("wrong archive %+v", a)
		}
	}
	file("one.jpg", "replaced")
	for _, c := range get(id, "", 200).Copies {
		if c.URI == first && c.Status != "changed" {
			t.Fatal("stale verification")
		}
	}
}
