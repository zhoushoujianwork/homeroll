package mcp

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	"github.com/zhoushoujianwork/rollmori/core/internal/photoreview"
	"github.com/zhoushoujianwork/rollmori/core/internal/updater"
)

func TestReviewSelectionDefaults(t *testing.T) {
	for _, tc := range []struct {
		args  map[string]any
		limit int
		query string
	}{
		{nil, 12, ""},
		{map[string]any{"asset_ids": []any{"ast_1", "ast_2"}, "query": " 海边合影 "}, 2, "海边合影"},
		{map[string]any{"limit": float64(48), "query": strings.Repeat("海", 160)}, 48, strings.Repeat("海", 160)},
	} {
		got, err := parseReviewArgs(tc.args)
		if err != nil || got.limit != tc.limit || got.query != tc.query {
			t.Fatalf("%+v %v", got, err)
		}
	}
}

func TestReviewToolPolicy(t *testing.T) {
	db, err := ledger.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	r := NewRouterWithUpdater(db, nil, updater.NewManager(db, updater.Options{Channel: "dev"}))
	tool, ok := r.toolByName[reviewToolName]
	if !ok || !tool.ReadOnly || len(tool.Properties) != 3 {
		t.Fatalf("missing read-only photo review tool")
	}
	ids := tool.Properties["asset_ids"].(map[string]any)
	if ids["uniqueItems"] != true || ids["maxItems"] != 48 || ids["minItems"] != 1 {
		t.Fatalf("unexpected ID contract: %v", ids)
	}
	request := func(args string) []byte {
		return []byte(fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"homeroll_review_photos","arguments":%s}}`, args))
	}
	if bridgeTimeout(request("{}")) != 90*time.Second || bridgeTimeout([]byte(`{"method":"tools/call","params":{"name":"homeroll_search_assets","arguments":{"query":"homeroll_review_photos"}}}`)) != 20*time.Second {
		t.Fatal("unexpected bridge deadline")
	}
	tooMany := make([]string, 49)
	for i := range tooMany {
		tooMany[i] = fmt.Sprintf("ast_%d", i)
	}
	large, _ := json.Marshal(map[string]any{"asset_ids": tooMany})
	for _, args := range []string{
		`null`, `[]`, `{"path":"/private/photo"}`, `{"/private/photo":true}`, `{"confirm":true}`,
		`{"asset_ids":null}`, `{"asset_ids":[]}`, `{"asset_ids":"ast_1"}`, `{"asset_ids":[""]}`, `{"asset_ids":[false]}`,
		`{"asset_ids":["ast_1",5]}`, `{"asset_ids":["ast_1","ast_1"]}`, `{"asset_ids":["a","b"],"limit":1}`,
		`{"asset_ids":["/private/photo"]}`, string(large),
		`{"limit":null}`, `{"limit":0}`, `{"limit":49}`, `{"limit":2.5}`, `{"limit":"2"}`,
		`{"query":null}`, `{"query":true}`, `{"query":"a\nb"}`, fmt.Sprintf(`{"query":%q}`, strings.Repeat("海", 161)),
	} {
		raw := r.HandleLine(request(args))
		var reply struct {
			Error  *struct{ Code int }
			Result struct{ IsError bool }
		}
		if err := json.Unmarshal(raw, &reply); err != nil {
			t.Fatal(err)
		}
		invalidParams := reply.Error != nil && reply.Error.Code == -32602
		if (!reply.Result.IsError && !invalidParams) || strings.Contains(string(raw), "/private/photo") {
			t.Fatalf("invalid or unredacted response for %s: %s", args, raw)
		}
	}
}

func TestPhotoBetaToolsFollowLaunchChannel(t *testing.T) {
	db, err := ledger.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const query = `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"homeroll_review_photos","arguments":{"query":"海边"}}}`
	for _, channel := range []string{"", "release", "nightly", "dev", "beta"} {
		enabled := channel == "dev" || channel == "beta"
		r := NewRouterWithUpdater(db, nil, updater.NewManager(db, updater.Options{Channel: channel}))
		other := "dev"
		if enabled {
			other = "release"
		}
		if _, err := r.Updater().Configure(updater.ConfigPatch{Channel: &other}); err != nil {
			t.Fatal(err)
		}
		review := r.toolByName[reviewToolName]
		capture := r.toolByName["homeroll_capture_window"]
		action := r.toolByName["homeroll_trigger_app_action"]
		tabs := capture.Properties["tab"].(map[string]any)["enum"].([]string)
		actions := action.Properties["action"].(map[string]any)["enum"].([]string)
		if _, ok := review.Properties["query"]; ok != enabled || strings.Contains(review.Description, "SigLIP") != enabled || slices.Contains(tabs, "ai_search") != enabled {
			t.Fatalf("channel %q has wrong search capabilities", channel)
		}
		if !slices.Contains(tabs, "dedupe") || !slices.Contains(tabs, "dedupe_similar") ||
			!slices.Contains(tabs, "dedupe_compare") || !slices.Contains(tabs, "dedupe_cloud") || !slices.Contains(actions, "navigate_dedupe") {
			t.Fatalf("channel %q must always expose dedupe capabilities", channel)
		}
		if !slices.Contains(tabs, "restore_settings") || !slices.Contains(tabs, "restore_preview") {
			t.Fatalf("channel %q missing restore capture tabs", channel)
		}
		_, actionErr := action.Handler(map[string]any{"action": "navigate_dedupe"})
		_, captureErr := capture.Handler(map[string]any{"tab": "dedupe"})
		if actionErr != nil || r.hub.State().ActiveTab != "dedupe" {
			t.Fatalf("channel %q did not navigate to duplicate review: %v", channel, actionErr)
		}
		if captureErr == nil || !strings.Contains(captureErr.Error(), "no RollMori desktop window") {
			t.Fatalf("channel %q did not attempt to capture duplicate review: %v", channel, captureErr)
		}
		_, searchCapErr := capture.Handler(map[string]any{"tab": "ai_search"})
		if enabled {
			if searchCapErr == nil || !strings.Contains(searchCapErr.Error(), "no RollMori desktop window") {
				t.Fatalf("channel %q did not attempt to capture ai_search: %v", channel, searchCapErr)
			}
		} else {
			if searchCapErr == nil || searchCapErr.Error() != photoreview.SearchBetaOnly {
				t.Fatalf("channel %q did not block capture of ai_search: %v", channel, searchCapErr)
			}
		}
		var reply struct {
			Error  *struct{ Code int }
			Result *struct{ IsError bool }
		}
		if err := json.Unmarshal(r.HandleLine([]byte(query)), &reply); err != nil {
			t.Fatal(err)
		}
		if enabled {
			if reply.Result == nil || reply.Result.IsError {
				t.Fatalf("channel %q rejected query", channel)
			}
		} else if reply.Error == nil || reply.Error.Code != -32602 {
			t.Fatalf("channel %q permitted query", channel)
		}
		if _, err := review.Handler(map[string]any{}); err != nil {
			t.Fatal("ordinary review failed", err)
		}
	}
}
