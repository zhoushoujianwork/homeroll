package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/zhoushoujianwork/homeroll/core/internal/connector"
	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
	"github.com/zhoushoujianwork/homeroll/core/internal/photoreview"
	hruntime "github.com/zhoushoujianwork/homeroll/core/internal/runtime"
	"github.com/zhoushoujianwork/homeroll/core/internal/updater"
)

func TestSpecialistDecisions(t *testing.T) {
	dark, flat, low, good := 2., 4., -0.7, 0.8
	for _, tc := range []struct {
		name    string
		in      ledger.VisionInputItem
		v       connector.VisionTagResult
		tags    []string
		quality string
		scene   bool
	}{
		{"camera over monitor", ledger.VisionInputItem{Camera: true}, connector.VisionTagResult{FaceCount: 3, Tags: []string{"截图", "人像", "人像"}, IsUtility: true, OCRSnippet: "abc"}, []string{"人像", "多人"}, "ok", false},
		{"avatars", ledger.VisionInputItem{Category: domain.CategoryScreenshot}, connector.VisionTagResult{FaceCount: 2, Tags: []string{"人像", "风景", "聊天截图"}}, []string{"截图", "聊天截图"}, "ok", false},
		{"no person inference", ledger.VisionInputItem{}, connector.VisionTagResult{Tags: []string{"人像", "风景", "风景"}}, []string{"风景"}, "ok", false},
		{"person without context", ledger.VisionInputItem{}, connector.VisionTagResult{HumanCount: 1, Tags: []string{"人像"}}, []string{"人像"}, "ok", true},
		{"black with false scenery", ledger.VisionInputItem{}, connector.VisionTagResult{Brightness: &dark, Tags: []string{"风景"}}, nil, "review", false},
		{"black with text", ledger.VisionInputItem{}, connector.VisionTagResult{Brightness: &dark, OCRSnippet: "标题"}, nil, "protected", false},
		{"soft portrait", ledger.VisionInputItem{}, connector.VisionTagResult{Detail: &flat, AestheticScore: &low, FaceCount: 1}, []string{"人像"}, "protected", false},
		{"soft design", ledger.VisionInputItem{}, connector.VisionTagResult{Detail: &flat, AestheticScore: &good}, nil, "ok", true},
		{"soft and poor", ledger.VisionInputItem{}, connector.VisionTagResult{Detail: &flat, AestheticScore: &low}, nil, "review", false},
		{"score alone", ledger.VisionInputItem{}, connector.VisionTagResult{AestheticScore: &low}, nil, "ok", true},
		{"receipt", ledger.VisionInputItem{}, connector.VisionTagResult{Tags: []string{"票据账单", "票据账单"}}, []string{"票据账单"}, "ok", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := photoreview.Assess(tc.in, tc.v)
			if !slices.Equal(tc.tags, got.Tags) || tc.quality != got.Quality || tc.scene != got.NeedsScene {
				t.Fatalf("unexpected decision %+v", got)
			}
		})
	}
}

