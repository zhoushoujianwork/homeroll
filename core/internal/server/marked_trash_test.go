package server

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
)

const markedPreview = "cleanup/marked-trash/preview"
const markedApply = "cleanup/marked-trash/apply"

func setupMarkedTrash(t *testing.T) (*autoFixture, string, string) {
	t.Helper()
	f := newAutoFixture(t, 1)
	assets, err := f.db.ListAssets(100)
	if err != nil || len(assets) != 1 {
		t.Fatal(err)
	}
	r, err := f.db.GetReplicaByID(assets[0].CanonicalReplicaID)
	if err != nil {
		t.Fatal(err)
	}
	_, id, _, err := f.db.UpsertAssetReplica(ledger.IngestItem{SourceID: r.SourceID, URI: r.URI + ".old", OriginalName: "old.jpg", SHA256: r.SHA256, SizeBytes: r.SizeBytes, MediaType: domain.MediaPhoto})
	if err != nil {
		t.Fatal(err)
	}
	old, err := f.db.GetReplicaByID(id)
	if err != nil {
		t.Fatal(err)
	}
	log, err := f.db.MarkReplicaTrashed(old, filepath.Join(f.source, ".trash"), "test")
	if err != nil {
		t.Fatal(err)
	}
	root := f.cfg.TargetLocation
	path := filepath.Join(root, "photo.jpg")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("original 0"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := f.db.UpsertArchivedRecord(domain.ArchivedRecord{AssetID: r.AssetID, ReplicaID: r.ID, PrimarySHA256: r.SHA256, TargetLocation: root, DestAbsPath: path, DestRelPath: "photo.jpg", SourceBytes: r.SizeBytes, WrittenBytes: r.SizeBytes}); err != nil {
		t.Fatal(err)
	}
	f.call(markedPreview, autoBody{"log_id": log.ID, "restore": false}, 409, nil)
	if err := f.db.SetDeletionScope(log.ID, "local_archive"); err != nil {
		t.Fatal(err)
	}
	return f, log.ID, path
}

func TestMarkedTrashRoundTrip(t *testing.T) {
	f, id, path := setupMarkedTrash(t)
	var p autoBody
	preview := func(restore bool) autoBody {
		f.call(markedPreview, autoBody{"log_id": id, "restore": restore}, 200, &p)
		if len(p) != 3 || p["path"] != path || p["bytes"] != float64(10) {
			t.Fatal(p)
		}
		return autoBody{"preview_id": p["preview_id"], "confirm": true}
	}
	check := func(trashed bool, state string, n int) {
		var logs struct {
			Logs []ledger.CleanupLog `json:"logs"`
		}
		f.call("cleanup/logs", nil, 200, &logs)
		if len(logs.Logs) != 1 || logs.Logs[0].ArchiveTrashed != trashed || logs.Logs[0].LocalState != state {
			t.Fatal(logs)
		}
		cfg, err := f.db.GetArchiveConfig()
		if err != nil || cfg.LocalArchivedCount != n {
			t.Fatal(err, cfg)
		}
		if b, err := os.ReadFile(f.photo(0)); err != nil || string(b) != "original 0" {
			t.Fatal("master changed")
		}
	}
	check(false, "pending", 1)
	var mark deletionPreview
	f.call("cleanup/mark/preview", autoBody{"log_id": id, "scope": "replica"}, 200, &mark)
	req := preview(false)
	f.call(markedApply, autoBody{"preview_id": req["preview_id"]}, 400, nil)
	var moved ledger.CleanupLog
	f.call(markedApply, req, 200, &moved)
	if !moved.ArchiveTrashed || moved.LocalState != "absent" {
		t.Fatal(moved)
	}
	f.call(markedApply, req, 409, nil)
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	check(true, "absent", 0)
	f.call("cleanup/restore", autoBody{"log_id": id}, 409, nil)
	f.call("cleanup/mark/preview", autoBody{"log_id": id, "scope": "replica"}, 409, nil)
	f.call("cleanup/mark/apply", autoBody{"preview_id": mark.ID, "confirm": true}, 409, nil)
	req = preview(true)
	if err := os.WriteFile(path, []byte("new photo"), 0600); err != nil {
		t.Fatal(err)
	}
	f.call(markedApply, req, 409, nil)
	check(true, "pending", 0)
	if b, err := os.ReadFile(path); err != nil || string(b) != "new photo" {
		t.Fatal("overwrite")
	}
	if err := os.Rename(path, path+".new"); err != nil {
		t.Fatal(err)
	}
	f.call(markedApply, preview(true), 200, nil)
	check(false, "pending", 1)
	if b, err := os.ReadFile(path); err != nil || string(b) != "original 0" {
		t.Fatal("archive lost")
	}
	f.call(markedPreview, autoBody{"log_id": id, "restore": true}, 409, nil)
}
func TestMarkedTrashRevalidation(t *testing.T) {
	f, id, path := setupMarkedTrash(t)
	for _, endpoint := range []string{markedPreview, markedApply} {
		w := httptest.NewRecorder()
		f.Handler().ServeHTTP(w, httptest.NewRequest("POST", "/api/"+endpoint, nil))
		if w.Code != 403 {
			t.Fatal(w.Code)
		}
	}
	req := autoBody{"log_id": id, "restore": false}
	var p autoBody
	for _, file := range []string{f.photo(0), path} {
		f.call(markedPreview, req, 200, &p)
		if err := os.WriteFile(file, []byte("original 1"), 0600); err != nil {
			t.Fatal(err)
		}
		f.call(markedApply, autoBody{"preview_id": p["preview_id"], "confirm": true}, 409, nil)
		if b, err := os.ReadFile(file); err != nil || string(b) != "original 1" {
			t.Fatal("modified file moved")
		}
		if err := os.WriteFile(file, []byte("original 0"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Rename(f.photo(0), f.photo(0)+".offline"); err != nil {
		t.Fatal(err)
	}
	f.call(markedPreview, req, 409, nil)
	if err := os.Rename(f.photo(0)+".offline", f.photo(0)); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(f.cfg.TargetLocation, ".HomeRoll-Trash")); err != nil {
		t.Skip(err)
	}
	f.call(markedPreview, req, 409, nil)
}

func TestMarkedTrashInterruptedUndo(t *testing.T) {
	f, id, path := setupMarkedTrash(t)
	var p autoBody
	apply := func(restore bool, want int) {
		f.call(markedPreview, autoBody{"log_id": id, "restore": restore}, 200, &p)
		f.call(markedApply, autoBody{"preview_id": p["preview_id"], "confirm": true}, want, nil)
	}
	apply(false, 200)
	ticket, ok, err := f.db.ArchiveTrash(id)
	if err != nil || !ok {
		t.Fatal(err)
	}
	if err := os.Rename(ticket.TrashPath, path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("original 1"), 0600); err != nil {
		t.Fatal(err)
	}
	apply(true, 409)
	if err := os.WriteFile(path, []byte("original 0"), 0600); err != nil {
		t.Fatal(err)
	}
	apply(true, 200)
	if cfg, err := f.db.GetArchiveConfig(); err != nil || cfg.LocalArchivedCount != 1 {
		t.Fatal(err, cfg)
	}
}
