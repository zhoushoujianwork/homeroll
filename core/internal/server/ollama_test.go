package server_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zhoushoujianwork/homeroll/core/internal/ai"
	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
	hruntime "github.com/zhoushoujianwork/homeroll/core/internal/runtime"
	"github.com/zhoushoujianwork/homeroll/core/internal/server"
)

func localAI(t *testing.T, ollama http.HandlerFunc) (string, *ledger.DB, *hruntime.Hub) {
	t.Helper()
	db, err := ledger.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	_, err = db.SaveAIConfig(domain.SavedAIConfig{ProviderID: "qwen", BaseURL: "https://example.org/v1", APIKey: "remote-api-key", Model: "existing"})
	if err != nil {
		t.Fatal(err)
	}
	mock := httptest.NewServer(ollama)
	t.Cleanup(mock.Close)
	hub := hruntime.NewHub()
	srv := server.New(db, hub)
	srv.SetOllamaHost(mock.URL)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts.URL + "/api/ai/ollama", db, hub
}

func runRequest(t *testing.T, url string, data string, status int) *http.Response {
	t.Helper()
	resp, err := http.Post(url+"/run", "application/json", strings.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	if resp.StatusCode != status {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("expected HTTP %d, got %d: %s", status, resp.StatusCode, body)
	}
	return resp
}

func readProgress(t *testing.T, resp *http.Response) []ai.OllamaProgress {
	t.Helper()
	if !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/x-ndjson") {
		t.Fatal("expected NDJSON")
	}
	var events []ai.OllamaProgress
	decoder := json.NewDecoder(resp.Body)
	for {
		var progress ai.OllamaProgress
		err := decoder.Decode(&progress)
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if progress.Message == "" {
			t.Fatal("empty message")
		}
		events = append(events, progress)
	}
	if len(events) == 0 {
		t.Fatal("missing progress")
	}
	return events
}

