package ai

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/version"
)

var harnessPluginVersion = version.Version

// HarnessStatus describes detection, installation, and runtime health for a local AI harness.
type HarnessStatus struct {
	ID                string `json:"id"` // "codex" | "claude" | "agy" | "opencode" | "gemini" | "cursor"
	Name              string `json:"name"`
	Kind              string `json:"kind"` // "cli" | "ide"
	Detected          bool   `json:"detected"`
	BinaryPath        string `json:"binary_path,omitempty"`
	ConfigPath        string `json:"config_path,omitempty"`
	SkillPath         string `json:"skill_path,omitempty"`
	MCPConfigured     bool   `json:"mcp_configured"`
	SkillInstalled    bool   `json:"skill_installed"`
	PluginInstalled   bool   `json:"plugin_installed"`
	Recognized        bool   `json:"recognized"`
	HealthStatus      string `json:"health_status"` // "healthy" | "configured_only" | "not_installed" | "not_detected" | "error"
	HealthDetail      string `json:"health_detail"`
	MCPToolCount      int    `json:"mcp_tool_count"`
	BridgeLive        bool   `json:"bridge_live"`
	CanInstall        bool   `json:"can_install"`
	CanLaunchTerminal bool   `json:"can_launch_terminal"`
	LaunchCommand     string `json:"launch_command,omitempty"`
	LastCheckedAt     string `json:"last_checked_at"`
}

// HarnessReport aggregates core MCP bridge health and all known local AI harnesses.
type HarnessReport struct {
	CoreBinary       string          `json:"core_binary"`
	CoreBinaryExists bool            `json:"core_binary_exists"`
	BridgeSocket     string          `json:"bridge_socket"`
	BridgeLive       bool            `json:"bridge_live"`
	MCPToolCount     int             `json:"mcp_tool_count"`
	DetectedCount    int             `json:"detected_count"`
	InstalledCount   int             `json:"installed_count"`
	HealthyCount     int             `json:"healthy_count"`
	Harnesses        []HarnessStatus `json:"harnesses"`
}

// LaunchResult reports the outcome of a 1-click Terminal launch.
type LaunchResult struct {
	OK        bool   `json:"ok"`
	HarnessID string `json:"harness_id"`
	Terminal  string `json:"terminal"`
	Command   string `json:"command"`
}

// HarnessEnv parameterizes host paths and execution hooks for deterministic hermetic testing.
type HarnessEnv struct {
	HomeDir            string
	GOOS               string
	PathEnv            string
	ExtraBinDirs       []string
	ApplicationsDir    string
	BridgeSocket       string
	CoreBinary         string
	ExecutablePath     string
	DisableSystemPaths bool
	LaunchRunner       func(ctx context.Context, name string, args ...string) error
}

// DefaultHarnessEnv returns the live host environment configuration.
func DefaultHarnessEnv() HarnessEnv {
	home, _ := os.UserHomeDir()
	sock := strings.TrimSpace(os.Getenv("HOMEROLL_MCP_SOCKET"))
	if sock == "" && home != "" {
		sock = filepath.Join(home, ".homeroll", "mcp", "bridge.sock")
	}
	exe, _ := os.Executable()
	appsDir := ""
	if runtime.GOOS == "darwin" {
		appsDir = "/Applications"
	}
	return HarnessEnv{
		HomeDir:         home,
		GOOS:            runtime.GOOS,
		PathEnv:         os.Getenv("PATH"),
		ExtraBinDirs:    defaultExtraBinDirs(home, runtime.GOOS),
		ApplicationsDir: appsDir,
		BridgeSocket:    sock,
		ExecutablePath:  exe,
	}
}

func defaultExtraBinDirs(home, goos string) []string {
	var dirs []string
	if goos != "windows" {
		dirs = append(dirs, "/opt/homebrew/bin", "/usr/local/bin")
	}
	if home != "" {
		dirs = append(dirs,
			filepath.Join(home, ".local", "bin"),
			filepath.Join(home, ".npm-global", "bin"),
			filepath.Join(home, ".opencode", "bin"),
			filepath.Join(home, ".cargo", "bin"),
		)
	}
	return dirs
}

func (e HarnessEnv) normalized() HarnessEnv {
	out := e
	if out.GOOS == "" {
		out.GOOS = runtime.GOOS
	}
	if out.HomeDir == "" {
		out.HomeDir, _ = os.UserHomeDir()
	}
	if out.BridgeSocket == "" {
		if !out.DisableSystemPaths {
			if envSock := strings.TrimSpace(os.Getenv("HOMEROLL_MCP_SOCKET")); envSock != "" {
				out.BridgeSocket = envSock
			}
		}
		if out.BridgeSocket == "" && out.HomeDir != "" {
			out.BridgeSocket = filepath.Join(out.HomeDir, ".homeroll", "mcp", "bridge.sock")
		}
	}
	if out.ExecutablePath == "" && !out.DisableSystemPaths {
		out.ExecutablePath, _ = os.Executable()
	}
	if !out.DisableSystemPaths {
		if out.PathEnv == "" {
			out.PathEnv = os.Getenv("PATH")
		}
		if len(out.ExtraBinDirs) == 0 {
			out.ExtraBinDirs = defaultExtraBinDirs(out.HomeDir, out.GOOS)
		}
		if out.ApplicationsDir == "" && out.GOOS == "darwin" {
			out.ApplicationsDir = "/Applications"
		}
	} else {
		// Always allow home-local bin dirs even in hermetic mode so installed mock binaries are found.
		if out.HomeDir != "" {
			homeBins := []string{
				filepath.Join(out.HomeDir, ".local", "bin"),
				filepath.Join(out.HomeDir, ".npm-global", "bin"),
				filepath.Join(out.HomeDir, ".opencode", "bin"),
				filepath.Join(out.HomeDir, ".cargo", "bin"),
			}
			out.ExtraBinDirs = append(append([]string(nil), out.ExtraBinDirs...), homeBins...)
		}
	}
	return out
}

type harnessSpec struct {
	ID         string
	Name       string
	Kind       string
	BinaryName string
	AppBundle  string
}

var builtinHarnessSpecs = []harnessSpec{
	{ID: "codex", Name: "Codex CLI", Kind: "cli", BinaryName: "codex"},
	{ID: "claude", Name: "Claude Code", Kind: "cli", BinaryName: "claude"},
	{ID: "agy", Name: "Antigravity", Kind: "ide", BinaryName: "agy", AppBundle: "Antigravity.app"},
	{ID: "opencode", Name: "OpenCode", Kind: "cli", BinaryName: "opencode"},
	{ID: "gemini", Name: "Gemini CLI", Kind: "cli", BinaryName: "gemini"},
	{ID: "cursor", Name: "Cursor", Kind: "ide", BinaryName: "cursor", AppBundle: "Cursor.app"},
}

