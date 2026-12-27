# AGENTS.md — HomeRoll Engineering & Verification Guide

This file is the single source of truth for AI agents (Antigravity, Claude Code, Codex) working in `homeroll`. `CLAUDE.md` is a committed relative symlink to `AGENTS.md`; `.claude/skills` is a committed relative symlink to `.agents/skills`.

## 1. Architecture & Guardrails

HomeRoll follows **DeskLoop Track 3 (Cross-Platform Thin Shell + Thick Core)**:

- **`core/` (Go, pure cross-platform, CGO-free)**:
  - Owns all domain state, SQLite migrations (`families`, `members`, `sources`, `assets`, `replicas`, `dedupe_clusters`, `sync_plans`), storage connectors (`local`, `apple-photos`, `s3-oss`, `google-photos`, `yike-import`), media metadata extraction, deduplication, and Plan/Apply orchestration.
  - Must remain 100% buildable and headless-testable on macOS, Windows, and Linux (`go test ./...`).
  - **Safety invariant**: Scanning any source is strictly **read-only**. Destructive or mutating operations require generating a `SyncPlan` (dry-run) first and explicit user confirmation before `Apply`.
- **`desktop/` (Tauri 2 + React + TypeScript)**:
  - Thin UI shell communicating with `homeroll-core` over local HTTP JSON-RPC.
  - Must never embed business rules or touch raw SQLite files directly.
- **`helpers/apple-photos/` (macOS Swift)**:
  - Isolated macOS-only `PhotoKit` bridge outputting structured JSON metadata and on-demand original exports. Never reads or mutates `.photoslibrary` SQLite databases directly.

## 2. Git & Branch Conventions (`agent-conventions`)

- `main`: released code only. Never develop directly on `main`.
- `dev`: integration branch. All tasks merge into `dev` first.
- `<type>/<task>` (`feat/`, `fix/`, `docs/`, `chore/`): one task = one branch = one worktree.
- Stage named files explicitly; never `git add -A` or `git add .`.
- Clean up merged task worktrees and branches immediately after merging into `dev`.

## 3. Verification & DeskLoop Hygiene

- Strict two-slot macOS install hygiene: `/Applications/HomeRoll.app` (Release, `com.homeroll.app`) and `/Applications/HomeRoll Dev.app` (Dev, `com.homeroll.app.dev`). Never leave scratch `.app` bundles outside `/tmp`.
- Always run headless verification before UI launch:
  1. `cd core && go test -v ./...`
  2. `make test-desktop` (Chrome shortcut tests + `pnpm typecheck` + `pnpm build`)
  3. `make e2e-functional`
  4. On macOS, verify Swift helper & Tauri shell (`make build-swift && make check-tauri`)
  5. **Mandatory visual screenshot verification for ANY UI change**: rebuild & launch `/Applications/HomeRoll Dev.app`, invoke `homeroll_capture_window` via MCP at both standard width (`1120×740`) and minimum narrow width (`880×620`) across modified tabs, and inspect the resulting PNG images visually before claiming UI work is done.
- See `.agents/skills/homeroll-verify/SKILL.md` for the project-local verification procedure.
