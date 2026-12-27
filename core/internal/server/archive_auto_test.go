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
	"github.com/zhoushoujianwork/homeroll/core/internal/planner"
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
	a.first, a.wait, a.idle, a.retry = time.Millisecond, 50*time.Millisecond, 100*time.Millisecond, 100*time.Millisecond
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
	if !status.Enabled || status.State != "waiting" || status.Pending != 1 || status.Reserve != 50_000_000_000 || status.MaxConcurrency < planner.DefaultAutoArchiveConcurrency || status.Next == nil {
		t.Fatal(status)
	}
	f.call("jobs/archive", autoBody{"preview_id": p.ID, "confirm": true}, 409, nil)
	f.call("archive/auto", req, 409, nil)
	f.restart()
	if status := f.status(); !status.Enabled || status.State != "waiting" || status.Reserve != 50_000_000_000 || status.MaxConcurrency < planner.DefaultAutoArchiveConcurrency {
		t.Fatal(status)
	}
	f.call("archive/auto", autoBody{"enabled": false, "confirm": true}, 200, nil)
	f.call("archive/auto", req, 409, nil)
	f.restart()
	if status := f.status(); status.Enabled || status.State != "off" || status.MaxConcurrency != 0 {
		t.Fatal(status)
	}
}

func TestAutoArchiveContinuousAndNewPhotos(t *testing.T) {
	f := newAutoFixture(t, 35)
	f.autoArchive.wait = 250 * time.Millisecond
	p := f.preview()
	events, stop := f.hub.Subscribe()
	defer stop()
	var enabledStatus autoStatus
	f.call("archive/auto", autoEnable(p.AutoID), 200, &enabledStatus)
	if enabledStatus.MaxConcurrency < planner.DefaultAutoArchiveConcurrency {
		t.Fatalf("expected MaxConcurrency>=1, got %+v", enabledStatus)
	}
	select {
	case ev := <-events:
		job, ok := ev.Payload["job"].(hruntime.ScanJob)
		if ev.Type != "job_progress" || !ok || job.Kind != "archive_align" || !job.ArchiveAuto || job.ArchiveTrial || job.TotalItems != 35 {
			t.Fatal(ev)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no archive event")
	}
	idleStatus := f.wait("idle", 0)
	if idleStatus.MaxConcurrency < planner.DefaultAutoArchiveConcurrency {
		t.Fatalf("expected MaxConcurrency>=1 while idle, got %+v", idleStatus)
	}
	if cfg, err := f.db.GetArchiveConfig(); err != nil || cfg.LocalArchivedCount != 35 || cfg.LastPlanID == "" {
		t.Fatal(cfg, err)
	}
	jobs := f.hub.ListJobs()
	if len(jobs) != 1 || jobs[0].TotalItems != 35 || jobs[0].CopiedCount != 35 {
		t.Fatal(jobs)
	}
	if !jobs[0].ArchiveAuto || jobs[0].Status != hruntime.JobCompleted || jobs[0].ProcessedItems != jobs[0].TotalItems {
		t.Fatal(jobs[0])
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
	if len(f.hub.ListJobs()) != 1 {
		t.Fatal("empty job started")
	}
	if err := os.WriteFile(f.photo(35), []byte("new photo"), 0600); err != nil {
		t.Fatal(err)
	}
	f.call("sources/rescan", autoBody{}, 200, nil)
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
	if jobs := f.hub.ListJobs(); len(jobs) != 2 || jobs[0].CopiedCount != 1 {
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
	f.autoArchive.first, f.autoArchive.wait = time.Millisecond, 20*time.Millisecond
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

func TestAutoArchivePartialSpaceContinuous(t *testing.T) {
	f := newAutoFixture(t, 0)
	for i := 0; i < 3; i++ {
		payload := bytes.Repeat([]byte{'a' + byte(i)}, 1000)
		if err := os.WriteFile(f.photo(i), payload, 0600); err != nil {
			t.Fatal(err)
		}
	}
	f.scan()
	// Headroom above reserve fits 2 of the 3 photos (2500 bytes vs 3000 needed).
	var headroom atomic.Int64
	headroom.Store(2500)
	f.autoArchive.space = func(string) (bool, int64, int64) {
		var used int64
		_ = filepath.Walk(f.cfg.TargetLocation, func(_ string, info os.FileInfo, err error) error {
			if err == nil && !info.IsDir() {
				used += info.Size()
			}
			return nil
		})
		free := defaultReserve + headroom.Load() - used
		return true, free, 100_000_000_000
	}

	f.call("archive/auto", autoEnable(f.preview().AutoID), 200, nil)
	s := f.wait("low_space", 1)
	if !s.Enabled || s.Error != autoLowSpace || s.MaxConcurrency < planner.DefaultAutoArchiveConcurrency {
		t.Fatalf("unexpected low_space status: %+v", s)
	}
	jobs := f.hub.ListJobs()
	if len(jobs) != 1 || jobs[0].TotalItems != 3 || jobs[0].CopiedCount != 2 || jobs[0].Status != hruntime.JobFailed {
		t.Fatalf("expected 1 continuous job copying 2/3 items before low_space: %+v", jobs)
	}
	if cfg, err := f.db.GetArchiveConfig(); err != nil || cfg.LocalArchivedCount != 2 || cfg.LastPlanID != "" {
		t.Fatalf("expected 2 archived and unaligned: cfg=%+v err=%v", cfg, err)
	}

	var archivedFiles int
	if err := filepath.Walk(f.cfg.TargetLocation, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() && filepath.Base(path) != filepath.Base(f.cfg.TargetLocation) && len(filepath.Base(path)) > 0 && filepath.Base(path)[0] == '.' {
			t.Errorf("left temporary directory on disk: %s", path)
		}
		if !info.IsDir() {
			if filepath.Base(path)[0] == '.' {
				t.Errorf("left temporary file on disk: %s", path)
			}
			archivedFiles++
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if archivedFiles != 2 {
		t.Fatalf("expected 2 preserved archived files on disk, got %d", archivedFiles)
	}

	// Freeing space allows the remaining photo to archive cleanly.
	headroom.Store(5000)
	f.wait("idle", 0)
	if cfg, err := f.db.GetArchiveConfig(); err != nil || cfg.LocalArchivedCount != 3 || cfg.LastPlanID == "" {
		t.Fatalf("expected all 3 archived after space recovered: cfg=%+v err=%v", cfg, err)
	}
}

func TestAutoArchiveWakeSemantics(t *testing.T) {
	t.Run("wakes_idle_immediately", func(t *testing.T) {
		f := newAutoFixture(t, 1)
		f.autoArchive.idle = time.Hour
		f.autoArchive.retry = time.Hour
		f.call("archive/auto", autoEnable(f.preview().AutoID), 200, nil)
		f.wait("idle", 0)

		if err := os.WriteFile(f.photo(1), []byte("arrived while idle"), 0600); err != nil {
			t.Fatal(err)
		}
		// Local scan HTTP endpoint records scan_completed and wakes idle auto archive.
		f.call("scan/local", autoBody{"source_name": "Photos", "kind": "local", "path": f.source}, 200, nil)

		deadline := time.Now().Add(3 * time.Second)
		for {
			cfg, err := f.db.GetArchiveConfig()
			if err == nil && cfg.LocalArchivedCount == 2 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("idle scheduler did not wake immediately: status=%+v cfg=%+v err=%v", f.status(), cfg, err)
			}
			time.Sleep(5 * time.Millisecond)
		}
		f.wait("idle", 0)
		if jobs := f.hub.ListJobs(); len(jobs) != 2 || jobs[0].CopiedCount != 1 {
			t.Fatalf("unexpected jobs after idle wake: %+v", jobs)
		}
	})

	t.Run("mid_run_wake_and_live_pending", func(t *testing.T) {
		f := newAutoFixture(t, 2)
		f.autoArchive.idle = time.Hour
		f.autoArchive.retry = time.Hour
		var calls atomic.Int32
		midRun, release := make(chan struct{}), make(chan struct{})
		resume := sync.OnceFunc(func() { close(release) })
		defer resume()
		f.autoArchive.space = func(string) (bool, int64, int64) {
			// Call 1: pre-flight, 2: applyLocal root, 3: item 0 pre-write, 4: item 0 post-stage,
			// 5: item 1 pre-write (item 0 is already copied and progress reported).
			if calls.Add(1) == 5 {
				close(midRun)
				<-release
			}
			return true, 100_000_000_000, 100_000_000_000
		}
		f.call("archive/auto", autoEnable(f.preview().AutoID), 200, nil)
		select {
		case <-midRun:
		case <-time.After(5 * time.Second):
			t.Fatal("archive never reached second item")
		}
		// Verify live pending count decremented from 2 to 1 mid-run.
		deadline := time.Now().Add(2 * time.Second)
		for {
			st := f.status()
			if st.State == "running" && st.Pending == 1 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("expected live running status with pending=1, got %+v", st)
			}
			time.Sleep(2 * time.Millisecond)
		}
		// Ingest a new photo while the continuous run is active.
		if err := os.WriteFile(f.photo(2), []byte("arrived mid-run"), 0600); err != nil {
			t.Fatal(err)
		}
		f.call("scan/local", autoBody{"source_name": "Photos", "kind": "local", "path": f.source}, 200, nil)
		resume()

		deadline = time.Now().Add(5 * time.Second)
		for {
			cfg, err := f.db.GetArchiveConfig()
			if err == nil && cfg.LocalArchivedCount == 3 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("mid-run wake did not trigger follow-up check: status=%+v cfg=%+v err=%v", f.status(), cfg, err)
			}
			time.Sleep(5 * time.Millisecond)
		}
		f.wait("idle", 0)
		if jobs := f.hub.ListJobs(); len(jobs) != 2 || jobs[0].CopiedCount != 1 || jobs[1].CopiedCount != 2 {
			t.Fatalf("unexpected jobs after mid-run wake: %+v", jobs)
		}
	})

	t.Run("does_not_bypass_offline_backoff", func(t *testing.T) {
		f := newAutoFixture(t, 1)
		f.autoArchive.idle = time.Hour
		f.autoArchive.retry = time.Hour
		var online atomic.Bool
		var probes atomic.Int32
		f.autoArchive.space = func(string) (bool, int64, int64) {
			probes.Add(1)
			if !online.Load() {
				return false, 0, 100_000_000_000
			}
			return true, 100_000_000_000, 100_000_000_000
		}
		f.call("archive/auto", autoEnable(f.preview().AutoID), 200, nil)
		f.wait("offline", 1)

		before := probes.Load()
		online.Store(true)
		f.wakeAutoArchive()
		time.Sleep(50 * time.Millisecond)
		if got := f.status(); got.State != "offline" || probes.Load() != before || len(f.hub.ListJobs()) != 0 {
			t.Fatalf("wake bypassed offline backoff: status=%+v probes=%d->%d jobs=%d", got, before, probes.Load(), len(f.hub.ListJobs()))
		}
	})

	t.Run("does_not_bypass_low_space_backoff", func(t *testing.T) {
		f := newAutoFixture(t, 1)
		f.autoArchive.idle = time.Hour
		f.autoArchive.retry = time.Hour
		var free atomic.Int64
		free.Store(defaultReserve)
		var probes atomic.Int32
		f.autoArchive.space = func(string) (bool, int64, int64) {
			probes.Add(1)
			return true, free.Load(), 100_000_000_000
		}
		f.call("archive/auto", autoEnable(f.preview().AutoID), 200, nil)
		f.wait("low_space", 1)

		before := probes.Load()
		free.Store(defaultReserve + 1_000_000)
		f.wakeAutoArchive()
		time.Sleep(50 * time.Millisecond)
		if got := f.status(); got.State != "low_space" || probes.Load() != before || len(f.hub.ListJobs()) != 0 {
			t.Fatalf("wake bypassed low_space backoff: status=%+v probes=%d->%d jobs=%d", got, before, probes.Load(), len(f.hub.ListJobs()))
		}
	})

	t.Run("does_not_bypass_retry_backoff", func(t *testing.T) {
		f := newAutoFixture(t, 1)
		f.autoArchive.idle = time.Hour
		f.autoArchive.retry = time.Hour
		p := f.preview()
		if err := os.WriteFile(f.photo(0), []byte("modified 0"), 0600); err != nil {
			t.Fatal(err)
		}
		f.call("archive/auto", autoEnable(p.AutoID), 200, nil)
		f.wait("retry", 1)

		if err := os.WriteFile(f.photo(0), []byte("original 0"), 0600); err != nil {
			t.Fatal(err)
		}
		f.wakeAutoArchive()
		time.Sleep(50 * time.Millisecond)
		if got := f.status(); got.State != "retry" || len(f.hub.ListJobs()) != 1 {
			t.Fatalf("wake bypassed retry backoff: status=%+v jobs=%d", got, len(f.hub.ListJobs()))
		}
	})
}
