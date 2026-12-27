package ai

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func sceneJPEG(t *testing.T, edge int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewGray(image.Rect(0, 0, edge, 8)), nil); err != nil {
		t.Fatal(err)
	}
	return append(buf.Bytes(), "private-sentinel"...)
}

func sceneServer(t *testing.T, show string, chat http.HandlerFunc) string {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/tags", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"models":[{"name":"test-model"}]}`)
	})
	mux.HandleFunc("POST /api/show", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, show)
	})
	mux.HandleFunc("POST /api/chat", chat)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL
}

const visionShow = `{"capabilities":["vision","completion"]}`

func TestSceneReviewLimits(t *testing.T) {
	input := sceneJPEG(t, 560)
	root := sceneServer(t, visionShow, func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Model    string
			Stream   *bool
			Format   string
			Options  map[string]int
			Messages []struct {
				Role, Content string
				Images        [][]byte
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
			return
		}
		if r.Header.Get("Authorization") != "" || request.Model != "test-model" || request.Format != "json" || request.Stream == nil || *request.Stream || request.Options["temperature"] != 0 || len(request.Messages) != 1 || len(request.Messages[0].Images) != 1 {
			t.Error("unexpected scene payload")
			return
		}
		m := request.Messages[0]
		img := m.Images[0]
		if bytes.Contains(img, []byte("private-sentinel")) || m.Role != "user" || !strings.Contains(m.Content, "宠物动物") {
			t.Error("unsafe scene message")
		}
		if _, err := jpeg.Decode(bytes.NewReader(img)); err != nil {
			t.Error(err)
		}
		fmt.Fprint(w, `{"model":"test-model:latest","done":true,"message":{"content":"{\"tags\":[\" 美食 \",\"美食\",\"人像\",\"截图\",\"身份\",\"模糊\",\"聚会\",\"夜景\",\"户外\"]}"}}`)
	})
	got, err := ReviewLocalScene(t.Context(), root, "test-model", input)
	if err != nil || !slices.Equal(got, []string{"美食", "聚会", "夜景"}) {
		t.Fatalf("unexpected suggestions %v err %v", got, err)
	}
}

func TestSceneRefusesUnverifiedImageRoutes(t *testing.T) {
	input := sceneJPEG(t, 40)
	deny := func(w http.ResponseWriter, r *http.Request) { t.Error("image sent unexpectedly") }
	for _, show := range []string{`{"remote_host":"https://example.org","capabilities":["completion","vision"]}`, `{"capabilities":["completion"]}`, `{}`} {
		if _, err := ReviewLocalScene(t.Context(), sceneServer(t, show, deny), "test-model", input); err == nil {
			t.Errorf("model accepted despite %s", show)
		}
	}
	root := sceneServer(t, visionShow, deny)
	for _, url := range []string{"https://example.invalid", "http://192.0.2.1:11434", "http://user@localhost:11434"} {
		if _, err := ReviewLocalScene(t.Context(), url, "test-model", input); !errors.Is(err, ErrOllamaOffline) {
			t.Errorf("accepted %q: %v", url, err)
		}
	}
	for _, data := range [][]byte{nil, []byte("private-sentinel"), sceneJPEG(t, 561)} {
		if _, err := ReviewLocalScene(t.Context(), root, "test-model", data); err == nil {
			t.Error("accepted invalid thumbnail")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := ReviewLocalScene(ctx, root, "test-model", input); !errors.Is(err, context.Canceled) {
		t.Errorf("cancellation lost: %v", err)
	}
	if _, err := ReviewLocalScene(t.Context(), root, "test-model:cloud", input); err == nil {
		t.Error("cloud alias accepted")
	}
	redirect := sceneServer(t, visionShow, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, root+"/api/chat", http.StatusTemporaryRedirect)
	})
	if _, err := ReviewLocalScene(t.Context(), redirect, "test-model", input); err == nil {
		t.Error("redirect accepted")
	}
}

func TestSceneRejectsInvalidResponsesWithoutEcho(t *testing.T) {
	input := sceneJPEG(t, 30)
	for _, content := range []string{"upstream error", `{"tags":["夜景"]} trailing`, `{"tags":null}`, `{"tags":[5]}`, `{"tags":[],"path":"private-sentinel"}`, strings.Repeat("x", 65537)} {
		root := sceneServer(t, visionShow, func(w http.ResponseWriter, r *http.Request) {
			if content == "upstream error" {
				http.Error(w, base64.StdEncoding.EncodeToString(input)+"private-sentinel", 500)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"model": "test-model", "done": true, "message": map[string]string{"content": content}})
		})
		if _, err := ReviewLocalScene(t.Context(), root, "test-model", input); err == nil || strings.Contains(err.Error(), "private-sentinel") || len(err.Error()) > 128 {
			t.Errorf("invalid response propagated: %v", err)
		}
	}
}
