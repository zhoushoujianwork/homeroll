package server

import (
	"context"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	"github.com/zhoushoujianwork/rollmori/core/internal/planner"
)

type existingPreview struct {
	planner.ExistingPlan
	ID string `json:"preview_id"`
}

const existingRoute = "archive/existing"

func existingFixture(t *testing.T) (*autoFixture, string, string) {
	t.Helper()
	f := newAutoFixture(t, 2)
	sources, err := f.db.SourceArchiveCoverage(t.Context())
	if err != nil || len(sources) != 1 {
		t.Fatalf("%v %v", sources, err)
	}
	return f, sources[0].SourceID, t.TempDir()
}
func writeExisting(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}
func TestExistingEvidence(t *testing.T) {
	f, id, root := existingFixture(t)
	body := autoBody{"source_id": id, "root": root}
	for _, name := range []string{"album.photoslibrary/original.jpg", "Trash/old.jpg", ".HomeRoll-Trash/old.jpg"} {
		writeExisting(t, filepath.Join(root, name), "original 0")
	}
	if err := os.Link(f.photo(0), filepath.Join(root, "alias.jpg")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(f.photo(1), filepath.Join(root, "link.jpg")); err != nil {
		t.Fatal(err)
	}
	writeExisting(t, filepath.Join(root, "photo_1.jpg"), "different!")
	var p existingPreview
	f.call(existingRoute+"/preview", body, 200, &p)
	if p.ID != "" || p.Checked != 2 || p.Unmatched != 2 || p.Items == nil || len(p.Items) != 0 {
		t.Fatal(p)
	}
	for _, name := range []string{"copy.jpg", "nested/new.jpg"} {
		writeExisting(t, filepath.Join(root, name), "original 0")
	}
	preview := func() string {
		var p existingPreview
		f.call(existingRoute+"/preview", body, 200, &p)
		if p.ID == "" || p.Unmatched != 1 || p.Checked != 2 || len(p.Items) != 1 || p.Items[0].SourcePath != f.photo(0) || p.Items[0].BackupPath != filepath.Join(root, "copy.jpg") {
			t.Fatal(p)
		}
		return p.ID
	}
	first, next := preview(), preview()
	apply := func(token string, confirm bool, code int) ledger.EvidenceResult {
		var res ledger.EvidenceResult
		f.call(existingRoute+"/apply", autoBody{"preview_id": token, "confirm": confirm}, code, &res)
		return res
	}
	apply(first, true, 409)
	apply(next, false, 400)
	if res := apply(next, true, 200); res.Registered != 1 || res.Bytes != 10 {
		t.Fatal(res)
	}
	apply(next, true, 409)
	if res := apply(preview(), true, 200); res.Registered != 0 || res.Bytes != 0 {
		t.Fatal(res)
	}
	f.restart()
	var history existingPreview
	f.call(existingRoute+"?source_id="+id, nil, 200, &history)
	if len(history.Items) != 1 || history.Items[0].VerifiedAt == "" {
		t.Fatal(history)
	}
	sources, err := f.db.SourceArchiveCoverage(t.Context())
	if err != nil || sources[0].Coverage.Missing.Count != 2 {
		t.Fatalf("%v %v", sources, err)
	}
}

func TestExistingChanges(t *testing.T) {
	for _, change := range []string{"source", "backup", "root", "ledger"} {
		t.Run(change, func(t *testing.T) {
			f, id, root := existingFixture(t)
			writeExisting(t, filepath.Join(root, "a"), "original 0")
			path := filepath.Join(root, "b")
			writeExisting(t, path, "original 1")
			var p existingPreview
			f.call(existingRoute+"/preview", autoBody{"source_id": id, "root": root}, 200, &p)
			if len(p.Items) != 2 {
				t.Fatal(p)
			}
			switch change {
			case "source":
				writeExisting(t, f.photo(1), "original 9")
			case "backup":
				st, err := os.Stat(path)
				if err != nil {
					t.Fatal(err)
				}
				writeExisting(t, path, "original 9")
				if err := os.Chtimes(path, st.ModTime(), st.ModTime()); err != nil {
					t.Fatal(err)
				}
			case "root":
				if err := os.Rename(root, root+".old"); err != nil {
					t.Fatal(err)
				}
				writeExisting(t, path, "original 1")
			case "ledger":
				f.call("archive/config", autoBody{"target_kind": "local", "target_location": t.TempDir(), "burst_mode": "all", "screenshot_mode": "original"}, 200, nil)
			}
			f.call(existingRoute+"/apply", autoBody{"preview_id": p.ID, "confirm": true}, 409, nil)
			items, err := f.db.ExistingBackups(t.Context(), id)
			if err != nil || len(items) != 0 {
				t.Fatalf("%v %v", items, err)
			}
		})
	}
}
func TestExistingScope(t *testing.T) {
	f, id, root := existingFixture(t)
	for _, bad := range []string{f.source, filepath.Dir(f.source), "relative"} {
		f.call(existingRoute+"/preview", autoBody{"source_id": id, "root": bad}, 400, nil)
	}
	r := httptest.NewRequest("GET", "/api/"+existingRoute+"?source_id="+id, nil)
	w := httptest.NewRecorder()
	f.Handler().ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal(w.Code)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := planner.PreviewExisting(ctx, f.db, id, root, false); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := os.Truncate(f.photo(0), 50_000_001); err != nil {
		t.Fatal(err)
	}
	f.scan()
	for _, large := range []bool{false, true} {
		var p existingPreview
		f.call(existingRoute+"/preview", autoBody{"source_id": id, "root": root, "include_large": large}, 200, &p)
		if p.Deferred+p.Checked != 2 || (p.Deferred == 1) == large {
			t.Fatal(p)
		}
	}
}

func TestExistingEvidenceRollback(t *testing.T) {
	f, id, root := existingFixture(t)
	writeExisting(t, filepath.Join(root, "a"), "original 0")
	writeExisting(t, filepath.Join(root, "b"), "original 1")
	plan, err := planner.PreviewExisting(t.Context(), f.db, id, root, false)
	if err != nil || len(plan.Items) != 2 {
		t.Fatalf("%v %v", plan, err)
	}
	// Simulate a retired second replica after the first INSERT has succeeded.
	plan.Items[1].ReplicaID = "no-longer-current"
	res, err := plan.Apply(t.Context(), f.db, true)
	if !errors.Is(err, ledger.ErrExistingChanged) || res.Registered != 0 {
		t.Fatalf("%+v %v", res, err)
	}
	items, err := f.db.ExistingBackups(t.Context(), id)
	if err != nil || len(items) != 0 {
		t.Fatalf("%v %v", items, err)
	}
}
