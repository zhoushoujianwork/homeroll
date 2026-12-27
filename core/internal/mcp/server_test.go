package mcp_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
	"github.com/zhoushoujianwork/homeroll/core/internal/mcp"
	hruntime "github.com/zhoushoujianwork/homeroll/core/internal/runtime"
)

func callRPC(t *testing.T, r *mcp.Router, payload map[string]any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	reply := r.HandleLine(raw)
	if reply == nil {
		t.Fatalf("expected non-nil reply for %v", payload["method"])
	}
	var out map[string]any
	if err := json.Unmarshal(reply, &out); err != nil {
		t.Fatalf("unmarshal reply: %v (%s)", err, string(reply))
	}
	return out
}

func TestMCPProtocolAndAppActions(t *testing.T) {
	tmp := t.TempDir()
	db, err := ledger.Open(filepath.Join(tmp, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	hub := hruntime.NewHub()
	router := mcp.NewRouter(db, hub)

	// 1. Initialize
	initRes := callRPC(t, router, map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "initialize",
		"params":  map[string]any{"protocolVersion": "2025-03-26"},
	})
	resMap := initRes["result"].(map[string]any)
	if resMap["protocolVersion"] != "2025-03-26" {
		t.Fatalf("unexpected protocolVersion: %v", resMap["protocolVersion"])
	}

	// 2. Notification produces nil reply
	if notif := router.HandleLine([]byte(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)); notif != nil {
		t.Fatalf("expected nil reply for notification, got %s", string(notif))
	}

	// 3. Tools list
	listRes := callRPC(t, router, map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "tools/list",
	})
	tools := listRes["result"].(map[string]any)["tools"].([]any)
	if len(tools) != 30 {
		t.Fatalf("expected 30 built-in MCP tools, got %d", len(tools))
	}

	// 3b. Verify new storage volume & archive config MCP tools
	volRes := callRPC(t, router, map[string]any{
		"jsonrpc": "2.0",
		"id":      21,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "homeroll_list_storage_volumes",
			"arguments": map[string]any{},
		},
	})
	if volRes["error"] != nil {
		t.Fatalf("homeroll_list_storage_volumes error: %v", volRes["error"])
	}

	cfgRes := callRPC(t, router, map[string]any{
		"jsonrpc": "2.0",
		"id":      22,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "homeroll_configure_archive_storage",
			"arguments": map[string]any{
				"target_location":     filepath.Join(tmp, "MyArchive"),
				"volume_name":         "TestDrive",
				"screenshot_mode":     "compress",
				"screenshot_quality":  80,
				"screenshot_max_edge": 1920,
				"burst_mode":          "best_only",
			},
		},
	})
	if cfgRes["error"] != nil {
		t.Fatalf("homeroll_configure_archive_storage error: %v", cfgRes["error"])
	}

	burstCleanRes := callRPC(t, router, map[string]any{
		"jsonrpc": "2.0",
		"id":      23,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "homeroll_preview_cleanup",
			"arguments": map[string]any{
				"scope": "bursts",
			},
		},
	})
	if burstCleanRes["error"] != nil {
		t.Fatalf("homeroll_preview_cleanup(bursts) error: %v", burstCleanRes["error"])
	}

	// 4. Scan local sample folder via MCP tool
	sampleDir := filepath.Join(tmp, "photos")
	_ = os.MkdirAll(sampleDir, 0o755)
	_ = os.WriteFile(filepath.Join(sampleDir, "IMG_20260101_000100.HEIC"), []byte("photo-a"), 0o644)
	_ = os.WriteFile(filepath.Join(sampleDir, "IMG_20260101_copy.jpg"), []byte("photo-a"), 0o644)

	scanRes := callRPC(t, router, map[string]any{
		"jsonrpc": "2.0",
		"id":      3,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "homeroll_scan_local",
			"arguments": map[string]any{
				"path":        sampleDir,
				"source_name": "MCP Sample",
				"kind":        "local",
			},
		},
	})
	if scanRes["error"] != nil {
		t.Fatalf("scan tool error: %v", scanRes["error"])
	}

	// 4b. Test new Smart Tags & Search MCP tools (homeroll_set_asset_tags, homeroll_list_tags, homeroll_search_assets)
	assets, err := db.ListAssets(10)
	if err != nil || len(assets) == 0 {
		t.Fatalf("expected scanned asset in db, err=%v len=%d", err, len(assets))
	}
	targetAssetID := assets[0].ID

	setTagsRes := callRPC(t, router, map[string]any{
		"jsonrpc": "2.0",
		"id":      31,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "homeroll_set_asset_tags",
			"arguments": map[string]any{
				"asset_id": targetAssetID,
				"add":      []string{"证件", "护照备份"},
				"source":   "user",
			},
		},
	})
	if setTagsRes["error"] != nil {
		t.Fatalf("homeroll_set_asset_tags error: %v", setTagsRes["error"])
	}
	if err := db.SetAssetOCRSnippet(targetAssetID, "PASSPORT NO E88990011"); err != nil {
		t.Fatal(err)
	}

	listTagsRes := callRPC(t, router, map[string]any{
		"jsonrpc": "2.0",
		"id":      32,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "homeroll_list_tags",
			"arguments": map[string]any{},
		},
	})
	if listTagsRes["error"] != nil {
		t.Fatalf("homeroll_list_tags error: %v", listTagsRes["error"])
	}
	listTagsContent := listTagsRes["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	var listTagsPayload struct {
		TotalTaggedAssets int `json:"total_tagged_assets"`
		Tags              []struct {
			Tag   string `json:"tag"`
			Group string `json:"group"`
			Count int    `json:"count"`
		} `json:"tags"`
	}
	if err := json.Unmarshal([]byte(listTagsContent), &listTagsPayload); err != nil {
		t.Fatalf("unmarshal homeroll_list_tags output: %v", err)
	}
	if listTagsPayload.TotalTaggedAssets != 1 || len(listTagsPayload.Tags) != 2 {
		t.Fatalf("unexpected homeroll_list_tags payload: %+v", listTagsPayload)
	}

	searchRes := callRPC(t, router, map[string]any{
		"jsonrpc": "2.0",
		"id":      33,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "homeroll_search_assets",
			"arguments": map[string]any{
				"query": "e88990011",
				"tag":   "证件",
				"limit": 10,
			},
		},
	})
	if searchRes["error"] != nil {
		t.Fatalf("homeroll_search_assets error: %v", searchRes["error"])
	}
	searchContent := searchRes["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	var searchPayload struct {
		Count  int `json:"count"`
		Assets []struct {
			ID         string   `json:"id"`
			Tags       []string `json:"tags"`
			OCRSnippet string   `json:"ocr_snippet"`
		} `json:"assets"`
	}
	if err := json.Unmarshal([]byte(searchContent), &searchPayload); err != nil {
		t.Fatalf("unmarshal homeroll_search_assets output: %v", err)
	}
	if searchPayload.Count != 1 || searchPayload.Assets[0].ID != targetAssetID || len(searchPayload.Assets[0].Tags) != 2 {
		t.Fatalf("unexpected homeroll_search_assets payload: %+v", searchPayload)
	}

	searchUnarchRes := callRPC(t, router, map[string]any{
		"jsonrpc": "2.0",
		"id":      34,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "homeroll_search_assets",
			"arguments": map[string]any{
				"exclude_archived": true,
				"limit":            10,
			},
		},
	})
	if searchUnarchRes["error"] != nil {
		t.Fatalf("homeroll_search_assets(exclude_archived) error: %v", searchUnarchRes["error"])
	}
	searchOnlyArchRes := callRPC(t, router, map[string]any{
		"jsonrpc": "2.0",
		"id":      35,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "homeroll_search_assets",
			"arguments": map[string]any{
				"only_archived": true,
				"limit":         10,
			},
		},
	})
	if searchOnlyArchRes["error"] != nil {
		t.Fatalf("homeroll_search_assets(only_archived) error: %v", searchOnlyArchRes["error"])
	}

	// 5. Trigger DeskLoop allowlisted App Action
	actionRes := callRPC(t, router, map[string]any{
		"jsonrpc": "2.0",
		"id":      4,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "homeroll_trigger_app_action",
			"arguments": map[string]any{"action": "navigate_dedupe"},
		},
	})
	if actionRes["error"] != nil {
		t.Fatalf("app action error: %v", actionRes["error"])
	}
	if got := hub.State().ActiveTab; got != "dedupe" {
		t.Fatalf("expected hub active_tab=dedupe, got %q", got)
	}

	// 6. Verify Unix Socket bridge forwarding (DeskLoop bridge contract)
	sockPath := filepath.Join("/tmp", "homeroll-mcp-test-"+filepath.Base(tmp)+".sock")
	defer os.Remove(sockPath)
	ln, err := router.ServeUnixSocket(sockPath)
	if err != nil {
		t.Fatalf("ServeUnixSocket: %v", err)
	}
	defer ln.Close()

	reply, err := mcp.ForwardOne(sockPath, []byte(`{"jsonrpc":"2.0","id":9,"method":"ping"}`))
	if err != nil {
		t.Fatalf("ForwardOne: %v", err)
	}
	var pingOut map[string]any
	if err := json.Unmarshal(reply, &pingOut); err != nil || pingOut["error"] != nil {
		t.Fatalf("unexpected ping reply: %s (%v)", string(reply), err)
	}
}
