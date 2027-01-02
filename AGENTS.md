# AGENTS.md — RollMori Engineering & Multi-Agent Development Guide

This guide applies to agents working in the RollMori desktop and Core repository. Start with the [documentation index](docs/README.md) and [contributor guide](CONTRIBUTING.md). Keep `CLAUDE.md` and `.claude/skills` as the relative symlinks specified below. Preserve the existing `homeroll-core`, `homeroll_*`, `homeroll-pair://` and `~/.homeroll` compatibility identifiers.

Before editing, inspect `git status --short --branch`, `git worktree list` and the latest local `dev` commit. Record the base revision and scope. Preserve unrelated work, installed applications, profiles, active jobs and real media. Never publish a branch, release, credential or user artifact as part of a local check.

## 1. Architecture and safety

RollMori follows DeskLoop Track 3. See the [architecture](docs/ARCHITECTURE.md) for the data flow.

| Area | Responsibility |
| --- | --- |
| [Go Core](core/) | Own SQLite migrations, domain state, indexing, fingerprints, metadata, previews, archive plans, reversible cleanup, jobs, HTTP/SSE, MCP and updates. Keep Core CGO-free and headless-testable on macOS, Windows and Linux. |
| [Source packages](core/pkg/source/) | Provide typed public scanners and the capabilities reported by the application. Keep low-level integrations in [internal adapters](core/internal/connector/). |
| [Desktop](desktop/) | Tauri 2, React and TypeScript render Core state over local HTTP/SSE. Native adapters handle PhotoKit, file pickers and window capture. Never open SQLite or duplicate domain rules in the shell. |
| [Helpers](helpers/) | Keep platform-specific photo access, Vision classification and OCR behind explicit interfaces. Use PhotoKit and respect system permissions. Never access private Photos databases. |

### Source integration

1. Read [the SDK guide](docs/SOURCE_PACKAGES.md) and [working example](core/examples/source/main.go). Add each provider under `core/pkg/source/<provider>`. Implement `source.Scanner` with a stable kind, context cancellation and optional progress. Keep secrets out of JSON, examples and logs.
2. Register the kind and capabilities in [spec.go](core/pkg/source/spec.go). Add directory dispatch only for filesystem inputs. Route HTTP, CLI and MCP scans through the public packages. Inside Core borrow the live catalog via `scancatalog.Borrow(db)`. External examples use `source.Open` with a separate catalog and import only public packages.
3. Keep source scans read-only. They may update the local catalog. Downloads, uploads, restores, archive writes, credential sharing and cleanup need a separate preview and explicit approval (`confirm: true` where supported). Revalidate approved targets and device scope before automatic work. Stop if authorization no longer matches.
4. Verify the kept master on disk before cleanup. Move redundant local files only to reversible Trash or `.HomeRoll-Trash`. Never permanently remove originals. Visual similarity, a cover preference, a placeholder or an ETag alone cannot justify removal.
5. Extend [public consumer tests](core/pkg/source/source_test.go) with synthetic inputs, cancellation, read-only behavior and failure cases. Test downloads independently, including refusal without confirmation.

### Family access and private data

- Follow [family sharing](docs/FAMILY_CLOUD.md), [object storage](docs/OBJECT_STORAGE.md) and the [mobile protocol](docs/MOBILE_PROTOCOL.md). LAN discovery must never launch the mobile app. Keep reception, Bonjour and family archive tied to the desktop session. Never start the legacy gateway for normal use.
- Ordinary invitations are LAN-only, single-use and valid for ten minutes. Sharing a household AK/SK requires an explicit targeted invitation to a writer or a separately confirmed credential transfer. Never include credentials in a pairing URI. Do not enable public uploads implicitly.
- Keep deletion and policy management in DeskApp. Mobile clients may read and upload only within their documented scope. Shared keys grant the same provider permissions to every holder. Prefixes do not isolate family members. Revoke pairing locally and rotate the key at the provider to withdraw shared cloud access. Preserve the default cloud ban on direct deletion.
- Use temporary profiles, fake credentials, loopback services and synthetic media. Never publish real QR codes, links, tokens, private paths, signed URLs, photos, database dumps or account files. Never use production storage for automated tests.

