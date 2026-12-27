package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zhoushoujianwork/homeroll/core/internal/connector"
	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
	hruntime "github.com/zhoushoujianwork/homeroll/core/internal/runtime"
)

type autoFixture struct {
	*Server
	t      *testing.T
	source string
	cfg    domain.ArchiveConfig
}

type autoBody = map[string]any

func newAutoFixture(t *testing.T, count int) *autoFixture {
	t.Helper()
	t.Setenv("HOMEROLL_MOBILE_ADDR", "off")
	dir := t.TempDir()
	db, err := ledger.Open(filepath.Join(dir, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	f := &autoFixture{Server: New(db, hruntime.NewHub()), t: t, source: filepath.Join(dir, "photos")}
	t.Cleanup(func() { f.Close() })
	if err := os.Mkdir(f.source, 0700); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < count; i++ {
		if err := os.WriteFile(f.photo(i), []byte(fmt.Sprintf("original %d", i)), 0600); err != nil {
			t.Fatal(err)
		}
	}
	f.scan()
	f.call("archive/config", autoBody{"target_kind": "local", "target_location": filepath.Join(dir, "archive"), "burst_mode": "all", "screenshot_mode": "original"}, 200, &f.cfg)
	a := &f.autoArchive
	a.first, a.batch, a.idle, a.retry = time.Millisecond, 50*time.Millisecond, 100*time.Millisecond, 100*time.Millisecond
	a.space = func(string) (bool, int64, int64) { return true, 100_000_000_000, 100_000_000_000 }
	return f
}

func (f *autoFixture) photo(i int) string {
	return filepath.Join(f.source, fmt.Sprintf("photo_%d.jpg", i))
}

func (f *autoFixture) scan() {
	f.t.Helper()
	if _, err := connector.ScanLocalDirectory(f.db, "Photos", domain.SourceLocal, f.source); err != nil {
		f.t.Fatal(err)
	}
}

func (f *autoFixture) call(path string, body autoBody, want int, out any) {
	f.t.Helper()
	data, err := json.Marshal(body)
	if err != nil {
		f.t.Fatal(err)
	}
	method := http.MethodPost
	if body == nil {
		method = http.MethodGet
	}
	r := httptest.NewRequest(method, "/api/"+path, bytes.NewReader(data))
	r.RemoteAddr = "127.0.0.1:12345"
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", "tauri://localhost")
	w := httptest.NewRecorder()
	f.Handler().ServeHTTP(w, r)
	if w.Code != want {
		f.t.Fatalf("%s: got %d want %d: %s", path, w.Code, want, w.Body)
	}
	if out != nil {
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			f.t.Fatal(err)
		}
	}
}

func (f *autoFixture) preview() archivePreview {
	f.t.Helper()
	var p archivePreview
	f.call("archive/preview", autoBody{"config": f.cfg}, 200, &p)
	if p.AutoID == "" || p.AutoID == p.ID {
		f.t.Fatalf("missing independent auto preview: %+v", p)
	}
	return p
}

func autoEnable(id string) autoBody {
	return autoBody{"preview_id": id, "enabled": true, "confirm": true}
}

func (f *autoFixture) status() autoStatus {
	f.t.Helper()
	var status autoStatus
	f.call("archive/auto", nil, 200, &status)
	return status
}

func (f *autoFixture) wait(state string, pending int) autoStatus {
	f.t.Helper()
	end := time.Now().Add(8 * time.Second)
	for {
		status := f.status()
		if status.State == state && status.Pending == pending {
			return status
		}
		if time.Now().After(end) {
			f.t.Fatalf("waiting for %s/%d: %+v, jobs=%+v", state, pending, status, f.hub.ListJobs())
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func (f *autoFixture) restart() {
	f.t.Helper()
	if err := f.Close(); err != nil {
		f.t.Fatal(err)
	}
	f.Server = New(f.db, hruntime.NewHub())
}

func TestAutoArchiveAuthorization(t *testing.T) {
	f := newAutoFixture(t, 1)
	f.autoArchive.first = time.Hour
	if status := f.status(); status.Enabled || status.State != "off" {
		t.Fatal(status)
	}
	var trial archivePreview
	f.call("archive/preview", autoBody{"config": f.cfg, "trial": true}, 200, &trial)
	if trial.AutoID != "" || trial.ID == "" {
		t.Fatal(trial)
	}
	f.call("archive/auto", autoEnable(trial.ID), 409, nil)
	p := f.preview()
	for _, body := range []autoBody{
		{"enabled": true, "preview_id": p.AutoID},
		{"enabled": true, "confirm": true},
		{"confirm": true},
		{"enabled": false, "confirm": false},
		{"enabled": true, "confirm": true, "preview_id": p.AutoID, "access_key_id": "test"},
		{"enabled": true, "confirm": true, "preview_id": p.AutoID, "reserve_bytes": nil},
		{"enabled": true, "confirm": true, "preview_id": p.AutoID, "reserve_bytes": 0},
	} {
		f.call("archive/auto", body, 400, nil)
	}
	f.call("archive/auto", autoEnable(p.ID), 409, nil)
	f.call("jobs/archive", autoBody{"preview_id": p.AutoID, "confirm": true}, 409, nil)
	for _, remote := range []bool{false, true} {
		data, _ := json.Marshal(autoEnable(p.AutoID))
		r := httptest.NewRequest("POST", "/api/archive/auto", bytes.NewReader(data))
		r.Header.Set("Content-Type", "application/json")
		if !remote {
			r.RemoteAddr = "127.0.0.1:1234"
			r.Header.Set("Origin", "https://example.invalid")
		}
		w := httptest.NewRecorder()
		f.Handler().ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatal(w.Code)
		}
	}
	f.autoArchive.offerNow.expires = time.Now().Add(-time.Second)
	f.call("archive/auto", autoEnable(p.AutoID), 409, nil)
	if _, err := os.Stat(f.cfg.TargetLocation); !os.IsNotExist(err) || len(f.hub.ListJobs()) != 0 {
		t.Fatal("preview or invalid request wrote to disk")
	}
	p = f.preview()
	req := autoEnable(p.AutoID)
	req["reserve_bytes"] = 50_000_000_000
	var status autoStatus
	f.call("archive/auto", req, 200, &status)
	if !status.Enabled || status.State != "waiting" || status.Pending != 1 || status.Reserve != 50_000_000_000 || status.Next == nil {
		t.Fatal(status)
	}
	f.call("jobs/archive", autoBody{"preview_id": p.ID, "confirm": true}, 409, nil)
	f.call("archive/auto", req, 409, nil)
	f.restart()
	if status := f.status(); !status.Enabled || status.State != "waiting" || status.Reserve != 50_000_000_000 {
		t.Fatal(status)
	}
	f.call("archive/auto", autoBody{"enabled": false, "confirm": true}, 200, nil)
	f.call("archive/auto", req, 409, nil)
	f.restart()
	if status := f.status(); status.Enabled || status.State != "off" {
		t.Fatal(status)
	}
}

func TestAutoArchiveBatchesAndNewPhotos(t *testing.T) {
	f := newAutoFixture(t, 35)
	f.autoArchive.batch = 250 * time.Millisecond
	p := f.preview()
	events, stop := f.hub.Subscribe()
	defer stop()
	f.call("archive/auto", autoEnable(p.AutoID), 200, nil)
	select {
	case ev := <-events:
		job, ok := ev.Payload["job"].(hruntime.ScanJob)
		if ev.Type != "job_progress" || !ok || job.Kind != "archive_align" || !job.ArchiveAuto || job.ArchiveTrial || job.TotalItems != 32 {
			t.Fatal(ev)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no archive event")
	}
	f.wait("waiting", 3)
	if cfg, err := f.db.GetArchiveConfig(); err != nil || cfg.LocalArchivedCount != 32 || cfg.LastPlanID != "" {
		t.Fatal(cfg, err)
	}
	f.wait("idle", 0)
	if cfg, err := f.db.GetArchiveConfig(); err != nil || cfg.LocalArchivedCount != 35 || cfg.LastPlanID == "" {
		t.Fatal(cfg, err)
	}
	jobs := f.hub.ListJobs()
	if len(jobs) != 2 || jobs[0].CopiedCount+jobs[1].CopiedCount != 35 {
		t.Fatal(jobs)
	}
	for _, job := range jobs {
		if !job.ArchiveAuto || job.Status != hruntime.JobCompleted || job.ProcessedItems != job.TotalItems {
			t.Fatal(job)
		}
	}
	for i := 0; i < 35; i++ {
		if data, err := os.ReadFile(f.photo(i)); err != nil || string(data) != fmt.Sprintf("original %d", i) {
			t.Fatal("source changed", err)
		}
	}
	f.call("archive/auto", autoBody{"enabled": false, "confirm": true}, 200, nil)
	empty := f.preview()
	if empty.ID != "" {
		t.Fatal("already archived items issued a manual write token")
	}
	f.call("archive/auto", autoEnable(empty.AutoID), 200, nil)
	f.wait("idle", 0)
	if len(f.hub.ListJobs()) != 2 {
		t.Fatal("empty job started")
	}
	if err := os.WriteFile(f.photo(35), []byte("new photo"), 0600); err != nil {
		t.Fatal(err)
	}
	f.scan()
	end := time.Now().Add(5 * time.Second)
	for {
		cfg, err := f.db.GetArchiveConfig()
		if err == nil && cfg.LocalArchivedCount == 36 {
			break
		}
		if time.Now().After(end) {
			t.Fatal(f.status(), cfg, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	f.wait("idle", 0)
	if jobs := f.hub.ListJobs(); len(jobs) != 3 || jobs[0].CopiedCount != 1 {
		t.Fatal(jobs)
	}
}

func TestAutoArchiveWaitForSpace(t *testing.T) {
	f := newAutoFixture(t, 1)
	var free atomic.Int64
	f.autoArchive.space = func(string) (bool, int64, int64) {
		n := free.Load()
		return n > 0, n, 100_000_000_000
	}
	req := autoEnable(f.preview().AutoID)
	req["reserve_bytes"] = 50_000_000_000
	f.call("archive/auto", req, 200, nil)
	if s := f.wait("offline", 1); !s.Enabled || s.Error == "" || s.Next == nil {
		t.Fatal(s)
	}
	free.Store(50_000_000_001)
	if s := f.wait("low_space", 1); !s.Enabled || s.Error == "" {
		t.Fatal(s)
	}
	if _, err := os.Stat(f.cfg.TargetLocation); !os.IsNotExist(err) || len(f.hub.ListJobs()) != 0 {
		t.Fatal("insufficient space allowed I/O")
	}
	free.Store(51_000_000_000)
	f.wait("idle", 0)
	if jobs := f.hub.ListJobs(); len(jobs) != 1 || jobs[0].CopiedCount != 1 {
		t.Fatal(jobs)
	}
}

func TestAutoArchiveLowSpaceDuringBatch(t *testing.T) {
	f := newAutoFixture(t, 2)
	var calls atomic.Int32
	f.autoArchive.space = func(string) (bool, int64, int64) {
		// Initial estimate, root check, first item, then post-staging.
		if calls.Add(1) >= 4 {
			return true, defaultReserve - 1, 100_000_000_000
		}
		return true, defaultReserve + 1_000, 100_000_000_000
	}
	f.call("archive/auto", autoEnable(f.preview().AutoID), 200, nil)
	if s := f.wait("low_space", 2); !s.Enabled || s.Error != autoLowSpace {
		t.Fatal(s)
	}
	if jobs := f.hub.ListJobs(); len(jobs) != 1 || jobs[0].Status != hruntime.JobFailed || jobs[0].BytesWritten != 0 {
		t.Fatal(jobs)
	}
	if cfg, err := f.db.GetArchiveConfig(); err != nil || cfg.LocalArchivedCount != 0 || cfg.LastPlanID != "" {
		t.Fatal(cfg, err)
	}
	if err := filepath.Walk(f.cfg.TargetLocation, func(path string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			t.Errorf("left a staged file at %s", path)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestAutoArchiveChangedApproval(t *testing.T) {
	f := newAutoFixture(t, 1)
	p := f.preview()
	other := t.TempDir()
	if _, err := connector.ScanLocalDirectory(f.db, "Other", domain.SourceLocal, other); err != nil {
		t.Fatal(err)
	}
	f.call("archive/auto", autoEnable(p.AutoID), 409, nil)
	f.autoArchive.first = time.Hour
	f.call("archive/auto", autoEnable(f.preview().AutoID), 200, nil)
	f.call("archive/config", autoBody{"screenshot_mode": "skip"}, 200, &f.cfg)
	if s := f.status(); s.State != "changed" || s.Enabled || s.Error == "" {
		t.Fatal(s)
	}
	f.restart()
	if s := f.status(); s.State != "changed" || s.Enabled {
		t.Fatal(s)
	}
	// A source attached after confirmation also revokes the authorization.
	f.ioSem <- struct{}{}
	f.autoArchive.first, f.autoArchive.batch = time.Millisecond, 20*time.Millisecond
	f.call("archive/auto", autoEnable(f.preview().AutoID), 200, nil)
	if _, err := connector.ScanLocalDirectory(f.db, "Third", domain.SourceLocal, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	<-f.ioSem
	if s := f.wait("changed", 0); s.Enabled || len(f.hub.ListJobs()) != 0 {
		t.Fatal(s)
	}
}

func TestAutoArchiveManualPriority(t *testing.T) {
	f := newAutoFixture(t, 1)
	var probes atomic.Int32
	f.autoArchive.space = func(string) (bool, int64, int64) {
		probes.Add(1)
		return true, 100_000_000_000, 100_000_000_000
	}
	f.ioSem <- struct{}{}
	var initial autoStatus
	f.call("archive/auto", autoEnable(f.preview().AutoID), 200, &initial)
	deadline := time.Now().Add(3 * time.Second)
	for {
		s := f.status()
		if s.Next != nil && s.Next.After(*initial.Next) && s.State == "waiting" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal(s)
		}
		time.Sleep(time.Millisecond)
	}
	if jobs := f.hub.ListJobs(); len(jobs) != 0 {
		t.Fatal(jobs)
	}
	job, _, _ := f.hub.StartJob("archive_align", "manual", "archive-targets")
	<-f.ioSem
	// A registered manual job remains exclusive even while awaiting its I/O slot.
	deadline = time.Now().Add(5 * time.Second)
	for {
		if probes.Load() > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("did not start a check")
		}
		time.Sleep(time.Millisecond)
	}
	f.wait("waiting", 1)
	if _, err := os.Stat(f.cfg.TargetLocation); !os.IsNotExist(err) {
		t.Fatal("manual and background jobs overlapped")
	}
	f.hub.FinishJob(job.ID, hruntime.JobCompleted, "", nil)
	f.wait("idle", 0)
	if jobs := f.hub.ListJobs(); len(jobs) != 2 || !jobs[0].ArchiveAuto {
		t.Fatal(jobs)
	}
}

func TestAutoArchiveCancelPersists(t *testing.T) {
	f := newAutoFixture(t, 2)
	var calls atomic.Int32
	blocked, release := make(chan struct{}), make(chan struct{})
	resume := sync.OnceFunc(func() { close(release) })
	defer resume()
	f.autoArchive.space = func(string) (bool, int64, int64) {
		if calls.Add(1) == 2 {
			close(blocked)
			<-release
		}
		return true, 100_000_000_000, 100_000_000_000
	}
	f.call("archive/auto", autoEnable(f.preview().AutoID), 200, nil)
	select {
	case <-blocked:
	case <-time.After(5 * time.Second):
		t.Fatal("archive never reached worker")
	}
	status := f.status()
	if status.JobID == "" || status.State != "running" {
		t.Fatal(status)
	}
	f.call("jobs/cancel", autoBody{"job_id": status.JobID}, 200, nil)
	if s := f.status(); s.State != "paused" || s.Enabled || s.JobID != "" {
		t.Fatal(s)
	}
	resume()
	f.restart()
	if s := f.status(); s.State != "paused" || s.Enabled {
		t.Fatal(s)
	}
	if cfg, err := f.db.GetArchiveConfig(); err != nil || cfg.LocalArchivedCount != 0 || cfg.LastPlanID != "" {
		t.Fatal(cfg, err)
	}
}

func TestAutoArchiveFailureBackoff(t *testing.T) {
	f := newAutoFixture(t, 2)
	p := f.preview()
	// Keep the size unchanged so only the on-write SHA-256 check can
	// detect the edit. Missing or resized files are skipped at planning.
	if err := os.WriteFile(f.photo(0), []byte("modified 0"), 0600); err != nil {
		t.Fatal(err)
	}
	f.call("archive/auto", autoEnable(p.AutoID), 200, nil)
	s := f.wait("retry", 1)
	if s.Error == "" || !s.Enabled || s.Next == nil {
		t.Fatal(s)
	}
	if cfg, err := f.db.GetArchiveConfig(); err != nil || cfg.LocalArchivedCount != 1 || cfg.LastPlanID != "" {
		t.Fatal(cfg, err)
	}
	if err := os.WriteFile(f.photo(0), []byte("original 0"), 0600); err != nil {
		t.Fatal(err)
	}
	f.scan()
	f.wait("idle", 0)
	if cfg, err := f.db.GetArchiveConfig(); err != nil || cfg.LocalArchivedCount != 2 || cfg.LastPlanID == "" {
		t.Fatal(cfg, err)
	}
}

func TestAutoArchiveUnavailableSourceReturns(t *testing.T) {
	f := newAutoFixture(t, 2)
	p := f.preview()
	missing := f.photo(0) + ".offline"
	if err := os.Rename(f.photo(0), missing); err != nil {
		t.Fatal(err)
	}
	f.call("archive/auto", autoEnable(p.AutoID), 200, nil)
	f.wait("idle", 0)
	if cfg, err := f.db.GetArchiveConfig(); err != nil || cfg.LocalArchivedCount != 1 {
		t.Fatal(cfg, err)
	}
	if err := os.Rename(missing, f.photo(0)); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		cfg, err := f.db.GetArchiveConfig()
		if err != nil || time.Now().After(deadline) {
			t.Fatal(cfg, err)
		}
		if cfg.LocalArchivedCount == 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	f.wait("idle", 0)
}
