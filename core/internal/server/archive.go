package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strings"

	"github.com/zhoushoujianwork/rollmori/core/internal/connector"
	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/planner"
	hruntime "github.com/zhoushoujianwork/rollmori/core/internal/runtime"
)

func cloudConnection(cloud *domain.ArchiveCloud, id, secret string) connector.CloudSyncConfig {
	if cloud == nil {
		return connector.CloudSyncConfig{}
	}
	return connector.CloudSyncConfig{
		Endpoint:                cloud.Endpoint,
		Region:                  cloud.Region,
		Bucket:                  cloud.Bucket,
		Prefix:                  cloud.Prefix,
		PathStyle:               cloud.PathStyle,
		AccessKeyID:             id,
		SecretAccessKey:         secret,
		DefaultStorageClass:     cloud.DefaultStorageClass,
		RequireLocalPreview:     cloud.RequireLocalPreview,
		UploadStandardThumbnail: cloud.UploadStandardThumbnail,
		LifecycleRules:          slices.Clone(cloud.LifecycleRules),
	}
}

func validateDestinations(cfg *domain.ArchiveConfig) error {
	cfg.CloudLocation = ""
	if c := cfg.Cloud; c != nil {
		c.Endpoint = strings.TrimRight(strings.TrimSpace(c.Endpoint), "/")
		c.Bucket = strings.TrimSpace(c.Bucket)
		c.Region = strings.TrimSpace(c.Region)
		if c.Endpoint == "" && c.Bucket == "" {
			cfg.Cloud = nil
		} else {
			if c.Region == "" {
				c.Region = "oss-cn-hangzhou"
			}
			if strings.TrimSpace(c.DefaultStorageClass) != "" {
				canon, ok := connector.CanonicalStorageClass(c.DefaultStorageClass)
				if !ok {
					return fmt.Errorf("unsupported default_storage_class %q", c.DefaultStorageClass)
				}
				c.DefaultStorageClass = canon
			}
			if len(c.LifecycleRules) > 0 {
				if _, err := connector.ValidateLifecycleRules(c.LifecycleRules); err != nil {
					return err
				}
			}
			location, err := connector.ArchiveS3Location(cloudConnection(c, "", ""))
			if err != nil {
				return err
			}
			c.Prefix = strings.TrimSuffix(c.Prefix, "/")
			cfg.CloudLocation = location
		}
	}
	cfg.TargetLocation = strings.TrimSpace(cfg.TargetLocation)
	switch cfg.TargetKind {
	case domain.SourceLocal:
		// Saving only the family ledger's destination is also allowed.
	case domain.ArchiveBoth, domain.SourceS3OSS:
		if cfg.Cloud == nil {
			return errors.New("set up a cloud destination first")
		}
		if cfg.TargetKind == domain.ArchiveBoth && cfg.TargetLocation == "" {
			return errors.New("choose a local directory for dual backup")
		}
	default:
		return errors.New("unsupported archive destination")
	}
	if cfg.TargetLocation != "" && (!filepath.IsAbs(cfg.TargetLocation) || strings.Contains(cfg.TargetLocation, "://")) {
		return errors.New("choose an absolute local archive directory")
	}
	return nil
}

func normalizeArchiveCloudStorageClass(sc string) string {
	s := strings.TrimSpace(sc)
	if s == "" || strings.EqualFold(s, "Standard") {
		return "Standard"
	}
	return s
}

func sameArchiveCloud(a, b *domain.ArchiveCloud) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	reqLocalA := a.RequireLocalPreview == nil || *a.RequireLocalPreview
	reqLocalB := b.RequireLocalPreview == nil || *b.RequireLocalPreview
	return a.Endpoint == b.Endpoint &&
		a.Region == b.Region &&
		a.Bucket == b.Bucket &&
		a.Prefix == b.Prefix &&
		a.PathStyle == b.PathStyle &&
		normalizeArchiveCloudStorageClass(a.DefaultStorageClass) == normalizeArchiveCloudStorageClass(b.DefaultStorageClass) &&
		reqLocalA == reqLocalB &&
		a.UploadStandardThumbnail == b.UploadStandardThumbnail &&
		slices.Equal(a.LifecycleRules, b.LifecycleRules)
}

