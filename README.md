# HomeRoll

**HomeRoll** is a local-first, BYOS (Bring Your Own Storage) family photo aggregation, deduplication, and multi-device sync hub.

## Vision

Family photos are fragmented across devices and clouds — Apple Photos on Mac/iPhone, Aliyun OSS / S3 buckets, Google Photos subscriptions, YiKe (一刻相册) exports, and old external hard drives. **HomeRoll** unifies them without forcing family members to abandon their existing habits:

- **4-layer family asset ledger (SQLite)**: `Family → Member → Source → Asset → Replica`
- **Read-only source scanning**: never mutates original libraries or drives during indexing
- **Two-stage deduplication**: exact SHA-256 + perceptual visual clustering, auto-picking the highest-quality canonical master (preserving EXIF, RAW+JPG / Live Photo pairs, and reliable capture dates)
- **Plan → Review → Apply**: dry-run sync & archive plans with human visual confirmation before writing to target storage
- **Local-first & BYOS**: cross-platform Go Core (`homeroll-core`) + Tauri 2 desktop shell (`macOS`, `Windows`, `Linux`) + lightweight macOS Swift PhotoKit helper

## Architecture (DeskLoop Track 3: AI-Native Thin Shell + Thick Core)

```text
homeroll/
├── core/                   # Portable Go Core (CLI + HTTP/SSE + Native MCP Server + SQLite ledger)
├── desktop/                # Tauri 2 + React + TypeScript cross-platform AI-Native desktop UI
├── helpers/
│   └── apple-photos/       # macOS-only Swift PhotoKit read-only bridge
├── plugins/
│   └── homeroll/           # 3-Harness AI Plugin (Antigravity + Claude Code + Codex) + MCP config
├── install-plugin.sh       # One-command build & local plugin install for AGY / Claude / Codex
├── docs/                   # Architecture & connector specs
├── .agents/skills/         # Project-local verification skill (DeskLoop)
├── AGENTS.md               # Single source of truth for AI agent conventions
└── Makefile                # Build, test, MCP smoke, plugin validation, and dev shortcuts
```

## AI-Native MCP & Companion Plugin

HomeRoll ships with a built-in JSON-RPC 2.0 MCP server (`homeroll-core mcp`, 19 tools including zero-permission `homeroll_capture_window`) following DeskLoop conventions:

- **Live Desktop Mode**: When `homeroll-core serve` is running (listening on `~/.homeroll/mcp/bridge.sock`), MCP calls automatically bridge into the live daemon and push SSE events to the desktop shell (`homeroll_trigger_app_action`, `homeroll_capture_window`, live ledger refresh).
- **Headless Fallback Mode**: When the desktop app is closed, `homeroll-core mcp` seamlessly reads/scans the local SQLite ledger directly.
- **3-Harness Companion Plugin**: Install across Antigravity, Claude Code, and Codex with:

```bash
./install-plugin.sh
```

## CI/CD & Main-Branch Releases

- **CI (`.github/workflows/ci.yml`)**: Runs Go Core tests on macOS, Windows, and Linux plus frontend shortcut tests, 8-stage E2E, macOS Swift PhotoKit helper build, Tauri 2 `cargo check`, and 3-harness plugin validation on every PR and push to `dev`.
- **Release (`.github/workflows/release.yml`)**: Merging verified `dev` into `main` runs pre-release gates, cross-compiles `homeroll-core` (macOS/Windows/Linux) + Tauri 2 installers (macOS `.dmg` & Windows `.exe`) + plugin tarball, tags `v<version>`, and publishes a GitHub Release automatically.

## Quickstart

```bash
# Run Go Core unit tests
make test-core

# Build Go Core CLI
make build-core

# Scan a local folder into a local SQLite ledger (read-only)
./core/bin/homeroll-core scan --db /tmp/homeroll.db --source-name "Sample" --path /path/to/photos

# Show summary & exact duplicates
./core/bin/homeroll-core summary --db /tmp/homeroll.db
./core/bin/homeroll-core dedupe --db /tmp/homeroll.db

# Run desktop frontend checks
make test-desktop
```
