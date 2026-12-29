package server

import (
	"encoding/json"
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
	archive(first, 2, now.Add(-time.Hour), false)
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
	if got.HasMore || len(got.Items) != 1 || got.Items[0].Path != filepath.Join(roots[2], first.DestRelPath) {
		t.Fatal(got)
	}
	got = get("?offset=100", 200)
	if got.HasMore || len(got.Items) != 0 || got.Total != 2 {
		t.Fatal(got)
	}
}
