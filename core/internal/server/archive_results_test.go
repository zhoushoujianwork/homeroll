package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	hruntime "github.com/zhoushoujianwork/rollmori/core/internal/runtime"
)

func TestTierArchiveResults(t *testing.T) {
	t.Setenv("HOMEROLL_MOBILE_ADDR", "off")
	tmp := t.TempDir()
	db, err := ledger.Open(filepath.Join(tmp, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var ids, roots []string
	for _, name := range []string{"input", "a", "b"} {
		p := filepath.Join(tmp, name)
		if name != "b" {
			if err = os.Mkdir(p, 0700); err != nil {
				t.Fatal(err)
			}
		}
		src, e := db.UpsertSource(name, domain.SourceLocal, p, 1)
		if e != nil {
			t.Fatal(e)
		}
		ids = append(ids, src.ID)
		roots = append(roots, p)
	}
	srv := New(db, hruntime.NewHub())
	defer srv.Close()
	get := func(query string, status int) archiveResults {
		t.Helper()
		req := httptest.NewRequest("GET", "/api/archive/results"+query, nil)
		if status != 403 {
			req.RemoteAddr = "127.0.0.1:1234"
		}
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("status %d: %s", w.Code, w.Body.String())
		}
		var got archiveResults
		if status == 200 {
			if e := json.Unmarshal(w.Body.Bytes(), &got); e != nil {
				t.Fatal(e)
			}
			if got.Items == nil || got.History == nil || got.Disks == nil || w.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("invalid response %s", w.Body.String())
			}
		}
		return got
	}
	get("", 403)
	for _, query := range []string{"?offset=-1", "?limit=101", "?offset=abc", "?limit=0"} {
		get(query, 400)
	}
	if got := get("", 200); got.Total != 0 || len(got.Disks) != 0 {
		t.Fatal(got)
	}
	st, err := srv.loadTierState()
	if err != nil {
		t.Fatal(err)
	}
	val, err := json.Marshal(savedTiers{Inventory: tierInventory(st.Nodes), Layout: tierLayout{Levels: [][]string{ids[:1], ids[1:]}, Release: map[string]string{}}})
	if err != nil {
		t.Fatal(err)
	}
	if err = db.SetSetting(tierSetting, string(val)); err != nil {
		t.Fatal(err)
	}
	ingest := func(name, letter string) domain.ArchivedRecord {
		sha := strings.Repeat(letter, 64)
		aid, rid, _, err := db.UpsertAssetReplica(ledger.IngestItem{SourceID: ids[0], URI: filepath.Join(roots[0], name), OriginalName: name, SHA256: sha, SizeBytes: 8, MediaType: domain.MediaPhoto, DateSource: domain.DateSourceMTime, Category: domain.CategoryFamily})
		if err != nil {
			t.Fatal(err)
		}
		return domain.ArchivedRecord{AssetID: aid, ReplicaID: rid, PrimarySHA256: sha, TargetKind: domain.SourceLocal, DestRelPath: filepath.Join("HomeRoll-Originals", sha[:2], sha+".jpg"), SourceBytes: 8, WrittenBytes: 8}
	}
	first := ingest("sun.jpg", "a")
	ingest("duplicate.jpg", "a")
	other := ingest("sky.jpg", "b")
	ingest("frame123.jpg", "c")
	now := time.Date(2026, 12, 30, 0, 5, 0, 0, time.Local)
	archive := func(r domain.ArchivedRecord, idx int, stamp time.Time, escape bool) {
		r.ArchivedAt = stamp
		r.TargetLocation = roots[idx]
		r.DestAbsPath = filepath.Join(r.TargetLocation, r.DestRelPath)
		if escape {
			r.DestAbsPath = filepath.Join(tmp, "private.jpg")
		}
		if err := db.UpsertArchivedRecord(r); err != nil {
			t.Fatal(err)
		}
	}
	archive(first, 1, now, false)
	second := first
	second.DestRelPath = strings.Replace(first.DestRelPath, "HomeRoll-", "RollMori-", 1)
	archive(second, 2, now.Add(-time.Hour), false)
	archive(other, 0, now, false)
	archive(other, 1, now, true)
	other.Compressed = true
	archive(other, 2, now, false)
	got := get("?offset=0&limit=1", 200)
	if got.Total != 2 || got.Bytes != 16 || got.Eligible != 2 || got.Covered != 1 || !got.HasMore || len(got.Items) != 1 || got.Items[0].RecordID == "" || got.Items[0].Name != "sun.jpg" || got.Items[0].LocalReplicaID != first.ReplicaID || got.Items[0].Path != filepath.Join(roots[1], first.DestRelPath) {
		t.Fatalf("wrong page %+v", got)
	}
	if len(got.History) != 2 || got.History[0].Day != "2026-12-30" || got.History[1].Day != "2026-12-29" || got.History[0].Bytes != 8 {
		t.Fatal(got.History)
	}
	if len(got.Disks) != 2 || !got.Disks[0].Online || got.Disks[0].Count != 1 || got.Disks[1].Online || got.Disks[1].Bytes != 8 {
		t.Fatal(got.Disks)
	}
	got = get("?offset=1&limit=1", 200)
	if got.HasMore || len(got.Items) != 1 || got.Items[0].Path != filepath.Join(roots[2], second.DestRelPath) {
		t.Fatal(got)
	}
	got = get("?offset=100", 200)
	if got.HasMore || len(got.Items) != 0 || got.Total != 2 {
		t.Fatal(got)
	}
}

