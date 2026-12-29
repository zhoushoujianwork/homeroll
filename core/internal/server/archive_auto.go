package server

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"mime"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/connector"
	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/planner"
	hruntime "github.com/zhoushoujianwork/rollmori/core/internal/runtime"
)

const (
	autoSetting          = "archive.local.authorization.v1"
	defaultReserve int64 = 10_000_000_000
	autoSaveError        = "could not save automatic archive authorization"
	autoChanged          = "automatic archive settings changed; preview again"
	autoExpired          = "automatic archive preview expired or settings changed; preview again"
	autoOffline          = "local archive volume is offline"
	autoLowSpace         = "insufficient space for automatic archive"
	autoRetry            = "automatic archive failed; retrying"
)

type autoStatus struct {
	Enabled        bool       `json:"enabled"`
	State          string     `json:"state"`
	Pending        int        `json:"pending"`
	Reserve        int64      `json:"reserve_bytes"`
	Concurrency    int        `json:"concurrency,omitempty"`
	MaxConcurrency int        `json:"max_concurrency,omitempty"`
	PacingReason   string     `json:"pacing_reason,omitempty"`
	Next           *time.Time `json:"next_check_at,omitempty"`
	Error          string     `json:"last_error,omitempty"`
	JobID          string     `json:"job_id,omitempty"`
}

func autoTargetMaxConcurrency(target string) int {
	if strings.TrimSpace(target) == "" {
		return planner.DefaultAutoArchiveConcurrency
	}
	snap := hruntime.NewAdaptiveLimiter(hruntime.AdaptiveOptions{
		Kind:       hruntime.WorkloadLocalAuto,
		TargetPath: target,
	}).Snapshot()
	if snap.MaxConcurrency > 0 {
		return snap.MaxConcurrency
	}
	return planner.DefaultAutoArchiveConcurrency
}

// Only an explicit disposition or this complete authorization is stored in
// local app_settings. The preview token and write plans never survive restart.
type autoAuthorization struct {
	Settings domain.ArchiveConfig `json:"settings"`
	Scope    planner.AutoScope    `json:"scope"`
	Reserve  int64                `json:"reserve_bytes"`
}

type autoOffer struct {
	id       string
	manualID string
	expires  time.Time
	grant    *autoAuthorization
	pending  int
}

type archiveScheduler struct {
	mu       sync.Mutex
	workers  sync.WaitGroup
	closed   bool
	offerNow autoOffer
	status   autoStatus
	grant    *autoAuthorization
	cancel   context.CancelFunc
	wake     chan struct{}

	// Fixed before starting the worker. Tests use a short clock and simulated volume.
	first, wait, idle, retry time.Duration
	space                    func(string) (bool, int64, int64)
}

func (a *archiveScheduler) wakeChanLocked() chan struct{} {
	if a.wake == nil {
		a.wake = make(chan struct{}, 1)
	}
	return a.wake
}

func (a *archiveScheduler) wakeChan() chan struct{} {
	a.mu.Lock()
	ch := a.wakeChanLocked()
	a.mu.Unlock()
	return ch
}

func (a *archiveScheduler) drainWake() {
	ch := a.wakeChan()
	for {
		select {
		case <-ch:
		default:
			return
		}
	}
}

func (s *Server) wakeAutoArchive() {
	a := &s.autoArchive
	a.mu.Lock()
	if a.closed || a.grant == nil {
		a.mu.Unlock()
		return
	}
	ch := a.wakeChanLocked()
	a.mu.Unlock()
	select {
	case ch <- struct{}{}:
	default:
	}
}

func (a *archiveScheduler) close() {
	a.mu.Lock()
	a.closed = true
	if a.cancel != nil {
		a.cancel()
	}
	a.mu.Unlock()
	a.workers.Wait()
}