func knownHarnessSpec(id string) (harnessSpec, bool) {
	for _, s := range builtinHarnessSpecs {
		if s.ID == id {
			return s, true
		}
	}
	return harnessSpec{}, false
}

func harnessConfigPath(home, id string) string {
	switch id {
	case "codex":
		return filepath.Join(home, ".codex", "config.toml")
	case "claude":
		return filepath.Join(home, ".claude.json")
	case "agy":
		return filepath.Join(home, ".gemini", "config", "plugins", "homeroll", "mcp_config.json")
	case "opencode":
		return filepath.Join(home, ".config", "opencode", "opencode.json")
	case "gemini":
		return filepath.Join(home, ".gemini", "settings.json")
	case "cursor":
		return filepath.Join(home, ".cursor", "mcp.json")
	default:
		return ""
	}
}

func harnessSkillPath(home, id string) string {
	switch id {
	case "claude":
		return filepath.Join(home, ".claude", "skills", "homeroll", "SKILL.md")
	case "agy":
		return filepath.Join(home, ".gemini", "config", "plugins", "homeroll", "skills", "homeroll", "SKILL.md")
	case "opencode":
		return filepath.Join(home, ".config", "opencode", "skills", "homeroll", "SKILL.md")
	default:
		return filepath.Join(home, ".agents", "skills", "homeroll", "SKILL.md")
	}
}

func coreBinaryName(goos string) string {
	if goos == "windows" {
		return "homeroll-core.exe"
	}
	return "homeroll-core"
}

func isExecutableFile(path, goos string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return false
	}
	if goos == "windows" {
		return true
	}
	return info.Mode()&0o111 != 0
}

