package mcp_test

import (
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhoushoujianwork/rollmori/core/internal/connector"
	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	"github.com/zhoushoujianwork/rollmori/core/internal/mcp"
	"github.com/zhoushoujianwork/rollmori/core/internal/media"
	"github.com/zhoushoujianwork/rollmori/core/internal/planner"
	hruntime "github.com/zhoushoujianwork/rollmori/core/internal/runtime"
	"github.com/zhoushoujianwork/rollmori/core/internal/updater"
	"github.com/zhoushoujianwork/rollmori/core/internal/version"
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

func TestBrandKeepsMCPIdentity(t *testing.T) {
	db, err := ledger.Open(filepath.Join(t.TempDir(), "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	router := mcp.NewRouter(db, nil)
	for ver, title := range map[string]any{"2025-03-26": nil, "2025-06-18": "RollMori", "2025-11-25": "RollMori"} {
		res := callRPC(t, router, map[string]any{
			"jsonrpc": "2.0", "id": 1, "method": "initialize",
			"params": map[string]any{"protocolVersion": ver},
		})
		info := res["result"].(map[string]any)["serverInfo"].(map[string]any)
		if info["name"] != "homeroll" || info["title"] != title {
			t.Fatalf("unexpected server identity for %s: %v", ver, info)
		}
	}
}

func TestMCPProtocolAndAppActions(t *testing.T) {
	tmp := t.TempDir()
	db, err := ledger.Open(filepath.Join(tmp, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	hub := hruntime.NewHub()
	router := mcp.NewRouterWithUpdater(db, hub, updater.NewManager(db, updater.Options{Channel: "dev"}))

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
	serverInfo := resMap["serverInfo"].(map[string]any)
	if serverInfo["version"] != version.Version {
		t.Fatalf("expected serverInfo.version=%q, got %v", version.Version, serverInfo["version"])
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
	if len(tools) != 38 {
		t.Fatalf("expected 38 built-in MCP tools, got %d", len(tools))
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
				"keep_one_source":     false,
			},
		},
	})
	if cfgRes["error"] != nil {
		t.Fatalf("homeroll_configure_archive_storage error: %v", cfgRes["error"])
	}
	cfgText := cfgRes["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	var cfgOut map[string]any
	if err := json.Unmarshal([]byte(cfgText), &cfgOut); err != nil || cfgOut["keep_one_source"] != false {
		t.Fatalf("expected keep_one_source=false in homeroll_configure_archive_storage output, got %s", cfgText)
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

	// 4c. Test post_align preview & keep_archive_path trash cleanup via MCP tools
	t.Setenv("HOME", tmp)
	archiveTarget := filepath.Join(tmp, "MyArchive")
	previewPlanRes := callRPC(t, router, map[string]any{
		"jsonrpc": "2.0",
		"id":      36,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "homeroll_preview_plan",
			"arguments": map[string]any{
				"target_kind":     "local",
				"target_location": archiveTarget,
				"persist":         true,
				"screenshot_mode": "original",
				"burst_mode":      "all",
			},
		},
	})
	if previewPlanRes["error"] != nil {
		t.Fatalf("homeroll_preview_plan error: %v", previewPlanRes["error"])
	}
	var previewPlanOut struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal([]byte(previewPlanRes["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)), &previewPlanOut)

	applyPlanRes := callRPC(t, router, map[string]any{
		"jsonrpc": "2.0",
		"id":      37,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "homeroll_apply_plan",
			"arguments": map[string]any{
				"plan_id": previewPlanOut.ID,
				"confirm": true,
			},
		},
	})
	if applyPlanRes["error"] != nil {
		t.Fatalf("homeroll_apply_plan error: %v", applyPlanRes["error"])
	}

	postAlignRes := callRPC(t, router, map[string]any{
		"jsonrpc": "2.0",
		"id":      38,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "homeroll_preview_cleanup",
			"arguments": map[string]any{
				"scope":           "post_align",
				"target_location": archiveTarget,
				"keep_one_source": false,
			},
		},
	})
	if postAlignRes["error"] != nil {
		t.Fatalf("homeroll_preview_cleanup(post_align) error: %v", postAlignRes["error"])
	}
	postAlignText := postAlignRes["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	var postAlignPlan struct {
		TrashableCount int `json:"trashable_count"`
		Groups         []struct {
			Redundant []struct {
				ReplicaID       string `json:"replica_id"`
				KeepArchivePath string `json:"keep_archive_path"`
			} `json:"redundant"`
		} `json:"groups"`
	}
	if err := json.Unmarshal([]byte(postAlignText), &postAlignPlan); err != nil || postAlignPlan.TrashableCount != 2 {
		t.Fatalf("unexpected post_align MCP preview: err=%v body=%s", err, postAlignText)
	}

	trashItems := make([]map[string]any, 0)
	for _, g := range postAlignPlan.Groups {
		for _, c := range g.Redundant {
			trashItems = append(trashItems, map[string]any{
				"replica_id":        c.ReplicaID,
				"keep_archive_path": c.KeepArchivePath,
			})
		}
	}
	events, unsubscribe := hub.Subscribe()
	trashArchRes := callRPC(t, router, map[string]any{
		"jsonrpc": "2.0",
		"id":      39,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "homeroll_trash_duplicates",
			"arguments": map[string]any{
				"confirm": true,
				"items":   trashItems,
			},
		},
	})
	if trashArchRes["error"] != nil {
		t.Fatalf("homeroll_trash_duplicates(keep_archive_path) error: %v", trashArchRes["error"])
	}
	trashText := trashArchRes["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	var trashOut struct {
		TrashedCount int `json:"trashed_count"`
	}
	if err := json.Unmarshal([]byte(trashText), &trashOut); err != nil || trashOut.TrashedCount != 2 {
		t.Fatalf("expected trashed_count=2 via keep_archive_path, got err=%v body=%s", err, trashText)
	}
	unsubscribe()
	event := <-events
	ids, ok := event.Payload["removed_asset_ids"].([]string)
	if event.Type != "cleanup_executed" || event.Actor != "mcp" || !ok || len(ids) != 1 || ids[0] != targetAssetID {
		t.Fatalf("unexpected MCP cleanup event: %+v", event)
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

	// 5b. Test new DeskLoop popover & family app actions + updater MCP tools
	popRes := callRPC(t, router, map[string]any{
		"jsonrpc": "2.0",
		"id":      41,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "homeroll_trigger_app_action",
			"arguments": map[string]any{"action": "open_update_popover"},
		},
	})
	if popRes["error"] != nil || !hub.State().UpdatePopoverOpen {
		t.Fatalf("expected open_update_popover to set update_popover_open=true, res=%v", popRes)
	}

	platform := "darwin-aarch64"
	payload := []byte("mcp-signed-update-payload")
	kp, err := updater.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	artPath := filepath.Join(tmp, "RollMori-mcp.dmg")
	_ = os.WriteFile(artPath, payload, 0o644)
	sha, sz, sig, err := updater.SignArtifact(kp.PrivateKey, artPath, "0.9.2", 11, "release", platform)
	if err != nil {
		t.Fatal(err)
	}

	var feedSrv *httptest.Server
	feedSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest.json":
			_ = json.NewEncoder(w).Encode(updater.UpdateFeed{
				Version: "0.9.2",
				Build:   11,
				Channel: "release",
				MinOS:   "13.0",
				Notes:   []string{"MCP update note"},
				Platforms: map[string]updater.FeedPlatform{
					platform: {URL: feedSrv.URL + "/RollMori.dmg", Size: sz, SHA256: sha, Signature: sig},
				},
			})
		case "/RollMori.dmg":
			_, _ = w.Write(payload)
		}
	}))
	defer feedSrv.Close()

	router.SetUpdater(updater.NewManager(db, updater.Options{StagingDir: filepath.Join(tmp, "upd-stage")}))
	cfgUpdRes := callRPC(t, router, map[string]any{
		"jsonrpc": "2.0",
		"id":      42,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "homeroll_configure_updater",
			"arguments": map[string]any{
				"installed_version": "0.9.0",
				"installed_build":   9,
				"channel":           "release",
				"os_version":        "14.5",
				"platform":          platform,
				"feed_url":          feedSrv.URL + "/latest.json",
				"public_key":        kp.PublicKey,
			},
		},
	})
	if cfgUpdRes["error"] != nil {
		t.Fatalf("homeroll_configure_updater error: %v", cfgUpdRes["error"])
	}

	chkUpdRes := callRPC(t, router, map[string]any{
		"jsonrpc": "2.0",
		"id":      43,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "homeroll_check_updates",
			"arguments": map[string]any{"manual": true},
		},
	})
	chkText := chkUpdRes["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	var mcpUpdState updater.State
	if err := json.Unmarshal([]byte(chkText), &mcpUpdState); err != nil || mcpUpdState.Phase != updater.PhaseAvailable {
		t.Fatalf("expected available state from homeroll_check_updates, err=%v st=%+v", err, mcpUpdState)
	}

	// confirm=false must fail with isError=true
	dlDenyRes := callRPC(t, router, map[string]any{
		"jsonrpc": "2.0",
		"id":      44,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "homeroll_download_update",
			"arguments": map[string]any{"confirm": false},
		},
	})
	if dlDenyRes["result"].(map[string]any)["isError"] != true {
		t.Fatalf("expected isError=true when confirm=false, got %v", dlDenyRes)
	}

	// confirm=true downloads and verifies cleanly
	dlOkRes := callRPC(t, router, map[string]any{
		"jsonrpc": "2.0",
		"id":      45,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "homeroll_download_update",
			"arguments": map[string]any{"confirm": true},
		},
	})
	dlText := dlOkRes["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	var dlUpdState updater.State
	if err := json.Unmarshal([]byte(dlText), &dlUpdState); err != nil || dlUpdState.Phase != updater.PhaseReady {
		t.Fatalf("expected ready state from homeroll_download_update, err=%v st=%+v", err, dlUpdState)
	}

	getUpdRes := callRPC(t, router, map[string]any{
		"jsonrpc": "2.0",
		"id":      46,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "homeroll_get_update_state",
			"arguments": map[string]any{},
		},
	})
	getText := getUpdRes["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	var getUpdState updater.State
	if err := json.Unmarshal([]byte(getText), &getUpdState); err != nil || getUpdState.Phase != updater.PhaseReady {
		t.Fatalf("expected ready state from homeroll_get_update_state, err=%v st=%+v", err, getUpdState)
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

func TestMCPBurstRequiresExplicitCurrentGroup(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)
	db, err := ledger.Open(filepath.Join(tmp, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	src, err := db.UpsertSource("Camera", domain.SourceLocal, tmp, 90)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a.jpg", "b.jpg"} {
		path := filepath.Join(tmp, name)
		if err := os.WriteFile(path, []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
		hash, err := media.HashFileSHA256(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, _, err := db.UpsertAssetReplica(ledger.IngestItem{
			SourceID: src.ID, URI: path, OriginalName: name, SizeBytes: int64(len(name)), SHA256: hash,
			MediaType: domain.MediaPhoto, BurstID: "camera-series",
		}); err != nil {
			t.Fatal(err)
		}
	}
	router := mcp.NewRouter(db, hruntime.NewHub())
	call := func(name string, args map[string]any, out any) {
		t.Helper()
		reply := callRPC(t, router, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call",
			"params": map[string]any{"name": name, "arguments": args},
		})
		if reply["error"] != nil {
			t.Fatalf("MCP error %v", reply)
		}
		raw := reply["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
		if err := json.Unmarshal([]byte(raw), out); err != nil {
			t.Fatal(err)
		}
	}
	var plan planner.CleanupPlan
	call("homeroll_preview_cleanup", map[string]any{"scope": "bursts"}, &plan)
	if plan.TrashableCount != 1 {
		t.Fatalf("missing burst pair: %+v", plan)
	}
	c := plan.Groups[0].Redundant[0]
	item := map[string]any{"replica_id": c.ReplicaID, "keep_replica_id": c.KeepReplicaID, "reason": c.Reason}
	args := map[string]any{"items": []any{item}, "confirm": true}
	var skipped, approved planner.CleanupResult
	call("homeroll_trash_duplicates", args, &skipped)
	if skipped.TrashedCount != 0 || skipped.SkippedCount != 1 {
		t.Fatalf("old request bypassed cleanup guard: %+v", skipped)
	}
	item["cluster_kind"] = c.ClusterKind
	item["cluster_id"] = c.ClusterID
	call("homeroll_trash_duplicates", args, &approved)
	if approved.TrashedCount != 1 {
		t.Fatalf("confirmed burst refused: %+v", approved)
	}
}

func TestMCPS3AlignAndGooglePhotosStatus(t *testing.T) {
	tmp := t.TempDir()
	restoreSecret := connector.SetGoogleSecretPathForTest(filepath.Join(tmp, "google_photos.json"))
	defer restoreSecret()

	db, err := ledger.Open(filepath.Join(tmp, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	// Seed one local photo and matching ColdArchive OSS object.
	photoBytes := []byte("mcp-oss-cold-archive-photo-payload")
	photoPath := filepath.Join(tmp, "IMG_20250501_120000.jpg")
	if err := os.WriteFile(photoPath, photoBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := connector.ScanLocalDirectory(db, "LocalMac", domain.SourceLocal, tmp); err != nil {
		t.Fatal(err)
	}
	md5Sum := md5.Sum(photoBytes)
	md5Hex := hex.EncodeToString(md5Sum[:])

	ossSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("list-type") != "2" {
			t.Errorf("unexpected non-list request: %s %s", r.Method, r.URL.String())
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/xml")
		_, _ = fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?>
<ListBucketResult>
  <IsTruncated>false</IsTruncated>
  <Contents>
    <Key>archive/IMG_20250501_120000.jpg</Key>
    <LastModified>2025-05-01T12:00:00Z</LastModified>
    <ETag>"%s"</ETag>
    <Size>%d</Size>
    <StorageClass>ColdArchive</StorageClass>
  </Contents>
</ListBucketResult>`, md5Hex, len(photoBytes))
	}))
	defer ossSrv.Close()

	router := mcp.NewRouter(db, hruntime.NewHub())

	// 1. Read-only alignment preview (confirm=false)
	prevRes := callRPC(t, router, map[string]any{
		"jsonrpc": "2.0",
		"id":      100,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "homeroll_align_s3_archive",
			"arguments": map[string]any{
				"endpoint":   ossSrv.URL,
				"bucket":     "family-cold",
				"path_style": true,
				"confirm":    false,
			},
		},
	})
	prevText := prevRes["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	var prevReport connector.S3AlignReport
	if err := json.Unmarshal([]byte(prevText), &prevReport); err != nil {
		t.Fatalf("unmarshal align preview: %v (%s)", err, prevText)
	}
	if prevReport.Applied || prevReport.MatchedExactMD5 != 1 || prevReport.ColdArchiveObjects != 1 {
		t.Fatalf("unexpected MCP align preview: %+v", prevReport)
	}

	// 2. Confirmed apply (confirm=true)
	applyRes := callRPC(t, router, map[string]any{
		"jsonrpc": "2.0",
		"id":      101,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "homeroll_align_s3_archive",
			"arguments": map[string]any{
				"endpoint":   ossSrv.URL,
				"bucket":     "family-cold",
				"path_style": true,
				"confirm":    true,
			},
		},
	})
	applyText := applyRes["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	var applyReport connector.S3AlignReport
	if err := json.Unmarshal([]byte(applyText), &applyReport); err != nil {
		t.Fatalf("unmarshal align apply: %v (%s)", err, applyText)
	}
	if !applyReport.Applied || applyReport.ArchivedRecordsAdded != 1 || applyReport.LocalNotInCloudCount != 0 {
		t.Fatalf("unexpected MCP align apply: %+v", applyReport)
	}

	// 3. Google Photos status tool must report write_enabled and never leak secrets
	store := &connector.GoogleSecretStore{}
	if err := store.Save(connector.GoogleCredentials{
		ClientID:     "1234567890-abcdefg.apps.googleusercontent.com",
		ClientSecret: "super-secret-value-never-expose",
		AccessToken:  "ya29.super-secret-access-token",
		RefreshToken: "1//super-secret-refresh-token",
		Scopes:       connector.GooglePhotosReadOnlyScopes,
		AccountEmail: "family@example.com",
	}); err != nil {
		t.Fatal(err)
	}
	gpRes := callRPC(t, router, map[string]any{
		"jsonrpc": "2.0",
		"id":      102,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "homeroll_google_photos_status",
			"arguments": map[string]any{},
		},
	})
	gpText := gpRes["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	for _, secret := range []string{"super-secret-value-never-expose", "ya29.super-secret-access-token", "1//super-secret-refresh-token"} {
		if strings.Contains(gpText, secret) {
			t.Fatalf("MCP google photos status leaked secret %q: %s", secret, gpText)
		}
	}
	var gpStatus connector.GooglePhotosStatus
	if err := json.Unmarshal([]byte(gpText), &gpStatus); err != nil {
		t.Fatalf("unmarshal google status: %v", err)
	}
	if !gpStatus.Configured || !gpStatus.Connected || gpStatus.WriteEnabled || gpStatus.AccountEmail != "family@example.com" {
		t.Fatalf("unexpected MCP google photos status: %+v", gpStatus)
	}
}
