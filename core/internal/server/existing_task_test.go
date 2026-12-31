package server

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLargeBackupTask(t *testing.T) {
	f, id, root := existingFixture(t)
	const path = "archive/existing/task"
	const n = 50_000_001
	for _, file := range []string{filepath.Join(f.source, "movie.mp4"), filepath.Join(root, "copy.mp4")} {
		if err := os.WriteFile(file, []byte("movie"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Truncate(file, n); err != nil {
			t.Fatal(err)
		}
	}
	f.scan()
	status := func() largeStatus {
		var st largeStatus
		f.call(path+"?source_id="+id, nil, 200, &st)
		return st
	}
	completed := func() largeStatus {
		deadline := time.Now().Add(10 * time.Second)
		for {
			st := status()
			if st.State == "completed" {
				return st
			}
			if st.State != "running" || time.Now().After(deadline) {
				t.Fatalf("unexpected task %+v", st)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	r := httptest.NewRequest("GET", "/api/"+path+"?source_id="+id, nil)
	w := httptest.NewRecorder()
	f.Handler().ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal(w.Code)
	}
	f.call(path, autoBody{"action": "start", "source_id": id, "root": "relative"}, 400, nil)
	start := autoBody{"action": "start", "source_id": id, "root": root}
	var run largeStatus
	f.call(path, start, 200, &run)
	if run.State != "running" || run.ID == "" {
		t.Fatal(run)
	}
	f.call(path, autoBody{"action": "pause", "task_id": "wrong"}, 409, nil)
	f.call(path, autoBody{"action": "pause", "task_id": run.ID}, 200, nil)
	f.call(path, start, 409, nil)
	var other largeStatus
	f.call(path+"?source_id=other", nil, 200, &other)
	if other.State != "idle" || other.Root != "" || other.ID != "" {
		t.Fatal(other)
	}
	f.restart()
	if st := status(); st.State != "paused" || st.ID != run.ID || st.Preview != nil {
		t.Fatal(st)
	}
	resume := autoBody{"action": "resume", "task_id": run.ID}
	f.call(path, resume, 200, nil)
	first := completed()
	if first.Matched != 1 || first.Total != 1 || first.Preview == nil || first.Preview.Deferred != 2 || first.Preview.Token == "" || first.ReadBytes != 2*n {
		t.Fatalf("%+v", first)
	}
	f.largeBackup.mu.Lock()
	f.largeBackup.expires = time.Now().Add(-time.Second)
	f.largeBackup.mu.Unlock()
	apply := autoBody{"preview_id": first.Preview.Token, "confirm": true}
	f.call(existingRoute+"/apply", apply, 409, nil)
	if s := status(); s.State != "paused" || s.Preview != nil {
		t.Fatal(s)
	}
	f.call(path, resume, 200, nil)
	second := completed()
	if second.Preview == nil || second.Preview.Token == first.Preview.Token {
		t.Fatal(second)
	}
	f.restart()
	if st := status(); !st.Restored || st.Total != 1 || st.Matched != 1 || st.Preview != nil || st.State != "paused" {
		t.Fatal(st)
	}
	apply["preview_id"] = second.Preview.Token
	f.call(existingRoute+"/apply", apply, 409, nil)
	f.call(path, resume, 200, nil)
	third := completed()
	apply["preview_id"] = third.Preview.Token
	f.call(existingRoute+"/apply", apply, 200, nil)
	f.call(existingRoute+"/apply", apply, 409, nil)
	f.restart()
	if s := status(); s.State != "idle" {
		t.Fatal(s)
	}
	f.call(path, start, 200, &run)
	f.call(path, autoBody{"action": "cancel", "task_id": run.ID}, 200, nil)
	f.restart()
	if s := status(); s.State != "idle" {
		t.Fatal(s)
	}
}

func TestLargeBackupReconnect(t *testing.T) {
	f, id, root := existingFixture(t)
	const path = "archive/existing/task"
	drive := filepath.Join(root, "reconnect")
	var st largeStatus
	f.call(path, autoBody{"action": "start", "source_id": id, "root": drive}, 200, &st)
	wait := func(state string) {
		deadline := time.Now().Add(4 * time.Second)
		for time.Now().Before(deadline) {
			f.call(path+"?source_id="+id, nil, 200, &st)
			if st.State == state {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatalf("want %s got %+v", state, st)
	}
	wait("failed")
	if err := os.Mkdir(drive, 0700); err != nil {
		t.Fatal(err)
	}
	f.call(path, autoBody{"action": "resume", "task_id": st.ID}, 200, nil)
	wait("completed")
	if st.Preview == nil || st.Preview.Token != "" || st.Matched != 0 {
		t.Fatal(st)
	}
}
