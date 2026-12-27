package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/zhoushoujianwork/homeroll/core/internal/connector"
	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
	"github.com/zhoushoujianwork/homeroll/core/internal/photoreview"
)

func photoTaskTestRequest(t *testing.T, handler http.Handler, request *http.Request, want int) string {
	t.Helper()
	request.RemoteAddr = "127.0.0.1:32100"
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != want || response.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("%s %s got %d, want %d: %s", request.Method, request.URL.Path, response.Code, want, response.Body.String())
	}
	return response.Body.String()
}

func readPhotoTask(t *testing.T, handler http.Handler, kind string) *photoTaskSnapshot {
	t.Helper()
	raw := photoTaskTestRequest(t, handler, httptest.NewRequest("GET", "/api/ai/photo-tasks/"+kind, nil), 200)
	var task *photoTaskSnapshot
	if err := json.Unmarshal([]byte(raw), &task); err != nil {
		t.Fatal(err)
	}
	return task
}

func awaitPhotoTask(t *testing.T, handler http.Handler, kind, id string, status photoTaskStatus) *photoTaskSnapshot {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		task := readPhotoTask(t, handler, kind)
		if task == nil || task.ID != id {
			t.Fatalf("task %q was lost or replaced: %+v", id, task)
		}
		if task.Status == status {
			return task
		}
		if task.Status != photoTaskRunning || time.Now().After(deadline) {
			t.Fatalf("task %q did not reach %s, snapshot: %+v", id, status, task)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestDiscoveryBackgroundReattachesAfterRequestEnds(t *testing.T) {
	d := setupDiscovery(t)
	handler := d.handler
	if task := readPhotoTask(t, handler, "index"); task != nil {
		t.Fatalf("new server has a task: %+v", task)
	}
	gate := filepath.Join(t.TempDir(), "allow-inference")
	t.Setenv("HR_DISCOVERY_TEST_GATE", gate)
	plan := d.call("preview", map[string]int{"limit": 2})
	ctx, disconnect := context.WithCancel(context.Background())
	body := fmt.Sprintf(`{"preview_id":%q,"confirm":true}`, plan.ID)
	req := httptest.NewRequest("POST", "/api/ai/discovery/build?background=1", strings.NewReader(body)).WithContext(ctx)
	raw := photoTaskTestRequest(t, handler, req, 202)
	disconnect()
	var task photoTaskSnapshot
	if err := json.Unmarshal([]byte(raw), &task); err != nil || task.Status != photoTaskRunning {
		t.Fatalf("bad initial snapshot: %s (%v)", raw, err)
	}
	d.post("build?background=1", discoveryConfirmation{ID: plan.ID, Confirm: true}, 409)
	if status := readPhotoTask(t, handler, "index"); status.ID != task.ID || status.Status != photoTaskRunning {
		t.Fatalf("task did not survive client disconnect: %+v", status)
	}
	for _, remote := range []bool{false, true} {
		req := httptest.NewRequest("GET", "/api/ai/photo-tasks/index", nil)
		req.RemoteAddr = "127.0.0.1:32100"
		if remote {
			req.RemoteAddr = "192.0.2.1:32100"
		} else {
			req.Header.Set("Origin", "https://example.org")
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != http.StatusForbidden {
			t.Fatal("snapshot readable from an untrusted origin or a remote host")
		}
	}
	if err := os.WriteFile(gate, nil, 0600); err != nil {
		t.Fatal(err)
	}
	done := awaitPhotoTask(t, handler, "index", task.ID, photoTaskCompleted)
	var progress discoveryProgress
	if len(done.Events) != 1 || json.Unmarshal(done.Events[0], &progress) != nil || progress.Stage != "done" ||
		progress.Total != 2 || progress.Indexed+progress.Skipped != 2 {
		t.Fatalf("unexpected index completion: %+v", done)
	}

	if err := os.Remove(gate); err != nil {
		t.Fatal(err)
	}
	plan = d.call("preview", map[string]int{"limit": 1})
	body = fmt.Sprintf(`{"preview_id":%q,"confirm":true}`, plan.ID)
	req = httptest.NewRequest("POST", "/api/ai/discovery/build?background=1", strings.NewReader(body))
	raw = photoTaskTestRequest(t, handler, req, 202)
	var next photoTaskSnapshot
	if err := json.Unmarshal([]byte(raw), &next); err != nil || next.ID == task.ID {
		t.Fatalf("bad second task: %s (%v)", raw, err)
	}
	const cancelPath = "/api/ai/photo-tasks/index/cancel"
	photoTaskTestRequest(t, handler, httptest.NewRequest("POST", cancelPath, strings.NewReader(fmt.Sprintf(`{"id":%q}`, task.ID))), 409)
	photoTaskTestRequest(t, handler, httptest.NewRequest("POST", cancelPath, strings.NewReader(fmt.Sprintf(`{"id":%q}`, next.ID))), 200)
	cancelled := awaitPhotoTask(t, handler, "index", next.ID, photoTaskCancelled)
	if len(cancelled.Events) != 1 || d.call("status", map[string]any{}).Stored != progress.Indexed {
		t.Fatal("a cancelled job changed the previous index or lost progress")
	}
}

func TestPhotoTaskVisionChild(t *testing.T) {
	gate := os.Getenv("HR_PHOTO_TASK_VISION_GATE")
	if gate == "" {
		return
	}
	var request []ledger.VisionInputItem
	if json.NewDecoder(os.Stdin).Decode(&request) != nil {
		os.Exit(2)
	}
	for {
		if _, err := os.Stat(gate); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	results := make([]connector.VisionTagResult, 0, len(request))
	for _, item := range request {
		results = append(results, connector.VisionTagResult{AssetID: item.AssetID, FaceCount: 2})
	}
	if json.NewEncoder(os.Stdout).Encode(results) != nil {
		os.Exit(3)
	}
	os.Exit(0)
}

func TestPhotoReviewBackgroundReattachesAndApplies(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Vision helper requires macOS")
	}
	db, err := ledger.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	dir, fixtures := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(fixtures, "portrait.jpg"), []byte{1}, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := connector.ScanLocalDirectory(db, "test", domain.SourceLocal, fixtures); err != nil {
		t.Fatal(err)
	}
	testExe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	gate, helper := filepath.Join(dir, "allow-vision"), filepath.Join(dir, "vision-helper")
	if err := os.WriteFile(helper, []byte("#!/bin/sh\nexec \"$HR_TEST_EXE\" -test.run '^TestPhotoTaskVisionChild$'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HR_TEST_EXE", testExe)
	t.Setenv("HR_PHOTO_TASK_VISION_GATE", gate)
	t.Setenv("HOMEROLL_VISION_HELPER", helper)
	t.Setenv("HOMEROLL_MOBILE_ADDR", "off")
	server := New(db, nil)
	defer server.Close()
	handler := server.Handler()
	const startPath = "/api/ai/photo-review?background=1"
	ctx, disconnect := context.WithCancel(context.Background())
	r := httptest.NewRequest("POST", startPath, strings.NewReader(`{"limit":6}`)).WithContext(ctx)
	raw := photoTaskTestRequest(t, handler, r, 202)
	disconnect()
	var task photoTaskSnapshot
	if err := json.Unmarshal([]byte(raw), &task); err != nil || task.Status != photoTaskRunning {
		t.Fatalf("bad initial snapshot: %s (%v)", raw, err)
	}
	photoTaskTestRequest(t, handler, httptest.NewRequest("POST", startPath, strings.NewReader(`{"limit":6}`)), 409)
	if current := readPhotoTask(t, handler, "review"); current.ID != task.ID || current.Status != photoTaskRunning {
		t.Fatalf("review did not survive client disconnect: %+v", current)
	}
	if err := os.WriteFile(gate, nil, 0600); err != nil {
		t.Fatal(err)
	}
	done := awaitPhotoTask(t, handler, "review", task.ID, photoTaskCompleted)
	if len(done.Events) != 3 {
		t.Fatalf("expected replayable start/item/done: %+v", done)
	}
	var item struct {
		Item photoreview.Item
	}
	var result struct {
		ID string `json:"preview_id"`
	}
	if json.Unmarshal(done.Events[1], &item) != nil || len(item.Item.Tags) == 0 || json.Unmarshal(done.Events[2], &result) != nil || result.ID == "" {
		t.Fatal("incomplete preview after reattachment")
	}
	if _, tagCount, _, err := db.ListTagSummaries(false); err != nil || tagCount != 0 {
		t.Fatalf("review modified tags without approval: %d, %v", tagCount, err)
	}
	apply := fmt.Sprintf(`{"preview_id":%q,"asset_ids":[%q],"confirm":true}`, result.ID, item.Item.AssetID)
	photoTaskTestRequest(t, handler, httptest.NewRequest("POST", "/api/ai/photo-review/apply", strings.NewReader(apply)), 200)
	taskAfterApply := readPhotoTask(t, handler, "review")
	if taskAfterApply.Applied == nil || *taskAfterApply.Applied != int64(len(item.Item.Tags)) {
		t.Fatalf("applied preview was not marked: %+v", taskAfterApply)
	}
	photoTaskTestRequest(t, handler, httptest.NewRequest("POST", "/api/ai/photo-review/apply", strings.NewReader(apply)), 409)
}
