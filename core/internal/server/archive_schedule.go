package server

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/connector"
	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/planner"
	hruntime "github.com/zhoushoujianwork/rollmori/core/internal/runtime"
)

func waitAutoCooldown(ctx context.Context, d time.Duration, wake <-chan struct{}) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	case <-wake:
		return ctx.Err() == nil
	}
}

// A single worker owns the retry state for this authorization. A replaced
// authorization can never inherit a stale worker's status or current job ID.
func (s *Server) runAutoArchive(ctx context.Context, grant *autoAuthorization) {
	a := &s.autoArchive
	delay, backoff := a.first, a.retry
	var wake <-chan struct{}
	for waitAutoCooldown(ctx, delay, wake) {
		a.mu.Lock()
		if ctx.Err() != nil || a.grant != grant {
			a.mu.Unlock()
			return
		}
		pending := a.status.Pending
		a.status.State, a.status.Next, a.status.Error = "checking", nil, ""
		a.mu.Unlock()

		state := s.autoCycle(ctx, grant, &pending)

		a.mu.Lock()
		if ctx.Err() != nil || a.grant != grant {
			a.mu.Unlock()
			return
		}
		if state == "changed" || state == "paused" {
			_ = s.stopAutoLocked(state)
			a.mu.Unlock()
			return
		}
		var msg string
		wake = nil
		switch state {
		case "offline":
			delay, msg = a.retry, autoOffline
		case "low_space":
			delay, msg = a.idle, autoLowSpace
		case "retry":
			delay, msg = backoff, autoRetry
			backoff = min(2*backoff, 15*time.Minute)
		case "idle":
			delay, backoff, wake = a.idle, a.retry, a.wakeChanLocked()
		default:
			delay, backoff = a.wait, a.retry
		}
		next := time.Now().UTC().Add(delay)
		a.status = autoStatus{
			Enabled:        true,
			State:          state,
			Pending:        pending,
			Reserve:        grant.Reserve,
			MaxConcurrency: autoTargetMaxConcurrency(grant.Settings.TargetLocation),
			Next:           &next,
			Error:          msg,
		}
		a.mu.Unlock()
	}
}

// A missing disk is transient. A different disk, changed source set or edited
// selection rule invalidates authorization, even if the path still exists.
func (s *Server) checkAutoScope(grant *autoAuthorization) (domain.ArchiveConfig, string) {
	cfg, err := s.db.GetArchiveConfig()
	if err != nil {
		return cfg, "retry"
	}
	if !grant.matches(cfg) {
		return cfg, "changed"
	}
	scope, err := planner.InspectAutoScope(s.db, cfg)
	if errors.Is(err, planner.ErrAutoOffline) {
		return cfg, "offline"
	}
	if err != nil || scope != grant.Scope {
		return cfg, "changed"
	}
	return cfg, ""
}