// Equality checks only confirmed settings. Counts, mount status and timestamps
// can legitimately change while the user examines a preview.
func sameArchiveSettings(a, b domain.ArchiveConfig) bool {
	return a.TargetKind == b.TargetKind && a.TargetLocation == b.TargetLocation &&
		a.ScreenshotMode == b.ScreenshotMode && a.ScreenshotMaxEdge == b.ScreenshotMaxEdge &&
		a.ScreenshotQuality == b.ScreenshotQuality && a.BurstMode == b.BurstMode &&
		a.KeepOneSource == b.KeepOneSource &&
		sameArchiveCloud(a.Cloud, b.Cloud)
}

// One replaceable dry-run per desktop Core bounds memory for large libraries.
// The full plans stay here and cannot be edited by a client or individually
// applied using legacy plan IDs. No credentials are retained with a preview.
type archivePreview struct {
	repairTarget   *planner.RepairTarget
	RepairSourceID string       `json:"repair_source_id,omitempty"`
	RepairGroup    string       `json:"repair_group,omitempty"`
	Pull           *pullPreview `json:"pull,omitempty"`
	pullConfirmed  bool
	AutoID         string            `json:"auto_preview_id,omitempty"`
	Trial          bool              `json:"trial,omitempty"`
	ID             string            `json:"preview_id"`
	Plans          []domain.SyncPlan `json:"plans"`
	settings       domain.ArchiveConfig
}

func (s *Server) archiveRoutes() {
	s.existingBackupRoutes()
	s.mux.HandleFunc("GET /api/archive/advice", func(w http.ResponseWriter, r *http.Request) {
		if !localAutoRequest(r) {
			writeJSON(w, 403, map[string]string{"error": "local request required"})
			return
		}
		advice, _, err := planner.ArchiveAdvice(r.Context(), s.db, nil, "", "")
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": "archive advice unavailable"})
			return
		}
		writeJSON(w, 200, advice)
	})
	s.mux.HandleFunc("GET /api/archive/coverage", func(w http.ResponseWriter, r *http.Request) {
		if !localAutoRequest(r) {
			writeJSON(w, 403, map[string]string{"error": "local request required"})
			return
		}
		sources, err := s.db.SourceArchiveCoverage(r.Context())
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"sources": sources})
	})
	s.mux.HandleFunc("GET /api/archive/auto", s.handleArchiveAuto)
	s.mux.HandleFunc("POST /api/archive/auto", s.handleArchiveAuto)
	s.mux.HandleFunc("POST /api/archive/preview", s.previewArchive)
	s.mux.HandleFunc("POST /api/jobs/archive", s.startArchive)
}