func TestPhotoBetaFeaturesRequireBetaLaunch(t *testing.T) {
	t.Setenv("HOMEROLL_MOBILE_ADDR", "off")
	db, err := ledger.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, channel := range []string{"", "release", "nightly", "beta", "dev"} {
		s := NewWithUpdater(db, nil, updater.NewManager(db, updater.Options{Channel: channel}))
		post := func(path, body string, status int) string {
			t.Helper()
			r := httptest.NewRequest("POST", "/api/"+path, strings.NewReader(body))
			r.RemoteAddr = "127.0.0.1:12345"
			r.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			s.Handler().ServeHTTP(w, r)
			if w.Code != status {
				t.Fatalf("channel %q %s: %d %s", channel, path, w.Code, w.Body.String())
			}
			return w.Body.String()
		}
		post("ui/state", `{"app_channel":"dev","bundle_id":"com.homeroll.app.dev"}`, 200)
		post("updater/config", `{"channel":"beta","prerelease":true}`, 200)
		post("ai/photo-review", `{"query":" ", "limit":61}`, 400)
		post("ai/discovery/search", `{"person_id":"person", "limit":101}`, 400)
		searchStatus, dedupeStatus := 403, 403
		if channel == "dev" || channel == "beta" {
			// Validation runs before a platform-specific helper is required.
			searchStatus, dedupeStatus = 400, 200
		}
		post("ai/photo-review", `{"query":"海边","limit":61}`, searchStatus)
		post("ai/discovery/search", `{"query":"海边","limit":101}`, searchStatus)
		navigation := post("app-actions", `{"action":"navigate_dedupe"}`, dedupeStatus)
		if searchStatus == 403 {
			for _, path := range []string{"ai/photo-review", "ai/discovery/search"} {
				if body := post(path, `{"query":"海边"}`, 403); !strings.Contains(body, photoreview.SearchBetaOnly) {
					t.Fatalf("channel %q %s: wrong reason: %s", channel, path, body)
				}
			}
			if !strings.Contains(navigation, hruntime.DedupeBetaOnly) || s.hub.State().ActiveTab != "timeline" {
				t.Fatalf("channel %q did not block duplicate review: %s", channel, navigation)
			}
		} else if s.hub.State().ActiveTab != "dedupe" {
			t.Fatalf("channel %q did not navigate to duplicate review: %s", channel, navigation)
		}
		s.Close()
	}
}