// Give manual jobs priority. Never enqueue speculative background transfers
// behind an existing manual archive or cleanup.
func (s *Server) autoCycle(ctx context.Context, grant *autoAuthorization, pending *int) string {
	select {
	case s.ioSem <- struct{}{}:
		defer func() { <-s.ioSem }()
	default:
		return "waiting"
	}
	if ctx.Err() != nil {
		return "paused"
	}
	cfg, state := s.checkAutoScope(grant)
	if state != "" {
		return state
	}
	a := &s.autoArchive
	// Drain any pending wake right before planning so photos ingested while
	// this continuous run is active immediately trigger a follow-up check.
	a.drainWake()
	s.archiveScope.RLock()
	defer s.archiveScope.RUnlock()
	plans, err := planner.BuildArchiveTargets(s.db, cfg)
	if err == nil {
		_, err = s.reconcileArchive(ctx, cfg, plans)
	}
	if err != nil || len(plans) != 1 {
		return "retry"
	}
	if ctx.Err() != nil {
		return "paused"
	}
	work, total, minRequired := planner.AutoPlan(plans[0])
	*pending = total
	if total == 0 {
		return "idle"
	}
	if len(work.Items) == 0 || work.TargetKind != domain.SourceLocal || work.TargetLocation != cfg.TargetLocation {
		return "retry"
	}
	if _, state := s.checkAutoScope(grant); state != "" {
		return state
	}
	online, free, _ := a.space(cfg.TargetLocation)
	if !online {
		return "offline"
	}
	if free < grant.Reserve || minRequired < 0 || minRequired > free-grant.Reserve {
		return "low_space"
	}

	targets := []hruntime.ArchiveTarget{{TargetKind: string(work.TargetKind), TargetLocation: work.TargetLocation, TotalItems: len(work.Items), Status: "pending"}}
	var activeJobID atomic.Value
	limiter := hruntime.NewAdaptiveLimiter(hruntime.AdaptiveOptions{
		Kind:       hruntime.WorkloadLocalAuto,
		TargetPath: cfg.TargetLocation,
		TotalItems: len(work.Items),
		OtherActiveJobs: func() int {
			id, _ := activeJobID.Load().(string)
			return s.hub.ActiveJobCount(id)
		},
	})
	initSnap := limiter.Snapshot()

	a.mu.Lock()
	if ctx.Err() != nil || a.grant != grant {
		a.mu.Unlock()
		return "paused"
	}
	job, jobCtx, busy := s.hub.StartJobWithProgress("archive_align", "自动归档", "archive-targets", func(j *hruntime.ScanJob) {
		j.ArchiveAuto = true
		j.PlanID = work.ID
		j.Concurrency = initSnap.Concurrency
		j.MaxConcurrency = initSnap.MaxConcurrency
		j.PacingReason = initSnap.Reason
		updateTargets(j, targets)
	})
	if busy {
		a.mu.Unlock()
		return "waiting"
	}
	activeJobID.Store(job.ID)
	a.status.State = "running"
	a.status.Pending = total
	a.status.JobID = job.ID
	a.status.Concurrency = initSnap.Concurrency
	a.status.MaxConcurrency = initSnap.MaxConcurrency
	a.status.PacingReason = initSnap.Reason
	a.mu.Unlock()

	// Cancel the current I/O on disable, a settings edit, or service shutdown.
	stop := context.AfterFunc(ctx, func() { _, _ = s.hub.CancelJob(job.ID) })
	defer stop()
	if ctx.Err() != nil {
		_, _ = s.hub.CancelJob(job.ID)
	}
	preview := archivePreview{ID: work.ID, Plans: []domain.SyncPlan{work}, settings: cfg}
	jobCtx = planner.WithAutoReserve(jobCtx, grant.Reserve, a.space)
	jobCtx = hruntime.WithAdaptiveLimiter(jobCtx, limiter)
	onUpdate := func(cur []hruntime.ArchiveTarget) {
		if len(cur) == 0 {
			return
		}
		t := cur[0]
		rem := max(0, total-t.CopiedCount-t.CompressedCount-t.SkippedExisting-t.SkippedArchived)
		live := limiter.Snapshot()
		a.mu.Lock()
		if a.grant == grant && a.status.JobID == job.ID {
			a.status.Pending = rem
			a.status.Concurrency = live.Concurrency
			a.status.MaxConcurrency = live.MaxConcurrency
			a.status.PacingReason = live.Reason
		}
		a.mu.Unlock()
	}
	final, cause := s.executeArchive(jobCtx, job.ID, &preview, targets, connector.CloudSyncConfig{}, true, onUpdate)
	target := targets[0]
	*pending = max(0, total-target.CopiedCount-target.CompressedCount-target.SkippedExisting-target.SkippedArchived)
	switch final {
	case hruntime.JobCancelled:
		return "paused"
	case hruntime.JobFailed:
		online, free, _ := a.space(cfg.TargetLocation)
		if !online || errors.Is(cause, planner.ErrAutoOffline) {
			return "offline"
		}
		if free < grant.Reserve || errors.Is(cause, planner.ErrAutoLowSpace) {
			return "low_space"
		}
		return "retry"
	}
	if *pending == 0 {
		return "idle"
	}
	return "waiting"
}
