package runtime

import (
	"testing"
)

func TestJobLifecycleAndCancellation(t *testing.T) {
	hub := NewHub()

	job, ctx, already := hub.StartJob("local", "媒体库", "/tmp/photos")
	if already || job.Status != JobRunning {
		t.Fatalf("expected new running job, got already=%v job=%+v", already, job)
	}

	// Duplicate start for same location returns existing running job
	dup, _, already2 := hub.StartJob("local", "媒体库", "/tmp/photos")
	if !already2 || dup.ID != job.ID {
		t.Fatalf("expected deduped existing job %s, got already=%v dup=%+v", job.ID, already2, dup)
	}

	hub.UpdateJob(job.ID, func(j *ScanJob) {
		j.ScannedFiles = 42
		j.MediaIndexed = 40
		j.CurrentFile = "IMG_0042.HEIC"
	})

	if _, err := hub.CancelJob(job.ID); err != nil {
		t.Fatalf("CancelJob: %v", err)
	}
	select {
	case <-ctx.Done():
	default:
		t.Fatalf("expected job context to be cancelled")
	}

	hub.FinishJob(job.ID, JobCancelled, "", nil)
	list := hub.ListJobs()
	if len(list) != 1 || list[0].Status != JobCancelled || list[0].MediaIndexed != 40 {
		t.Fatalf("unexpected jobs list: %+v", list)
	}
}
