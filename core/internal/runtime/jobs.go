package runtime

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sort"
	"time"
)

type JobStatus string

const (
	JobRunning   JobStatus = "running"
	JobCompleted JobStatus = "completed"
	JobCancelled JobStatus = "cancelled"
	JobFailed    JobStatus = "failed"
)

// ArchiveTarget is a per-destination snapshot, including partial failures.
type ArchiveTarget struct {
	Direction       string    `json:"direction,omitempty"`
	TargetKind      string    `json:"target_kind"`
	TargetLocation  string    `json:"target_location"`
	Status          JobStatus `json:"status"`
	TotalItems      int       `json:"total_items"`
	ProcessedItems  int       `json:"processed_items"`
	CopiedCount     int       `json:"copied_count"`
	CompressedCount int       `json:"compressed_count"`
	SkippedExisting int       `json:"skipped_existing"`
	SkippedArchived int       `json:"skipped_archived"`
	SkippedNonLocal int       `json:"skipped_non_local"`
	BytesWritten    int64     `json:"bytes_written"`
	BytesSaved      int64     `json:"bytes_saved,omitempty"`
	Error           string    `json:"error,omitempty"`
}

type ScanJob struct {
	ArchiveRepairSourceID string `json:"archive_repair_source_id,omitempty"`
	ArchiveRepairGroup    string `json:"archive_repair_group,omitempty"`

	ArchiveAuto      bool            `json:"archive_auto,omitempty"`
	ArchiveTrial     bool            `json:"archive_trial,omitempty"`
	ArchiveTargets   []ArchiveTarget `json:"archive_targets,omitempty"`
	ID               string          `json:"id"`
	Kind             string          `json:"kind"`
	SourceName       string          `json:"source_name"`
	Location         string          `json:"location"`
	Status           JobStatus       `json:"status"`
	ScannedFiles     int             `json:"scanned_files"`
	MediaIndexed     int             `json:"media_indexed"`
	NewAssets        int             `json:"new_assets"`
	DuplicateHits    int             `json:"duplicate_hits"`
	SkippedUnchanged int             `json:"skipped_unchanged"`
	BytesHashed      int64           `json:"bytes_hashed"`
	PlanID           string          `json:"plan_id,omitempty"`
	TotalItems       int             `json:"total_items,omitempty"`
	ProcessedItems   int             `json:"processed_items,omitempty"`
	CopiedCount      int             `json:"copied_count,omitempty"`
	CompressedCount  int             `json:"compressed_count,omitempty"`
	SkippedExisting  int             `json:"skipped_existing,omitempty"`
	SkippedArchived  int             `json:"skipped_archived,omitempty"`
	SkippedNonLocal  int             `json:"skipped_non_local,omitempty"`
	BytesWritten     int64           `json:"bytes_written,omitempty"`
	BytesSaved       int64           `json:"bytes_saved,omitempty"`
	TaggedCount      int             `json:"tagged_count,omitempty"`
	TrashedCount     int             `json:"trashed_count,omitempty"`
	SkippedCount     int             `json:"skipped_count,omitempty"`
	ReclaimedBytes   int64           `json:"reclaimed_bytes,omitempty"`
	Queued           bool            `json:"queued,omitempty"`
	Concurrency      int             `json:"concurrency,omitempty"`
	MaxConcurrency   int             `json:"max_concurrency,omitempty"`
	PacingReason     string          `json:"pacing_reason,omitempty"`
	AdviceResult     any             `json:"advice_result,omitempty"`
	CurrentFile      string          `json:"current_file,omitempty"`
	Error            string          `json:"error,omitempty"`
	StartedAt        time.Time       `json:"started_at"`
	UpdatedAt        time.Time       `json:"updated_at"`
	FinishedAt       *time.Time      `json:"finished_at,omitempty"`
}

type managedJob struct {
	job    ScanJob
	cancel context.CancelFunc
}

func newJobID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return "job_" + hex.EncodeToString(b)
}

// StartJob registers a new background scan job and returns its cancellable context.
// If a running job already exists for the same (kind, location), it returns that job and alreadyRunning=true.
func (h *Hub) StartJob(kind, sourceName, location string) (ScanJob, context.Context, bool) {
	return h.StartJobWithProgress(kind, sourceName, location, nil)
}