func (a *archiveScheduler) offer(grant *autoAuthorization, pending int, manualID string) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.offerNow = autoOffer{}
	if grant != nil && !a.closed {
		a.offerNow = autoOffer{id: "auto_" + rand.Text(), manualID: manualID, expires: time.Now().Add(15 * time.Minute), grant: grant, pending: pending}
	}
	return a.offerNow.id
}

func localAutoRequest(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || !net.ParseIP(host).IsLoopback() || !allowedOrigin(r.Header.Get("Origin")) {
		return false
	}
	if r.Method == http.MethodPost {
		kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		return kind == "application/json"
	}
	return true
}

func validReserve(n int64) bool { return n == 10_000_000_000 || n == 50_000_000_000 }

func (g *autoAuthorization) matches(cfg domain.ArchiveConfig) bool {
	return cfg.Configured && cfg.TargetKind == domain.SourceLocal && cfg.VolumeName == g.Settings.VolumeName && sameArchiveSettings(cfg, g.Settings)
}

func (s *Server) restoreAutoArchive() {
	a := &s.autoArchive
	a.first, a.wait, a.idle, a.retry = 2*time.Second, 10*time.Second, 5*time.Minute, time.Minute
	a.space = connector.VolumeSpaceForPath
	a.wake = make(chan struct{}, 1)
	a.status = autoStatus{State: "off", Reserve: defaultReserve}
	raw, ok, err := s.db.GetSetting(autoSetting)
	if err != nil {
		a.status.State, a.status.Error = "paused", autoSaveError
		return
	}
	if !ok || raw == "off" {
		return
	}
	if raw == "paused" || raw == "changed" {
		a.status.State = raw
		return
	}
	var grant autoAuthorization
	if json.Unmarshal([]byte(raw), &grant) != nil || !validReserve(grant.Reserve) || !grant.matches(grant.Settings) || grant.Scope == (planner.AutoScope{}) {
		a.status.State, a.status.Error = "changed", autoChanged
		return
	}
	// Do not probe a removable drive or plan library transfers at startup.
	a.startLocked(s, &grant, 0)
}

func (a *archiveScheduler) startLocked(s *Server, grant *autoAuthorization, pending int) {
	ctx, cancel := context.WithCancel(context.Background())
	a.grant, a.cancel = grant, cancel
	ch := a.wakeChanLocked()
	select {
	case <-ch:
	default:
	}
	next := time.Now().UTC().Add(a.first)
	a.status = autoStatus{
		Enabled:        true,
		State:          "waiting",
		Pending:        pending,
		Reserve:        grant.Reserve,
		MaxConcurrency: autoTargetMaxConcurrency(grant.Settings.TargetLocation),
		Next:           &next,
	}
	a.workers.Add(1)
	go func() { defer a.workers.Done(); s.runAutoArchive(ctx, grant) }()
}

func (s *Server) autoArchiveStatus() autoStatus {
	a := &s.autoArchive
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.status
}

// Always cancel in memory first, including when the ledger has become
// unwritable. Fail visibly if we cannot persist a requested stop.
func (s *Server) stopAutoLocked(state string) error {
	a := &s.autoArchive
	if a.cancel != nil {
		a.cancel()
	}
	a.cancel, a.grant = nil, nil
	a.offerNow = autoOffer{}
	a.status = autoStatus{State: state, Reserve: a.status.Reserve}
	if state == "changed" {
		a.status.Error = autoChanged
	}
	err := s.db.SetSetting(autoSetting, state)
	if err != nil {
		a.status.Error = autoSaveError
	}
	return err
}

// Serialize a user's cancellation with the transition to the next batch.
// A late click on an already finished job must not pause a fresh grant.
func (s *Server) cancelAutoJob(w http.ResponseWriter, r *http.Request, id string) bool {
	a := &s.autoArchive
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.grant == nil || a.status.JobID != id {
		return false
	}
	if !localAutoRequest(r) {
		writeJSON(w, 403, map[string]string{"error": "automatic archive requires a trusted local request"})
		return true
	}
	job, err := s.hub.CancelJob(id)
	if err != nil {
		writeJSON(w, 404, map[string]string{"error": err.Error()})
	} else if job.FinishedAt == nil && s.stopAutoLocked("paused") != nil {
		writeJSON(w, 500, map[string]string{"error": autoSaveError})
	} else {
		writeJSON(w, 200, job)
	}
	return true
}

