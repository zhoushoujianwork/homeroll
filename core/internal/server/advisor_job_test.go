package server_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	hruntime "github.com/zhoushoujianwork/rollmori/core/internal/runtime"
	"github.com/zhoushoujianwork/rollmori/core/internal/server"
)

func TestBackgroundAdvisorCancelsProviderAndKeepsTerminalJob(t *testing.T) {
	t.Setenv("HOMEROLL_MOBILE_ADDR", "disabled")
	db, err := ledger.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	root := t.TempDir()
	src, err := db.UpsertSource("advisor test", domain.SourceLocal, root, 90)
	if err != nil {
		t.Fatal(err)
	}
	for i, hash := range []string{"5a2d49381e04bfde", "5a2d49381e04bfdf"} {
		name := fmt.Sprintf("photo-%d.jpg", i)
		_, _, _, err := db.UpsertAssetReplica(ledger.IngestItem{
			SourceID: src.ID, URI: filepath.Join(root, name), OriginalName: name,
			SizeBytes: 42, SHA256: strings.Repeat(fmt.Sprint(i), 64), PerceptualHash: hash,
			Width: 320, Height: 240, MediaType: domain.MediaPhoto,
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	started := make(chan struct{})
	cancelled := make(chan struct{})
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, req)
			return
		}
		_, _ = io.Copy(io.Discard, req.Body)
		close(started)
		select {
		case <-req.Context().Done():
			close(cancelled)
		case <-time.After(5 * time.Second):
			t.Error("provider still connected after cancellation")
		}
	}))
	defer model.Close()

	hub := hruntime.NewHub()
	s := server.New(db, hub)
	defer s.Close()
	post := func(path string, payload map[string]any, want int) *httptest.ResponseRecorder {
		t.Helper()
		body, _ := json.Marshal(payload)
		res := httptest.NewRecorder()
		s.Handler().ServeHTTP(res, httptest.NewRequest("POST", path, bytes.NewReader(body)))
		if res.Code != want {
			t.Fatalf("%s: got %d, want %d", path, res.Code, want)
		}
		return res
	}

	res := post("/api/jobs/ai-advise", map[string]any{
		"scope": "similar", "model": "example", "base_url": model.URL + "/v1",
	}, http.StatusAccepted)
	var job hruntime.ScanJob
	if err := json.NewDecoder(res.Body).Decode(&job); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("advisor did not reach provider")
	}
	if jobs := hub.ListJobs(); len(jobs) != 1 || jobs[0].Location != "similar" ||
		jobs[0].Status != hruntime.JobRunning || jobs[0].CurrentFile != "正在等待 AI 模型返回审图建议…" {
		t.Fatalf("unexpected running snapshot: %+v", jobs)
	}
	post("/api/jobs/cancel", map[string]any{"job_id": job.ID}, http.StatusOK)
	select {
	case <-cancelled:
	case <-time.After(5 * time.Second):
		t.Fatal("provider did not observe cancellation")
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		result := httptest.NewRecorder()
		s.Handler().ServeHTTP(result, httptest.NewRequest("GET", "/api/jobs", nil))
		var snapshot struct {
			Jobs []hruntime.ScanJob `json:"jobs"`
		}
		if err := json.NewDecoder(result.Body).Decode(&snapshot); err != nil || len(snapshot.Jobs) != 1 {
			t.Fatalf("advisor snapshot: %+v, %v", snapshot, err)
		}
		final := snapshot.Jobs[0]
		if final.Status == hruntime.JobCancelled {
			if final.ID != job.ID || final.AdviceResult != nil || final.FinishedAt == nil || final.CurrentFile != "" {
				t.Fatalf("invalid terminal snapshot: %+v", final)
			}
			return
		}
		if final.Status != hruntime.JobRunning {
			t.Fatalf("unexpected terminal status: %+v", final)
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("advisor never published a terminal status")
}
