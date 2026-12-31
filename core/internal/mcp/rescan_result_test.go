package mcp_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	"github.com/zhoushoujianwork/rollmori/core/internal/mcp"
	hruntime "github.com/zhoushoujianwork/rollmori/core/internal/runtime"
	"github.com/zhoushoujianwork/rollmori/core/pkg/source/builtin"
)

func TestRescanResultMCP(t *testing.T) {
	db, err := ledger.Open(filepath.Join(t.TempDir(), "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	hub := hruntime.NewHub()
	router := mcp.NewRouter(db, hub)
	call := func(args any) map[string]any {
		t.Helper()
		return callRPC(t, router, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": "homeroll_rescan_sources", "arguments": args}})
	}
	for _, args := range []any{nil, map[string]any{"source_id": nil}, map[string]any{"source_id": 1}, map[string]any{"source_id": "  "}, map[string]any{"sourceId": "typo"}} {
		reply := call(args)
		result, _ := reply["result"].(map[string]any)
		if reply["error"] == nil && result["isError"] != true {
			t.Errorf("accepted invalid arguments: %#v", args)
		}
	}
	if hub.State().LastAction == "scan_completed" {
		t.Error("invalid selection triggered rescan")
	}

	dir := t.TempDir()
	src, err := db.UpsertSource("removable", domain.SourceLocal, dir, 60)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(dir, dir+".offline"); err != nil {
		t.Fatal(err)
	}
	events, unsubscribe := hub.Subscribe()
	defer unsubscribe()
	scan := func(args map[string]any) builtin.RescanReport {
		t.Helper()
		reply := call(args)
		result, ok := reply["result"].(map[string]any)
		if !ok || result["isError"] == true {
			t.Fatalf("expected rescan report: %v", reply)
		}
		txt := result["content"].([]any)[0].(map[string]any)["text"].(string)
		var report builtin.RescanReport
		if err := json.Unmarshal([]byte(txt), &report); err != nil {
			t.Fatal(err)
		}
		return report
	}
	if report := scan(map[string]any{"source_id": src.ID}); len(report.Errors) != 1 || report.SourcesRescanned != 0 {
		t.Fatalf("offline scan: %+v", report)
	}
	select {
	case event := <-events:
		if event.Type == "scan_completed" {
			t.Error("offline scan reported success")
		}
	default:
	}
	if err := os.Rename(dir+".offline", dir); err != nil {
		t.Fatal(err)
	}
	for _, args := range []map[string]any{{}, {"source_id": ""}} {
		if report := scan(args); len(report.Errors) != 0 || report.SourcesRescanned != 1 {
			t.Fatalf("recovered scan: %+v", report)
		}
		select {
		case event := <-events:
			if event.Type != "scan_completed" {
				t.Fatalf("unexpected event: %+v", event)
			}
		default:
			t.Error("missing recovered scan_completed")
		}
	}
}
