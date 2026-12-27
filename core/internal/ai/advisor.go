package ai

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
	"github.com/zhoushoujianwork/homeroll/core/internal/media"
	"github.com/zhoushoujianwork/homeroll/core/internal/planner"
)

type BYOKConfig struct {
	BaseURL        string `json:"base_url"`
	APIKey         string `json:"api_key"`
	Model          string `json:"model"`
	SendThumbnails bool   `json:"send_thumbnails"`
}

type ClusterAdvice struct {
	ClusterID               string `json:"cluster_id"`
	RecommendedKeepReplica  string `json:"recommended_keep_replica_id"`
	Confidence              string `json:"confidence"`
	Reason                  string `json:"reason"`
	SuggestTrashRedundant   bool   `json:"suggest_trash_redundant"`
}

type CleanupAdviceResponse struct {
	Model   string          `json:"model"`
	Summary string          `json:"summary"`
	Advices []ClusterAdvice `json:"advices"`
}

func normalizeChatURL(baseURL string) string {
	u := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if strings.HasSuffix(u, "/chat/completions") {
		return u
	}
	return u + "/chat/completions"
}

func callOpenAICompatible(ctx context.Context, cfg BYOKConfig, messages []map[string]any) (string, error) {
	if strings.TrimSpace(cfg.BaseURL) == "" {
		return "", fmt.Errorf("base_url is required")
	}
	if strings.TrimSpace(cfg.Model) == "" {
		return "", fmt.Errorf("model is required")
	}
	client := &http.Client{Timeout: 45 * time.Second}
	if u, err := url.Parse(normalizeOllamaRoot(cfg.BaseURL)); err == nil && u.Port() == "11434" &&
		(u.Hostname() == "127.0.0.1" || u.Hostname() == "::1" || strings.EqualFold(u.Hostname(), "localhost")) {
		// A saved local model can be replaced by a cloud alias in Ollama.
		// Verify the current model before passing any messages or thumbnails.
		if _, err := checkLocalModel(ctx, normalizeOllamaRoot(cfg.BaseURL), cfg.Model); err != nil {
			return "", err
		}
		client.CheckRedirect = ollamaClient.CheckRedirect
		client.Timeout = 3 * time.Minute
	}
	return postChat(ctx, client, cfg, messages)
}

func postChat(ctx context.Context, client *http.Client, cfg BYOKConfig, messages []map[string]any) (string, error) {
	payload := map[string]any{
		"model":       cfg.Model,
		"temperature": 0.2,
		"messages":    messages,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, normalizeChatURL(cfg.BaseURL), bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	if strings.TrimSpace(cfg.APIKey) != "" {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(cfg.APIKey))
	}

	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("model request failed: %w", err)
	}
	defer resp.Body.Close()

	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if resp.StatusCode >= 300 {
		return "", fmt.Errorf("model API returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}

	var parsed struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", fmt.Errorf("decode model response: %w", err)
	}
	if len(parsed.Choices) == 0 {
		return "", fmt.Errorf("empty model response choices")
	}
	return strings.TrimSpace(parsed.Choices[0].Message.Content), nil
}

// TestBYOKConnection verifies connectivity and credentials against any OpenAI-compatible endpoint (Ollama/OpenAI/Gemini/DeepSeek).
func TestBYOKConnection(ctx context.Context, cfg BYOKConfig) (string, error) {
	return callOpenAICompatible(ctx, cfg, connectionTestMessages())
}

func connectionTestMessages() []map[string]any {
	return []map[string]any{
		{"role": "system", "content": "Reply with one concise line confirming readiness."},
		{"role": "user", "content": "HomeRoll BYOK connection test. Reply OK."},
	}
}

func extractJSONObject(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "```json")
	s = strings.TrimPrefix(s, "```")
	s = strings.TrimSuffix(s, "```")
	s = strings.TrimSpace(s)
	start := strings.Index(s, "{")
	end := strings.LastIndex(s, "}")
	if start >= 0 && end > start {
		return s[start : end+1]
	}
	return s
}

func readSmallImageDataURL(uri, sha string) string {
	servePath, mime, err := media.ResolveDisplayMedia(uri, sha)
	if err != nil || servePath == "" {
		return ""
	}
	info, err := os.Stat(servePath)
	if err != nil || info.Size() == 0 || info.Size() > 1_200_000 {
		return ""
	}
	data, err := os.ReadFile(servePath)
	if err != nil {
		return ""
	}
	if mime == "" {
		mime = "image/jpeg"
	}
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data)
}

