package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	"github.com/zhoushoujianwork/rollmori/core/internal/photoreview"
)

const (
	reviewToolName = "homeroll_review_photos"
	reviewMax      = 48
	reviewTimeout  = 75 * time.Second
)

var reviewID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

type reviewArgs struct {
	ids   []string
	limit int
	query string
}

// Validate the original JSON values. The permissive string slice helper would
// silently discard bad IDs and could turn an explicit selection into a scan.
func parseReviewArgs(args map[string]any) (reviewArgs, error) {
	var req reviewArgs
	if raw, ok := args["asset_ids"]; ok {
		list, ok := raw.([]any)
		if !ok || len(list) < 1 || len(list) > reviewMax {
			return req, errors.New("asset_ids 必须包含 1 至 48 个照片 ID")
		}
		seen := map[string]bool{}
		for _, item := range list {
			id, ok := item.(string)
			if !ok || !reviewID.MatchString(id) || seen[id] {
				return req, errors.New("照片 ID 无效或重复")
			}
			seen[id] = true
			req.ids = append(req.ids, id)
		}
	}
	req.limit = len(req.ids)
	if req.limit == 0 {
		req.limit = 12
	}
	if raw, ok := args["limit"]; ok {
		n, ok := raw.(float64)
		if !ok || n < 1 || n > reviewMax || float64(int(n)) != n || int(n) < len(req.ids) {
			return req, errors.New("limit 必须是 1 至 48 的整数且不能小于所选照片数")
		}
		req.limit = int(n)
	}
	if raw, ok := args["query"]; ok {
		query, ok := raw.(string)
		if !ok || !photoreview.ValidQuery(query) {
			return req, errors.New("query 必须是最多 160 个字符且不含控制字符的文本")
		}
		req.query = strings.TrimSpace(query)
	}
	return req, nil
}

func photoReviewTool(db *ledger.DB, searchBeta bool) Tool {
	var busy sync.Mutex
	tool := Tool{
		Name:        reviewToolName,
		ReadOnly:    true,
		Description: "Review local photos in memory with Apple Vision for tag suggestions, possible tag conflicts, face counts and quality warnings. Outputs asset IDs and observations only. No names, paths, OCR text, embeddings, writes, remote calls or prior index.",
		Properties: map[string]any{
			"asset_ids": map[string]any{"type": "array", "items": map[string]any{"type": "string", "pattern": reviewID.String()}, "minItems": 1, "maxItems": reviewMax, "uniqueItems": true, "description": "Select specific asset IDs from homeroll_search_assets. Omit for the latest local photos."},
			"limit":     map[string]any{"type": "integer", "minimum": 1, "maximum": reviewMax, "description": "Defaults to the selected ID count, or 12 for recent photos. Must cover all supplied IDs."},
		},
		Handler: func(args map[string]any) (any, error) {
			if _, supplied := args["query"]; supplied && !searchBeta {
				return nil, errors.New(photoreview.SearchBetaOnly)
			}
			req, err := parseReviewArgs(args)
			if err != nil {
				return nil, err
			}
			if !busy.TryLock() {
				return nil, errors.New("本机照片审阅正在运行，请稍后重试")
			}
			defer busy.Unlock()
			ctx, cancel := context.WithTimeout(context.Background(), reviewTimeout)
			defer cancel()
			report, err := photoreview.Inspect(ctx, db, req.ids, req.limit, req.query)
			if ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) {
				return nil, errors.New("本机照片审阅超时，请减少照片数量后重试")
			}
			if err != nil {
				// Native helper errors can include private file paths and model input.
				if req.query != "" {
					return nil, errors.New("本机照片审阅失败，请检查 Apple Vision 和 SigLIP 2 模型")
				}
				return nil, errors.New("本机照片审阅失败，请检查 Apple Vision")
			}
			return report, nil
		},
	}
	if searchBeta {
		tool.Description += " Add a text query for SigLIP 2 + Vision ranking (Beta)."
		tool.Properties["query"] = map[string]any{"type": "string", "maxLength": 160, "description": "Optional scene description, e.g. 海边的家庭合影. Only matched_ids are likely matches. search_state=no_match means none. items includes all reviewed photos in combined order, semantic_rank is the original SigLIP 2 position."}
	}
	return tool
}

// Leave standard bridge calls on the short deadline. Local inference alone
// gets enough time to finish or return its own timeout to the caller.
func bridgeTimeout(line []byte) time.Duration {
	var call struct {
		Method string `json:"method"`
		Params struct {
			Name string `json:"name"`
		} `json:"params"`
	}
	if json.Unmarshal(line, &call) == nil && call.Method == "tools/call" && call.Params.Name == reviewToolName {
		return reviewTimeout + 15*time.Second
	}
	return 20 * time.Second
}
