package server

import (
	"context"
	"errors"
	"time"

	"github.com/zhoushoujianwork/homeroll/core/internal/connector"
	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
	"github.com/zhoushoujianwork/homeroll/core/internal/planner"
	hruntime "github.com/zhoushoujianwork/homeroll/core/internal/runtime"
)

func waitAutoArchiveCooldown(ctx context.Context, d time.Duration, wake <-chan struct{}) bool {
	if d <= 0 {
		return true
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

// A single worker owns the retry cursor for this authorization. A replaced
// authorization can never inherit a stale worker's status or current job ID.
func (s *Server) runAutoArchive(ctx context.Context, grant *autoAuthorization, wake <-chan struct{}) {
	a := &s.autoArchive
	delay, backoff := a.first, a.retry
	offset := 0
	for waitAutoArchiveCooldown(ctx, delay, wake) {
		a.mu.Lock()
		if ctx.Err() != nil || a.grant != grant {
			a.mu.Unlock()
			return
		}
		pending := a.status.Pending
		a.status.State, a.status.Next, a.status.Error = "checking", nil, ""
		a.mu.Unlock()

		state := s.autoCycle(ctx, grant, &offset, &pending)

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
		switch state {
		case "offline":
			delay, msg = a.retry, autoOffline
		case "low_space":
			delay, msg = a.idle, autoLowSpace
		case "retry":
			delay, msg = backoff, autoRetry
			backoff = min(2*backoff, 15*time.Minute)
		case "idle":
			delay, backoff = a.idle, a.retry
		default:
			delay, backoff = a.batch, a.retry
		}
		next := time.Now().UTC().Add(delay)
		a.status = autoStatus{Enabled: true, State: state, Pending: pending, Reserve: grant.Reserve, Next: &next, Error: msg}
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
func (s *Server) autoCycle(ctx context.Context, grant *autoAuthorization, offset, pending *int) string {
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
	plans, err := planner.BuildArchiveTargets(s.db, cfg)
	if err != nil || len(plans) != 1 {
		return "retry"
	}
	if ctx.Err() != nil {
		return "paused"
	}
	batch, total, required := planner.AutoBatch(plans[0], *offset)
	*pending = total
	if total == 0 {
		*offset = 0
		return "idle"
	}
	if len(batch.Items) == 0 || batch.TargetKind != domain.SourceLocal || batch.TargetLocation != cfg.TargetLocation {
		return "retry"
	}
	if _, state := s.checkAutoScope(grant); state != "" {
		return state
	}
	a := &s.autoArchive
	online, free, _ := a.space(cfg.TargetLocation)
	if !online {
		return "offline"
	}
	if free < grant.Reserve || required < 0 || required > free-grant.Reserve {
		return "low_space"
	}

	targets := []hruntime.ArchiveTarget{{TargetKind: string(batch.TargetKind), TargetLocation: batch.TargetLocation, TotalItems: len(batch.Items), Status: "pending"}}
	a.mu.Lock()
	if ctx.Err() != nil || a.grant != grant {
		a.mu.Unlock()
		return "paused"
	}
	job, jobCtx, busy := s.hub.StartJobWithProgress("archive_align", "自动归档", "archive-targets", func(j *hruntime.ScanJob) {
		j.ArchiveAuto = true
		j.PlanID = batch.ID
		updateTargets(j, targets)
	})
	if busy {
		a.mu.Unlock()
		return "waiting"
	}
	a.status.State, a.status.Pending, a.status.JobID = "running", total, job.ID
	a.mu.Unlock()

	// Cancel the current I/O on disable, a settings edit, or service shutdown.
	stop := context.AfterFunc(ctx, func() { _, _ = s.hub.CancelJob(job.ID) })
	defer stop()
	if ctx.Err() != nil {
		_, _ = s.hub.CancelJob(job.ID)
	}
	preview := archivePreview{ID: batch.ID, Plans: []domain.SyncPlan{batch}, settings: cfg}
	jobCtx = planner.WithAutoReserve(jobCtx, grant.Reserve, a.space)
	final, cause := s.executeArchive(jobCtx, job.ID, &preview, targets, connector.CloudSyncConfig{}, len(batch.Items) == total)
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
		// A failed file near the front must not starve later work. Rebuild
		// against the archive ledger on the next tick, skipping prior successes.
		*offset += len(batch.Items)
		return "retry"
	}
	*offset = 0
	if *pending == 0 {
		return "idle"
	}
	return "waiting"
}
