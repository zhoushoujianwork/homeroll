package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestOllamaProxyRetry(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a POSIX shell as the desktop helper")
	}
	for _, tc := range []string{"success", "still-blocked", "wrong-catalog", "invalid-port", "cancel", "cancel-during-startup"} {
		t.Run(tc, func(t *testing.T) {
			const catalog = `{"models":[{"name":"local","digest":"abc"}]}`
			primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/tags" {
					t.Errorf("unexpected primary request: %s", r.URL.Path)
				}
				fmt.Fprint(w, catalog)
			}))
			defer primary.Close()
			var pulls atomic.Int32
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/tags":
					if tc == "wrong-catalog" {
						fmt.Fprint(w, `{"models":[{"name":"local","digest":"xyz"}]}`)
						return
					}
					fmt.Fprint(w, catalog)
				case "/api/pull":
					var body struct {
						Model  string
						Stream bool
					}
					if json.NewDecoder(r.Body).Decode(&body) != nil || body.Model != "qwen2.5vl:7b" || !body.Stream {
						t.Errorf("unexpected pull: %+v", body)
					}
					pulls.Add(1)
					switch tc {
					case "still-blocked":
						fmt.Fprint(w, `{"error":"redirect target not allowed: registry.ollama.ai resolves to non-public 198.18.0.99"}`)
					case "cancel":
						cancel()
						<-r.Context().Done()
					default:
						fmt.Fprint(w, `{"status":"success"}`)
					}
				default:
					t.Errorf("unexpected proxy request: %s", r.URL.Path)
				}
			}))
			defer proxy.Close()

			port := strings.TrimPrefix(proxy.URL, "http://127.0.0.1:")
			if tc == "invalid-port" {
				port = "11434"
			}
			dir := t.TempDir()
			helper := filepath.Join(dir, "helper")
			script := "#!/bin/sh\n[ \"$1\" = --ollama-pull-helper ] || exit 1\necho " + port +
				"\ncat >/dev/null\ntouch \"$0.stopped\"\n"
			if tc == "cancel-during-startup" {
				script = "#!/bin/sh\n[ \"$1\" = --ollama-pull-helper ] || exit 1\ncat >/dev/null\ntouch \"$0.stopped\"\n"
				go func() {
					time.Sleep(40 * time.Millisecond)
					cancel()
				}()
			}
			if err := os.WriteFile(helper, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			p := OllamaPlan{Model: "qwen2.5vl:7b", root: primary.URL, NeedsPull: true}
			err := p.retryPull(ctx, func(event OllamaProgress) error {
				if event.Stage != "pulling" {
					t.Errorf("unexpected event: %+v", event)
				}
				return nil
			}, helper, errOllamaFakeIP)

			if _, e := os.Stat(helper + ".stopped"); e != nil {
				t.Fatalf("helper left running or killed before receiving EOF: %v", e)
			}
			want := int32(1)
			switch tc {
			case "success":
				if err != nil {
					t.Fatal(err)
				}
			case "cancel", "cancel-during-startup":
				if tc == "cancel-during-startup" {
					want = 0
				}
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("cancellation lost: %v", err)
				}
			default:
				if tc != "still-blocked" {
					want = 0
				}
				if !errors.Is(err, errOllamaFakeIP) {
					t.Fatalf("missing diagnostic: %v", err)
				}
			}
			if pulls.Load() != want || p.root != primary.URL {
				t.Fatalf("unexpected pulls or changed target: %d, %s", pulls.Load(), p.root)
			}
		})
	}
}
