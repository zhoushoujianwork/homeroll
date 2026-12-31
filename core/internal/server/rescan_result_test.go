package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	hruntime "github.com/zhoushoujianwork/rollmori/core/internal/runtime"
	"github.com/zhoushoujianwork/rollmori/core/internal/server"
	"github.com/zhoushoujianwork/rollmori/core/pkg/source/builtin"
)

func rescanHTTPFixture(t *testing.T) (*ledger.DB, *hruntime.Hub, http.Handler) {
	t.Helper()
	db, err := ledger.Open(filepath.Join(t.TempDir(), "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	hub := hruntime.NewHub()
	srv := server.NewDesktopServer(db, hub, nil)
	t.Cleanup(func() { srv.Close() })
	return db, hub, srv.Handler()
}

func postRescan(t *testing.T, h http.Handler, path, body string, want int, dest any) {
	t.Helper()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, path, strings.NewReader(body)))
	if w.Code != want {
		t.Fatalf("POST %s %q: got %d, want %d: %s", path, body, w.Code, want, w.Body.String())
	}
	if dest != nil {
		if err := json.Unmarshal(w.Body.Bytes(), dest); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRescanRejectsInvalidSelectionHTTP(t *testing.T) {
	_, hub, h := rescanHTTPFixture(t)
	for _, path := range []string{"/api/sources/rescan", "/api/jobs/rescan"} {
		for _, body := range []string{
			`null`, `{"source_id":null}`, `{"source_id":1}`, `{"sourceId":"typo"}`,
			`{"source_id":"  "}`, `{"source_id":"one","source_id":""}`, `{} garbage`, `{} {}`,
		} {
			t.Run(path+"/"+body, func(t *testing.T) {
				postRescan(t, h, path, body, http.StatusBadRequest, nil)
			})
		}
	}
	if len(hub.ListJobs()) != 0 || hub.State().LastAction == "scan_completed" {
		t.Error("invalid request triggered a scan")
	}
}

func TestRescanResultHTTP(t *testing.T) {
	db, hub, h := rescanHTTPFixture(t)
	disk := filepath.Join(t.TempDir(), "removable")
	for _, root := range []string{disk, t.TempDir()} {
		if err := os.MkdirAll(root, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "image.jpg"), []byte(filepath.Base(root)), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := db.UpsertSource(filepath.Base(root), domain.SourceLocal, root, 60); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Rename(disk, disk+".offline"); err != nil {
		t.Fatal(err)
	}
	events, unsubscribe := hub.Subscribe()
	defer unsubscribe()

	var partial builtin.RescanReport
	postRescan(t, h, "/api/sources/rescan", `{}`, http.StatusOK, &partial)
	if len(partial.Errors) != 1 || partial.SourcesRescanned != 1 || partial.MediaIndexed != 1 {
		t.Fatalf("partial rescan: %+v", partial)
	}

	// Wait for the recovered job's own success event, rejecting any earlier
	// scan_completed from either partial rescan, even after job_completed.
	run := func(online bool) {
		t.Helper()
		var started hruntime.ScanJob
		postRescan(t, h, "/api/jobs/rescan", `{"source_id":""}`, http.StatusAccepted, &started)
		timeout := time.After(5 * time.Second)
		finished, completed := false, false
		for !finished || (online && !completed) {
			select {
			case event := <-events:
				switch event.Type {
				case "scan_completed":
					if !online || event.Payload["job_id"] != started.ID {
						t.Errorf("partial scan reported success: %+v", event)
						continue
					}
					completed = true
				case "job_completed":
					job := event.Payload["job"].(hruntime.ScanJob)
					if job.ID != started.ID {
						t.Fatalf("unexpected job: %+v", job)
					}
					if online {
						if job.Status != hruntime.JobCompleted || job.Error != "" || job.MediaIndexed != 2 {
							t.Errorf("recovered job: %+v", job)
						}
					} else if job.Status != hruntime.JobFailed || job.Error == "" || job.MediaIndexed != 1 || job.SkippedUnchanged != 1 {
						t.Errorf("partial job: %+v", job)
					}
					finished = true
				}
			case <-timeout:
				t.Fatalf("missing rescan events for %s", started.ID)
			}
		}
	}
	run(false)
	if err := os.Rename(disk+".offline", disk); err != nil {
		t.Fatal(err)
	}
	run(true)
	var recovered builtin.RescanReport
	postRescan(t, h, "/api/sources/rescan", `{"source_id":""}`, http.StatusOK, &recovered)
	if len(recovered.Errors) != 0 || recovered.SourcesRescanned != 2 || recovered.MediaIndexed != 2 {
		t.Fatalf("recovered rescan: %+v", recovered)
	}
	select {
	case event := <-events:
		if event.Type != "scan_completed" {
			t.Fatalf("unexpected event: %+v", event)
		}
	default:
		t.Error("missing recovered scan_completed")
	}
}