// StartJobWithProgress initializes all progress fields before the job becomes
// visible in the list or the first event. The initializer must not call the hub.
func (h *Hub) StartJobWithProgress(kind, sourceName, location string, initialize func(*ScanJob)) (ScanJob, context.Context, bool) {
	h.mu.Lock()
	if h.jobs == nil {
		h.jobs = make(map[string]*managedJob)
	}
	for _, mj := range h.jobs {
		if mj.job.Status == JobRunning && mj.job.Kind == kind && mj.job.Location == location {
			existing := mj.job
			h.mu.Unlock()
			return existing, nil, true
		}
	}

	now := time.Now().UTC()
	ctx, cancel := context.WithCancel(context.Background())
	job := ScanJob{
		ID:         newJobID(),
		Kind:       kind,
		SourceName: sourceName,
		Location:   location,
		Status:     JobRunning,
		StartedAt:  now,
		UpdatedAt:  now,
	}
	if initialize != nil {
		initialize(&job)
	}
	h.jobs[job.ID] = &managedJob{job: job, cancel: cancel}
	h.mu.Unlock()

	h.Broadcast(Event{
		Type:    "job_progress",
		Actor:   "core",
		Payload: map[string]any{"job": job},
	})
	return job, ctx, false
}

func (h *Hub) UpdateJob(jobID string, mutate func(j *ScanJob)) {
	h.mu.Lock()
	mj, ok := h.jobs[jobID]
	if !ok || mj.job.Status != JobRunning {
		h.mu.Unlock()
		return
	}
	mutate(&mj.job)
	mj.job.UpdatedAt = time.Now().UTC()
	snap := mj.job
	h.mu.Unlock()

	h.Broadcast(Event{
		Type:    "job_progress",
		Actor:   "core",
		Payload: map[string]any{"job": snap},
	})
}

func (h *Hub) FinishJob(jobID string, status JobStatus, errMsg string, mutate func(j *ScanJob)) {
	h.mu.Lock()
	mj, ok := h.jobs[jobID]
	if !ok {
		h.mu.Unlock()
		return
	}
	if mutate != nil {
		mutate(&mj.job)
	}
	now := time.Now().UTC()
	mj.job.Status = status
	mj.job.Error = errMsg
	mj.job.Queued = false
	mj.job.CurrentFile = ""
	mj.job.UpdatedAt = now
	mj.job.FinishedAt = &now
	if mj.cancel != nil {
		mj.cancel()
		mj.cancel = nil
	}
	snap := mj.job

	// Prune old completed jobs beyond the most recent 12
	var finished []ScanJob
	for _, item := range h.jobs {
		if item.job.Status != JobRunning {
			finished = append(finished, item.job)
		}
	}
	if len(finished) > 12 {
		sort.Slice(finished, func(i, j int) bool {
			return finished[i].UpdatedAt.After(finished[j].UpdatedAt)
		})
		for _, drop := range finished[12:] {
			delete(h.jobs, drop.ID)
		}
	}
	h.mu.Unlock()

	h.Broadcast(Event{
		Type:    "job_completed",
		Actor:   "core",
		Payload: map[string]any{"job": snap},
	})
}

func (h *Hub) CancelJob(jobID string) (ScanJob, error) {
	h.mu.Lock()
	mj, ok := h.jobs[jobID]
	if !ok {
		h.mu.Unlock()
		return ScanJob{}, fmt.Errorf("job not found: %s", jobID)
	}
	if mj.job.Status != JobRunning {
		snap := mj.job
		h.mu.Unlock()
		return snap, nil
	}
	cancel := mj.cancel
	snap := mj.job
	h.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	return snap, nil
}

func (h *Hub) ActiveJobCount(excludeID string) int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	count := 0
	for id, mj := range h.jobs {
		if id != excludeID && mj.job.Status == JobRunning {
			count++
		}
	}
	return count
}

func (h *Hub) ListJobs() []ScanJob {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := make([]ScanJob, 0, len(h.jobs))
	for _, mj := range h.jobs {
		out = append(out, mj.job)
	}
	sort.Slice(out, func(i, j int) bool {
		if (out[i].Status == JobRunning) != (out[j].Status == JobRunning) {
			return out[i].Status == JobRunning
		}
		return out[i].StartedAt.After(out[j].StartedAt)
	})
	return out
}