## 2. Multi-Agent Development Requirements (Mandatory)

For any non-trivial feature, refactor or cross-layer task, delegate independent scopes to multiple agents. Assign one coordinator and explicit file ownership before work begins.

### 2.1 Role Split & Disjoint File Ownership

Every spawned agent must be assigned a clear scope with **non-overlapping file ownership** so two writers never collide:

| Role | Owned Paths | Responsibilities |
| --- | --- | --- |
| **Coordinator / Integrator** (Main Agent) | Contract design, `dev` integration, final build & handoff | Freeze API/JSON/MCP contracts before parallel coding. Dispatch workers, integrate verified branches into `dev`, build and sign isolated Dev fixtures for UI changes, inspect results and report to the user. |
| **Core Engine Agent** | `core/**` | Go domain models, SQLite migrations, connectors, dedupe/burst/cleanup/BYOK logic, HTTP/SSE handlers, MCP tools, and headless unit + Windows cross-compile tests. |
| **Desktop & Native Agent** | `desktop/**`, `helpers/**` | React/TypeScript UI, Apple HIG CSS, Chrome shortcuts, Tauri 2 Rust commands (`src-tauri/src/lib.rs`), and macOS Objective-C/Swift bridges. |
| **Verification & QA Agent** | `tests/**`, `plugins/**`, `deskloop.reward.json` | Run the relevant checks below. Report the revision, fixtures, results and missing evidence. Inspect both window sizes for UI changes. |
| **Research / Review Agent** (Read-Only) | Read-only across repo & docs | Codebase survey, upstream API/SDK verification (PhotoKit, S3 SigV4, Google Photos), and independent security/regression review prior to merge. |

### 2.2 Multi-Agent Execution Rules

1. **Contract-first before parallel fan-out**: Before Core and Desktop agents start editing in parallel, the Coordinator defines exact HTTP endpoints, JSON payloads, SSE event names, and MCP tool schemas in each worker's brief.
2. **Isolated workspaces for parallel writers**:
   - Each writing agent MUST work in its own isolated Git worktree based on the agreed `dev` revision (for example, `git worktree add -b docs/source-guide ../rollmori-wt-source-guide dev`) or isolated subagent workspace (`share` / `branch`).
   - Never have two agents write to the same worktree or same file simultaneously. Never edit the main checkout directly while workers are active.
3. **Coordinate with the available tools**. Use a scoped worker for one assignment and a read-only reviewer for research. Use a workflow or swarm only when explicitly requested. Record each worker's commit, tests and outstanding risks. Recheck the integration tip before merging and rerun affected checks if it changed.
4. **Shared builds & installs come ONLY from clean `dev`**:
   - Never package or install `/Applications/RollMori Dev.app` or `~/.local/bin/homeroll-core` from a worker worktree.
   - Merge verified worker branches into `dev` first, verify all gates on the integrated tip, then build a hidden fixture from clean `dev`. Reserve `make install-dev-app` for a requested installation. It stops the installed desktop and must never be a verification step.
5. **Immediate worktree cleanup**:
   - Once a worker's branch is merged into `dev` and pushed, immediately remove its worktree (`git worktree remove`) and delete the merged task branch (`git branch -d`) in the same turn.

## 3. Git & Branch Conventions (`agent-conventions`)

