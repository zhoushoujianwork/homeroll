package ai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"strings"
	"time"
)

func advisorOllamaRoot(baseURL string) string {
	if strings.TrimSpace(baseURL) == "" {
		return ""
	}
	root := normalizeOllamaRoot(baseURL)
	if !loopbackOllama(root) {
		return ""
	}
	u, _ := url.Parse(root)
	if u.Port() != "11434" {
		return ""
	}
	return root
}

type advisorOllamaMessage struct {
	Role    string   `json:"role"`
	Content string   `json:"content"`
	Images  [][]byte `json:"images,omitempty"`
}

// Native Ollama chat can release the runner when the request ends, including
// if HomeRoll exits. The OpenAI-compatible adapter does not forward keep_alive.
func runOllamaAdvisor(parent context.Context, root, model, prompt, input string, images []reviewImage) (text string, err error) {
	if !loopbackOllama(root) {
		return "", ErrOllamaOffline
	}
	ctx, cancel := context.WithTimeout(parent, 3*time.Minute)
	defer cancel()
	vision, err := checkLocalModel(ctx, root, model)
	if err != nil {
		return "", err
	}
	if len(images) > 0 && !vision {
		return "", errors.New("本机模型不支持图片识别")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}

	// On a canceled or broken connection, explicitly expire just this runner.
	// Ollama keeps active references until their requests finish. Detach the
	// cleanup request from the canceled inference, with its own short deadline.
	defer func() {
		if err != nil {
			expireAdvisorModel(parent, root, model)
		}
	}()
	user := advisorOllamaMessage{Role: "user", Content: input}
	if len(images) > 0 {
		var labels []string
		for _, image := range images {
			labels = append(labels, image.label)
			user.Images = append(user.Images, image.jpeg)
		}
		user.Content += "\n图片依次对应以下组和帧：\n" + strings.Join(labels, "\n")
	}
	resp, err := ollamaRequest(ctx, root, "/api/chat", map[string]any{
		"model":      model,
		"stream":     false,
		"format":     "json",
		"keep_alive": 0,
		"options":    map[string]int{"temperature": 0, "num_predict": 1536},
		"messages":   []advisorOllamaMessage{{Role: "system", Content: prompt}, user},
	})
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", errors.New("本机 Ollama 审图请求失败，请检查模型状态")
	}
	defer resp.Body.Close()
	const maxReply = 1 << 20
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxReply+1))
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	var reply struct {
		ollamaInfo
		Done    bool                 `json:"done"`
		Message advisorOllamaMessage `json:"message"`
	}
	if err != nil || len(raw) > maxReply || json.Unmarshal(raw, &reply) != nil ||
		!reply.Done || reply.cloud() || modelKey(reply.Model) != modelKey(model) {
		return "", errors.New("本机 Ollama 未返回完整的审图结果")
	}
	return strings.TrimSpace(reply.Message.Content), nil
}

func expireAdvisorModel(parent context.Context, root, model string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 3*time.Second)
	defer cancel()
	resp, err := ollamaRequest(ctx, root, "/api/generate", map[string]any{
		"model": model, "keep_alive": 0, "stream": false,
	})
	if err == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}
}
