package server

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	"github.com/zhoushoujianwork/rollmori/core/internal/planner"
)

const batchesPath = "cleanup/batches"

func (f *autoFixture) batches() []ledger.CleanupBatch {
	f.t.Helper()
	var data struct {
		Batches []ledger.CleanupBatch `json:"batches"`
	}
	f.call(batchesPath, nil, 200, &data)
	if data.Batches == nil {
		f.t.Fatal("null batches")
	}
	return data.Batches
}

func (f *autoFixture) batchRequest(id string, n int) autoBody {
	f.t.Helper()
	var p batchPreview
	f.call(batchesPath+"/preview", autoBody{"batch_id": id}, 200, &p)
	if p.BatchID != id || p.Items == nil || len(p.Items) != n {
		f.t.Fatal(p)
	}
	eligible := false
	for _, item := range p.Items {
		if item.Log.BatchID != id {
			f.t.Fatal(item)
		}
		eligible = eligible || item.Blocked == ""
	}
	if eligible != (p.ID != "") {
		f.t.Fatal(p)
	}
	return autoBody{"batch_id": id, "preview_id": p.ID, "confirm": true}
}

func TestBatchRestoreAuthorization(t *testing.T) {
	f, e := restoreFixture(t)
	for path, method := range map[string]string{batchesPath: "GET", batchesPath + "/restore": "POST", batchesPath + "/preview": "POST"} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(method, "/api/"+path, nil)
		r.RemoteAddr = "192.0.2.1:5555"
		r.Header.Set("Content-Type", "application/json")
		f.Handler().ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatal(w.Code)
		}
	}
	req := f.batchRequest(e.BatchID, 1)
	const apply = batchesPath + "/restore"
	f.call(apply, autoBody{"batch_id": e.BatchID, "preview_id": req["preview_id"]}, 400, nil)
	f.call(apply, autoBody{"batch_id": "other", "preview_id": req["preview_id"], "confirm": true}, 409, nil)
	expired := *f.batchPreview.Load()
	expired.expires = time.Now().Add(-time.Second)
	f.batchPreview.Store(&expired)
	f.call(apply, req, 409, nil)
	if _, err := os.Lstat(e.OriginalURI); !os.IsNotExist(err) {
		t.Fatal("unconfirmed restore")
	}
	req = f.batchRequest(e.BatchID, 1)
	var result planner.BatchRestoreResult
	f.call(apply, req, 200, &result)
	if len(result.RestoredIDs) != 1 || result.RestoredIDs[0] != e.ID || result.Skipped == nil || len(result.Skipped) != 0 {
		t.Fatal(result)
	}
	f.call(apply, req, 409, nil)
	if len(f.batches()) != 0 {
		t.Fatal("completed batch still pending")
	}
	f.batchRequest(e.BatchID, 0)
}

func TestBatchRestorePartial(t *testing.T) {
	f := newAutoFixture(t, 62)
	assets, err := f.db.ListAssets(62)
	if err != nil || len(assets) != 62 {
		t.Fatal(len(assets), err)
	}
	id := ledger.NewCleanupBatchID()
	var logs []ledger.CleanupLog
	var total int64
	for _, asset := range assets {
		rep, err := f.db.GetReplicaByID(asset.CanonicalReplicaID)
		if err != nil {
			t.Fatal(err)
		}
		trash := rep.URI + ".trash"
		if err := os.Rename(rep.URI, trash); err != nil {
			t.Fatal(err)
		}
		e, err := f.db.MarkReplicaTrashedInBatch(rep, trash, "batch test", id)
		if err != nil {
			t.Fatal(err)
		}
		total += rep.SizeBytes
		logs = append(logs, e)
	}
	if b := f.batches(); len(b) != 1 || b[0].Count != 62 || b[0].Bytes != total || b[0].BatchID != id {
		t.Fatal(b)
	}
	write := func(path string) {
		t.Helper()
		if err := os.WriteFile(path, []byte("new"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(logs[0].OriginalURI)
	req := f.batchRequest(id, 62)
	if err := os.Rename(logs[0].OriginalURI, logs[0].OriginalURI+".away"); err != nil {
		t.Fatal(err)
	}
	write(logs[1].OriginalURI)
	write(logs[2].TrashedURI)
	events, cancel := f.hub.Subscribe()
	defer cancel()
	var result planner.BatchRestoreResult
	f.call(batchesPath+"/restore", req, 200, &result)
	if result.BatchID != id || len(result.RestoredIDs) != 59 || len(result.Skipped) != 3 {
		t.Fatal(result)
	}
	for i, reason := range []string{"occupied", "occupied", "changed"} {
		if result.Skipped[i].LogID != logs[i].ID || result.Skipped[i].Blocked != reason {
			t.Fatal(result.Skipped)
		}
	}
	if len(events) != 1 || (<-events).Type != "cleanup_restored" {
		t.Fatal("expected a single restore event")
	}
	if _, err := os.Lstat(logs[0].OriginalURI); !os.IsNotExist(err) {
		t.Fatal("preblocked item restored")
	}
	if data, err := os.ReadFile(logs[1].OriginalURI); err != nil || string(data) != "new" {
		t.Fatal("file overwritten")
	}
	if b := f.batches(); len(b) != 1 || b[0].Count != 3 || b[0].Bytes != logs[0].SizeBytes+logs[1].SizeBytes+logs[2].SizeBytes {
		t.Fatal(b)
	}
	req = f.batchRequest(id, 3)
	write(logs[0].OriginalURI)
	result = planner.BatchRestoreResult{}
	f.call(batchesPath+"/restore", req, 200, &result)
	if result.RestoredIDs == nil || len(result.RestoredIDs) != 0 || len(result.Skipped) != 3 || len(events) != 0 {
		t.Fatal(result)
	}
	f.batchRequest(id, 3)
}

func TestBatchRestoreConcurrentReplay(t *testing.T) {
	f, e := restoreFixture(t)
	req, err := json.Marshal(f.batchRequest(e.BatchID, 1))
	if err != nil {
		t.Fatal(err)
	}
	events, cancel := f.hub.Subscribe()
	defer cancel()
	status := make(chan int, 2)
	for i := 0; i < 2; i++ {
		go func() {
			r := httptest.NewRequest("POST", "/api/"+batchesPath+"/restore", bytes.NewReader(req))
			r.RemoteAddr = "127.0.0.1:12345"
			r.Header.Set("Origin", "tauri://localhost")
			r.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			f.Handler().ServeHTTP(w, r)
			status <- w.Code
		}()
	}
	a, b := <-status, <-status
	if !(a == 200 && b == 409 || a == 409 && b == 200) || len(events) != 1 {
		t.Fatal(a, b, len(events))
	}
}