func TestOllamaRunWorkflow(t *testing.T) {
	var pulls, tests atomic.Int32
	url, db, hub := localAI(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("cloud credentials leaked")
		}
		switch r.URL.Path {
		case "/api/tags":
			if pulls.Load() == 0 {
				fmt.Fprint(w, `{"models":[]}`)
				return
			}
			fmt.Fprint(w, `{"models":[{"name":"qwen2.5vl:3b"}]}`)
		case "/api/ps":
			fmt.Fprint(w, `{"models":[]}`)
		case "/api/pull":
			var body struct {
				Model  string
				Stream bool
			}
			if json.NewDecoder(r.Body).Decode(&body) != nil || body.Model != "qwen2.5vl:3b" || !body.Stream {
				t.Errorf("bad pull request %+v", body)
			}
			pulls.Add(1)
			fmt.Fprintln(w, `{"status":"pulling abc","completed":50,"total":100}`)
			fmt.Fprintln(w, `{"status":"success"}`)
		case "/api/show":
			fmt.Fprint(w, `{"capabilities":["completion","vision"]}`)
		case "/v1/chat/completions":
			body, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(body), "qwen2.5vl:3b") || strings.Contains(string(body), "image_url") || !strings.Contains(string(body), "Reply OK") {
				t.Errorf("unexpected inference: %s", body)
			}
			tests.Add(1)
			fmt.Fprint(w, `{"choices":[{"message":{"content":"OK"}}]}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	})
	ch, unsub := hub.Subscribe()
	defer unsub()

	resp, err := http.Get(url + "/status")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var status ai.OllamaStatus
	if json.NewDecoder(resp.Body).Decode(&status) != nil || !status.Online || len(status.Models) == 0 {
		t.Fatalf("unexpected status %+v", status)
	}

	var preview ai.OllamaPlan
	resp = runRequest(t, url, `{"model":"qwen2.5vl:3b","confirm":false}`, 200)
	if json.NewDecoder(resp.Body).Decode(&preview) != nil || !preview.NeedsPull || preview.Model != "qwen2.5vl:3b" {
		t.Fatalf("bad preview: %+v", preview)
	}
	runRequest(t, url, `{"model":"qwen2.5vl:3b","confirm":true,"allow_pull":false}`, http.StatusConflict)
	cfg, _ := db.GetAIConfig()
	if pulls.Load() != 0 || tests.Load() != 0 || cfg.Model != "existing" {
		t.Fatal("preview mutated state")
	}

	const request = `{"model":"qwen2.5vl:3b","send_thumbnails":true,"confirm":true,"allow_pull":true}`
	events := readProgress(t, runRequest(t, url, request, 200))
	if len(events) != 4 || events[1].Stage != "pulling" || events[1].Completed != 50 || events[1].Total != 100 || events[2].Stage != "testing" || events[3].Stage != "done" {
		t.Fatalf("unexpected stream: %+v", events)
	}
	cfg, err = db.GetAIConfig()
	saved := events[3].Config
	if err != nil || saved == nil || saved.Model != cfg.Model || cfg.Model != preview.Model || cfg.VerifiedAt == nil || saved.VerifiedAt == nil || cfg.LastTestReply != "OK" ||
		cfg.ProviderID != "ollama" || cfg.APIKey != "" || saved.APIKey != "" || !strings.HasSuffix(cfg.BaseURL, "/v1") || !cfg.SendThumbnails {
		t.Fatalf("config not verified: %+v, %+v, %v", cfg, saved, err)
	}
	select {
	case ev := <-ch:
		if ev.Type != "ai_config_updated" || ev.Payload["api_key"] != nil {
			t.Fatalf("bad event %+v", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("no config event")
	}
	events = readProgress(t, runRequest(t, url, request, 200))
	if len(events) != 2 || events[0].Stage != "testing" || pulls.Load() != 1 || tests.Load() != 2 {
		t.Fatalf("unexpected reinstall or no actual inference: %+v", events)
	}
}

func TestOllamaRunRejectsUnsafeRequests(t *testing.T) {
	url, _, _ := localAI(t, func(w http.ResponseWriter, r *http.Request) { t.Errorf("unexpected Ollama request: %s", r.URL) })
	for _, body := range []string{`{"model":"foo:cloud","confirm":true}`, `{"model":"test","confirm":true,"base_url":"http://example.org"}`, `{"model":"test","confirm":true,"api_key":"x"}`, `{"model":"test"} {}`} {
		runRequest(t, url, body, 400)
	}
	for _, test := range []struct {
		origin, contentType string
		status              int
	}{{"https://example.org", "application/json", 403}, {"", "text/plain", 415}} {
		req, _ := http.NewRequest("POST", url+"/run", strings.NewReader(`{"model":"test","confirm":true}`))
		req.Header.Set("Origin", test.origin)
		req.Header.Set("Content-Type", test.contentType)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != test.status {
			t.Fatalf("got HTTP %d, expected %d", resp.StatusCode, test.status)
		}
	}
}

func TestOllamaRunErrorsKeepExistingProvider(t *testing.T) {
	for _, failure := range []string{"pull", "incomplete", "cloud", "embedding", "redirect", "empty"} {
		t.Run(failure, func(t *testing.T) {
			url, db, _ := localAI(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/tags":
					if failure == "pull" || failure == "incomplete" {
						fmt.Fprint(w, `{"models":[]}`)
						return
					}
					fmt.Fprint(w, `{"models":[{"name":"test:latest"}]}`)
				case "/api/pull":
					if failure == "pull" {
						fmt.Fprint(w, `{"error":"no space"}`)
					}
				case "/api/show":
					switch failure {
					case "cloud":
						fmt.Fprint(w, `{"remote_host":"https://ollama.com"}`)
					case "embedding":
						fmt.Fprint(w, `{"capabilities":["embedding"]}`)
					default:
						fmt.Fprint(w, `{"capabilities":["completion"]}`)
					}
				case "/v1/chat/completions":
					switch failure {
					case "redirect":
						http.Redirect(w, r, "/unexpected", 307)
					case "empty":
						fmt.Fprint(w, `{"choices":[{"message":{"content":""}}]}`)
					default:
						t.Error("unsafe inference")
					}
				default:
					t.Errorf("unexpected request %s", r.URL.Path)
				}
			})
			events := readProgress(t, runRequest(t, url, `{"model":"test","confirm":true}`, 200))
			cfg, err := db.GetAIConfig()
			if err != nil || cfg.Model != "existing" || cfg.APIKey != "remote-api-key" || events[len(events)-1].Stage != "error" {
				t.Fatalf("unexpected result %+v, %v", events, err)
			}
		})
	}
}

func TestOllamaPullDiagnostics(t *testing.T) {
	const host = "dd20bb891979d25aebc8bec07b2b3bbc.r2.cloudflarestorage.com"
	const download = `max retries exceeded: Get "https://` + host + `/blob?X-Amz-Signature=secret": `
	const blocked = download + "redirect target not allowed: "
	const nonPublic = " resolves to non-public "
	for _, tc := range []struct {
		name   string
		status int
		detail string
		want   string
		filter bool
	}{
		{"stream", 200, blocked + host + nonPublic + "198.18.0.88", "Fake-IP", true},
		{"http", 500, blocked + host + nonPublic + "2001:2::58", "Fake-IP", true},
		{"private", 200, blocked + host + nonPublic + "192.168.1.1", "非公网", false},
		{"unknown-host", 500, blocked + host + ".example" + nonPublic + "198.18.0.1", "Fake-IP", false},
		{"timeout", 200, download + "TLS handshake timeout", "TLS handshake timeout", false},
		{"long", 500, download + "no space left on device" + strings.Repeat("!", 1000), "no space left on device", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			url, db, _ := localAI(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/tags":
					fmt.Fprint(w, `{"models":[]}`)
				case "/api/pull":
					w.WriteHeader(tc.status)
					_ = json.NewEncoder(w).Encode(map[string]string{"error": tc.detail})
				default:
					t.Errorf("unexpected request: %s", r.URL.Path)
				}
			})
			events := readProgress(t, runRequest(t, url, `{"model":"qwen2.5vl:7b","confirm":true,"allow_pull":true}`, 200))
			last := events[len(events)-1]
			if last.Stage != "error" || !strings.Contains(last.Message, tc.want) || len([]rune(last.Message)) > 240 {
				t.Fatalf("bad diagnostic: %+v", last)
			}
			if strings.Contains(last.Message, "fake-ip-filter") != tc.filter || strings.Contains(last.Message, host) != tc.filter {
				t.Fatalf("unsafe or missing DNS advice: %q", last.Message)
			}
			for _, fragment := range []string{"https://", "/blob", "X-Amz", "secret", ".example"} {
				if strings.Contains(last.Message, fragment) {
					t.Fatalf("download details leaked: %q", last.Message)
				}
			}
			if cfg, err := db.GetAIConfig(); err != nil || cfg.Model != "existing" || cfg.APIKey != "remote-api-key" {
				t.Fatal("failed download changed provider")
			}
		})
	}
}

func TestOllamaConcurrentAndCancelledPull(t *testing.T) {
	stopped := make(chan struct{})
	url, db, _ := localAI(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			fmt.Fprint(w, `{"models":[]}`)
		case "/api/pull":
			_, _ = io.Copy(io.Discard, r.Body)
			fmt.Fprintln(w, `{"status":"pulling manifest"}`)
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
				close(stopped)
			case <-time.After(4 * time.Second):
				t.Error("upstream not cancelled")
			}
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
		}
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	const body = `{"model":"test","confirm":true}`
	req, _ := http.NewRequestWithContext(ctx, "POST", url+"/run", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	dec := json.NewDecoder(resp.Body)
	for i := 0; i < 2; i++ {
		var event ai.OllamaProgress
		if err := dec.Decode(&event); err != nil || event.Stage != "pulling" {
			t.Fatalf("missing stream: %+v, %v", event, err)
		}
	}
	runRequest(t, url, body, 409)
	cancel()
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("client cancellation not propagated")
	}
	if cfg, _ := db.GetAIConfig(); cfg.Model != "existing" {
		t.Fatal("cancelled run persisted")
	}
}
