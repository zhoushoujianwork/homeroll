package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/connector"
	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	hruntime "github.com/zhoushoujianwork/rollmori/core/internal/runtime"
)

func TestArchiveTrialLifecycle(t *testing.T) {
	for _, status := range []hruntime.JobStatus{hruntime.JobCompleted, hruntime.JobFailed, hruntime.JobCancelled} {
		t.Run(string(status), func(t *testing.T) { testArchiveTrial(t, status) })
	}
}

func testArchiveTrial(t *testing.T, want hruntime.JobStatus) {
	dir := t.TempDir()
	db, err := ledger.Open(filepath.Join(dir, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	source := filepath.Join(dir, "photos")
	if err := os.Mkdir(source, 0700); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(source, "IMG_20250110_100000.jpg")
	if err := os.WriteFile(src, []byte("photo"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "clip.mp4"), []byte("video"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := connector.ScanLocalDirectory(db, "Photos", domain.SourceLocal, source); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(dir, "archive")
	hub := hruntime.NewHub()
	s := New(db, hub)
	h := s.Handler()
	call := func(path string, payload any, wantCode int, out any) {
		t.Helper()
		body, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		method := http.MethodPost
		if payload == nil {
			method = http.MethodGet
		}
		req := httptest.NewRequest(method, "/api/"+path, bytes.NewReader(body))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != wantCode {
			t.Fatalf("%s returned %d: %s", path, w.Code, w.Body)
		}
		if out != nil {
			if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
				t.Fatal(err)
			}
		}
	}
	type body = map[string]any
	var cfg domain.ArchiveConfig
	for _, k := range []string{"both", "s3-oss"} {
		call("archive/config", body{"target_kind": k, "target_location": dest, "cloud": body{"endpoint": "https://example.invalid", "bucket": "test"}}, 200, &cfg)
		call("archive/preview", body{"config": cfg, "trial": true}, 400, nil)
	}
	call("archive/config", body{"target_kind": "local", "target_location": dest, "keep_one_source": false}, 200, &cfg)
	if err := db.MarkArchiveAligned("earlier"); err != nil {
		t.Fatal(err)
	}
	var full, trial archivePreview
	call("archive/preview", body{"config": cfg}, 200, &full)
	if full.Trial || full.ID == "" || len(full.Plans) != 1 || full.Plans[0].CopyCount != 2 {
		t.Fatal(full)
	}
	call("jobs/archive", body{"preview_id": full.ID, "trial": true, "confirm": true}, 409, nil)
	call("archive/preview", body{"config": cfg, "trial": true}, 200, &trial)
	if !trial.Trial || trial.ID == "" || len(trial.Plans) != 1 || trial.Plans[0].CopyCount != 1 {
		t.Fatal(trial)
	}
	call("jobs/archive", body{"preview_id": trial.ID, "confirm": true}, 409, nil)
	call("jobs/archive", body{"preview_id": trial.ID, "trial": true, "confirm": false}, 400, nil)
	if _, err := os.Stat(dest); !os.IsNotExist(err) || len(hub.ListJobs()) != 0 {
		t.Fatal("unexpected writes before confirmation")
	}

	if want == hruntime.JobFailed {
		if err := os.WriteFile(src, []byte("stale"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if want == hruntime.JobCancelled {
		s.ioSem <- struct{}{}
		defer func() { <-s.ioSem }()
	}
	events, stop := hub.Subscribe()
	defer stop()
	var started hruntime.ScanJob
	payload := body{"preview_id": trial.ID, "trial": true, "confirm": true}
	call("jobs/archive", payload, 202, &started)
	if started.ID == "" || !started.ArchiveTrial || started.PlanID != trial.ID || started.TotalItems != 1 {
		t.Fatal(started)
	}
	sawFile, sawQueue := false, false
	deadline := time.After(5 * time.Second)
wait:
	for {
		select {
		case ev := <-events:
			if ev.Type != "job_progress" && ev.Type != "job_completed" {
				continue
			}
			job := ev.Payload["job"].(hruntime.ScanJob)
			if !job.ArchiveTrial || job.ID != started.ID || job.PlanID != trial.ID || job.TotalItems != 1 || len(job.ArchiveTargets) != 1 {
				t.Fatalf("missing trial metadata in %s: %+v", ev.Type, job)
			}
			if job.CurrentFile == filepath.Base(src) && job.ProcessedItems == 0 {
				sawFile = true
			}
			if job.Queued && want == hruntime.JobCancelled && !sawQueue {
				sawQueue = true
				call("jobs/cancel", body{"job_id": job.ID}, 200, nil)
			}
			if ev.Type == "job_completed" {
				if job.Status != want || job.ArchiveTargets[0].Status != want || job.CurrentFile != "" || job.Queued {
					t.Fatal(job)
				}
				break wait
			}
		case <-deadline:
			t.Fatal("trial never finished")
		}
	}
	if want == hruntime.JobCancelled && !sawQueue || want != hruntime.JobCancelled && !sawFile {
		t.Fatal("missing progress event")
	}
	var list struct{ Jobs []hruntime.ScanJob }
	call("jobs", nil, 200, &list)
	if len(list.Jobs) != 1 || !list.Jobs[0].ArchiveTrial || list.Jobs[0].Status != want {
		t.Fatal(list)
	}
	call("jobs/archive", payload, 409, nil)
	current, err := db.GetArchiveConfig()
	if err != nil || current.LastPlanID != "earlier" {
		t.Fatal(current, err)
	}
	if _, err := os.Stat(src); err != nil {
		t.Fatal(err)
	}
	if want != hruntime.JobCompleted {
		if current.LocalArchivedCount != 0 || list.Jobs[0].BytesWritten != 0 {
			t.Fatal(current, list)
		}
		return
	}
	if current.LocalArchivedCount != 1 || list.Jobs[0].CopiedCount != 1 || list.Jobs[0].BytesWritten != 5 {
		t.Fatal(current, list)
	}
	var empty, next archivePreview
	call("archive/preview", body{"config": cfg, "trial": true}, 200, &empty)
	if !empty.Trial || empty.ID != "" || len(empty.Plans) != 1 || empty.Plans[0].TotalItems != 0 {
		t.Fatal(empty)
	}
	call("jobs/archive", body{"preview_id": empty.ID, "trial": true, "confirm": true}, 400, nil)
	call("archive/preview", body{"config": cfg}, 200, &next)
	if next.ID == "" || next.Trial || len(next.Plans) != 1 || next.Plans[0].AlreadyArchivedCount != 1 || next.Plans[0].CopyCount != 1 {
		t.Fatal(next)
	}
}
