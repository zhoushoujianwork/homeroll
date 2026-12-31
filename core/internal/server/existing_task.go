package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"sync"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	"github.com/zhoushoujianwork/rollmori/core/internal/planner"
)

const largeTaskKey = "archive.existing.large.v1"
const largeTaskPath = "/api/archive/existing/task"

type largeSelection struct {
	ID     string `json:"task_id"`
	Source string `json:"source_id"`
	Root   string `json:"root"`
}

// Display counts survive a restart, independently of the file identities
// the planner must check again. Never serialize the preview or its token.
type largeBookmark struct {
	largeSelection
	Total   int `json:"total"`
	Matched int `json:"matched"`
}

func (b largeBookmark) save(db *ledger.DB) error {
	data, err := json.Marshal(b)
	if err != nil {
		return err
	}
	return db.SetSetting(largeTaskKey, string(data))
}

type largePreview struct {
	*planner.ExistingPlan
	Token string `json:"preview_id"`
}

type largeStatus struct {
	largeSelection
	State     string        `json:"state"`
	Total     int           `json:"total"`
	Matched   int           `json:"matched"`
	Reused    int           `json:"reused"`
	ReadBytes int64         `json:"read_bytes"`
	Restored  bool          `json:"restored,omitempty"`
	Preview   *largePreview `json:"preview,omitempty"`
}

type largeBackupTask struct {
	// Serialize control commands separately so cancellation can join the reader
	// without holding the progress lock, even while paused.
	control          sync.Mutex
	mu               sync.Mutex
	status           largeStatus
	expires          time.Time
	wake             chan struct{}
	stop             context.CancelFunc
	done             chan struct{}
	closed, applying bool
}

func (t *largeBackupTask) routes(s *Server) {
	db := s.db
	t.status.State = "idle"
	// Only restore the selection and last reported counts. No automatic disk access, no persisted
	// approval token and no assumption that a re-mounted volume is the same.
	if raw, ok, err := db.GetSetting(largeTaskKey); err == nil && ok {
		var sel largeBookmark
		if json.Unmarshal([]byte(raw), &sel) == nil && sel.ID != "" && filepath.IsAbs(sel.Root) {
			if _, err := db.GetSourceByID(sel.Source); err == nil {
				t.status = largeStatus{largeSelection: sel.largeSelection, State: "paused", Total: sel.Total, Matched: sel.Matched, Restored: true}
			}
		}
	}
	handler := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		fail := func(code int, msg string) { writeJSON(w, code, map[string]string{"error": msg}) }
		if !localAutoRequest(r) {
			fail(403, "仅允许本机操作")
			return
		}
		if r.Method == http.MethodGet {
			source := r.URL.Query().Get("source_id")
			if source == "" {
				fail(400, "请选择来源")
				return
			}
			t.mu.Lock()
			t.expire()
			st := t.status
			t.mu.Unlock()
			if st.Source != source {
				st = largeStatus{State: "idle"}
			}
			writeJSON(w, 200, st)
			return
		}
		var req struct {
			largeSelection
			Action string `json:"action"`
		}
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 65536))
		d.DisallowUnknownFields()
		if d.Decode(&req) != nil || d.Decode(&struct{}{}) != io.EOF {
			fail(400, "无效请求")
			return
		}
		switch req.Action {
		case "start":
			if _, err := db.GetSourceByID(req.Source); err != nil || req.ID != "" || !filepath.IsAbs(req.Root) {
				fail(400, "请选择来源和备份目录")
				return
			}
			req.Root = filepath.Clean(req.Root)
		case "pause", "resume", "cancel":
			if req.ID == "" || req.Source != "" || req.Root != "" {
				fail(400, "请指定任务")
				return
			}
		default:
			fail(400, "无效操作")
			return
		}
		st, code := t.command(db, req.Action, req.largeSelection)
		if code == 409 {
			fail(code, "已有任务或核验状态已变化，请刷新后重试")
			return
		}
		if code != 200 {
			fail(code, "无法保存核验进度")
			return
		}
		writeJSON(w, 200, st)
	}
	s.mux.HandleFunc("GET "+largeTaskPath, handler)
	s.mux.HandleFunc("POST "+largeTaskPath, handler)
}