// The source does not exist. Only the registered final copy can supply pixels.
func TestArchiveResultThumb(t *testing.T) {
	t.Setenv("HOMEROLL_MOBILE_ADDR", "off")
	dir := t.TempDir()
	db, err := ledger.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	root := filepath.Join(dir, "dest")
	if err = os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	src, err := db.UpsertSource("in", domain.SourceLocal, dir, 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.SaveArchiveConfig(domain.ArchiveConfig{Configured: true, TargetKind: domain.SourceLocal, TargetLocation: root}); err != nil {
		t.Fatal(err)
	}
	var data bytes.Buffer
	if err = png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 32, 32))); err != nil {
		t.Fatal(err)
	}
	sha := fmt.Sprintf("%x", sha256.Sum256(data.Bytes()))
	n := int64(data.Len())
	aid, rid, _, err := db.UpsertAssetReplica(ledger.IngestItem{SourceID: src.ID, URI: filepath.Join(dir, "absent.png"), OriginalName: "absent.png", SHA256: sha, SizeBytes: n, MediaType: domain.MediaPhoto, DateSource: domain.DateSourceMTime, Category: domain.CategoryFamily})
	if err != nil {
		t.Fatal(err)
	}
	rel := filepath.Join("HomeRoll-Originals", sha[:2], sha+".png")
	path := filepath.Join(root, rel)
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, data.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	if err = db.UpsertArchivedRecord(domain.ArchivedRecord{ID: "sample", AssetID: aid, ReplicaID: rid, PrimarySHA256: sha, TargetKind: domain.SourceLocal, TargetLocation: root, DestRelPath: rel, DestAbsPath: path, SourceBytes: n, WrittenBytes: n}); err != nil {
		t.Fatal(err)
	}
	srv := New(db, hruntime.NewHub())
	defer srv.Close()
	check := func(id string, status int) {
		t.Helper()
		r := httptest.NewRequest("GET", "/api/archive/results/thumb?record_id="+id, nil)
		if status != 403 {
			r.RemoteAddr = "127.0.0.1:1234"
		}
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("got %d want %d", w.Code, status)
		}
		if status == 200 {
			if _, err := jpeg.Decode(w.Body); err != nil {
				t.Fatal(err)
			}
		}
	}
	check("sample", 403)
	check("unknown", 404)
	check("sample", 200)
	if err = os.Rename(path, filepath.Join(dir, "moved.png")); err != nil {
		t.Fatal(err)
	}
	check("sample", 404)
	if os.Symlink(filepath.Join(dir, "moved.png"), path) == nil {
		check("sample", 404)
	}
}
