package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"runtime"
	"sort"
	"strings"
	"time"
	"unicode"
)

const defaultOllamaHost = "http://127.0.0.1:11434"

type AIProviderModel struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Vision bool   `json:"vision"`
	Note   string `json:"note,omitempty"`
}

type AIProviderPreset struct {
	ID             string            `json:"id"` // "qwen" | "gemini" | "openai" | "deepseek" | "zhipu" | "siliconflow" | "openrouter" | "ollama" | "custom"
	Name           string            `json:"name"`
	Badge          string            `json:"badge"`
	Region         string            `json:"region"` // "cn" | "global" | "local"
	BaseURL        string            `json:"base_url"`
	DefaultModel   string            `json:"default_model"`
	RequiresKey    bool              `json:"requires_key"`
	SupportsVision bool              `json:"supports_vision"`
	KeyPlaceholder string            `json:"key_placeholder"`
	ConsoleURL     string            `json:"console_url,omitempty"`
	DocsURL        string            `json:"docs_url,omitempty"`
	KeyHint        string            `json:"key_hint"`
	Models         []AIProviderModel `json:"models"`
	LocalDetected  bool              `json:"local_detected,omitempty"`
	LocalModels    []string          `json:"local_models,omitempty"`
}

func builtinProviderPresets() []AIProviderPreset {
	return []AIProviderPreset{
		{
			ID:             "qwen",
			Name:           "通义千问 · 阿里云百炼",
			Badge:          "国内直连 · 视觉强",
			Region:         "cn",
			BaseURL:        "https://dashscope.aliyuncs.com/compatible-mode/v1",
			DefaultModel:   "qwen-vl-max-latest",
			RequiresKey:    true,
			SupportsVision: true,
			KeyPlaceholder: "sk-...",
			ConsoleURL:     "https://bailian.console.aliyun.com/?apiKey=1#/api-key",
			DocsURL:        "https://help.aliyun.com/zh/model-studio/getting-started/first-api-call-to-qwen",
			KeyHint:        "登录阿里云百炼控制台 -> API-KEY 管理 -> 创建并复制 sk- 开头的密钥",
			Models: []AIProviderModel{
				{ID: "qwen-vl-max-latest", Label: "Qwen-VL-Max (视觉旗舰)", Vision: true, Note: "推荐 · 识图与连拍选片精度高"},
				{ID: "qwen-vl-plus", Label: "Qwen-VL-Plus (视觉均衡)", Vision: true, Note: "响应快、成本更低"},
				{ID: "qwen-plus", Label: "Qwen-Plus (纯文本)", Vision: false, Note: "仅基于元数据推理，不传缩略图"},
			},
		},
		{
			ID:             "gemini",
			Name:           "Google Gemini",
			Badge:          "多模态 · 免费额度",
			Region:         "global",
			BaseURL:        "https://generativelanguage.googleapis.com/v1beta/openai",
			DefaultModel:   "gemini-2.5-flash",
			RequiresKey:    true,
			SupportsVision: true,
			KeyPlaceholder: "AIza...",
			ConsoleURL:     "https://aistudio.google.com/apikey",
			DocsURL:        "https://ai.google.dev/gemini-api/docs/openai",
			KeyHint:        "登录 Google AI Studio -> Create API key，免费额度即可用于相册选片",
			Models: []AIProviderModel{
				{ID: "gemini-2.5-flash", Label: "Gemini 2.5 Flash", Vision: true, Note: "推荐 · 多模态速度快"},
				{ID: "gemini-2.5-pro", Label: "Gemini 2.5 Pro", Vision: true, Note: "复杂细节对比与审美更强"},
			},
		},
		{
			ID:             "zhipu",
			Name:           "智谱 GLM (BigModel)",
			Badge:          "国内直连 · 免费视觉",
			Region:         "cn",
			BaseURL:        "https://open.bigmodel.cn/api/paas/v4",
			DefaultModel:   "glm-4v-flash",
			RequiresKey:    true,
			SupportsVision: true,
			KeyPlaceholder: "id.secret",
			ConsoleURL:     "https://bigmodel.cn/usercenter/proj-mgmt/apikeys",
			DocsURL:        "https://open.bigmodel.cn/dev/api",
			KeyHint:        "登录智谱 BigModel 控制台 -> API Keys，glm-4v-flash 提供免费视觉额度",
			Models: []AIProviderModel{
				{ID: "glm-4v-flash", Label: "GLM-4V-Flash", Vision: true, Note: "推荐 · 免费视觉模型"},
				{ID: "glm-4v-plus", Label: "GLM-4V-Plus", Vision: true, Note: "更高精度视觉识别"},
				{ID: "glm-4-flash", Label: "GLM-4-Flash (纯文本)", Vision: false, Note: "免费纯文本元数据推理"},
			},
		},
		{
			ID:             "openai",
			Name:           "OpenAI",
			Badge:          "通用视觉旗舰",
			Region:         "global",
			BaseURL:        "https://api.openai.com/v1",
			DefaultModel:   "gpt-4.1-mini",
			RequiresKey:    true,
			SupportsVision: true,
			KeyPlaceholder: "sk-proj-...",
			ConsoleURL:     "https://platform.openai.com/api-keys",
			DocsURL:        "https://platform.openai.com/docs/guides/vision",
			KeyHint:        "登录 OpenAI Platform -> API keys -> Create new secret key",
			Models: []AIProviderModel{
				{ID: "gpt-4.1-mini", Label: "GPT-4.1 mini", Vision: true, Note: "推荐 · 视觉性价比均衡"},
				{ID: "gpt-4o-mini", Label: "GPT-4o mini", Vision: true, Note: "轻量快速多模态"},
				{ID: "gpt-4.1", Label: "GPT-4.1", Vision: true, Note: "旗舰视觉与综合推理"},
			},
		},
		{
			ID:             "deepseek",
			Name:           "DeepSeek",
			Badge:          "高性价比文本推理",
			Region:         "cn",
			BaseURL:        "https://api.deepseek.com/v1",
			DefaultModel:   "deepseek-chat",
			RequiresKey:    true,
			SupportsVision: false,
			KeyPlaceholder: "sk-...",
			ConsoleURL:     "https://platform.deepseek.com/api_keys",
			DocsURL:        "https://api-docs.deepseek.com/",
			KeyHint:        "登录 DeepSeek 开放平台 -> API keys 创建密钥（仅支持纯文本元数据分析）",
			Models: []AIProviderModel{
				{ID: "deepseek-chat", Label: "DeepSeek-V3 (Chat)", Vision: false, Note: "高性价比元数据整理"},
				{ID: "deepseek-reasoner", Label: "DeepSeek-R1 (Reasoner)", Vision: false, Note: "深度推理对比"},
			},
		},
		{
			ID:             "siliconflow",
			Name:           "硅基流动 SiliconFlow",
			Badge:          "国内开源视觉聚合",
			Region:         "cn",
			BaseURL:        "https://api.siliconflow.cn/v1",
			DefaultModel:   "Qwen/Qwen2.5-VL-72B-Instruct",
			RequiresKey:    true,
			SupportsVision: true,
			KeyPlaceholder: "sk-...",
			ConsoleURL:     "https://cloud.siliconflow.cn/account/ak",
			DocsURL:        "https://docs.siliconflow.cn/",
			KeyHint:        "登录 SiliconFlow 控制台 -> API 密钥 -> 新建密钥，一站调用开源视觉模型",
			Models: []AIProviderModel{
				{ID: "Qwen/Qwen2.5-VL-72B-Instruct", Label: "Qwen2.5-VL-72B", Vision: true, Note: "推荐 · 开源视觉旗舰"},
				{ID: "deepseek-ai/DeepSeek-V3", Label: "DeepSeek-V3 (纯文本)", Vision: false, Note: "高性价比文本推理"},
			},
		},
		{
			ID:             "openrouter",
			Name:           "OpenRouter",
			Badge:          "多模型一站聚合",
			Region:         "global",
			BaseURL:        "https://openrouter.ai/api/v1",
			DefaultModel:   "google/gemini-2.5-flash",
			RequiresKey:    true,
			SupportsVision: true,
			KeyPlaceholder: "sk-or-v1-...",
			ConsoleURL:     "https://openrouter.ai/keys",
			DocsURL:        "https://openrouter.ai/docs",
			KeyHint:        "登录 OpenRouter -> Keys -> Create Key，一个密钥自由切换多家旗舰模型",
			Models: []AIProviderModel{
				{ID: "google/gemini-2.5-flash", Label: "Gemini 2.5 Flash", Vision: true, Note: "推荐 · 多模态高性价比"},
				{ID: "openai/gpt-4.1-mini", Label: "GPT-4.1 mini", Vision: true, Note: "均衡视觉识别"},
				{ID: "anthropic/claude-3.7-sonnet", Label: "Claude 3.7 Sonnet", Vision: true, Note: "构图审美与细节推理强"},
			},
		},
		{
			ID:             "ollama",
			Name:           "本地 Ollama",
			Badge:          "100% 离线 · 零 Key",
			Region:         "local",
			BaseURL:        "http://127.0.0.1:11434/v1",
			DefaultModel:   "qwen2.5vl:7b",
			RequiresKey:    false,
			SupportsVision: true,
			KeyPlaceholder: "本地模型无需填写 Key",
			ConsoleURL:     "https://ollama.com/download",
			DocsURL:        "https://github.com/ollama/ollama",
			KeyHint:        "本机运行 Ollama 后自动识别已装模型，照片完全不出本机（推荐 qwen2.5vl:7b）",
			Models: []AIProviderModel{
				{ID: "qwen2.5vl:7b", Label: "Qwen2.5-VL 7B", Vision: true, Note: "推荐 · 中文视觉强"},
				{ID: "llama3.2-vision", Label: "Llama 3.2 Vision", Vision: true, Note: "通用本地视觉"},
				{ID: "llava:latest", Label: "LLaVA", Vision: true, Note: "轻量本地视觉"},
			},
		},
		{
			ID:             "custom",
			Name:           "自定义 OpenAI 兼容",
			Badge:          "自建 / 中转 / LM Studio",
			Region:         "global",
			BaseURL:        "http://127.0.0.1:1234/v1",
			DefaultModel:   "",
			RequiresKey:    false,
			SupportsVision: true,
			KeyPlaceholder: "按需填写 API Key",
			ConsoleURL:     "",
			DocsURL:        "",
			KeyHint:        "支持任意 OpenAI 兼容接口（LM Studio、vLLM、OneAPI、NewAPI 或私有网关）",
			Models:         []AIProviderModel{},
		},
	}
}