func (t *largeBackupTask) command(db *ledger.DB, action string, sel largeSelection) (largeStatus, int) {
	t.control.Lock()
	defer t.control.Unlock()
	t.mu.Lock()
	defer t.mu.Unlock()
	st := &t.status
	if t.closed || t.applying || (action != "start" && sel.ID != st.ID) {
		return largeStatus{}, 409
	}
	switch action {
	case "start":
		if st.State != "idle" {
			// Another source can supersede an inactive result. A removed
			// source must not strand a paused task with no UI to cancel it.
			if _, err := db.GetSourceByID(st.Source); !errors.Is(err, sql.ErrNoRows) && (st.State == "running" || st.State == "paused" || st.Source == sel.Source) {
				return largeStatus{}, 409
			}
			if !t.clear(db) {
				return largeStatus{}, 500
			}
		}
		sel.ID = newPrefixedPreviewID("verify")
		if (largeBookmark{largeSelection: sel}).save(db) != nil {
			return largeStatus{}, 500
		}
		*st = largeStatus{largeSelection: sel, State: "running"}
		t.launch(db)
	case "pause":
		if st.State != "running" {
			return largeStatus{}, 409
		}
		st.State = "paused"
		t.wake = make(chan struct{})
	case "resume":
		if st.State != "paused" && st.State != "failed" {
			return largeStatus{}, 409
		}
		st.State = "running"
		if t.wake != nil {
			close(t.wake)
			t.wake = nil
		} else {
			t.join()
			st.Total, st.Matched, st.Reused, st.ReadBytes = 0, 0, 0, 0
			st.Restored = false
			t.launch(db)
		}
	case "cancel":
		if !t.clear(db) {
			return largeStatus{}, 500
		}
	}
	return *st, 200
}

// Called under control and mu. Keep the checkpoint on shutdown, but remove
// it on explicit cancellation or successful registration.
func (t *largeBackupTask) join() {
	if t.stop != nil {
		t.stop()
		t.mu.Unlock()
		<-t.done
		t.mu.Lock()
		t.stop = nil
		t.wake = nil
	}
}

func (t *largeBackupTask) clear(db *ledger.DB) bool {
	t.join()
	if db.ClearExistingProgress(context.Background(), t.status.Source, t.status.Root) != nil || db.SetSetting(largeTaskKey, "") != nil {
		t.status.State = "failed"
		t.status.Preview = nil
		return false
	}
	t.status = largeStatus{State: "idle"}
	return true
}

func (t *largeBackupTask) close() {
	t.control.Lock()
	defer t.control.Unlock()
	t.mu.Lock()
	defer t.mu.Unlock()
	t.closed = true
	t.join()
}

func (t *largeBackupTask) launch(db *ledger.DB) {
	sel := t.status.largeSelection
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	t.stop, t.done = cancel, done
	go func() {
		defer close(done)
		defer cancel()
		// Check the pause barrier on publication too, including very small
		// scans and scans that finish while a pause request is in flight.
		update := func(fn func(*largeStatus)) error {
			for {
				t.mu.Lock()
				wake := t.wake
				if ctx.Err() != nil {
					t.mu.Unlock()
					return ctx.Err()
				}
				if wake == nil {
					fn(&t.status)
					t.mu.Unlock()
					return nil
				}
				t.mu.Unlock()
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-wake:
				}
			}
		}
		last := largeBookmark{largeSelection: sel, Total: -1}
		plan, err := planner.PreviewExistingLarge(ctx, db, sel.Source, sel.Root, func(p planner.ExistingProgress) error {
			if p.Total != last.Total || p.Matched != last.Matched {
				last.Total, last.Matched = p.Total, p.Matched
				if err := last.save(db); err != nil {
					return err
				}
			}
			return update(func(st *largeStatus) {
				st.Total, st.Matched, st.Reused, st.ReadBytes = p.Total, p.Matched, p.Reused, p.ReadBytes
			})
		})
		_ = update(func(st *largeStatus) {
			if err != nil {
				st.State = "failed"
				return
			}
			st.State = "completed"
			st.Matched = len(plan.Items)
			st.Preview = &largePreview{ExistingPlan: plan}
			if st.Matched > 0 {
				st.Preview.Token = newPrefixedPreviewID("large")
				t.expires = time.Now().Add(5 * time.Minute)
			}
		})
	}()
}

// The reader has finished. An expired result must be rebuilt from the
// checkpoint before a fresh token is issued, even when the UI stayed open.
func (t *largeBackupTask) expire() {
	if p := t.status.Preview; !t.applying && p != nil && p.Token != "" && !time.Now().Before(t.expires) {
		t.status.State = "paused"
		t.status.Restored = true
		t.status.Preview = nil
	}
}

func (t *largeBackupTask) claim(token string) *planner.ExistingPlan {
	t.control.Lock()
	defer t.control.Unlock()
	t.mu.Lock()
	defer t.mu.Unlock()
	t.expire()
	p := t.status.Preview
	if t.closed || t.applying || p == nil || token != p.Token || !time.Now().Before(t.expires) {
		return nil
	}
	t.applying = true
	return p.ExistingPlan
}

func (t *largeBackupTask) finishApply(db *ledger.DB, ok bool) {
	t.control.Lock()
	defer t.control.Unlock()
	t.mu.Lock()
	defer t.mu.Unlock()
	t.applying = false
	if ok {
		t.clear(db)
	} else {
		t.status.State = "failed"
		t.status.Preview = nil
	}
}
