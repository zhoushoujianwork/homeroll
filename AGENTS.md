# AGENTS.md — RollMori Engineering & Multi-Agent Development Guide

This file is the single source of truth for all AI agents (Antigravity, Claude Code, Codex, Gemini CLI) working in `homeroll`. `CLAUDE.md` is a committed relative symlink to `AGENTS.md`; `.claude/skills` is a committed relative symlink to `.agents/skills`.

## 1. Architecture & Safety Guardrails

RollMori follows **DeskLoop Track 3 (Cross-Platform Thin Shell + Thick Core)**:

- **`core/` (Go, pure cross-platform, CGO-free)**:
  - Owns all domain state, SQLite migrations (`families`, `members`, `sources`, `assets`, `replicas`, `sync_plans`, `cleanup_logs`, `archive_configs`, `asset_tags`), storage connectors (`local`, `apple-photos`, `s3-oss`, `google-photos`, `yike-import`), media fingerprinting (`SHA-256`, 64-bit `dHash`, burst stacks), App-Level smart tagging + OCR full-text search, pure-Go screenshot compression on archive write, mounted external disk detection, background scan/alignment/tag-indexing job queue + SSE progress, reversible Trash cleanup + Undo, Mode B BYOK AI advisor, signed in-app updater (Ed25519 + SHA-256 verification, coalesced checks, restart/on-quit staging), and the 34-tool native MCP server (`homeroll-core mcp` + `~/.homeroll/mcp/bridge.sock`).
  - Must remain 100% buildable and headless-testable on macOS, Windows, and Linux (`go test ./...` + `GOOS=windows GOARCH=amd64 go build`).
  - **Safety invariant**: Scanning any source is strictly **read-only**. Destructive or mutating operations require Dry-Run preview + explicit user confirmation (`confirm: true`), and cleanup MUST move redundant local files to reversible Trash / `.HomeRoll-Trash` (never permanent `os.Remove`) after verifying the kept master exists on disk.
- **`desktop/` (Tauri 2 + React + TypeScript + macOS Objective-C Bridge)**:
  - Thin Apple-HIG UI shell communicating with `homeroll-core` over local HTTP + SSE.
  - Owns native macOS adapters in `desktop/src-tauri/src/` (`PhotoKit` read-only indexing & Retina thumbnails, `NSOpenPanel` folder picker, zero-permission `WKWebView.takeSnapshot` window capture).
  - Must never embed domain business rules or open SQLite files directly.
- **`helpers/apple-photos/` & `helpers/vision-tagger/` (macOS Swift)**:
  - Standalone macOS CLI helpers: `PhotoKit` read-only indexing without touching `.photoslibrary` private databases, and on-device Apple `Vision` (`VNClassifyImageRequest` + `VNRecognizeTextRequest` zh-Hans/en-US OCR) for private App-Level photo tagging.

## 2. Multi-Agent Development Requirements (Mandatory)

RollMori is developed with a **multi-agent collaborative workflow**. For any non-trivial feature, refactor, or cross-layer task (touching 2+ layers such as `core/` + `desktop/` + `tests/`/`plugins/`), agents MUST decompose and execute work via multi-agent delegation rather than doing everything serially in one monolithic context:

### 2.1 Role Split & Disjoint File Ownership

Every spawned agent must be assigned a clear scope with **non-overlapping file ownership** so two writers never collide:

| Role | Owned Paths | Responsibilities |
| --- | --- | --- |
| **Coordinator / Integrator** (Main Agent) | Contract design, `dev` integration, final build & handoff | Freeze API/JSON/MCP contracts before parallel coding; dispatch parallel workers; integrate verified branches into `dev`; build/sign isolated Dev fixtures; run final visual inspection and report to the user. |
| **Core Engine Agent** | `core/**` | Go domain models, SQLite migrations, connectors, dedupe/burst/cleanup/BYOK logic, HTTP/SSE handlers, MCP tools, and headless unit + Windows cross-compile tests. |
| **Desktop & Native Agent** | `desktop/**`, `helpers/**` | React/TypeScript UI, Apple HIG CSS, Chrome shortcuts, Tauri 2 Rust commands (`src-tauri/src/lib.rs`), and macOS Objective-C/Swift bridges. |
| **Verification & QA Agent** | `tests/**`, `plugins/**`, `deskloop.reward.json` | Run `deskloop_reward.py`, `e2e_functional.py`, `agy plugin validate --strict`, and dual-size `homeroll_capture_window` visual checks (`880×620` & `1040×680`), reporting concrete evidence before merge. |
| **Research / Review Agent** (Read-Only) | Read-only across repo & docs | Codebase survey, upstream API/SDK verification (PhotoKit, S3 SigV4, Google Photos), and independent security/regression review prior to merge. |

### 2.2 Multi-Agent Execution Rules