// AdviseCleanup uses the user's configured BYOK model to review duplicate/similar groups and recommend which master photo to keep.
// Strictly read-only: NEVER mutates files or ledger.
func AdviseCleanup(ctx context.Context, db *ledger.DB, cfg BYOKConfig, scope string, maxDistance int) (CleanupAdviceResponse, error) {
	plan, err := planner.BuildCleanupPlan(db, scope, maxDistance, nil)
	if err != nil {
		return CleanupAdviceResponse{}, err
	}
	if len(plan.Groups) == 0 {
		emptyMsg := "当前没有检测到重复或视觉相似照片，无需清理。"
		if strings.EqualFold(strings.TrimSpace(scope), "bursts") {
			emptyMsg = "当前没有检测到连拍照片组，无需精选封面。"
		}
		return CleanupAdviceResponse{
			Model:   cfg.Model,
			Summary: emptyMsg,
			Advices: []ClusterAdvice{},
		}, nil
	}

	limit := len(plan.Groups)
	if limit > 12 {
		limit = 12
	}
	subset := plan.Groups[:limit]
	compactJSON, _ := json.MarshalIndent(subset, "", "  ")

	isBursts := strings.EqualFold(strings.TrimSpace(scope), "bursts")
	sysPrompt := `你是 HomeRoll 家庭照片整理参谋。根据提供的重复/视觉相似照片分组信息（及可选缩略图），为每组挑选最值得保留的 1 张主原件，并给出简短中文理由。
规则：
1. 必须仅返回合法 JSON，不要输出多余说明。
2. JSON 结构严格为：{"summary":"一句中文总结","advices":[{"cluster_id":"...","recommended_keep_replica_id":"...","confidence":"high|medium|low","reason":"简短中文理由（20字以内）","suggest_trash_redundant":true}]}
3. 优先保留分辨率更高、体积更大、未压缩的原图；如果两张内容明显不同（误判），请设 suggest_trash_redundant=false 并说明。`

	userText := fmt.Sprintf("以下是 %d 组待审核的重复/相似照片（共 %d 组）：\n%s", limit, len(plan.Groups), string(compactJSON))
	keepLabel := "候选主原件"
	redundantLabel := "冗余候选"
	if isBursts {
		sysPrompt = `你是 HomeRoll 家庭照片连拍精选参谋。根据提供的连拍照片组信息（及可选缩略图），为每组连拍挑选最值得保留的 1 张最佳封面，并给出简短中文理由。
规则：
1. 必须仅返回合法 JSON，不要输出多余说明。
2. JSON 结构严格为：{"summary":"一句中文总结","advices":[{"cluster_id":"...","recommended_keep_replica_id":"...","confidence":"high|medium|low","reason":"简短中文理由（20字以内）","suggest_trash_redundant":true}]}
3. 优先挑选构图更稳、人物未闭眼/更清晰、分辨率更高的一张作为最佳封面；如果多张各有不可替代的瞬间，请设 suggest_trash_redundant=false 并说明。`
		userText = fmt.Sprintf("以下是 %d 组待精选的连拍照片（共 %d 组）：\n%s", limit, len(plan.Groups), string(compactJSON))
		keepLabel = "候选最佳封面"
		redundantLabel = "连拍同组帧"
	}

	var userMsg map[string]any
	if cfg.SendThumbnails {
		parts := []map[string]any{{"type": "text", "text": userText}}
		attached := 0
		for _, g := range subset {
			if attached >= 8 {
				break
			}
			if du := readSmallImageDataURL(g.KeepURI, g.KeepReplicaID); du != "" {
				parts = append(parts,
					map[string]any{"type": "text", "text": fmt.Sprintf("[组 %s %s %s: %s]", g.ClusterID, keepLabel, g.KeepReplicaID, g.KeepOriginalName)},
					map[string]any{"type": "image_url", "image_url": map[string]any{"url": du}},
				)
				attached++
			}
			for _, r := range g.Redundant {
				if attached >= 8 {
					break
				}
				if du := readSmallImageDataURL(r.URI, r.ReplicaID); du != "" {
					parts = append(parts,
						map[string]any{"type": "text", "text": fmt.Sprintf("[组 %s %s %s: %s]", g.ClusterID, redundantLabel, r.ReplicaID, r.OriginalName)},
						map[string]any{"type": "image_url", "image_url": map[string]any{"url": du}},
					)
					attached++
				}
			}
		}
		userMsg = map[string]any{"role": "user", "content": parts}
	} else {
		userMsg = map[string]any{"role": "user", "content": userText}
	}

	rawReply, err := callOpenAICompatible(ctx, cfg, []map[string]any{
		{"role": "system", "content": sysPrompt},
		userMsg,
	})
	if err != nil {
		return CleanupAdviceResponse{}, err
	}

	var parsed CleanupAdviceResponse
	if err := json.Unmarshal([]byte(extractJSONObject(rawReply)), &parsed); err != nil {
		// Graceful fallback if a small local model responded in plain text
		return CleanupAdviceResponse{
			Model:   cfg.Model,
			Summary: rawReply,
			Advices: []ClusterAdvice{},
		}, nil
	}
	parsed.Model = cfg.Model
	return parsed, nil
}