- Only a user request to publish a specific `X.Y.Z` authorizes a release. “Latest”, “install”, “preview” or “看效果” means verify the latest integrated `dev` locally. Keep version and build unchanged. Report Dev channel, version, build and short commit separately.
- `main`: release only. Fast-forward to the verified pushed `dev` commit after explicit version authorization. Build from clean pushed `main`. Push a separate annotated `vX.Y.Z` tag matching both `version.json` and remote `main`. Verify published assets before reporting a release. Never auto-tag, bypass hooks or rewrite published tags. See [release policy](docs/RELEASE_SIGNING.md).
- `dev`: integration branch (default branch). Every change lands on `dev` first.
- `<type>/<task>` (`feat/`, `fix/`, `docs/`, `chore/`): one task = one branch = one worktree.
- Stage named files explicitly. Never `git add -A` or `git add .`.
- Keep `CLAUDE.md -> AGENTS.md` and `.claude/skills -> ../.agents/skills` as committed relative symlinks.

## 4. Verification and handoff

Run commands from the repository root. Follow the [verification checklist](.agents/skills/homeroll-verify/SKILL.md) and [CI workflow](.github/workflows/ci.yml). Use [desktop interaction guidance](.agents/skills/rollmori-macos-interaction/SKILL.md) for keyboard, pointer, focus and accessibility changes.

- Keep [version.json](version.json) authoritative. Use `make sync-version` only for an authorized version change. Increment Build, check the staged files, and run `make check-version check-release-policy`. Install local guards with `make install-release-hooks`. Never persist the version confirmation in shell settings or CI.
- Check documentation with `make check-docs` and `git diff --check`. Keep the [documentation index](docs/README.md) current. Document changes to interfaces, permissions, defaults and failure recovery alongside the implementation.
- Complete headless checks before launching a UI. The [DeskLoop spec](deskloop.reward.json) also lists individual commands. From the repository root, use the following sequence with desktop dependencies installed.

```sh
make check-version check-docs
(cd core && go test -race ./...)
make cross-win
python3 -B tests/test_source_module.py
make test-desktop
make build-swift check-tauri validate-plugin
python3 -B tests/test_google_client_build.py
make test-yike-picker e2e-functional
make e2e-updater UPDATER_E2E_ARGS=--feed-only
```

### Performance acceptance

Treat responsiveness and resource use as product requirements. For changes to frequent interactions or media processing, define the user action, start and end events, representative fixture, latency budget and resource limits before measuring. Compare the baseline and candidate under the same conditions. Record sample count, P50, P95, unnecessary requests, concurrency and resource release when applicable. Include regressions and blocked checks in the handoff. Keep synthetic timings separate from native and real-library results.

For Live Photo changes run `make test-live-performance` and the isolated dual-size gallery checks in [Photo viewing](docs/PHOTO_VIEWING.md). A build, a shorter timer or a screenshot alone cannot establish playback performance.

### Native UI and installation

- Every UI change requires hidden-window verification on integrated, clean `dev`. Use `make verify-hidden` in a disposable clone under `/tmp`. Cover every affected tab with `homeroll_capture_window` at **1040×680** and **880×620** and visually inspect both PNGs. For updater changes include the toolbar badge, long versions, download progress, both ready actions and error recovery.
- Follow DeskLoop 0.5.1. Hide fixtures before the first frame, including retries and restarts. Require a private profile, Core, database, verified MCP socket, disabled LAN and verified visibility and focus through teardown. Never inject system input, manipulate user windows or restart existing services. Showing a window requires an explicit request. If isolation fails, report the missing check and continue headless tests.
- Report controlled feed checks separately from signed upgrades. Use the isolated fixture for restart and upgrade checks as described in the verification checklist.
- Preserve the two macOS slots, `/Applications/RollMori.app` (`com.homeroll.app`) and `/Applications/RollMori Dev.app` (`com.homeroll.app.dev`). Keep scratch bundles under `/tmp`. For an explicitly requested Dev installation, verify version, build, channel and persistent signing identity. Check the signing identity before replacement because the installer can fall back to ad hoc signing and disrupt Photos or Files access.
- Hand off the revision, checks actually run, any skipped or blocked checks and user-visible limitations. Distinguish simulated and physical results, local integration, remote publication and installation.