func (s *Server) archiveSettingsSaved(cfg domain.ArchiveConfig) {
	a := &s.autoArchive
	a.mu.Lock()
	defer a.mu.Unlock()
	if p := a.offerNow.grant; p != nil && !p.matches(cfg) {
		a.offerNow = autoOffer{}
	}
	if a.grant != nil && !a.grant.matches(cfg) {
		_ = s.stopAutoLocked("changed")
	}
}

func (s *Server) handleArchiveAuto(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !localAutoRequest(r) {
		writeJSON(w, 403, map[string]string{"error": "automatic archive requires a trusted local request"})
		return
	}
	a := &s.autoArchive
	if r.Method != http.MethodPost {
		a.mu.Lock()
		status := a.status
		a.mu.Unlock()
		writeJSON(w, 200, status)
		return
	}
	var req struct {
		Enabled *bool           `json:"enabled"`
		Confirm bool            `json:"confirm"`
		ID      string          `json:"preview_id"`
		Reserve json.RawMessage `json:"reserve_bytes"`
	}
	if !decodeReview(w, r, &req) {
		return
	}
	if req.Enabled == nil || !req.Confirm || (*req.Enabled && req.ID == "") {
		writeJSON(w, 400, map[string]string{"error": "enabled and confirm=true are required"})
		return
	}
	reserve := defaultReserve
	if req.Reserve != nil {
		var n int64
		if json.Unmarshal(req.Reserve, &n) != nil || !validReserve(n) {
			writeJSON(w, 400, map[string]string{"error": "invalid automatic archive reserve"})
			return
		}
		reserve = n
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		writeJSON(w, 503, map[string]string{"error": "archive service closed"})
		return
	}
	if !*req.Enabled {
		if err := s.stopAutoLocked("off"); err != nil {
			writeJSON(w, 500, map[string]string{"error": autoSaveError})
			return
		}
		writeJSON(w, 200, a.status)
		return
	}
	if a.grant != nil {
		writeJSON(w, 409, map[string]string{"error": "automatic archive is already enabled"})
		return
	}
	p := a.offerNow
	if p.grant == nil || p.id != req.ID || !time.Now().Before(p.expires) {
		writeJSON(w, 409, map[string]string{"error": autoExpired})
		return
	}
	a.offerNow = autoOffer{}
	cfg, err := s.db.GetArchiveConfig()
	if err != nil || !p.grant.matches(cfg) {
		writeJSON(w, 409, map[string]string{"error": autoExpired})
		return
	}
	scope, err := planner.InspectAutoScope(s.db, cfg)
	if errors.Is(err, planner.ErrAutoOffline) {
		writeJSON(w, 503, map[string]string{"error": autoOffline})
		return
	}
	if err != nil || scope != p.grant.Scope {
		writeJSON(w, 409, map[string]string{"error": autoExpired})
		return
	}
	// Both buttons refer to one dry-run. Only one mode may consume it.
	if p.manualID != "" {
		preview := s.archivePreview.Load()
		if preview == nil || preview.ID != p.manualID || !s.archivePreview.CompareAndSwap(preview, nil) {
			writeJSON(w, 409, map[string]string{"error": autoExpired})
			return
		}
	}
	p.grant.Reserve = reserve
	raw, err := json.Marshal(p.grant)
	if err != nil || s.db.SetSetting(autoSetting, string(raw)) != nil {
		writeJSON(w, 500, map[string]string{"error": autoSaveError})
		return
	}
	a.startLocked(s, p.grant, p.pending)
	writeJSON(w, 200, a.status)
}