func fileExists(path string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func dirExists(path string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func candidateBinaryNames(name, goos string) []string {
	if goos == "windows" && filepath.Ext(name) == "" {
		return []string{name + ".exe", name + ".cmd", name + ".bat", name}
	}
	return []string{name}
}

func findBinary(env HarnessEnv, name string) string {
	if strings.TrimSpace(name) == "" {
		return ""
	}
	if !env.DisableSystemPaths && env.PathEnv == os.Getenv("PATH") {
		if found, err := exec.LookPath(name); err == nil && isExecutableFile(found, env.GOOS) {
			return found
		}
	}

	var dirs []string
	seen := make(map[string]struct{})
	addDir := func(d string) {
		d = strings.TrimSpace(d)
		if d == "" {
			return
		}
		if _, ok := seen[d]; ok {
			return
		}
		seen[d] = struct{}{}
		dirs = append(dirs, d)
	}

	for _, d := range filepath.SplitList(env.PathEnv) {
		addDir(d)
	}
	for _, d := range env.ExtraBinDirs {
		addDir(d)
	}

	names := candidateBinaryNames(name, env.GOOS)
	for _, d := range dirs {
		for _, cand := range names {
			full := filepath.Join(d, cand)
			if isExecutableFile(full, env.GOOS) {
				return full
			}
		}
	}
	return ""
}

func findAppBundle(env HarnessEnv, bundle string) string {
	if bundle == "" || env.ApplicationsDir == "" {
		return ""
	}
	p := filepath.Join(env.ApplicationsDir, bundle)
	if dirExists(p) {
		return p
	}
	return ""
}

func resolveCoreBinary(env HarnessEnv) (string, bool) {
	if strings.TrimSpace(env.CoreBinary) != "" {
		return env.CoreBinary, isExecutableFile(env.CoreBinary, env.GOOS)
	}
	localTarget := filepath.Join(env.HomeDir, ".local", "bin", coreBinaryName(env.GOOS))
	if isExecutableFile(localTarget, env.GOOS) {
		return localTarget, true
	}
	if exe := strings.TrimSpace(env.ExecutablePath); exe != "" {
		base := strings.ToLower(filepath.Base(exe))
		if strings.Contains(base, "homeroll-core") && isExecutableFile(exe, env.GOOS) {
			return exe, true
		}
	}
	if found := findBinary(env, "homeroll-core"); found != "" {
		return found, true
	}
	return localTarget, false
}

// ProbeLiveMCP connects to the DeskLoop Unix domain socket and lists tools via JSON-RPC 2.0.
func ProbeLiveMCP(ctx context.Context, socketPath string) (bridgeLive bool, toolCount int) {
	if strings.TrimSpace(socketPath) == "" {
		return false, 0
	}
	if _, err := os.Stat(socketPath); err != nil {
		return false, 0
	}
	dialCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()

	var d net.Dialer
	conn, err := d.DialContext(dialCtx, "unix", socketPath)
	if err != nil {
		return false, 0
	}
	defer conn.Close()

	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
	req := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}` + "\n"
	if _, err := conn.Write([]byte(req)); err != nil {
		return false, 0
	}

	scanner := bufio.NewScanner(conn)
	scanner.Buffer(make([]byte, 4096), 4*1024*1024)
	if !scanner.Scan() {
		return false, 0
	}

	var resp struct {
		Result struct {
			Tools []json.RawMessage `json:"tools"`
		} `json:"result"`
		Error any `json:"error"`
	}
	if err := json.Unmarshal(scanner.Bytes(), &resp); err != nil || resp.Error != nil {
		return false, 0
	}
	return true, len(resp.Result.Tools)
}

func resolveConfiguredCommandValid(env HarnessEnv, cmd string) bool {
	cmd = strings.TrimSpace(cmd)
	if cmd == "" {
		return false
	}
	if filepath.IsAbs(cmd) || strings.ContainsAny(cmd, `/\`) {
		return isExecutableFile(cmd, env.GOOS)
	}
	return findBinary(env, cmd) != ""
}

func parseCodexMCPCommand(configPath string) (configured bool, command string) {
	raw, err := os.ReadFile(configPath)
	if err != nil {
		return false, ""
	}
	lines := strings.Split(string(raw), "\n")
	inSection := false
	foundSection := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if strings.HasPrefix(trimmed, "[") {
			header := stripTOMLInlineComment(trimmed)
			if isCodexHomerollHeader(header) {
				inSection = true
				foundSection = true
			} else {
				inSection = false
			}
			continue
		}
		if !inSection {
			continue
		}
		k, v, ok := splitTOMLKeyValue(trimmed)
		if ok && k == "command" {
			command = unquoteTOMLString(v)
		}
	}
	return foundSection && command != "", command
}

func isCodexHomerollHeader(header string) bool {
	h := strings.TrimSpace(header)
	return h == "[mcp_servers.homeroll]" ||
		h == `[mcp_servers."homeroll"]` ||
		h == `[mcp_servers.'homeroll']`
}

func stripTOMLInlineComment(line string) string {
	inDouble := false
	inSingle := false
	escaped := false
	for i := 0; i < len(line); i++ {
		c := line[i]
		if escaped {
			escaped = false
			continue
		}
		if c == '\\' && inDouble {
			escaped = true
			continue
		}
		if c == '"' && !inSingle {
			inDouble = !inDouble
		} else if c == '\'' && !inDouble {
			inSingle = !inSingle
		} else if c == '#' && !inDouble && !inSingle {
			return strings.TrimSpace(line[:i])
		}
	}
	return strings.TrimSpace(line)
}

func splitTOMLKeyValue(line string) (string, string, bool) {
	clean := stripTOMLInlineComment(line)
	idx := strings.IndexByte(clean, '=')
	if idx <= 0 {
		return "", "", false
	}
	key := strings.TrimSpace(clean[:idx])
	val := strings.TrimSpace(clean[idx+1:])
	return key, val, true
}

func unquoteTOMLString(val string) string {
	val = strings.TrimSpace(val)
	if len(val) >= 2 && val[0] == '"' && val[len(val)-1] == '"' {
		if u, err := strconv.Unquote(val); err == nil {
			return u
		}
		return val[1 : len(val)-1]
	}
	if len(val) >= 2 && val[0] == '\'' && val[len(val)-1] == '\'' {
		return val[1 : len(val)-1]
	}
	return val
}

func parseJSONMCPCommand(configPath, harnessID string) (configured bool, command string, validJSON bool) {
	raw, err := os.ReadFile(configPath)
	if err != nil {
		return false, "", false
	}
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil {
		return false, "", false
	}
	if harnessID == "opencode" {
		mcpMap, ok := root["mcp"].(map[string]any)
		if !ok {
			return false, "", true
		}
		entry, ok := mcpMap["homeroll"].(map[string]any)
		if !ok {
			return false, "", true
		}
		if enabled, ok := entry["enabled"].(bool); ok && !enabled {
			return false, "", true
		}
		switch cmdVal := entry["command"].(type) {
		case []any:
			if len(cmdVal) > 0 {
				if first, ok := cmdVal[0].(string); ok && strings.TrimSpace(first) != "" {
					return true, strings.TrimSpace(first), true
				}
			}
		case string:
			if strings.TrimSpace(cmdVal) != "" {
				return true, strings.TrimSpace(cmdVal), true
			}
		}
		return false, "", true
	}

	servers, ok := root["mcpServers"].(map[string]any)
	if !ok {
		return false, "", true
	}
	entry, ok := servers["homeroll"].(map[string]any)
	if !ok {
		return false, "", true
	}
	if cmd, ok := entry["command"].(string); ok && strings.TrimSpace(cmd) != "" {
		return true, strings.TrimSpace(cmd), true
	}
	return false, "", true
}

func isValidJSONFile(path string) bool {
	raw, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	var v any
	return json.Unmarshal(raw, &v) == nil
}

func verifyCodexCLI(ctx context.Context, binaryPath string) bool {
	if strings.TrimSpace(binaryPath) == "" {
		return false
	}
	tctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	out, err := exec.CommandContext(tctx, binaryPath, "mcp", "list").CombinedOutput()
	if err != nil {
		return false
	}
	return strings.Contains(strings.ToLower(string(out)), "homeroll")
}

func verifyClaudeCLI(ctx context.Context, binaryPath string) bool {
	if strings.TrimSpace(binaryPath) == "" {
		return false
	}
	tctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(tctx, binaryPath, "mcp", "get", "homeroll").CombinedOutput()
	if err != nil {
		return false
	}
	return strings.Contains(strings.ToLower(string(out)), "homeroll")
}

// InspectHarnesses detects local AI harnesses, checks MCP & Skill configuration, and verifies runtime health.
func InspectHarnesses(ctx context.Context, env HarnessEnv, deepVerify bool) HarnessReport {
	e := env.normalized()
	coreBin, coreExists := resolveCoreBinary(e)
	bridgeLive, mcpToolCount := ProbeLiveMCP(ctx, e.BridgeSocket)
	checkedAt := time.Now().UTC().Format(time.RFC3339)

	report := HarnessReport{
		CoreBinary:       coreBin,
		CoreBinaryExists: coreExists,
		BridgeSocket:     e.BridgeSocket,
		BridgeLive:       bridgeLive,
		MCPToolCount:     mcpToolCount,
		Harnesses:        make([]HarnessStatus, 0, len(builtinHarnessSpecs)),
	}

	for _, spec := range builtinHarnessSpecs {
		cliBin := findBinary(e, spec.BinaryName)
		appPath := findAppBundle(e, spec.AppBundle)
		binPath := cliBin
		if binPath == "" {
			binPath = appPath
		}

		cfgPath := harnessConfigPath(e.HomeDir, spec.ID)
		skillPath := harnessSkillPath(e.HomeDir, spec.ID)

		detected := false
		switch spec.ID {
		case "codex":
			detected = cliBin != "" || dirExists(filepath.Join(e.HomeDir, ".codex"))
		case "claude":
			detected = cliBin != "" || dirExists(filepath.Join(e.HomeDir, ".claude")) || fileExists(filepath.Join(e.HomeDir, ".claude.json"))
		case "agy":
			detected = cliBin != "" || appPath != "" || dirExists(filepath.Join(e.HomeDir, ".gemini", "config"))
		case "opencode":
			detected = cliBin != "" || dirExists(filepath.Join(e.HomeDir, ".config", "opencode"))
		case "gemini":
			detected = cliBin != "" || fileExists(filepath.Join(e.HomeDir, ".gemini", "settings.json"))
		case "cursor":
			detected = cliBin != "" || appPath != "" || dirExists(filepath.Join(e.HomeDir, ".cursor"))
		}

		var mcpConfigured bool
		var configuredCmd string
		var jsonValid bool
		switch spec.ID {
		case "codex":
			mcpConfigured, configuredCmd = parseCodexMCPCommand(cfgPath)
			jsonValid = true
		default:
			mcpConfigured, configuredCmd, jsonValid = parseJSONMCPCommand(cfgPath, spec.ID)
		}

		skillInstalled := fileExists(skillPath)
		configuredBinValid := mcpConfigured && resolveConfiguredCommandValid(e, configuredCmd)

		pluginInstalled := mcpConfigured && skillInstalled
		agyPluginValid := true
		if spec.ID == "agy" {
			pluginJSONPath := filepath.Join(e.HomeDir, ".gemini", "config", "plugins", "homeroll", "plugin.json")
			agyPluginValid = isValidJSONFile(pluginJSONPath)
			pluginInstalled = mcpConfigured && skillInstalled && agyPluginValid
		}

		recognized := false
		codexCLIConfirmed := false
		claudeCLIConfirmed := false

		if detected && mcpConfigured && configuredBinValid {
			if deepVerify {
				switch spec.ID {
				case "codex":
					if cliBin != "" && verifyCodexCLI(ctx, cliBin) {
						codexCLIConfirmed = true
						recognized = true
					} else {
						recognized = true
					}
				case "claude":
					if cliBin != "" && verifyClaudeCLI(ctx, cliBin) {
						claudeCLIConfirmed = true
						recognized = true
					} else {
						recognized = jsonValid
					}
				case "agy":
					recognized = jsonValid && agyPluginValid && skillInstalled
				default:
					recognized = jsonValid
				}
			} else {
				recognized = (bridgeLive && mcpToolCount > 0) || pluginInstalled
			}
		}

		healthStatus := "not_detected"
		healthDetail := "本机未检测到该 Harness"
		switch {
		case !detected:
			healthStatus = "not_detected"
			healthDetail = "本机未检测到该 Harness"
		case !mcpConfigured:
			healthStatus = "not_installed"
			healthDetail = "已检测到本机环境，可一键安装 RollMori MCP 插件"
		case !configuredBinValid:
			healthStatus = "error"
			healthDetail = "配置中的 homeroll-core 路径不可执行，点击「重装」即可修复"
		case bridgeLive && mcpToolCount > 0:
			healthStatus = "healthy"
			healthDetail = fmt.Sprintf("运行正常 · 已识别 %d 个 MCP 工具（实时桥接已连接）", mcpToolCount)
			if codexCLIConfirmed {
				healthDetail = "Codex CLI 已识别 · " + healthDetail
			} else if claudeCLIConfirmed {
				healthDetail = "Claude Code 已识别 · " + healthDetail
			}
		default:
			healthStatus = "configured_only"
			healthDetail = "插件已安装，等待 RollMori 核心引擎桥接启动"
			if codexCLIConfirmed {
				healthDetail = "Codex CLI 已识别 · " + healthDetail
			} else if claudeCLIConfirmed {
				healthDetail = "Claude Code 已识别 · " + healthDetail
			}
		}

		canLaunch := detected && cliBin != "" && (spec.Kind == "cli" || spec.ID == "agy")
		launchCmd := ""
		if canLaunch {
			launchCmd = spec.BinaryName
		}

		toolCountForHarness := 0
		if mcpConfigured && configuredBinValid && bridgeLive {
			toolCountForHarness = mcpToolCount
		}

		st := HarnessStatus{
			ID:                spec.ID,
			Name:              spec.Name,
			Kind:              spec.Kind,
			Detected:          detected,
			BinaryPath:        binPath,
			ConfigPath:        cfgPath,
			SkillPath:         skillPath,
			MCPConfigured:     mcpConfigured,
			SkillInstalled:    skillInstalled,
			PluginInstalled:   pluginInstalled,
			Recognized:        recognized,
			HealthStatus:      healthStatus,
			HealthDetail:      healthDetail,
			MCPToolCount:      toolCountForHarness,
			BridgeLive:        bridgeLive,
			CanInstall:        detected,
			CanLaunchTerminal: canLaunch,
			LaunchCommand:     launchCmd,
			LastCheckedAt:     checkedAt,
		}

		if st.Detected {
			report.DetectedCount++
		}
		if st.Detected && st.MCPConfigured {
			report.InstalledCount++
		}
		if st.HealthStatus == "healthy" {
			report.HealthyCount++
		}
		report.Harnesses = append(report.Harnesses, st)
	}

	return report
}

// InstallHarness safely installs RollMori's MCP configuration and Skill into one or all detected harnesses.
func InstallHarness(ctx context.Context, env HarnessEnv, harnessID string) (HarnessReport, []string, error) {
	e := env.normalized()
	targetID := strings.ToLower(strings.TrimSpace(harnessID))
	if targetID == "" {
		targetID = "all"
	}

	var targets []string
	if targetID == "all" {
		initial := InspectHarnesses(ctx, e, false)
		for _, h := range initial.Harnesses {
			if h.Detected {
				targets = append(targets, h.ID)
			}
		}
		if len(targets) == 0 {
			return initial, []string{}, nil
		}
	} else {
		if _, ok := knownHarnessSpec(targetID); !ok {
			return HarnessReport{}, nil, fmt.Errorf("unknown harness_id: %s", targetID)
		}
		targets = []string{targetID}
	}

	// Step 1: Ensure ~/.local/bin/homeroll-core exists when possible.
	coreBin, err := ensureInstalledCoreBinary(e)
	if err != nil {
		return HarnessReport{}, nil, err
	}

	// Step 2: Always write up-to-date shared RollMori SKILL.md + version marker.
	sharedSkillDir := filepath.Join(e.HomeDir, ".agents", "skills", "homeroll")
	if err := writeSharedSkillFiles(sharedSkillDir); err != nil {
		return HarnessReport{}, nil, fmt.Errorf("write shared skill: %w", err)
	}

	// Step 3: Per-harness safe atomic config mutation.
	installed := make([]string, 0, len(targets))
	for _, id := range targets {
		switch id {
		case "codex":
			err = installCodexConfig(harnessConfigPath(e.HomeDir, "codex"), coreBin)
		case "claude":
			err = installClaudeConfig(e.HomeDir, harnessConfigPath(e.HomeDir, "claude"), coreBin, sharedSkillDir)
		case "agy":
			err = installAgyPlugin(e.HomeDir, coreBin)
		case "opencode":
			err = installOpenCodeConfig(e.HomeDir, harnessConfigPath(e.HomeDir, "opencode"), coreBin)
		case "gemini":
			err = installStandardMCPServerJSON(harnessConfigPath(e.HomeDir, "gemini"), coreBin, 0o644)
		case "cursor":
			err = installStandardMCPServerJSON(harnessConfigPath(e.HomeDir, "cursor"), coreBin, 0o644)
		}
		if err != nil {
			return HarnessReport{}, installed, fmt.Errorf("install %s: %w", id, err)
		}
		installed = append(installed, id)
	}

	// Step 4: Deep verify after installation.
	report := InspectHarnesses(ctx, e, true)
	return report, installed, nil
}

func ensureInstalledCoreBinary(e HarnessEnv) (string, error) {
	if strings.TrimSpace(e.CoreBinary) != "" {
		return e.CoreBinary, nil
	}
	localBin := filepath.Join(e.HomeDir, ".local", "bin", coreBinaryName(e.GOOS))
	if isExecutableFile(localBin, e.GOOS) {
		return localBin, nil
	}
	if exe := strings.TrimSpace(e.ExecutablePath); exe != "" {
		base := strings.ToLower(filepath.Base(exe))
		if strings.Contains(base, "homeroll-core") && isExecutableFile(exe, e.GOOS) {
			if err := copyFileAtomic(exe, localBin, 0o755); err != nil {
				return "", fmt.Errorf("copy homeroll-core to %s: %w", localBin, err)
			}
			return localBin, nil
		}
	}
	resolved, _ := resolveCoreBinary(e)
	return resolved, nil
}

func writeSharedSkillFiles(skillDir string) error {
	if err := writeFileAtomic(filepath.Join(skillDir, "SKILL.md"), []byte(embeddedSkillMD), 0o644); err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(skillDir, ".homeroll-plugin"), []byte(harnessPluginVersion+"\n"), 0o644)
}

func backupOnce(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	bakPath := path + ".homeroll.bak"
	if _, err := os.Stat(bakPath); err == nil {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return writeFileAtomic(bakPath, data, info.Mode().Perm())
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".homeroll-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpName, perm); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func copyFileAtomic(src, dst string, perm os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	dir := filepath.Dir(dst)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".homeroll-bin-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	if _, err := io.Copy(tmp, in); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpName, perm); err != nil {
		return err
	}
	if err := os.Rename(tmpName, dst); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func installCodexConfig(configPath, coreBin string) error {
	if err := backupOnce(configPath); err != nil {
		return err
	}
	perm := os.FileMode(0o644)
	var existing string
	if info, err := os.Stat(configPath); err == nil {
		perm = info.Mode().Perm()
		raw, rerr := os.ReadFile(configPath)
		if rerr != nil {
			return rerr
		}
		existing = string(raw)
	}

	updated := upsertCodexTOML(existing, coreBin)
	return writeFileAtomic(configPath, []byte(updated), perm)
}

func upsertCodexTOML(existing, coreBin string) string {
	cmdLine := fmt.Sprintf("command = %s", strconv.Quote(coreBin))
	argsLine := `args = ["mcp"]`

	if strings.TrimSpace(existing) == "" {
		return "[mcp_servers.homeroll]\n" + cmdLine + "\n" + argsLine + "\n"
	}

	trimmedRight := strings.TrimSuffix(existing, "\n")
	lines := strings.Split(trimmedRight, "\n")

	sectionStart := -1
	sectionEnd := len(lines)
	for i, line := range lines {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "[") {
			header := stripTOMLInlineComment(t)
			if sectionStart >= 0 {
				sectionEnd = i
				break
			}
			if isCodexHomerollHeader(header) {
				sectionStart = i
			}
		}
	}

	if sectionStart >= 0 {
		cmdIdx := -1
		argsIdx := -1
		for i := sectionStart + 1; i < sectionEnd; i++ {
			t := strings.TrimSpace(lines[i])
			if t == "" || strings.HasPrefix(t, "#") {
				continue
			}
			k, _, ok := splitTOMLKeyValue(t)
			if !ok {
				continue
			}
			switch k {
			case "command":
				cmdIdx = i
			case "args":
				argsIdx = i
			}
		}

		sectionBody := append([]string(nil), lines[sectionStart+1:sectionEnd]...)
		if cmdIdx >= 0 {
			sectionBody[cmdIdx-(sectionStart+1)] = cmdLine
		}
		if argsIdx >= 0 {
			sectionBody[argsIdx-(sectionStart+1)] = argsLine
		}
		if cmdIdx < 0 {
			sectionBody = append([]string{cmdLine}, sectionBody...)
		}
		if argsIdx < 0 {
			insertAt := 1
			if cmdIdx >= 0 {
				insertAt = (cmdIdx - (sectionStart + 1)) + 1
			}
			if insertAt > len(sectionBody) {
				insertAt = len(sectionBody)
			}
			sectionBody = append(sectionBody[:insertAt], append([]string{argsLine}, sectionBody[insertAt:]...)...)
		}

		var out []string
		out = append(out, lines[:sectionStart+1]...)
		out = append(out, sectionBody...)
		out = append(out, lines[sectionEnd:]...)
		res := strings.Join(out, "\n") + "\n"
		return res
	}

	// Section absent: append cleanly with a single blank line separator.
	var b strings.Builder
	b.WriteString(strings.TrimRight(existing, "\r\n"))
	b.WriteString("\n\n[mcp_servers.homeroll]\n")
	b.WriteString(cmdLine)
	b.WriteString("\n")
	b.WriteString(argsLine)
	b.WriteString("\n")
	return b.String()
}

func readJSONMap(path string) (map[string]any, os.FileMode, bool, error) {
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]any{}, 0, false, nil
		}
		return nil, 0, false, err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, info.Mode().Perm(), true, err
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return map[string]any{}, info.Mode().Perm(), true, nil
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, info.Mode().Perm(), true, fmt.Errorf("parse %s: %w", path, err)
	}
	if m == nil {
		m = map[string]any{}
	}
	return m, info.Mode().Perm(), true, nil
}

func writeJSONMapAtomic(path string, root map[string]any, perm os.FileMode) error {
	if err := backupOnce(path); err != nil {
		return err
	}
	encoded, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return err
	}
	encoded = append(encoded, '\n')
	return writeFileAtomic(path, encoded, perm)
}

func installClaudeConfig(homeDir, configPath, coreBin, sharedSkillDir string) error {
	root, _, _, err := readJSONMap(configPath)
	if err != nil {
		return err
	}
	servers, ok := root["mcpServers"].(map[string]any)
	if !ok || servers == nil {
		servers = map[string]any{}
	}
	servers["homeroll"] = map[string]any{
		"type":    "stdio",
		"command": coreBin,
		"args":    []string{"mcp"},
	}
	root["mcpServers"] = servers

	if err := writeJSONMapAtomic(configPath, root, 0o600); err != nil {
		return err
	}

	// Ensure ~/.claude/skills/homeroll symlink (or copy fallback).
	claudeSkillParent := filepath.Join(homeDir, ".claude", "skills")
	if err := os.MkdirAll(claudeSkillParent, 0o755); err != nil {
		return err
	}
	claudeSkillLink := filepath.Join(claudeSkillParent, "homeroll")
	if linfo, err := os.Lstat(claudeSkillLink); err == nil {
		if linfo.Mode()&os.ModeSymlink != 0 {
			if target, rerr := os.Readlink(claudeSkillLink); rerr == nil && target == sharedSkillDir {
				return nil
			}
			_ = os.Remove(claudeSkillLink)
		} else if linfo.IsDir() {
			return writeSharedSkillFiles(claudeSkillLink)
		}
	}
	if err := os.Symlink(sharedSkillDir, claudeSkillLink); err != nil {
		return writeSharedSkillFiles(claudeSkillLink)
	}
	return nil
}

func installAgyPlugin(homeDir, coreBin string) error {
	pluginDir := filepath.Join(homeDir, ".gemini", "config", "plugins", "homeroll")

	// Preserve existing plugin.json if already present and valid; only create when missing.
	pluginJSONPath := filepath.Join(pluginDir, "plugin.json")
	pluginMeta, existingPerm, exists, err := readJSONMap(pluginJSONPath)
	if err != nil {
		return err
	}
	if !exists {
		if err := json.Unmarshal([]byte(embeddedPluginJSON), &pluginMeta); err != nil {
			return err
		}
		if err := writeJSONMapAtomic(pluginJSONPath, pluginMeta, 0o644); err != nil {
			return err
		}
	} else {
		needsUpdate := false
		if _, ok := pluginMeta["name"]; !ok {
			pluginMeta["name"] = "homeroll"
			needsUpdate = true
		}
		if label, ok := pluginMeta["displayName"]; !ok || label == "HomeRoll" {
			pluginMeta["displayName"] = "RollMori"
			needsUpdate = true
		}
		if pluginMeta["repository"] == "https://github.com/zhoushoujianwork/homeroll" {
			pluginMeta["repository"] = "https://github.com/zhoushoujianwork/rollmori"
			needsUpdate = true
		}
		if _, ok := pluginMeta["version"]; !ok {
			pluginMeta["version"] = harnessPluginVersion
			needsUpdate = true
		}
		if needsUpdate {
			if existingPerm == 0 {
				existingPerm = 0o644
			}
			if err := writeJSONMapAtomic(pluginJSONPath, pluginMeta, existingPerm); err != nil {
				return err
			}
		}
	}

	// Update mcp_config.json safely.
	mcpCfgPath := filepath.Join(pluginDir, "mcp_config.json")
	if err := installStandardMCPServerJSON(mcpCfgPath, coreBin, 0o644); err != nil {
		return err
	}

	// Write skills/homeroll/SKILL.md, rules/AGENTS.md, and .homeroll-plugin marker.
	if err := writeFileAtomic(filepath.Join(pluginDir, "skills", "homeroll", "SKILL.md"), []byte(embeddedSkillMD), 0o644); err != nil {
		return err
	}
	if err := writeFileAtomic(filepath.Join(pluginDir, "rules", "AGENTS.md"), []byte(embeddedAgentsMD), 0o644); err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(pluginDir, ".homeroll-plugin"), []byte(harnessPluginVersion+"\n"), 0o644)
}

func installOpenCodeConfig(homeDir, configPath, coreBin string) error {
	root, existingPerm, exists, err := readJSONMap(configPath)
	if err != nil {
		return err
	}
	if !exists {
		root["$schema"] = "https://opencode.ai/config.json"
		existingPerm = 0o644
	}
	if existingPerm == 0 {
		existingPerm = 0o644
	}
	mcpMap, ok := root["mcp"].(map[string]any)
	if !ok || mcpMap == nil {
		mcpMap = map[string]any{}
	}
	mcpMap["homeroll"] = map[string]any{
		"type":    "local",
		"command": []string{coreBin, "mcp"},
		"enabled": true,
	}
	root["mcp"] = mcpMap

	if err := writeJSONMapAtomic(configPath, root, existingPerm); err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(homeDir, ".config", "opencode", "skills", "homeroll", "SKILL.md"), []byte(embeddedSkillMD), 0o644)
}

func installStandardMCPServerJSON(configPath, coreBin string, defaultPerm os.FileMode) error {
	root, existingPerm, exists, err := readJSONMap(configPath)
	if err != nil {
		return err
	}
	perm := defaultPerm
	if exists && existingPerm != 0 {
		perm = existingPerm
	}
	servers, ok := root["mcpServers"].(map[string]any)
	if !ok || servers == nil {
		servers = map[string]any{}
	}
	servers["homeroll"] = map[string]any{
		"command": coreBin,
		"args":    []string{"mcp"},
	}
	root["mcpServers"] = servers
	return writeJSONMapAtomic(configPath, root, perm)
}

func shellSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func escapeAppleScriptString(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	s = strings.ReplaceAll(s, "\r", "")
	s = strings.ReplaceAll(s, "\n", `\n`)
	return s
}

func sanitizeSingleLine(s string) string {
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	return strings.TrimSpace(s)
}

func buildUnixLaunchCommand(e HarnessEnv, harnessID, cliBin, prompt string) string {
	localBinDir := filepath.Join(e.HomeDir, ".local", "bin")
	cleanPrompt := sanitizeSingleLine(prompt)

	var lines []string
	lines = append(lines, fmt.Sprintf("export PATH=%s:\"$PATH\"", shellSingleQuote(localBinDir)))
	lines = append(lines, `printf '\n\033[1;36mRollMori AI 助手 · 35 个 MCP 工具已就绪\033[0m\n'`)
	lines = append(lines, `printf '示例指令: 帮我汇总 RollMori 照片账本并找出可释放空间的重复原图\n\n'`)

	if harnessID == "shell" {
		if cleanPrompt != "" {
			lines = append(lines, fmt.Sprintf("printf '建议提问: %%s\\n\\n' %s", shellSingleQuote(cleanPrompt)))
		}
		lines = append(lines, `printf '提示: 可直接运行 codex / claude / opencode / gemini 或 homeroll-core summary\n'`)
		return strings.Join(lines, "; ")
	}

	if cleanPrompt != "" {
		switch harnessID {
		case "codex", "claude":
			lines = append(lines, fmt.Sprintf("%s %s", shellSingleQuote(cliBin), shellSingleQuote(cleanPrompt)))
		default:
			lines = append(lines, fmt.Sprintf("printf '建议提问: %%s\\n\\n' %s", shellSingleQuote(cleanPrompt)))
			lines = append(lines, shellSingleQuote(cliBin))
		}
	} else {
		lines = append(lines, shellSingleQuote(cliBin))
	}
	return strings.Join(lines, "; ")
}

func quoteWindowsCmdArg(s string) string {
	// Strip control characters and double quotes to avoid cmd.exe command injection.
	s = sanitizeSingleLine(s)
	s = strings.ReplaceAll(s, `"`, ` `)
	s = strings.ReplaceAll(s, `&`, ` `)
	s = strings.ReplaceAll(s, `|`, ` `)
	s = strings.ReplaceAll(s, `;`, ` `)
	s = strings.ReplaceAll(s, `>`, ` `)
	s = strings.ReplaceAll(s, `<`, ` `)
	s = strings.ReplaceAll(s, `%`, ` `)
	s = strings.ReplaceAll(s, `^`, ` `)
	return `"` + s + `"`
}

func buildWindowsLaunchCommand(e HarnessEnv, harnessID, cliBin, prompt string) string {
	banner := `echo RollMori AI 助手 · 35 个 MCP 工具已就绪 & echo 示例: 帮我检查 RollMori 重复照片并生成归档预览`
	if harnessID == "shell" {
		return banner
	}
	cleanPrompt := sanitizeSingleLine(prompt)
	if cleanPrompt != "" && (harnessID == "codex" || harnessID == "claude") {
		return fmt.Sprintf(`%s & "%s" %s`, banner, strings.ReplaceAll(cliBin, `"`, ``), quoteWindowsCmdArg(cleanPrompt))
	}
	return fmt.Sprintf(`%s & "%s"`, banner, strings.ReplaceAll(cliBin, `"`, ``))
}

// LaunchHarnessTerminal opens the OS terminal preloaded with RollMori's AI banner and chosen CLI harness.
func LaunchHarnessTerminal(ctx context.Context, env HarnessEnv, harnessID, prompt string) (LaunchResult, error) {
	e := env.normalized()
	id := strings.ToLower(strings.TrimSpace(harnessID))
	switch id {
	case "codex", "claude", "opencode", "gemini", "agy", "shell":
	default:
		return LaunchResult{OK: false, HarnessID: id}, fmt.Errorf("unsupported harness_id for terminal launch: %s", id)
	}

	cliBin := ""
	if id != "shell" {
		cliBin = findBinary(e, id)
		if cliBin == "" {
			return LaunchResult{OK: false, HarnessID: id}, fmt.Errorf("未在本机找到 %s CLI 可执行文件，请先安装或选择「终端 Shell」", id)
		}
	}

	run := e.LaunchRunner
	if run == nil {
		run = func(c context.Context, name string, args ...string) error {
			return exec.CommandContext(c, name, args...).Run()
		}
	}

	switch e.GOOS {
	case "darwin":
		cmdStr := buildUnixLaunchCommand(e, id, cliBin, prompt)
		res := LaunchResult{
			OK:        false,
			HarnessID: id,
			Terminal:  "Terminal.app",
			Command:   cmdStr,
		}
		err := run(ctx, "osascript",
			"-e", `tell application "Terminal"`,
			"-e", `activate`,
			"-e", fmt.Sprintf(`do script "%s"`, escapeAppleScriptString(cmdStr)),
			"-e", `end tell`,
		)
		if err != nil {
			return res, fmt.Errorf("launch Terminal.app: %w", err)
		}
		res.OK = true
		return res, nil

	case "windows":
		cmdStr := buildWindowsLaunchCommand(e, id, cliBin, prompt)
		res := LaunchResult{
			OK:        false,
			HarnessID: id,
			Terminal:  "cmd.exe",
			Command:   cmdStr,
		}
		if err := run(ctx, "cmd", "/c", "start", "", "cmd", "/k", cmdStr); err != nil {
			return res, fmt.Errorf("launch cmd.exe: %w", err)
		}
		res.OK = true
		return res, nil

	default:
		cmdStr := buildUnixLaunchCommand(e, id, cliBin, prompt)
		res := LaunchResult{
			OK:        false,
			HarnessID: id,
			Command:   cmdStr,
		}
		shellCmd := cmdStr + "; exec ${SHELL:-/bin/sh}"
		if term := findBinary(e, "x-terminal-emulator"); term != "" {
			res.Terminal = "x-terminal-emulator"
			if err := run(ctx, term, "-e", "sh", "-lc", shellCmd); err != nil {
				return res, fmt.Errorf("launch %s: %w", res.Terminal, err)
			}
			res.OK = true
			return res, nil
		}
		if term := findBinary(e, "gnome-terminal"); term != "" {
			res.Terminal = "gnome-terminal"
			if err := run(ctx, term, "--", "sh", "-lc", shellCmd); err != nil {
				return res, fmt.Errorf("launch %s: %w", res.Terminal, err)
			}
			res.OK = true
			return res, nil
		}
		return res, fmt.Errorf("未找到可用终端模拟器（x-terminal-emulator / gnome-terminal），可手动运行: %s", cmdStr)
	}
}

const embeddedPluginJSON = `{
  "name": "homeroll",
  "displayName": "RollMori",
  "version": "0.9.0",
  "description": "AI-Native family photo aggregation & deduplication plugin powered by RollMori MCP: scan multiple sources read-only, resolve cross-source duplicates, classify screenshots, and preview safe Dry-Run archive plans.",
  "logo": "assets/logo.svg",
  "author": {
    "name": "zhoushoujianwork"
  },
  "repository": "https://github.com/zhoushoujianwork/rollmori",
  "suggestedPrompts": [
    "Scan my photo folders into RollMori and summarize cross-source duplicates",
    "Review duplicate clusters in RollMori and switch the app to the Dedupe tab",
    "Generate a safe Dry-Run archive plan for Google Photos without modifying originals"
  ]
}
`

const embeddedAgentsMD = `# RollMori AI-Native Safety Rules

When operating RollMori through its MCP server (` + "`homeroll_*`" + ` tools):

- **Read-only scanning first**: Always inspect the current ledger with ` + "`homeroll_get_summary`" + ` before starting new scans or proposing cleanup.
- **Never delete or mutate source files directly**: Source directories, Apple Photos libraries, and external drives are strictly read-only inputs.
- **Always Plan before Apply**: Generate a Dry-Run archive plan via ` + "`homeroll_preview_plan`" + ` and present copy/skip/quarantine counts to the user for explicit approval before any external file transfer or deletion.
- **Drive the live UI via typed App Actions**: Select an action listed by ` + "`homeroll_trigger_app_action`" + ` (` + "`navigate_overview`" + `, ` + "`navigate_timeline`" + `, ` + "`navigate_dedupe`" + `, ` + "`navigate_plan`" + `, ` + "`refresh_ledger`" + `) to open the requested view.
`

const embeddedSkillMD = `---
name: homeroll
description: Operate the RollMori family photo aggregation hub via its native MCP server (homeroll-core mcp). Use when scanning local drives, Mac Apple Photos, Aliyun OSS/S3 buckets, Google Photos Takeout exports, or YiKe exports, inspecting exact SHA-256 and perceptual dHash similar clusters, reviewing recent local photos and ranking them by a scene description, classifying screenshots, generating and safely applying Dry-Run archive plans (local or Google Photos appendonly API), or driving the live RollMori desktop UI.
metadata:
  version: "0.9.0"
---

# RollMori AI-Native Workflow

RollMori exposes a native JSON-RPC 2.0 MCP server (` + "`homeroll-core mcp`" + `) that automatically bridges to a running desktop daemon (` + "`~/.homeroll/mcp/bridge.sock`" + `) when open, and seamlessly falls back to headless SQLite access when the desktop app is closed.

## Safety Rules

- **Read-only scanning first**: Always inspect the current ledger with ` + "`homeroll_get_summary`" + ` before starting new scans or proposing cleanup.
- **Never delete or mutate source files directly**: Source directories, Apple Photos libraries, and external drives are strictly read-only inputs.
- **Always Plan before Apply**: Generate a Dry-Run archive plan via ` + "`homeroll_preview_plan`" + ` or cleanup preview via ` + "`homeroll_preview_cleanup`" + ` and wait for explicit user approval (` + "`confirm: true`" + `) before copying, uploading, or moving redundant files to Trash.
- **Drive the live UI via typed App Actions**: Select an action listed by ` + "`homeroll_trigger_app_action`" + ` (` + "`navigate_overview`" + `, ` + "`navigate_timeline`" + `, ` + "`navigate_dedupe`" + `, ` + "`navigate_plan`" + `, ` + "`refresh_ledger`" + `) to open the requested view.

## Available MCP Tools (35)

| Tool | Mode | Purpose |
| --- | --- | --- |
| ` + "`homeroll_get_summary`" + ` | Read-only | Inspect family ledger counts, members, sources, duplicate groups, and reclaimable bytes |
| ` + "`homeroll_list_connectors`" + ` | Read-only | Check all 5 storage connectors (` + "`local`" + `, ` + "`apple-photos`" + `, ` + "`s3-oss`" + `, ` + "`google-photos`" + `, ` + "`yike-import`" + `) |
| ` + "`homeroll_list_members`" + ` | Read-only | List registered family members |
| ` + "`homeroll_add_member`" + ` | Family management | Register a new family member (e.g. Mom, Dad, Grandparents) |
| ` + "`homeroll_sync_snapshot`" + ` | BYOS file sync | Export or idempotently import a local JSON ledger snapshot |
| ` + "`homeroll_cloud_sync`" + ` | BYOS cloud sync | Push, pull, or bidirectionally sync family ledger snapshots with any S3-compatible bucket |
| ` + "`homeroll_list_assets`" + ` | Read-only | Query deduplicated logical assets filtered by ` + "`media_type`" + ` or ` + "`category`" + ` |
| ` + "`homeroll_search_assets`" + ` | Read-only | Full-library SQLite search across filenames, paths, App-Level tags, and OCR text |
| ` + "`homeroll_review_photos`" + ` | Read-only | Review up to 48 local photos in memory for tag conflicts, face counts and quality warnings. Rank by an optional scene description with Apple Vision and SigLIP 2. |
| ` + "`homeroll_list_tags`" + ` | Read-only | List aggregated App-Level photo tags with counts and cover assets |
| ` + "`homeroll_set_asset_tags`" + ` | Tag update | Add or remove custom or AI-detected tags on an asset |
| ` + "`homeroll_list_duplicates`" + ` | Read-only | Inspect exact SHA-256 cross-source duplicate clusters and the canonical master replica |
| ` + "`homeroll_list_similar`" + ` | Read-only | Find visually similar photos across qualities via 64-bit dHash |
| ` + "`homeroll_list_bursts`" + ` | Read-only | Auto-group burst photo sequences into collapsible stacks with best-shot cover picks |
| ` + "`homeroll_scan_local`" + ` | Read-only scan | Index a local folder, external drive, or YiKe export directory into the SQLite ledger |
| ` + "`homeroll_discover_local`" + ` | Read-only discovery | Safely probe standard local photo folders and mounted external drives |
| ` + "`homeroll_rescan_sources`" + ` | Incremental scan | Fast incremental read-only rescan of connected local/Takeout/YiKe sources |
| ` + "`homeroll_scan_s3`" + ` | Read-only scan | Index an Aliyun OSS / Tencent COS / S3-compatible bucket via SigV4 ListObjectsV2 |
| ` + "`homeroll_scan_takeout`" + ` | Read-only scan | Index an extracted Google Photos Takeout directory |
| ` + "`homeroll_scan_apple_photos`" + ` | Read-only scan | Index Mac Apple Photos metadata safely through the native Swift PhotoKit helper |
| ` + "`homeroll_set_asset_category`" + ` | Ledger tag update | Classify an asset as ` + "`family`" + `, ` + "`non_photo`" + `, ` + "`screenshot`" + `, or ` + "`unclassified`" + ` |
| ` + "`homeroll_preview_cleanup`" + ` | Dry-Run cleanup | Preview exact duplicates, explicit burst groups or archived sources. Visual similarity is review-only |
| ` + "`homeroll_trash_duplicates`" + ` | Reversible Trash | Only move approved preview items to Trash after rechecking files. Burst items need cluster_kind=burst and cluster_id (requires ` + "`confirm: true`" + `; undoable) |
| ` + "`homeroll_preview_plan`" + ` | Dry-Run | Build a ` + "`SyncPlan`" + ` showing canonical copies, compressed screenshots, skipped duplicates, and quarantined non-photos |
| ` + "`homeroll_list_storage_volumes`" + ` | Read-only | Detect mounted external disks with free/total capacity and suggested aligned archive paths |
| ` + "`homeroll_configure_archive_storage`" + ` | Storage config | Inspect or save persistent aligned archive storage target and compression/burst policies |
| ` + "`homeroll_apply_plan`" + ` | Confirmed copy | Execute an approved Dry-Run archive plan locally (` + "`confirm: true`" + `) |
| ` + "`homeroll_sync_google_photos`" + ` | Confirmed upload | Upload approved canonical family assets via official ` + "`photoslibrary.appendonly`" + ` API (` + "`confirm: true`" + `) |
| ` + "`homeroll_get_ui_state`" + ` | Read-only | Inspect the live desktop shell's active tab, connected UI count, and latest plan ID |
| ` + "`homeroll_trigger_app_action`" + ` | DeskLoop UI control | Drive the live desktop UI via allowlisted App Actions |
| ` + "`homeroll_capture_window`" + ` | DeskLoop Visual E2E | Capture a zero-permission in-process Retina PNG screenshot of the live RollMori window |
| ` + "`homeroll_get_update_state`" + ` | Read-only | Inspect installed version/build, release channel, updater phase, progress, and preferences |
| ` + "`homeroll_check_updates`" + ` | Read-only | Trigger a coalesced in-app update check against the configured release feed |
| ` + "`homeroll_configure_updater`" + ` | Updater config | Persist updater preferences (` + "`auto_check`" + `, ` + "`auto_download`" + `, ` + "`feed_url`" + `) and test metadata |
| ` + "`homeroll_download_update`" + ` | Verified staging | Download and verify (SHA-256 + Ed25519) an available update (` + "`confirm: true`" + `) |

## Local photo review

Use ` + "`homeroll_review_photos`" + ` with ` + "`{\"limit\":12,\"query\":\"海边的家庭合影\"}`" + ` for a quick search of recent local photos without creating an index. To check an old tag, select up to 48 unique IDs from ` + "`homeroll_search_assets`" + ` and pass them as ` + "`asset_ids`" + ` with no query. Stop if the selection is empty. A missing selection defaults to the latest 12 local candidates.

Compare the combined order against ` + "`semantic_rank`" + ` for the original SigLIP 2 ranking. Treat quality warnings and tag conflicts as suggestions for human review. No photo, path, OCR text, identity or embedding is returned. Keep originals and saved tags unchanged unless the user approves a separate edit.
`
