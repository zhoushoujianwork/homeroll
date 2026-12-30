package server

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
)

const restoreEndpoint = "cleanup/restore"

func restoreFixture(t *testing.T) (*autoFixture, ledger.CleanupLog) {
	t.Helper()
	f := newAutoFixture(t, 1)
	a, err := f.db.ListAssets(1)
	if err != nil || len(a) != 1 {
		t.Fatal(err)
	}
	rep, err := f.db.GetReplicaByID(a[0].CanonicalReplicaID)
	if err != nil {
		t.Fatal(err)
	}
	trash := filepath.Join(filepath.Dir(f.source), "Trash.jpg")
	if err := os.Rename(rep.URI, trash); err != nil {
		t.Fatal(err)
	}
	e, err := f.db.MarkReplicaTrashed(rep, trash, "test")
	if err != nil {
		t.Fatal(err)
	}
	return f, e
}

func (f *autoFixture) previewRestore(id, blocked string) autoBody {
	f.t.Helper()
	var p restorePreview
	f.call(restoreEndpoint+"/preview", autoBody{"log_id": id}, 200, &p)
	if p.Blocked != blocked || (p.ID == "") != (blocked != "") || p.Log.ID != id || p.Log.TrashedURI == "" {
		f.t.Fatal(p)
	}
	return autoBody{"log_id": id, "preview_id": p.ID, "confirm": true}
}

func TestRestoreReview(t *testing.T) {
	f, e := restoreFixture(t)
	for _, path := range []string{restoreEndpoint, restoreEndpoint + "/preview"} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "/api/"+path, nil)
		r.RemoteAddr = "192.0.2.1:5555"
		r.Header.Set("Content-Type", "application/json")
		f.Handler().ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatal(w.Code)
		}
	}
	req := f.previewRestore(e.ID, "")
	f.call(restoreEndpoint, autoBody{"log_id": e.ID}, 400, nil)
	f.call(restoreEndpoint, autoBody{"log_id": e.ID, "preview_id": req["preview_id"], "confirm": false}, 400, nil)
	f.call(restoreEndpoint, autoBody{"log_id": "other", "preview_id": req["preview_id"], "confirm": true}, 409, nil)
	expired := *f.restorePreview.Load()
	expired.expires = time.Now().Add(-time.Second)
	f.restorePreview.Store(&expired)
	f.call(restoreEndpoint, req, 409, nil)
	req = f.previewRestore(e.ID, "")
	if _, err := os.Lstat(e.OriginalURI); !os.IsNotExist(err) {
		t.Fatal("preview or unconfirmed request wrote a file")
	}
	if e2, err := f.db.GetCleanupLogByID(e.ID); err != nil || e2.Status != "trashed" {
		t.Fatal(e2, err)
	}
	var got ledger.CleanupLog
	f.call(restoreEndpoint, req, 200, &got)
	if got.ID != e.ID || got.Status != "restored" {
		t.Fatal(got)
	}
	f.call(restoreEndpoint, req, 409, nil)
	f.previewRestore(e.ID, "restored")
	b, err := os.ReadFile(e.OriginalURI)
	if err != nil || string(b) != "original 0" {
		t.Fatal("wrong restored bytes", err)
	}
	if _, err = os.Lstat(e.TrashedURI); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

func TestRestoreRefusesChanges(t *testing.T) {
	for _, reason := range []string{"occupied", "changed", "missing", "unsafe", "symlink-parent", "replaced", "mark"} {
		t.Run(reason, func(t *testing.T) {
			f, e := restoreFixture(t)
			req := f.previewRestore(e.ID, "")
			var err error
			blocked := reason
			switch reason {
			case "occupied":
				err = os.WriteFile(e.OriginalURI, []byte("new"), 0600)
			case "changed":
				err = os.WriteFile(e.TrashedURI, []byte("original 1"), 0600)
			case "missing":
				err = os.Rename(e.TrashedURI, e.TrashedURI+".away")
			case "unsafe":
				if err = os.Rename(e.TrashedURI, e.TrashedURI+".away"); err == nil {
					err = os.Symlink(e.TrashedURI+".away", e.TrashedURI)
				}
			case "symlink-parent":
				blocked = "unsafe"
				if err = os.Rename(f.source, f.source+".away"); err == nil {
					err = os.Symlink(f.source+".away", f.source)
				}
			case "replaced":
				blocked = ""
				if err = os.Rename(e.TrashedURI, e.TrashedURI+".away"); err == nil {
					err = os.WriteFile(e.TrashedURI, []byte("original 0"), 0600)
				}
			case "mark":
				blocked = ""
				err = f.db.SetDeletionScope(e.ID, "local_archive")
			}
			if err != nil {
				t.Fatal(err)
			}
			f.call(restoreEndpoint, req, 409, nil)
			if f.restorePreview.Load() != nil {
				t.Fatal("failed attempt retained authorization")
			}
			f.previewRestore(e.ID, blocked)
			if reason == "occupied" {
				if b, err := os.ReadFile(e.OriginalURI); err != nil || string(b) != "new" {
					t.Fatal("existing file overwritten")
				}
			} else if _, err := os.Lstat(e.OriginalURI); !os.IsNotExist(err) {
				t.Fatal(err)
			}
			if e2, err := f.db.GetCleanupLogByID(e.ID); err != nil || e2.Status != "trashed" {
				t.Fatal(e2, err)
			}
		})
	}
}

func TestRestoreWaitsForMarkedArchive(t *testing.T) {
	f, id, _ := setupMarkedTrash(t)
	var p autoBody
	f.call(markedPreview, autoBody{"log_id": id, "restore": false}, 200, &p)
	f.call(markedApply, autoBody{"preview_id": p["preview_id"], "confirm": true}, 200, nil)
	f.previewRestore(id, "archive_trashed")
}