func TestReviewStreamAndConfirmedSubset(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS helper")
	}
	db, err := ledger.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tmp := t.TempDir()
	for i := 0; i < 6; i++ {
		if err := os.WriteFile(filepath.Join(tmp, fmt.Sprintf("scene%d.jpg", i)), []byte{byte(i)}, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := connector.ScanLocalDirectory(db, "test", domain.SourceLocal, tmp); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	candidates, err := db.PhotoCandidates(ctx, nil, 24)
	if err != nil || len(candidates) != 6 {
		t.Fatal(err, len(candidates))
	}
	var img bytes.Buffer
	if err := jpeg.Encode(&img, image.NewGray(image.Rect(0, 0, 32, 32)), nil); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(tmp, "mock-vision")
	script := `#!/bin/sh
python3 -c '
import json,sys
print(json.dumps([{"asset_id": x["asset_id"], "face_count": 2, "thumbnail": "` + base64.StdEncoding.EncodeToString(img.Bytes()) + `" if x.get("review") else ""} for x in json.load(sys.stdin)]))
'`
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOMEROLL_VISION_HELPER", bin)
	var calls atomic.Int32
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			fmt.Fprint(w, `{"models":[{"name":"qwen2.5vl:7b"}]}`)
		case "/api/show":
			fmt.Fprint(w, `{"capabilities":["completion","vision"]}`)
		case "/api/chat":
			calls.Add(1)
			fmt.Fprint(w, `{"model":"qwen2.5vl:7b","done":true,"message":{"content":"{\"tags\":[\"美食\",\"截图\",\"美食\"]}"}}`)
		default:
			t.Errorf("unexpected network path %s", r.URL.Path)
		}
	}))
	defer mock.Close()
	s := NewWithUpdater(db, nil, updater.NewManager(db, updater.Options{Channel: "dev"}))
	defer s.Close()
	s.SetOllamaHost(mock.URL)
	post := func(path, raw string, want int) string {
		t.Helper()
		r := httptest.NewRequest("POST", "/api/ai/photo-review"+path, strings.NewReader(raw))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("got %d, want %d: %s", w.Code, want, w.Body.String())
		}
		return w.Body.String()
	}
	post("", `{"limit":61}`, 400)
	post("", `{"sample_dates":true,"check_chat":true}`, 400)
	post("", `{"sample_dates":true,"asset_ids":["test"]}`, 400)
	emptySample := post("", `{"sample_dates":true,"query":"海边"}`, 200)
	for _, want := range []string{`"total":0`, `"search_state":"no_match"`, `"ranked_ids":[]`, `"matched_ids":[]`} {
		if !strings.Contains(emptySample, want) {
			t.Fatal(emptySample)
		}
	}
	t.Setenv("HOMEROLL_PHOTO_INDEX_HELPER", filepath.Join(tmp, "missing"))
	fallback := post("", `{"query":"海边"}`, 200)
	if !strings.Contains(fallback, `"search_state":"unavailable"`) || !strings.Contains(fallback, `"matched_ids":[]`) || !strings.Contains(fallback, `"stage":"item"`) {
		t.Fatal(fallback)
	}
	post("", `{"path":"untrusted"}`, 400)
	data := post("", `{"use_ollama":true}`, 200)
	if !strings.Contains(data, modelWarning) || calls.Load() != 0 {
		t.Fatal("unverified model received input")
	}
	cfg := domain.SavedAIConfig{Model: "qwen2.5vl:7b", ProviderID: "ollama", SendThumbnails: true, LastTestReply: "OK"}
	if _, err := db.SaveVerifiedAIConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	data = post("", `{"use_ollama":true}`, 200)
	if strings.Contains(data, "thumbnail") || strings.Contains(data, tmp) || strings.Contains(data, "ocr_snippet") {
		t.Fatal("private fields leaked")
	}
	lines := strings.Split(strings.TrimSpace(data), "\n")
	var done struct {
		ID    string `json:"preview_id"`
		Calls int    `json:"model_calls"`
	}
	if len(lines) != 8 || json.Unmarshal([]byte(lines[7]), &done) != nil || done.ID == "" || done.Calls != 3 || calls.Load() != 3 {
		t.Fatal(data)
	}
	var first struct {
		Item photoreview.Item `json:"item"`
	}
	if err := json.Unmarshal([]byte(lines[1]), &first); err != nil || !slices.Equal(first.Item.Tags, []string{"人像", "多人", "美食"}) {
		t.Fatal(lines[1])
	}
	id := first.Item.AssetID
	apply := fmt.Sprintf(`{"confirm":true,"preview_id":%q,"asset_ids":[%q]}`, done.ID, id)
	search := post("", fmt.Sprintf(`{"query":"海边","asset_ids":[%q]}`, id), 200)
	lines = strings.Split(strings.TrimSpace(search), "\n")
	var result struct {
		ID string `json:"preview_id"`
	}
	if len(lines) != 3 || json.Unmarshal([]byte(lines[2]), &result) != nil || result.ID == "" || result.ID == done.ID {
		t.Fatal(search)
	}
	// The search ID is read-only. The existing tag preview remains usable.
	post("/apply", strings.Replace(apply, done.ID, result.ID, 1), 409)
	post("/apply", strings.Replace(apply, "true", "false", 1), 400)
	post("/apply", strings.Replace(apply, id, "not-in-preview", 1), 409)
	if _, n, _, err := db.ListTagSummaries(false); err != nil || n != 0 {
		t.Fatal("preview wrote tags", err)
	}
	if _, err := db.SetAssetTags(id, []string{"人像"}, nil, "user", 1); err != nil {
		t.Fatal(err)
	}
	if resp := post("/apply", apply, 200); !strings.Contains(resp, `"added":2`) {
		t.Fatal(resp)
	}
	post("/apply", apply, 409)
	if _, n, _, err := db.ListTagSummaries(false); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	cfg.Model = "another"
	if _, err := db.SaveAIConfig(cfg); err != nil || s.reviewModel() != "" {
		t.Fatal("verification inherited by other model", err)
	}
	preview := post("", fmt.Sprintf(`{"asset_ids":[%q]}`, id), 200)
	lines = strings.Split(strings.TrimSpace(preview), "\n")
	if len(lines) != 3 || json.Unmarshal([]byte(lines[2]), &done) != nil || done.Calls != 0 {
		t.Fatal(preview)
	}
	if err := os.WriteFile(filepath.Join(tmp, first.Item.Name), []byte{99}, 0600); err != nil {
		t.Fatal(err)
	}
	post("/apply", fmt.Sprintf(`{"confirm":true,"preview_id":%q,"asset_ids":[%q]}`, done.ID, id), 409)
}
