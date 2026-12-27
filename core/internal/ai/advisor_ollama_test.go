package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestAdvisorNativeOllamaRunnerLifecycle(t *testing.T) {
	for _, mode := range []string{"completed", "cancelled", "timed out", "provider failure"} {
		t.Run(mode, func(t *testing.T) {
			var releases atomic.Int32
			var inference atomic.Int32
			started := make(chan struct{})
			finished := make(chan struct{})
			mux := http.NewServeMux()
			mux.HandleFunc("GET /api/tags", func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprint(w, `{"models":[{"name":"test-model"},{"name":"untouched-model"}]}`)
			})
			mux.HandleFunc("POST /api/show", func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprint(w, visionShow)
			})
			mux.HandleFunc("POST /api/chat", func(w http.ResponseWriter, r *http.Request) {
				defer close(finished)
				inference.Add(1)
				var payload struct {
					Model     string                 `json:"model"`
					KeepAlive *int                   `json:"keep_alive"`
					Stream    bool                   `json:"stream"`
					Format    string                 `json:"format"`
					Options   map[string]int         `json:"options"`
					Messages  []advisorOllamaMessage `json:"messages"`
				}
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
					t.Error(err)
				}
				if payload.Model != "test-model" || payload.KeepAlive == nil || *payload.KeepAlive != 0 ||
					payload.Stream || payload.Format != "json" || payload.Options["num_predict"] <= 0 ||
					len(payload.Messages) != 2 || len(payload.Messages[1].Images) != 1 ||
					!strings.Contains(payload.Messages[1].Content, "group_1 replica_1") ||
					r.Header.Get("Authorization") != "" {
					t.Error("expected bounded native inference and immediate runner expiration")
				}
				close(started)
				switch mode {
				case "completed":
					fmt.Fprint(w, `{"model":"test-model:latest","done":true,"message":{"content":"{\"advices\":[]}"}}`)
				case "provider failure":
					http.Error(w, "upstream private request details", http.StatusInternalServerError)
				default:
					select {
					case <-r.Context().Done():
					case <-time.After(4 * time.Second):
						t.Error("provider did not receive cancellation")
					}
				}
			})
			mux.HandleFunc("POST /api/generate", func(w http.ResponseWriter, r *http.Request) {
				var payload struct {
					Model     string `json:"model"`
					KeepAlive *int   `json:"keep_alive"`
					Prompt    string `json:"prompt"`
				}
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || payload.Model != "test-model" ||
					payload.KeepAlive == nil || *payload.KeepAlive != 0 || payload.Prompt != "" {
					t.Error("release must expire only the advisor model without generation")
				}
				releases.Add(1)
				fmt.Fprint(w, `{"model":"test-model","done":true,"done_reason":"unload"}`)
			})
			mock := httptest.NewServer(mux)
			defer mock.Close()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var expectedErr error
			if mode == "timed out" {
				deadline, stop := context.WithTimeout(ctx, time.Second)
				defer stop()
				ctx = deadline
				expectedErr = context.DeadlineExceeded
			}
			if mode == "cancelled" {
				expectedErr = context.Canceled
				go func() {
					select {
					case <-started:
						cancel()
					case <-ctx.Done():
					}
				}()
			}
			reply, err := runOllamaAdvisor(ctx, mock.URL, "test-model", "prompt", "{}",
				[]reviewImage{{label: "group_1 replica_1", jpeg: sceneJPEG(t, 32)}})
			select {
			case <-finished:
			case <-time.After(5 * time.Second):
				t.Fatalf("inference request did not finish: %v", err)
			}
			if inference.Load() != 1 {
				t.Fatal("expected one inference request")
			}
			if mode == "completed" {
				if err != nil || reply != `{"advices":[]}` || releases.Load() != 0 {
					t.Fatalf("success should rely on native keep_alive=0: reply=%s err=%v releases=%d", reply, err, releases.Load())
				}
			} else if err == nil || (expectedErr != nil && !errors.Is(err, expectedErr)) ||
				strings.Contains(err.Error(), "private") || releases.Load() != 1 {
				t.Fatalf("failed inference did not expire the model cleanly: err=%v releases=%d", err, releases.Load())
			}
		})
	}
}

func TestAdvisorOllamaRouting(t *testing.T) {
	for _, u := range []string{"http://127.0.0.1:11434/v1", "http://[::1]:11434/v1/chat/completions", "http://localhost:11434"} {
		if advisorOllamaRoot(u) == "" {
			t.Errorf("local Ollama configuration missed: %s", u)
		}
	}
	for _, u := range []string{"", "https://example.test:11434/v1", "http://example.test:11434/v1",
		"http://localhost:1234/v1", "http://user@localhost:11434/v1"} {
		if advisorOllamaRoot(u) != "" {
			t.Errorf("remote/custom provider routed to Ollama: %s", u)
		}
	}
}
