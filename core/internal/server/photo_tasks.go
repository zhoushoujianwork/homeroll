package server

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"net"
	"net/http"
	"slices"
	"sync"
)

type photoTaskStatus string

const (
	photoTaskRunning   photoTaskStatus = "running"
	photoTaskCompleted photoTaskStatus = "completed"
	photoTaskFailed    photoTaskStatus = "failed"
	photoTaskCancelled photoTaskStatus = "cancelled"
)

type photoTaskSnapshot struct {
	ID      string            `json:"id"`
	Status  photoTaskStatus   `json:"status"`
	Events  []json.RawMessage `json:"events"`
	Applied *int64            `json:"applied,omitempty"`
}

type photoTaskResult struct {
	event     any
	failed    bool
	previewID string
	commit    func()
}

// A slot retains one job per kind. Review snapshots retain at most 60 item
// events plus start and finish. Index snapshots replace earlier progress.
type photoTaskSlot struct {
	mu        sync.Mutex
	task      *photoTaskSnapshot
	cancel    context.CancelFunc
	previewID string
	closed    bool
	workers   sync.WaitGroup
}

func (s *photoTaskSlot) snapshotLocked() *photoTaskSnapshot {
	if s.task == nil {
		return nil
	}
	snapshot := *s.task
	snapshot.Events = slices.Clone(s.task.Events)
	return &snapshot
}

func (s *photoTaskSlot) snapshot() *photoTaskSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.snapshotLocked()
}

func (s *photoTaskSlot) start(initial any, keepHistory bool, work func(context.Context, func(any) bool) photoTaskResult, release func()) *photoTaskSnapshot {
	event, err := json.Marshal(initial)
	if err != nil {
		release()
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || (s.task != nil && s.task.Status == photoTaskRunning) {
		release()
		return nil
	}

	ctx, cancel := context.WithCancel(context.Background())
	snapshot := &photoTaskSnapshot{
		ID: rand.Text(), Status: photoTaskRunning, Events: []json.RawMessage{event},
	}
	s.task, s.cancel, s.previewID = snapshot, cancel, ""
	s.workers.Add(1)
	go func() {
		defer s.workers.Done()
		defer cancel()
		result := work(ctx, func(update any) bool {
			raw, err := json.Marshal(update)
			if err != nil {
				return false
			}
			s.mu.Lock()
			defer s.mu.Unlock()
			if ctx.Err() != nil {
				return false
			}
			if keepHistory {
				snapshot.Events = append(snapshot.Events, raw)
			} else {
				snapshot.Events = []json.RawMessage{raw}
			}
			return true
		})

		s.mu.Lock()
		defer s.mu.Unlock()
		defer release()
		s.cancel = nil
		switch {
		case ctx.Err() != nil:
			snapshot.Status = photoTaskCancelled
		case result.failed:
			snapshot.Status = photoTaskFailed
		default:
			snapshot.Status = photoTaskCompleted
			if result.commit != nil {
				result.commit()
			}
			s.previewID = result.previewID
			if !keepHistory {
				snapshot.Events = nil
			}
		}
		if snapshot.Status != photoTaskCancelled {
			if terminal, err := json.Marshal(result.event); err == nil {
				snapshot.Events = append(snapshot.Events, terminal)
			}
		}
	}()
	return s.snapshotLocked()
}

func (s *photoTaskSlot) cancelCurrent(id string) *photoTaskSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.task == nil || s.task.ID != id {
		return nil
	}
	if s.cancel != nil {
		s.cancel()
	}
	return s.snapshotLocked()
}

func (s *photoTaskSlot) markApplied(id string, count int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.task != nil && s.previewID == id {
		s.task.Applied = &count
	}
}

func (s *photoTaskSlot) invalidateReview(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.task != nil && s.previewID != "" && s.previewID != id && s.task.Applied == nil {
		s.task = nil
		s.previewID = ""
	}
}

func (s *photoTaskSlot) close() {
	s.mu.Lock()
	s.closed = true
	if s.cancel != nil {
		s.cancel()
	}
	s.mu.Unlock()
	s.workers.Wait()
}

func localPhotoTaskRequest(w http.ResponseWriter, r *http.Request) bool {
	w.Header().Set("Cache-Control", "no-store")
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || !net.ParseIP(host).IsLoopback() || !allowedOrigin(r.Header.Get("Origin")) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "仅允许本机访问"})
		return false
	}
	return true
}

func (s *Server) photoTaskRoutes() {
	for kind, slot := range map[string]*photoTaskSlot{
		"review": &s.photoReviewTask,
		"index":  &s.photoIndexTask,
	} {
		path := "/api/ai/photo-tasks/" + kind
		s.mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) {
			if localPhotoTaskRequest(w, r) {
				writeJSON(w, 200, slot.snapshot())
			}
		})
		s.mux.HandleFunc("POST "+path+"/cancel", func(w http.ResponseWriter, r *http.Request) {
			var req struct {
				ID string `json:"id"`
			}
			if !localPhotoTaskRequest(w, r) || !decodeReview(w, r, &req) {
				return
			}
			snapshot := slot.cancelCurrent(req.ID)
			if snapshot == nil {
				writeJSON(w, 409, map[string]string{"error": "后台照片任务已更新，请刷新进度"})
				return
			}
			writeJSON(w, 200, snapshot)
		})
	}
}
