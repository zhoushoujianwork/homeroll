package ai_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/zhoushoujianwork/rollmori/core/internal/ai"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	"github.com/zhoushoujianwork/rollmori/core/internal/mcp"
	hruntime "github.com/zhoushoujianwork/rollmori/core/internal/runtime"
)

func writeMockExec(t *testing.T, dir, name, body string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func startLiveMCPSocket(t *testing.T) string {
	t.Helper()
	// Use a short directory under /tmp because Unix domain socket paths are capped (~104 bytes on macOS).
	sockDir, err := os.MkdirTemp("", "hr-mcp-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })

	db, err := ledger.Open(filepath.Join(sockDir, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	router := mcp.NewRouter(db, hruntime.NewHub())
	sockPath := filepath.Join(sockDir, "bridge.sock")
	ln, err := router.ServeUnixSocket(sockPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	return sockPath
}

func findHarnessByID(t *testing.T, report ai.HarnessReport, id string) ai.HarnessStatus {
	t.Helper()
	for _, h := range report.Harnesses {
		if h.ID == id {
			return h
		}
	}
	t.Fatalf("harness %q not found in report: %+v", id, report.Harnesses)
	return ai.HarnessStatus{}
}

func TestHarnessDetectionInstallAndLiveBridgeVerify(t *testing.T) {
	home := t.TempDir()
	binDir := filepath.Join(home, "mock-bin")
	appsDir := filepath.Join(home, "Applications")

	// Create mock CLIs for codex, claude, opencode, gemini + app bundles for agy & cursor.
	writeMockExec(t, binDir, "codex", "#!/bin/sh\nif [ \"$1\" = \"mcp\" ] && [ \"$2\" = \"list\" ]; then\n  echo \"homeroll  stdio  enabled\"\n  exit 0\nfi\nexit 0\n")
	writeMockExec(t, binDir, "claude", "#!/bin/sh\nif [ \"$1\" = \"mcp\" ] && [ \"$2\" = \"get\" ]; then\n  echo \"homeroll: stdio\"\n  exit 0\nfi\nexit 0\n")
	writeMockExec(t, binDir, "opencode", "#!/bin/sh\nexit 0\n")
	writeMockExec(t, binDir, "gemini", "#!/bin/sh\nexit 0\n")
	if err := os.MkdirAll(filepath.Join(appsDir, "Antigravity.app"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(appsDir, "Cursor.app"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Mock executable homeroll-core outside ~/.local/bin so InstallHarness exercises atomic copy into ~/.local/bin/homeroll-core.
	srcExeDir := filepath.Join(home, "dist")
	srcCoreBin := writeMockExec(t, srcExeDir, "homeroll-core", "#!/bin/sh\necho ok\n")

	// Pre-populate existing user configs to verify zero data loss & backup creation.
	codexCfgPath := filepath.Join(home, ".codex", "config.toml")
	if err := os.MkdirAll(filepath.Dir(codexCfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	originalCodexTOML := `# User Codex settings
model = "gpt-5"

[mcp_servers.playwright]
command = "npx"
args = ["@playwright/mcp@latest"]
`
	if err := os.WriteFile(codexCfgPath, []byte(originalCodexTOML), 0o644); err != nil {
		t.Fatal(err)
	}

	claudeCfgPath := filepath.Join(home, ".claude.json")
	originalClaudeJSON := `{
  "numStartups": 42,
  "projects": {
    "/work/demo": { "allowedTools": ["Read"] }
  },
  "mcpServers": {
    "github": {
      "type": "stdio",
      "command": "/usr/local/bin/github-mcp",
      "args": []
    }
  }
}
`
	if err := os.WriteFile(claudeCfgPath, []byte(originalClaudeJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	openCodeCfgPath := filepath.Join(home, ".config", "opencode", "opencode.json")
	if err := os.MkdirAll(filepath.Dir(openCodeCfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	originalOpenCodeJSON := `{
  "$schema": "https://opencode.ai/config.json",
  "theme": "tokyonight",
  "mcp": {
    "existing": { "type": "local", "command": ["echo", "hi"], "enabled": true }
  }
}
`
	if err := os.WriteFile(openCodeCfgPath, []byte(originalOpenCodeJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	// Pre-existing Antigravity plugin.json with custom field that must be preserved.
	agyPluginDir := filepath.Join(home, ".gemini", "config", "plugins", "homeroll")
	if err := os.MkdirAll(agyPluginDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agyPluginDir, "plugin.json"), []byte(`{"name":"homeroll","displayName":"HomeRoll","repository":"https://github.com/zhoushoujianwork/homeroll","version":"0.8.0","customRepoTag":"keep-me"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	geminiCfgPath := filepath.Join(home, ".gemini", "settings.json")
	if err := os.WriteFile(geminiCfgPath, []byte(`{"theme":"dark","mcpServers":{"other":{"command":"echo"}}}`), 0o644); err != nil {
		t.Fatal(err)
	}

	cursorCfgPath := filepath.Join(home, ".cursor", "mcp.json")
	if err := os.MkdirAll(filepath.Dir(cursorCfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cursorCfgPath, []byte(`{"mcpServers":{"linear":{"command":"npx","args":["mcp-linear"]}}}`), 0o644); err != nil {
		t.Fatal(err)
	}

	sockPath := startLiveMCPSocket(t)
	env := ai.HarnessEnv{
		HomeDir:            home,
		GOOS:               runtime.GOOS,
		PathEnv:            binDir,
		ApplicationsDir:    appsDir,
		BridgeSocket:       sockPath,
		ExecutablePath:     srcCoreBin,
		DisableSystemPaths: true,
	}

	ctx := context.Background()

	// 1. Initial inspect before install: all 6 detected, 0 installed, live bridge has 38 tools.
	before := ai.InspectHarnesses(ctx, env, false)
	if !before.BridgeLive || before.MCPToolCount != 38 {
		t.Fatalf("expected live bridge with 38 MCP tools, got live=%v count=%d", before.BridgeLive, before.MCPToolCount)
	}
	if before.DetectedCount != 6 || before.InstalledCount != 0 || before.HealthyCount != 0 {
		t.Fatalf("unexpected pre-install counts: detected=%d installed=%d healthy=%d", before.DetectedCount, before.InstalledCount, before.HealthyCount)
	}
	if len(before.Harnesses) != 6 {
		t.Fatalf("expected 6 harnesses in order, got %d", len(before.Harnesses))
	}
	expectedOrder := []string{"codex", "claude", "agy", "opencode", "gemini", "cursor"}
	for i, wantID := range expectedOrder {
		if before.Harnesses[i].ID != wantID {
			t.Fatalf("harness[%d] id=%q want %q", i, before.Harnesses[i].ID, wantID)
		}
		if before.Harnesses[i].HealthStatus != "not_installed" {
			t.Fatalf("harness %s expected not_installed, got %s", wantID, before.Harnesses[i].HealthStatus)
		}
	}

	// 2. Install "all" -> installs into all 6 detected harnesses and copies homeroll-core into ~/.local/bin/homeroll-core.
	after, installed, err := ai.InstallHarness(ctx, env, "all")
	if err != nil {
		t.Fatalf("InstallHarness(all) failed: %v", err)
	}
	if len(installed) != 6 {
		t.Fatalf("expected 6 installed IDs, got %v", installed)
	}
	expectedCoreBin := filepath.Join(home, ".local", "bin", "homeroll-core")
	if after.CoreBinary != expectedCoreBin || !after.CoreBinaryExists {
		t.Fatalf("expected installed core binary %s, got %q exists=%v", expectedCoreBin, after.CoreBinary, after.CoreBinaryExists)
	}
	if after.InstalledCount != 6 || after.HealthyCount != 6 {
		t.Fatalf("expected 6 installed & 6 healthy, got installed=%d healthy=%d; harnesses=%+v", after.InstalledCount, after.HealthyCount, after.Harnesses)
	}

	// Verify Codex CLI deep verification banner + TOML preservation + backup + idempotency.
	codexStatus := findHarnessByID(t, after, "codex")
	if !codexStatus.Recognized || !strings.Contains(codexStatus.HealthDetail, "Codex CLI 已识别") {
		t.Fatalf("expected Codex CLI confirmation, got recognized=%v detail=%q", codexStatus.Recognized, codexStatus.HealthDetail)
	}
	if codexStatus.MCPToolCount != 38 || !codexStatus.CanLaunchTerminal || codexStatus.LaunchCommand != "codex" {
		t.Fatalf("unexpected codex status: %+v", codexStatus)
	}
	codexAfterBytes, err := os.ReadFile(codexCfgPath)
	if err != nil {
		t.Fatal(err)
	}
	codexAfter := string(codexAfterBytes)
	if !strings.Contains(codexAfter, "# User Codex settings") ||
		!strings.Contains(codexAfter, "[mcp_servers.playwright]") ||
		!strings.Contains(codexAfter, `args = ["@playwright/mcp@latest"]`) ||
		!strings.Contains(codexAfter, "[mcp_servers.homeroll]") ||
		!strings.Contains(codexAfter, expectedCoreBin) {
		t.Fatalf("unexpected codex config.toml after install:\n%s", codexAfter)
	}
	bakBytes, err := os.ReadFile(codexCfgPath + ".homeroll.bak")
	if err != nil || string(bakBytes) != originalCodexTOML {
		t.Fatalf("expected original codex backup, err=%v", err)
	}

	// Re-install codex (idempotency check): no duplicate section and backup untouched.
	_, _, err = ai.InstallHarness(ctx, env, "codex")
	if err != nil {
		t.Fatalf("idempotent codex reinstall failed: %v", err)
	}
	codexSecondBytes, err := os.ReadFile(codexCfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(codexSecondBytes), "[mcp_servers.homeroll]") != 1 {
		t.Fatalf("expected exactly one [mcp_servers.homeroll] section, got:\n%s", string(codexSecondBytes))
	}
	if string(codexSecondBytes) != codexAfter {
		t.Fatalf("expected idempotent TOML reinstall:\n--- first ---\n%s\n--- second ---\n%s", codexAfter, string(codexSecondBytes))
	}
	bakSecondBytes, _ := os.ReadFile(codexCfgPath + ".homeroll.bak")
	if string(bakSecondBytes) != originalCodexTOML {
		t.Fatalf("expected original .homeroll.bak to remain untouched across reinstalls")
	}

	// Verify Claude ~/.claude.json preserves all keys, other mcpServers, mode 0600, and skill link.
	var claudeObj map[string]any
	claudeRaw, err := os.ReadFile(claudeCfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(claudeRaw, &claudeObj); err != nil {
		t.Fatal(err)
	}
	if claudeObj["numStartups"] != float64(42) {
		t.Fatalf("expected numStartups=42 preserved, got %v", claudeObj["numStartups"])
	}
	claudeServers := claudeObj["mcpServers"].(map[string]any)
	if _, ok := claudeServers["github"]; !ok {
		t.Fatalf("expected existing github MCP server preserved in .claude.json")
	}
	hrClaude := claudeServers["homeroll"].(map[string]any)
	if hrClaude["type"] != "stdio" || hrClaude["command"] != expectedCoreBin {
		t.Fatalf("unexpected claude homeroll entry: %+v", hrClaude)
	}
	if runtime.GOOS != "windows" {
		info, _ := os.Stat(claudeCfgPath)
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("expected .claude.json perm 0600, got %o", info.Mode().Perm())
		}
	}
	if _, err := os.Stat(filepath.Join(home, ".claude", "skills", "homeroll", "SKILL.md")); err != nil {
		t.Fatalf("expected claude skill SKILL.md accessible: %v", err)
	}

	// Verify OpenCode preserves $schema, theme, existing mcp, and writes skill.
	var ocObj map[string]any
	ocRaw, err := os.ReadFile(openCodeCfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(ocRaw, &ocObj); err != nil {
		t.Fatal(err)
	}
	if ocObj["$schema"] != "https://opencode.ai/config.json" || ocObj["theme"] != "tokyonight" {
		t.Fatalf("expected opencode $schema and theme preserved: %+v", ocObj)
	}
	ocMCP := ocObj["mcp"].(map[string]any)
	if _, ok := ocMCP["existing"]; !ok {
		t.Fatalf("expected existing opencode mcp preserved")
	}
	ocHR := ocMCP["homeroll"].(map[string]any)
	if ocHR["type"] != "local" || ocHR["enabled"] != true {
		t.Fatalf("unexpected opencode homeroll entry: %+v", ocHR)
	}
	if _, err := os.Stat(filepath.Join(home, ".config", "opencode", "skills", "homeroll", "SKILL.md")); err != nil {
		t.Fatalf("expected opencode SKILL.md: %v", err)
	}

	// Verify Antigravity preserves custom plugin.json fields and updates mcp_config.json + skill + rules.
	var agyPlugin map[string]any
	agyPluginRaw, _ := os.ReadFile(filepath.Join(agyPluginDir, "plugin.json"))
	_ = json.Unmarshal(agyPluginRaw, &agyPlugin)
	if agyPlugin["name"] != "homeroll" || agyPlugin["displayName"] != "RollMori" || agyPlugin["repository"] != "https://github.com/zhoushoujianwork/rollmori" {
		t.Fatalf("expected existing plugin identity with new display name: %+v", agyPlugin)
	}
	if agyPlugin["customRepoTag"] != "keep-me" {
		t.Fatalf("expected customRepoTag preserved in agy plugin.json: %+v", agyPlugin)
	}
	if _, err := os.Stat(filepath.Join(agyPluginDir, "rules", "AGENTS.md")); err != nil {
		t.Fatalf("expected agy rules/AGENTS.md: %v", err)
	}
	if _, err := os.Stat(filepath.Join(agyPluginDir, ".homeroll-plugin")); err != nil {
		t.Fatalf("expected agy .homeroll-plugin: %v", err)
	}

	// Verify Gemini & Cursor preserved existing entries and added homeroll.
	var gemObj map[string]any
	gemRaw, _ := os.ReadFile(geminiCfgPath)
	_ = json.Unmarshal(gemRaw, &gemObj)
	if gemObj["theme"] != "dark" {
		t.Fatalf("expected gemini theme preserved")
	}
	gemServers := gemObj["mcpServers"].(map[string]any)
	if _, ok := gemServers["other"]; !ok {
		t.Fatalf("expected gemini other server preserved")
	}
	if _, ok := gemServers["homeroll"]; !ok {
		t.Fatalf("expected gemini homeroll server installed")
	}

	var curObj map[string]any
	curRaw, _ := os.ReadFile(cursorCfgPath)
	_ = json.Unmarshal(curRaw, &curObj)
	curServers := curObj["mcpServers"].(map[string]any)
	if _, ok := curServers["linear"]; !ok {
		t.Fatalf("expected cursor linear server preserved")
	}
	if _, ok := curServers["homeroll"]; !ok {
		t.Fatalf("expected cursor homeroll server installed")
	}
}

func TestHarnessNotDetectedBrokenBinaryAndConfiguredOnly(t *testing.T) {
	home := t.TempDir()
	// Only create ~/.codex with a broken command path; leave all other harnesses undetected and bridge offline.
	codexCfg := filepath.Join(home, ".codex", "config.toml")
	if err := os.MkdirAll(filepath.Dir(codexCfg), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(codexCfg, []byte("[mcp_servers.homeroll]\ncommand = \"/nonexistent/homeroll-core\"\nargs = [\"mcp\"]\n"), 0o644)

	env := ai.HarnessEnv{
		HomeDir:            home,
		GOOS:               runtime.GOOS,
		BridgeSocket:       filepath.Join(home, "missing.sock"),
		DisableSystemPaths: true,
	}

	rep := ai.InspectHarnesses(context.Background(), env, false)
	if rep.BridgeLive || rep.MCPToolCount != 0 {
		t.Fatalf("expected bridge offline, got live=%v count=%d", rep.BridgeLive, rep.MCPToolCount)
	}
	codex := findHarnessByID(t, rep, "codex")
	if !codex.Detected || !codex.MCPConfigured || codex.HealthStatus != "error" {
		t.Fatalf("expected codex health_status=error for non-executable path, got %+v", codex)
	}
	claude := findHarnessByID(t, rep, "claude")
	if claude.Detected || claude.HealthStatus != "not_detected" || claude.CanInstall {
		t.Fatalf("expected claude not_detected, got %+v", claude)
	}

	// Fix by placing a valid executable and reinstalling codex -> configured_only (since bridge is offline).
	validCore := writeMockExec(t, filepath.Join(home, ".local", "bin"), "homeroll-core", "#!/bin/sh\nexit 0\n")
	env.CoreBinary = validCore
	rep2, installed, err := ai.InstallHarness(context.Background(), env, "codex")
	if err != nil {
		t.Fatalf("reinstall codex failed: %v", err)
	}
	if len(installed) != 1 || installed[0] != "codex" {
		t.Fatalf("unexpected installed list: %v", installed)
	}
	codex2 := findHarnessByID(t, rep2, "codex")
	if codex2.HealthStatus != "configured_only" {
		t.Fatalf("expected configured_only without live bridge, got %+v", codex2)
	}
}

func TestLaunchHarnessTerminalCrossPlatformAndEscaping(t *testing.T) {
	home := t.TempDir()
	binDir := filepath.Join(home, "bin")
	writeMockExec(t, binDir, "codex", "#!/bin/sh\nexit 0\n")

	var calledName string
	var calledArgs []string
	env := ai.HarnessEnv{
		HomeDir:            home,
		GOOS:               "darwin",
		PathEnv:            binDir,
		DisableSystemPaths: true,
		LaunchRunner: func(_ context.Context, name string, args ...string) error {
			calledName = name
			calledArgs = append([]string(nil), args...)
			return nil
		},
	}

	// Prompt with hostile shell metacharacters must be safely single-quoted.
	hostilePrompt := "check '; $(rm -rf /tmp/evil) `id`"
	res, err := ai.LaunchHarnessTerminal(context.Background(), env, "codex", hostilePrompt)
	if err != nil {
		t.Fatalf("darwin launch failed: %v", err)
	}
	if !res.OK || res.Terminal != "Terminal.app" || calledName != "osascript" {
		t.Fatalf("unexpected darwin launch result: %+v called=%s %v", res, calledName, calledArgs)
	}
	if !strings.Contains(res.Command, `'\''`) {
		t.Fatalf("expected single-quote escaping in command: %s", res.Command)
	}

	// Shell fallback on Windows.
	envWin := env
	envWin.GOOS = "windows"
	resWin, err := ai.LaunchHarnessTerminal(context.Background(), envWin, "shell", "")
	if err != nil {
		t.Fatalf("windows shell launch failed: %v", err)
	}
	if !resWin.OK || resWin.Terminal != "cmd.exe" || calledName != "cmd" {
		t.Fatalf("unexpected windows launch result: %+v called=%s", resWin, calledName)
	}

	// Linux without terminal emulator returns clean error containing command string.
	envLin := env
	envLin.GOOS = "linux"
	resLin, err := ai.LaunchHarnessTerminal(context.Background(), envLin, "shell", "")
	if err == nil || resLin.Command == "" {
		t.Fatalf("expected clean error with command on linux without terminal emulator, got res=%+v err=%v", resLin, err)
	}

	// Unknown harness rejected.
	if _, err := ai.LaunchHarnessTerminal(context.Background(), env, "unknown_cli", ""); err == nil {
		t.Fatalf("expected error for unknown harness_id")
	}
}