1. **Contract-first before parallel fan-out**: Before Core and Desktop agents start editing in parallel, the Coordinator defines exact HTTP endpoints, JSON payloads, SSE event names, and MCP tool schemas in each worker's brief.
2. **Isolated workspaces for parallel writers**:
   - Each writing agent MUST work in its own isolated Git worktree (`git worktree add -b <type>/<task> ../homeroll-wt-<task> origin/dev`) or isolated subagent workspace (`share` / `branch`).
   - Never have two agents write to the same worktree or same file simultaneously; never edit the main checkout directly while workers are active.
3. **Use the right orchestration primitive**:
   - Single scoped delegation -> `invoke_subagent` (with distinct `Role` and clear completion criteria).
   - Multi-file / multi-angle fan-out or staged pipelines -> `run_workflow` or `/teamwork` / `/swarm` (only when explicitly invoked by the user).
   - Pure codebase exploration -> `research` subagent so the coordinator's context stays clean.
4. **Shared builds & installs come ONLY from clean `dev`**:
   - Never package or install `/Applications/RollMori Dev.app` or `~/.local/bin/homeroll-core` from a worker worktree.
   - Merge verified worker branches into `dev` first, verify all gates on the integrated tip, then build a hidden fixture from clean `dev`. Reserve `make install-dev-app` for a requested installation. It stops the installed desktop and must never be a verification step.
5. **Immediate worktree cleanup**:
   - Once a worker's branch is merged into `dev` and pushed, immediately remove its worktree (`git worktree remove`) and delete the merged task branch (`git branch -d`) in the same turn.

## 3. Git & Branch Conventions (`agent-conventions`)

- `main`: released code only. Never develop directly on `main`. Release builds come only from a verified, pushed `main` commit when explicitly requested by the user.
- `dev`: integration branch (default branch). Every change lands on `dev` first.
- `<type>/<task>` (`feat/`, `fix/`, `docs/`, `chore/`): one task = one branch = one worktree.
- Stage named files explicitly; never `git add -A` or `git add .`.
- Keep `CLAUDE.md -> AGENTS.md` and `.claude/skills -> ../.agents/skills` as committed relative symlinks.

## 4. Verification & DeskLoop Hygiene

- For desktop interaction changes, use `.agents/skills/rollmori-macos-interaction/SKILL.md` to review keyboard, pointer, focus and accessibility behavior. Cover the affected user path in tests before hidden-window verification.

- **Single-source version truth (`version.json`)**: `version.json` defines `version`, `build`, `min_macos`, and `release_notes` for all 8 targets (`desktop/package.json`, `tauri.conf.json`, `Cargo.toml`, `Info.plist`, 3 plugin manifests, `core/internal/version/version.go`). Always verify alignment via `make check-version` (or sync via `make sync-version`); `make build-core` and `make install-dev-app` stamp version/build/channel metadata directly from `version.json`.
- Strict two-slot macOS install hygiene: `/Applications/RollMori.app` (Release, `com.homeroll.app`) and `/Applications/RollMori Dev.app` (Dev, `com.homeroll.app.dev`). Never leave scratch `.app` bundles outside `/tmp`.
- **Persistent macOS Dev Signing**: `make install-dev-app` stamps `CFBundleShortVersionString`, `CFBundleVersion`, and `HomeRollChannel=dev` from `version.json` before signing `/Applications/RollMori Dev.app` with the newest local `Developer ID Application` or `Apple Development` identity (`--identifier com.homeroll.app.dev`) so macOS TCC preserves Photos/Files permissions across rebuilds.
- Always run headless verification before UI launch (or via `python3 /Volumes/1TB/github/DeskLoop/harness/deskloop_reward.py --spec deskloop.reward.json`):
  1. `make check-version`
  2. `cd core && go test -v ./...` & `make cross-win`
  3. `make test-desktop` (Chrome shortcut & updater tests + `pnpm typecheck` + `pnpm build`)
  4. `make e2e-functional` and `make e2e-updater` (reports controlled `feed_checks` and isolated signed `completed_upgrades` separately; `--feed-only` in headless CI)
  5. `make build-swift && make check-tauri && make validate-plugin`
  6. **Mandatory dual-size visual screenshot verification for ANY UI change**: use `make verify-hidden` in a disposable clean dev checkout under /tmp. Invoke `homeroll_capture_window` via MCP at both standard width (`1040×680`) and minimum narrow width (`880×620`) across modified tabs, and visually inspect the resulting PNGs before claiming UI work is done. For version badge & in-app updater changes, also inspect the toolbar badge and open update popover at both sizes across long version, download progress, ready actions (Restart and Install / Install on Quit), and error states. Follow DeskLoop 0.5.1. Hide fixtures before their first frame, including retries and updater restarts. Use a private profile, Core, database and verified MCP socket. Monitor visibility and focus through teardown. Do not show, resize, close or replace user windows or restart existing services during verification. Never inject system input. If isolation fails, report the missing check and continue headless tests. Showing a window requires an explicit user request.
- See `.agents/skills/homeroll-verify/SKILL.md` for the project-local verification procedure.
