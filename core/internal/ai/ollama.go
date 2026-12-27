package ai

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
)

var (
	ErrOllamaOffline = errors.New("未连接到本机 Ollama，请启动后重试")
	errOllamaCloud   = errors.New("云端模型不能用于本地审图，请选择本地模型")
	errOllamaFakeIP  = errors.New("Ollama 已拦截疑似代理 Fake-IP 地址")
	// Only the default Ollama registry. No hostnames, ports, URL schemes or path traversal.
	ollamaID          = regexp.MustCompile(`^([A-Za-z0-9][A-Za-z0-9_-]*/)?[A-Za-z0-9][A-Za-z0-9._-]*(:[A-Za-z0-9][A-Za-z0-9._-]*)?$`)
	ollamaDownloadURL = regexp.MustCompile(`(?i)https?://[^\s"<>]+`)
	fakeIPv4          = netip.MustParsePrefix("198.18.0.0/15")
	fakeIPv6          = netip.MustParsePrefix("2001:2::/48")
	ollamaClient      = &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
)

type OllamaModel struct {
	AIProviderModel
	Installed bool `json:"installed"`
	Running   bool `json:"running"`
}

type OllamaStatus struct {
	Online     bool          `json:"online"`
	Models     []OllamaModel `json:"models"`
	CloudCount int           `json:"cloud_count"`
	cloud      map[string]bool
}

type ollamaInfo struct {
	Name         string   `json:"name"`
	Digest       string   `json:"digest"`
	Model        string   `json:"model"`
	Size         int64    `json:"size"`
	Capabilities []string `json:"capabilities"`
	RemoteHost   string   `json:"remote_host"`
	RemoteModel  string   `json:"remote_model"`
}

func (m ollamaInfo) cloud() bool {
	return m.RemoteHost != "" || m.RemoteModel != "" || cloudTag(m.Name) || cloudTag(m.Model)
}

func (m ollamaInfo) vision(name string) bool {
	if len(m.Capabilities) > 0 {
		return slices.Contains(m.Capabilities, "vision")
	}
	return isVisionLikeModel(name)
}

func (m ollamaInfo) id() string {
	name := m.Name
	if name == "" {
		name = m.Model
	}
	return strings.TrimPrefix(name, "registry.ollama.ai/")
}

func cloudTag(name string) bool {
	s := strings.TrimSuffix(strings.ToLower(name), ":latest")
	return strings.HasSuffix(s, ":cloud") || strings.HasSuffix(s, "-cloud") || strings.Contains(s, ":cloud-")
}

// The desktop cannot override the address. Even test overrides must stay on loopback.
func loopbackOllama(root string) bool {
	u, err := url.Parse(root)
	return err == nil && u.Scheme == "http" && u.User == nil && u.Path == "" && u.RawQuery == "" && u.Fragment == "" &&
		(net.ParseIP(u.Hostname()).IsLoopback() || strings.EqualFold(u.Hostname(), "localhost"))
}

func validOllamaModel(name string) error {
	if len(name) > 180 || !ollamaID.MatchString(name) || strings.Contains(name, "..") {
		return errors.New("请输入 Ollama 模型名，例如 qwen2.5vl:7b，不支持指定仓库地址")
	}
	if cloudTag(name) {
		return errOllamaCloud
	}
	return nil
}

func modelKey(name string) string {
	return strings.TrimSuffix(strings.TrimPrefix(strings.ToLower(name), "library/"), ":latest")
}

// No credentials, redirects or arbitrary endpoints from the run request.
func ollamaRequest(ctx context.Context, root, path string, payload any) (*http.Response, error) {
	method := http.MethodGet
	var body io.Reader
	if payload != nil {
		method = http.MethodPost
		data, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, root+path, body)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := ollamaClient.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		defer resp.Body.Close()
		var failure struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&failure)
		if path == "/api/pull" {
			return nil, ollamaPullError(fmt.Sprintf("HTTP %d %s", resp.StatusCode, failure.Error))
		}
		return nil, fmt.Errorf("Ollama %s HTTP %d %s", path, resp.StatusCode, failure.Error)
	}
	return resp, nil
}