func normalizeOllamaRoot(raw string) string {
	u := strings.TrimRight(strings.TrimSpace(raw), "/")
	if u == "" {
		return defaultOllamaHost
	}
	u = strings.TrimSuffix(u, "/chat/completions")
	u = strings.TrimSuffix(u, "/api/tags")
	u = strings.TrimSuffix(u, "/v1")
	return strings.TrimRight(u, "/")
}

func isVisionLikeModel(modelID string) bool {
	s := strings.ToLower(strings.TrimSpace(modelID))
	visionTokens := []string{
		"vl", "vision", "llava", "minicpm-v", "gemma3", "moondream",
		"bakllava", "pixtral", "4v", "4o", "4.1", "gemini", "claude-3", "claude-4", "omni",
	}
	for _, tok := range visionTokens {
		if strings.Contains(s, tok) {
			return true
		}
	}
	return false
}

func probeOllamaTags(ctx context.Context, ollamaHost string, timeout time.Duration) (bool, []string, error) {
	root := normalizeOllamaRoot(ollamaHost)
	probeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, root+"/api/tags", nil)
	if err != nil {
		return false, nil, err
	}
	client := &http.Client{Timeout: timeout}
	resp, err := client.Do(req)
	if err != nil {
		return false, nil, err
	}
	defer resp.Body.Close()

	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
	if resp.StatusCode >= 300 {
		return false, nil, fmt.Errorf("ollama /api/tags returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}

	var parsed struct {
		Models []struct {
			Name string `json:"name"`
		} `json:"models"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return false, nil, fmt.Errorf("decode ollama /api/tags: %w", err)
	}

	seen := map[string]bool{}
	names := make([]string, 0, len(parsed.Models))
	for _, m := range parsed.Models {
		name := strings.TrimSpace(m.Name)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		names = append(names, name)
	}
	return true, names, nil
}

// ListProviderPresets returns the 9 curated AI provider presets in fixed order,
// enriching the local Ollama preset with live auto-detection (600ms fast probe).
func ListProviderPresets(ctx context.Context, ollamaHost string) []AIProviderPreset {
	presets := builtinProviderPresets()

	detected, localModels, err := probeOllamaTags(ctx, ollamaHost, 600*time.Millisecond)
	if err != nil || !detected {
		return presets
	}

	for i := range presets {
		if presets[i].ID != "ollama" {
			continue
		}
		presets[i].LocalDetected = true
		presets[i].LocalModels = localModels

		if len(localModels) == 0 {
			break
		}

		// Pick first vision-like local model as default, else first detected local model.
		chosenDefault := localModels[0]
		for _, m := range localModels {
			if isVisionLikeModel(m) {
				chosenDefault = m
				break
			}
		}
		presets[i].DefaultModel = chosenDefault

		// Prepend detected local models ahead of curated suggestions without duplicates.
		merged := make([]AIProviderModel, 0, len(localModels)+len(presets[i].Models))
		seen := map[string]bool{}
		for _, m := range localModels {
			seen[m] = true
			merged = append(merged, AIProviderModel{
				ID:     m,
				Label:  m + " (本机已安装)",
				Vision: isVisionLikeModel(m),
				Note:   "Ollama 本机已就绪",
			})
		}
		for _, curated := range presets[i].Models {
			if seen[curated.ID] {
				continue
			}
			merged = append(merged, curated)
		}
		presets[i].Models = merged
		break
	}

	return presets
}

// LookupProviderPreset finds a built-in provider preset by ID.
func LookupProviderPreset(providerID string) (AIProviderPreset, bool) {
	id := strings.ToLower(strings.TrimSpace(providerID))
	for _, p := range builtinProviderPresets() {
		if p.ID == id {
			return p, true
		}
	}
	return AIProviderPreset{}, false
}

// validateHTTPSURL enforces strict https:// allowlisting with non-empty host and no whitespace/control chars.
func validateHTTPSURL(raw string) (string, error) {
	if raw == "" {
		return "", fmt.Errorf("console url is required")
	}
	for _, r := range raw {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return "", fmt.Errorf("console url contains disallowed whitespace or control characters")
		}
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("invalid console url: %w", err)
	}
	if strings.ToLower(parsed.Scheme) != "https" {
		return "", fmt.Errorf("only https:// console URLs are allowed (got %q)", parsed.Scheme)
	}
	if strings.TrimSpace(parsed.Host) == "" || strings.TrimSpace(parsed.Hostname()) == "" {
		return "", fmt.Errorf("console url must include a valid host")
	}
	return parsed.String(), nil
}

func defaultOpenBrowserURL(ctx context.Context, targetURL string) error {
	switch runtime.GOOS {
	case "darwin":
		return exec.CommandContext(ctx, "open", targetURL).Run()
	case "windows":
		return exec.CommandContext(ctx, "rundll32", "url.dll,FileProtocolHandler", targetURL).Run()
	default:
		return exec.CommandContext(ctx, "xdg-open", targetURL).Run()
	}
}

// urlOpener is swappable in unit tests to verify allowlisting and resolution without spawning a browser.
var urlOpener = defaultOpenBrowserURL

// SetURLOpenerForTest overrides the OS browser launcher for hermetic tests and returns a restore callback.
func SetURLOpenerForTest(fn func(ctx context.Context, targetURL string) error) func() {
	prev := urlOpener
	if fn == nil {
		urlOpener = defaultOpenBrowserURL
	} else {
		urlOpener = fn
	}
	return func() {
		urlOpener = prev
	}
}

// OpenProviderConsole resolves a provider's official console URL (or strictly validates customURL as https://)
// and launches it in the user's system default browser.
func OpenProviderConsole(ctx context.Context, providerID, customURL string) (string, error) {
	target := customURL
	if target == "" {
		preset, ok := LookupProviderPreset(providerID)
		if !ok {
			return "", fmt.Errorf("unknown provider_id: %q", providerID)
		}
		if preset.ConsoleURL == "" {
			return "", fmt.Errorf("provider %q has no official console URL", providerID)
		}
		target = preset.ConsoleURL
	}

	safeURL, err := validateHTTPSURL(target)
	if err != nil {
		return "", err
	}
	if err := urlOpener(ctx, safeURL); err != nil {
		return "", fmt.Errorf("open system browser: %w", err)
	}
	return safeURL, nil
}

func isOllamaBaseURL(baseURL string) bool {
	parsed, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil {
		return false
	}
	_, port, err := net.SplitHostPort(parsed.Host)
	if err == nil && port == "11434" {
		return true
	}
	return strings.Contains(strings.ToLower(parsed.Host), ":11434")
}

func normalizeModelsURL(baseURL string) string {
	u := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	u = strings.TrimSuffix(u, "/chat/completions")
	if strings.HasSuffix(u, "/models") {
		return u
	}
	return u + "/models"
}

// FetchAvailableModels queries live available models from either local Ollama (/api/tags)
// or any OpenAI-compatible GET <base_url>/models endpoint, returning up to 60 sorted model IDs.
func FetchAvailableModels(ctx context.Context, cfg BYOKConfig) ([]string, error) {
	baseURL := strings.TrimSpace(cfg.BaseURL)
	if baseURL == "" {
		return nil, fmt.Errorf("base_url is required")
	}

	if isOllamaBaseURL(baseURL) {
		_, models, err := probeOllamaTags(ctx, baseURL, 8*time.Second)
		if err != nil {
			return nil, fmt.Errorf("query ollama models failed: %w", err)
		}
		sort.Strings(models)
		if len(models) > 60 {
			models = models[:60]
		}
		return models, nil
	}

	reqCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, normalizeModelsURL(baseURL), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if key := strings.TrimSpace(cfg.APIKey); key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}

	client := &http.Client{Timeout: 8 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch models failed: %w", err)
	}
	defer resp.Body.Close()

	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("models API returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}

	var parsed struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("decode models response: %w", err)
	}

	seen := map[string]bool{}
	models := make([]string, 0, len(parsed.Data))
	for _, item := range parsed.Data {
		id := strings.TrimSpace(item.ID)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		models = append(models, id)
	}
	sort.Strings(models)
	if len(models) > 60 {
		models = models[:60]
	}
	return models, nil
}