func (s *Server) previewArchive(w http.ResponseWriter, r *http.Request) {
	var req struct {
		RepairSourceID json.RawMessage      `json:"repair_source_id"`
		RepairGroup    json.RawMessage      `json:"repair_group"`
		Trial          bool                 `json:"trial,omitempty"`
		Config         domain.ArchiveConfig `json:"config"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, 400, map[string]string{"error": "archive config is required"})
		return
	}
	cfg, err := s.db.GetArchiveConfig()
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	if req.Trial && cfg.TargetKind != domain.SourceLocal {
		writeJSON(w, 400, map[string]string{"error": "trial requires a local archive destination"})
		return
	}
	if !cfg.Configured || !sameArchiveSettings(req.Config, cfg) {
		writeJSON(w, 409, map[string]string{"error": "save the current archive settings before previewing"})
		return
	}
	if err := validateDestinations(&cfg); err != nil {
		writeJSON(w, 400, map[string]string{"error": err.Error()})
		return
	}
	var sourceID, group string
	repair := req.RepairSourceID != nil || req.RepairGroup != nil
	if repair {
		if !localAutoRequest(r) {
			writeJSON(w, 403, map[string]string{"error": "local request required"})
			return
		}
		// Explicit null or blank fields must never fall through to a full preview.
		if req.Trial || json.Unmarshal(req.RepairSourceID, &sourceID) != nil || strings.TrimSpace(sourceID) == "" ||
			json.Unmarshal(req.RepairGroup, &group) != nil || !domain.ValidRepairGroup(group) ||
			(cfg.TargetKind != domain.SourceLocal && cfg.TargetKind != domain.ArchiveBoth) || cfg.TargetLocation == "" {
			writeJSON(w, 400, map[string]string{"error": "repair requires a local destination, source and valid repair group"})
			return
		}
	}
	var plans []domain.SyncPlan
	var grant *autoAuthorization
	if repair {
		plans, err = planner.BuildLocalRepair(r.Context(), s.db, cfg, sourceID, group)
	} else if req.Trial {
		plans, err = planner.BuildLocalArchiveTrial(s.db, cfg)
	} else {
		if cfg.TargetKind == domain.SourceLocal && localAutoRequest(r) {
			if scope, err := planner.InspectAutoScope(s.db, cfg); err == nil {
				grant = &autoAuthorization{Settings: cfg, Scope: scope}
			}
		}
		plans, err = planner.BuildArchiveTargets(s.db, cfg)
	}
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	s.archiveScope.RLock()
	defer s.archiveScope.RUnlock()
	reconcileCfg := cfg
	if repair {
		// Apply local deletion marks without building a cloud pull or upload.
		reconcileCfg.TargetKind = domain.SourceLocal
	}
	pull, err := s.reconcileArchive(r.Context(), reconcileCfg, plans)
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	var eligible int
	if pull != nil {
		eligible = pull.Count
	}
	for _, plan := range plans {
		eligible += plan.CopyCount + plan.CompressCount + plan.QuarantineCount
	}
	if r.Context().Err() != nil {
		return
	}
	preview := &archivePreview{RepairSourceID: sourceID, RepairGroup: group, Pull: pull, ID: plans[0].ID, Plans: plans, settings: cfg, Trial: req.Trial}
	if repair && eligible > 0 {
		preview.repairTarget, err = planner.InspectRepairTarget(plans[0].TargetLocation)
		if err != nil {
			writeJSON(w, 409, map[string]string{"error": "备份目录不可用，请重新选择后预览。"})
			return
		}
	}
	if eligible == 0 {
		// An empty or fully skipped preview has no write authorization.
		preview.ID = ""
		s.archivePreview.Store(nil)
	} else {
		s.archivePreview.Store(preview)
	}
	// Bound JSON size and show actual transfers before skipped items.
	summary := archivePreview{RepairSourceID: sourceID, RepairGroup: group, Pull: pull, ID: preview.ID, Plans: slices.Clone(plans), Trial: preview.Trial}
	if localAutoRequest(r) {
		if grant != nil {
			_, eligible, _ = planner.AutoPlan(plans[0])
		}
		summary.AutoID = s.autoArchive.offer(grant, eligible, preview.ID)
	}
	for i, plan := range plans {
		sample := make([]domain.SyncPlanItem, 0, min(100, len(plan.Items)))
		for _, item := range plan.Items {
			if (item.Action == domain.ActionArchiveCopy || item.Action == domain.ActionArchiveCompress || item.Action == domain.ActionQuarantine) && item.TargetRelPath != "" {
				sample = append(sample, item)
				if len(sample) == 100 {
					break
				}
			}
		}
		if len(sample) == 0 {
			sample = plan.Items[:min(100, len(plan.Items))]
		}
		summary.Plans[i].Items = sample
	}
	writeJSON(w, http.StatusOK, summary)
}

func (s *Server) startArchive(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Trial           bool   `json:"trial,omitempty"`
		ID              string `json:"preview_id"`
		Confirm         bool   `json:"confirm"`
		Downloads       bool   `json:"confirm_downloads"`
		AccessKeyID     string `json:"access_key_id"`
		SecretAccessKey string `json:"secret_access_key"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || !req.Confirm || req.ID == "" {
		writeJSON(w, 400, map[string]string{"error": "preview_id and confirm=true are required"})
		return
	}
	preview := s.archivePreview.Load()
	cfg, err := s.db.GetArchiveConfig()
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	if preview == nil || preview.ID != req.ID || preview.Trial != req.Trial || !sameArchiveSettings(preview.settings, cfg) {
		writeJSON(w, 409, map[string]string{"error": "archive preview expired or settings changed; preview again"})
		return
	}
	var dest connector.CloudSyncConfig
	if preview.RepairSourceID != "" {
		if !localAutoRequest(r) {
			writeJSON(w, 403, map[string]string{"error": "local request required"})
			return
		}
		if req.Downloads || req.AccessKeyID != "" || req.SecretAccessKey != "" {
			writeJSON(w, 400, map[string]string{"error": "local repair does not use cloud access"})
			return
		}
		// A new scan, a changed source, or a completed backup can invalidate the
		// selection. Never expand the confirmed plan to include new arrivals.
		plans, err := planner.BuildLocalRepair(r.Context(), s.db, cfg, preview.RepairSourceID, preview.RepairGroup)
		if err == nil {
			cfg.TargetKind = domain.SourceLocal
			_, err = s.reconcileArchive(r.Context(), cfg, plans)
		}
		if err != nil || len(plans) != 1 || !preview.repairTarget.Matches(plans[0].TargetLocation) || !slices.Equal(plans[0].Items, preview.Plans[0].Items) {
			writeJSON(w, 409, map[string]string{"error": "repair scope changed; preview again"})
			return
		}
	} else if cfg.TargetKind != domain.SourceLocal {
		ak := strings.TrimSpace(req.AccessKeyID)
		sk := strings.TrimSpace(req.SecretAccessKey)
		dest = cloudConnection(cfg.Cloud, ak, sk)
		if ak == "" || sk == "" {
			if vak, vsk, ok := s.s3Store().ResolveForDestination(dest); ok {
				dest.AccessKeyID = vak
				dest.SecretAccessKey = vsk
			}
		}
		if dest.AccessKeyID == "" || dest.SecretAccessKey == "" {
			writeJSON(w, 400, map[string]string{"error": "S3 credentials are required"})
			return
		}
	}
	if preview.Pull != nil && preview.Pull.Count > 0 && !req.Downloads {
		writes := 0
		for _, plan := range preview.Plans {
			writes += plan.CopyCount + plan.QuarantineCount + plan.CompressCount
		}
		if writes == 0 {
			writeJSON(w, 400, map[string]string{"error": "confirm_downloads is required for a download-only preview"})
			return
		}
	}
	s.archiveScope.RLock()
	if !s.archivePreview.CompareAndSwap(preview, nil) {
		s.archiveScope.RUnlock()
		writeJSON(w, 409, map[string]string{"error": "archive preview already used; preview again"})
		return
	}
	preview.pullConfirmed = req.Downloads && preview.Pull != nil && preview.Pull.Count > 0
	targets := make([]hruntime.ArchiveTarget, len(preview.Plans))
	for i, p := range preview.Plans {
		targets[i] = hruntime.ArchiveTarget{TargetKind: string(p.TargetKind), TargetLocation: p.TargetLocation, TotalItems: len(p.Items), Status: "pending"}
		if p.TargetKind == domain.SourceLocal && preview.pullConfirmed {
			targets[i].TotalItems += preview.Pull.Count
		}
	}
	job, ctx, already := s.hub.StartJobWithProgress("archive_align", "归档同步", "archive-targets", func(j *hruntime.ScanJob) {
		j.PlanID = preview.ID
		j.ArchiveTrial = preview.Trial
		j.ArchiveRepairSourceID = preview.RepairSourceID
		j.ArchiveRepairGroup = preview.RepairGroup
		updateTargets(j, targets)
	})
	if already {
		s.archiveScope.RUnlock()
		writeJSON(w, 409, map[string]string{"error": "an archive job is already running"})
		return
	}
	go func() { defer s.archiveScope.RUnlock(); s.runArchive(ctx, job.ID, preview, targets, dest) }()
	writeJSON(w, http.StatusAccepted, job)
}

func updateTargets(job *hruntime.ScanJob, targets []hruntime.ArchiveTarget) {
	// Hub readers and SSE consumers retain snapshots after the lock is released.
	job.ArchiveTargets = slices.Clone(targets)
	job.TotalItems, job.ProcessedItems, job.CopiedCount, job.CompressedCount = 0, 0, 0, 0
	job.SkippedExisting, job.SkippedArchived, job.SkippedNonLocal, job.BytesWritten, job.BytesSaved = 0, 0, 0, 0, 0
	for _, t := range targets {
		job.TotalItems += t.TotalItems
		job.ProcessedItems += t.ProcessedItems
		job.CopiedCount += t.CopiedCount
		job.CompressedCount += t.CompressedCount
		job.SkippedExisting += t.SkippedExisting
		job.SkippedArchived += t.SkippedArchived
		job.SkippedNonLocal += t.SkippedNonLocal
		job.BytesWritten += t.BytesWritten
		job.BytesSaved += t.BytesSaved
	}
}

func (s *Server) runArchive(ctx context.Context, id string, preview *archivePreview, targets []hruntime.ArchiveTarget, dest connector.CloudSyncConfig) {
	if s.acquireBackgroundSlot(ctx, s.ioSem, id, "等待其他归档或清理任务完成…") {
		defer func() { <-s.ioSem }()
	}
	s.executeArchive(ctx, id, preview, targets, dest, preview.RepairSourceID == "" && !preview.Trial && (preview.Pull == nil || (preview.Pull.Cold+preview.Pull.Deleted+preview.Pull.Unverified == 0 && (preview.Pull.Count == 0 || preview.pullConfirmed))), nil)
}

// The caller either owns the I/O slot or has already been cancelled. Auto
// holds the slot across planning and execution to avoid a stale work queue.
func (s *Server) executeArchive(ctx context.Context, id string, preview *archivePreview, targets []hruntime.ArchiveTarget, dest connector.CloudSyncConfig, markAligned bool, onUpdate func([]hruntime.ArchiveTarget)) (hruntime.JobStatus, error) {
	final := hruntime.JobCompleted
	var cause error
	var failures []string
	var activeLimiter *hruntime.AdaptiveLimiter
	publish := func(name string) {
		var snap hruntime.PacingSnapshot
		if activeLimiter != nil {
			snap = activeLimiter.Snapshot()
		}
		s.hub.UpdateJob(id, func(j *hruntime.ScanJob) {
			updateTargets(j, targets)
			j.CurrentFile = name
			if snap.MaxConcurrency > 0 {
				j.Concurrency = snap.Concurrency
				j.MaxConcurrency = snap.MaxConcurrency
				j.PacingReason = snap.Reason
			}
		})
		if onUpdate != nil {
			onUpdate(targets)
		}
	}
	if ctx.Err() == nil {
		for i, p := range preview.Plans {
			if ctx.Err() != nil {
				break
			}
			legCtx := ctx
			legLimiter := hruntime.AdaptiveLimiterFromContext(ctx)
			if legLimiter == nil {
				switch p.TargetKind {
				case domain.SourceLocal:
					legLimiter = hruntime.NewAdaptiveLimiter(hruntime.AdaptiveOptions{
						Kind:            hruntime.WorkloadLocalManual,
						TargetPath:      p.TargetLocation,
						TotalItems:      len(p.Items),
						OtherActiveJobs: func() int { return s.hub.ActiveJobCount(id) },
					})
				case domain.SourceS3OSS:
					legLimiter = hruntime.NewAdaptiveLimiter(hruntime.AdaptiveOptions{
						Kind:            hruntime.WorkloadCloudS3,
						TargetPath:      p.TargetLocation,
						TotalItems:      len(p.Items),
						OtherActiveJobs: func() int { return s.hub.ActiveJobCount(id) },
					})
				}
				if legLimiter != nil {
					legCtx = hruntime.WithAdaptiveLimiter(ctx, legLimiter)
				}
			}
			activeLimiter = legLimiter
			target := &targets[i]
			target.Status = hruntime.JobRunning
			if p.TargetKind == domain.SourceLocal {
				target.Direction = "local"
			} else if p.TargetKind == domain.SourceS3OSS {
				target.Direction = "upload"
			}
			publish("")
			progress := func(n int, name string, res domain.ApplyResult) {
				target.ProcessedItems = n
				target.CopiedCount = res.CopiedCount + res.QuarantinedCount
				target.CompressedCount = res.CompressedCount
				target.SkippedArchived = res.SkippedArchived
				target.SkippedExisting = res.SkippedExisting
				target.SkippedNonLocal = res.SkippedNonLocal
				target.BytesWritten = res.BytesWritten
				target.BytesSaved = res.BytesSaved
				publish(name)
			}
			var result domain.ApplyResult
			var err error
			switch p.TargetKind {
			case domain.SourceLocal:
				if online, _, _ := connector.VolumeSpaceForPath(p.TargetLocation); !online {
					err = errors.New("local archive volume is offline")
					break
				}
				// The destination can be replaced while waiting for the I/O slot.
				if preview.RepairSourceID != "" && !preview.repairTarget.Matches(p.TargetLocation) {
					err = errors.New("备份目录已变化，请重新预览。")
					break
				}
				result, err = planner.ApplyLocalTarget(legCtx, s.db, p, true, func(v planner.ApplyProgress) {
					progress(v.ProcessedItems, v.CurrentFile, domain.ApplyResult{CopiedCount: v.CopiedCount, CompressedCount: v.CompressedCount,
						SkippedArchived: v.SkippedArchived, SkippedExisting: v.SkippedExisting, SkippedNonLocal: v.SkippedNonLocal,
						BytesWritten: v.BytesWritten, BytesSaved: v.BytesSaved})
				})
				if err == nil && len(result.Errors) == 0 && preview.pullConfirmed {
					target.Direction = "download"
					publish("")
					err = s.applyPull(legCtx, preview, dest, len(p.Items), &result, progress)
				}
			case domain.SourceS3OSS:
				result, err = connector.ArchiveToS3(legCtx, s.db, p, dest, true, progress)
			}
			if err == nil && len(result.Errors) > 0 {
				err = errors.New(result.Errors[0])
			}
			switch {
			case ctx.Err() != nil:
				target.Status = hruntime.JobCancelled
			case err != nil:
				cause = err
				target.Status = hruntime.JobFailed
				target.Error = err.Error()
				failures = append(failures, fmt.Sprintf("%s: %s", p.TargetKind, err))
				final = hruntime.JobFailed
			default:
				target.Status = hruntime.JobCompleted
				target.ProcessedItems = len(p.Items)
			}
			progress(target.ProcessedItems, "", result)
		}
	}
	if ctx.Err() != nil {
		final = hruntime.JobCancelled
		for i := range targets {
			if targets[i].Status == "pending" {
				targets[i].Status = hruntime.JobCancelled
			}
		}
	}
	if final == hruntime.JobCompleted && markAligned {
		if err := s.db.MarkTargetsAligned(preview.settings, preview.ID); err != nil {
			cause = err
			final = hruntime.JobFailed
			failures = append(failures, err.Error())
		}
	}
	s.hub.FinishJob(id, final, strings.Join(failures, "; "), func(j *hruntime.ScanJob) { updateTargets(j, targets) })
	if final == hruntime.JobCompleted {
		s.notifyFamilyLibraryChanged()
		s.hub.RecordLedgerMutation("plan_applied", "ui", map[string]any{"job_id": id, "plan_id": preview.ID, "status": final, "archive_targets": targets})
	}
	return final, cause
}