func listOllama(ctx context.Context, root, path string, timeout time.Duration) ([]ollamaInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	resp, err := ollamaRequest(ctx, root, path, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var data struct {
		Models []ollamaInfo `json:"models"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&data); err != nil || data.Models == nil {
		return nil, ErrOllamaOffline
	}
	return data.Models, nil
}

func ollamaCatalog(ctx context.Context, root string, timeout time.Duration) OllamaStatus {
	tags, err := listOllama(ctx, root, "/api/tags", timeout)
	out := OllamaStatus{Online: err == nil, cloud: make(map[string]bool)}
	for _, tag := range tags {
		if tag.cloud() {
			out.cloud[modelKey(tag.id())] = true
		}
	}
	out.CloudCount = len(out.cloud)
	seen := make(map[string]bool)
	for _, tag := range tags {
		name := tag.id()
		key := modelKey(name)
		if out.cloud[key] || seen[key] || validOllamaModel(name) != nil {
			continue
		}
		seen[key] = true
		out.Models = append(out.Models, OllamaModel{
			AIProviderModel: AIProviderModel{ID: name, Label: name, Vision: tag.vision(name), SizeBytes: tag.Size},
			Installed:       true,
		})
	}
	preset, _ := LookupProviderPreset("ollama")
	for _, m := range preset.Models {
		key := modelKey(m.ID)
		if !seen[key] && !out.cloud[key] {
			out.Models = append(out.Models, OllamaModel{AIProviderModel: m})
		}
	}
	return out
}

// LocalOllamaStatus still advertises downloadable recommendations when offline.
// /api/ps is optional so that older Ollama versions can still enumerate models.
func LocalOllamaStatus(ctx context.Context, host string) OllamaStatus {
	root := normalizeOllamaRoot(host)
	if !loopbackOllama(root) {
		return OllamaStatus{Models: []OllamaModel{}}
	}
	status := ollamaCatalog(ctx, root, 2*time.Second)
	if status.Online {
		active, _ := listOllama(ctx, root, "/api/ps", time.Second)
		running := make(map[string]bool)
		for _, m := range active {
			if !m.cloud() {
				running[modelKey(m.id())] = true
			}
		}
		for i, m := range status.Models {
			status.Models[i].Running = m.Installed && running[modelKey(m.ID)]
		}
	}
	return status
}

type OllamaPlan struct {
	Model     string `json:"model"`
	NeedsPull bool   `json:"needs_pull"`
	root      string
}

func PlanOllama(ctx context.Context, host, name string) (OllamaPlan, error) {
	if err := validOllamaModel(name); err != nil {
		return OllamaPlan{}, err
	}
	root := normalizeOllamaRoot(host)
	if !loopbackOllama(root) {
		return OllamaPlan{}, ErrOllamaOffline
	}
	status := ollamaCatalog(ctx, root, 3*time.Second)
	if !status.Online {
		return OllamaPlan{}, ErrOllamaOffline
	}
	key := modelKey(name)
	if status.cloud[key] {
		return OllamaPlan{}, errOllamaCloud
	}
	for _, m := range status.Models {
		if m.Installed && modelKey(m.ID) == key {
			return OllamaPlan{Model: m.ID, root: root}, nil
		}
	}
	return OllamaPlan{Model: name, NeedsPull: true, root: root}, nil
}

type OllamaProgress struct {
	Stage     string                `json:"stage"`
	Message   string                `json:"message"`
	Completed int64                 `json:"completed,omitempty"`
	Total     int64                 `json:"total,omitempty"`
	Config    *domain.SavedAIConfig `json:"config,omitempty"`
}

// Ollama may include a signed blob URL in both HTTP and streaming errors.
func ollamaPullError(detail string) error {
	if _, target, blocked := strings.Cut(detail, "redirect target not allowed: "); blocked {
		host, rawIP, nonPublic := strings.Cut(target, " resolves to non-public ")
		if !nonPublic {
			return errors.New("Ollama 已拦截下载重定向，请检查网络和代理设置")
		}
		ip, err := netip.ParseAddr(strings.TrimSpace(rawIP))
		if err != nil || !(fakeIPv4.Contains(ip.Unmap()) || fakeIPv6.Contains(ip)) {
			return errors.New("下载域名解析到非公网地址，Ollama 已拦截下载，请检查 DNS 设置")
		}
		// Only recommend exact known registry hosts, never arbitrary redirect targets.
		host = strings.ToLower(host)
		switch host {
		case "dd20bb891979d25aebc8bec07b2b3bbc.r2.cloudflarestorage.com", "registry.ollama.ai":
			return fmt.Errorf("%w %s。请将 %s 加入代理的 fake-ip-filter，重载配置后重试", errOllamaFakeIP, ip, host)
		default:
			return errors.New("Ollama 已拦截疑似代理 Fake-IP 地址，请检查代理的 DNS 设置后重试")
		}
	}
	detail = ollamaDownloadURL.ReplaceAllString(detail, "下载地址")
	summary := strings.Join(strings.Fields(detail), " ")
	if runes := []rune(summary); len(runes) > 200 {
		summary = string(runes[:200])
	}
	return fmt.Errorf("模型下载失败：%s", summary)
}

func (p OllamaPlan) pullOnce(ctx context.Context, emit func(OllamaProgress) error) error {
	if err := emit(OllamaProgress{Stage: "pulling", Message: "正在获取模型清单…"}); err != nil {
		return err
	}
	resp, err := ollamaRequest(ctx, p.root, "/api/pull", map[string]any{"model": p.Model, "stream": true})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	scanner := bufio.NewScanner(resp.Body)
	for scanner.Scan() {
		var update struct {
			Status    string `json:"status"`
			Completed int64  `json:"completed"`
			Total     int64  `json:"total"`
			Error     string `json:"error"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &update); err != nil {
			return fmt.Errorf("无法读取模型下载进度：%w", err)
		}
		if update.Error != "" {
			return ollamaPullError(update.Error)
		}
		if update.Status == "success" {
			return nil
		}
		msg := "正在下载 " + p.Model
		switch update.Status {
		case "pulling manifest":
			msg = "正在获取模型清单…"
		case "verifying sha256 digest", "writing manifest", "removing any unused layers":
			msg = "正在校验并安装模型…"
		}
		if err := emit(OllamaProgress{Stage: "pulling", Message: msg, Completed: update.Completed, Total: update.Total}); err != nil {
			return err
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	return errors.New("模型下载中断，请重试")
}

// Check again immediately before inference: remote aliases can have local-looking names.
func checkLocalModel(ctx context.Context, root, name string) (bool, error) {
	plan, err := PlanOllama(ctx, root, name)
	if err != nil {
		return false, err
	}
	if plan.NeedsPull {
		return false, errors.New("本机未找到该模型，请安装后重试")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	resp, err := ollamaRequest(ctx, root, "/api/show", map[string]string{"model": name})
	if err != nil {
		return false, fmt.Errorf("无法确认本地模型：%w", err)
	}
	defer resp.Body.Close()
	var info ollamaInfo
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(&info); err != nil {
		return false, err
	}
	if info.cloud() {
		return false, errOllamaCloud
	}
	if len(info.Capabilities) > 0 && !slices.Contains(info.Capabilities, "completion") {
		return false, errors.New("此模型不支持对话，请选择对话或视觉模型")
	}
	return info.vision(name), nil
}

// Run never uses photo data or a saved API key. Return an unsaved candidate only
// after the same OpenAI-compatible endpoint used by the advisor actually replies.
func (p OllamaPlan) Run(ctx context.Context, thumbnails bool, emit func(OllamaProgress) error) (domain.SavedAIConfig, error) {
	var cfg domain.SavedAIConfig
	if p.NeedsPull {
		if err := p.pull(ctx, emit); err != nil {
			return cfg, err
		}
	}
	if err := emit(OllamaProgress{Stage: "testing", Message: "正在加载并测试 " + p.Model + "…"}); err != nil {
		return cfg, err
	}
	vision, err := checkLocalModel(ctx, p.root, p.Model)
	if err != nil {
		return cfg, err
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	baseURL := p.root + "/v1"
	reply, err := postChat(ctx, ollamaClient, BYOKConfig{BaseURL: baseURL, Model: p.Model}, connectionTestMessages())
	if err != nil {
		return cfg, err
	}
	if reply == "" {
		return cfg, errors.New("本地模型未返回有效回复")
	}
	return domain.SavedAIConfig{ProviderID: "ollama", BaseURL: baseURL, Model: p.Model, SendThumbnails: thumbnails && vision, LastTestReply: reply}, nil
}
