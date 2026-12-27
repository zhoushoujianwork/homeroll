package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestListProviderPresetsCatalogOrderAndOllamaAutoDetect(t *testing.T) {
	mockOllama := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/tags" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"models": []map[string]any{
				{"name": "llama3.2:latest"},
				{"name": "gemma3:12b"},
				{"name": "qwen2.5vl:7b"},
			},
		})
	}))
	defer mockOllama.Close()

	presets := ListProviderPresets(context.Background(), mockOllama.URL)
	wantOrder := []string{"qwen", "gemini", "zhipu", "openai", "deepseek", "siliconflow", "openrouter", "ollama", "custom"}
	if len(presets) != len(wantOrder) {
		t.Fatalf("expected %d providers, got %d", len(wantOrder), len(presets))
	}
	for i, wantID := range wantOrder {
		if presets[i].ID != wantID {
			t.Fatalf("provider[%d]: want %q, got %q", i, wantID, presets[i].ID)
		}
	}

	// Verify key metadata on specific providers
	if presets[0].BaseURL != "https://dashscope.aliyuncs.com/compatible-mode/v1" || presets[0].DefaultModel != "qwen-vl-max-latest" || !presets[0].SupportsVision {
		t.Fatalf("unexpected qwen preset: %+v", presets[0])
	}
	if presets[4].ID != "deepseek" || presets[4].SupportsVision {
		t.Fatalf("expected deepseek supports_vision=false, got: %+v", presets[4])
	}

	// Verify live Ollama auto-detection picked a vision-like model and prepended detected models
	ollama := presets[7]
	if !ollama.LocalDetected {
		t.Fatalf("expected ollama.LocalDetected=true")
	}
	if len(ollama.LocalModels) != 3 {
		t.Fatalf("expected 3 local models, got %+v", ollama.LocalModels)
	}
	if ollama.DefaultModel != "gemma3:12b" {
		t.Fatalf("expected first vision-like local model gemma3:12b as default, got %q", ollama.DefaultModel)
	}
	if len(ollama.Models) < 3 || ollama.Models[0].ID != "llama3.2:latest" || ollama.Models[1].ID != "gemma3:12b" || !ollama.Models[1].Vision {
		t.Fatalf("expected local models prepended with vision flags, got %+v", ollama.Models)
	}
	// Ensure no duplicate qwen2.5vl:7b in merged models list
	seen := map[string]int{}
	for _, m := range ollama.Models {
		seen[m.ID]++
		if seen[m.ID] > 1 {
			t.Fatalf("duplicate model %q in ollama preset: %+v", m.ID, ollama.Models)
		}
	}
}

func TestListProviderPresetsOllamaUnreachableFastFallback(t *testing.T) {
	// Closed server guarantees immediate connection refused -> LocalDetected=false
	closedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	closedURL := closedSrv.URL
	closedSrv.Close()

	presets := ListProviderPresets(context.Background(), closedURL)
	ollama := presets[7]
	if ollama.ID != "ollama" || ollama.LocalDetected || len(ollama.LocalModels) != 0 || ollama.DefaultModel != "qwen2.5vl:7b" {
		t.Fatalf("unexpected fallback ollama preset: %+v", ollama)
	}
}

func TestOpenProviderConsoleAllowlisting(t *testing.T) {
	var opened []string
	orig := urlOpener
	urlOpener = func(_ context.Context, targetURL string) error {
		opened = append(opened, targetURL)
		return nil
	}
	defer func() { urlOpener = orig }()

	// 1. Valid built-in provider ID resolves catalog ConsoleURL
	gotURL, err := OpenProviderConsole(context.Background(), "qwen", "")
	if err != nil {
		t.Fatalf("OpenProviderConsole(qwen): %v", err)
	}
	if gotURL != "https://bailian.console.aliyun.com/?apiKey=1#/api-key" {
		t.Fatalf("unexpected qwen console url: %q", gotURL)
	}

	// 2. Valid https:// custom URL
	gotURL, err = OpenProviderConsole(context.Background(), "custom", "https://example.com/api-keys")
	if err != nil {
		t.Fatalf("OpenProviderConsole(custom https): %v", err)
	}
	if gotURL != "https://example.com/api-keys" {
		t.Fatalf("unexpected custom url: %q", gotURL)
	}
	if len(opened) != 2 {
		t.Fatalf("expected 2 valid browser launches, got %d (%+v)", len(opened), opened)
	}

	// 3. Reject unsafe schemes, whitespace, control chars, unknown providers, empty console URLs
	badCases := []struct {
		providerID string
		customURL  string
	}{
		{"", "http://example.com/keys"},
		{"", "file:///etc/passwd"},
		{"", "javascript:alert(1)"},
		{"", "https://example.com/keys?a=1 b=2"},
		{"", "https://example.com/\nfoo"},
		{"", "https:///no-host"},
		{"custom", ""},
		{"nonexistent-provider", ""},
	}
	for _, tc := range badCases {
		if u, err := OpenProviderConsole(context.Background(), tc.providerID, tc.customURL); err == nil {
			t.Fatalf("expected error for (%q, %q), got url=%q", tc.providerID, tc.customURL, u)
		}
	}
	if len(opened) != 2 {
		t.Fatalf("rejected URLs must never invoke urlOpener; opened=%+v", opened)
	}
}

func TestFetchAvailableModelsOpenAICompatible(t *testing.T) {
	var authHeader string
	var gotPath string

	mockSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authHeader = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		data := make([]map[string]string, 0, 75)
		for i := 75; i >= 1; i-- {
			data = append(data, map[string]string{"id": fmt.Sprintf("model-%03d", i)})
		}
		// Add a duplicate and an empty ID to verify dedupe & cleanup
		data = append(data, map[string]string{"id": "model-001"}, map[string]string{"id": "  "})
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	defer mockSrv.Close()

	models, err := FetchAvailableModels(context.Background(), BYOKConfig{
		BaseURL: mockSrv.URL + "/v1/",
		APIKey:  "sk-live-secret",
	})
	if err != nil {
		t.Fatalf("FetchAvailableModels: %v", err)
	}
	if authHeader != "Bearer sk-live-secret" {
		t.Fatalf("expected Authorization Bearer header, got %q", authHeader)
	}
	if gotPath != "/v1/models" {
		t.Fatalf("expected GET /v1/models, got %q", gotPath)
	}
	if len(models) != 60 {
		t.Fatalf("expected capped 60 sorted models, got %d", len(models))
	}
	if models[0] != "model-001" || models[59] != "model-060" {
		t.Fatalf("expected sorted model-001..model-060, got first=%q last=%q", models[0], models[59])
	}

	// Verify HTTP error surfaces cleanly
	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "invalid api key", http.StatusUnauthorized)
	}))
	defer errSrv.Close()

	if _, err := FetchAvailableModels(context.Background(), BYOKConfig{BaseURL: errSrv.URL + "/v1"}); err == nil || !strings.Contains(err.Error(), "HTTP 401") {
		t.Fatalf("expected HTTP 401 error, got %v", err)
	}
}
