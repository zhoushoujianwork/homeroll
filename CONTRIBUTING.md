# Contributing to RollMori

Start with the [documentation index](docs/README.md), [architecture](docs/ARCHITECTURE.md), and [Code of Conduct](CODE_OF_CONDUCT.md). To try the catalog without installing anything, run the [read-only example](README.md#quickstart-60-second-read-only-scan). For open-ended questions, architecture ideas, or plugin brainstorming, start in [GitHub Discussions](https://github.com/zhoushoujianwork/rollmori/discussions). For security issues, follow [SECURITY.md](SECURITY.md). Agents must also follow [AGENTS.md](AGENTS.md).

## Plugin and extension paths

| What you want to build | Where it lives | Guide & proposal template |
| --- | --- | --- |
| **Photo source connector** (drive, NAS, cloud, export) | `core/pkg/source/<provider>` | [Source packages](docs/SOURCE_PACKAGES.md) · [Connector template](.github/ISSUE_TEMPLATE/new_connector.md) |
| **Photo printer device plugin** | `core/pkg/photoprint/<vendor>` | [Photo printing guide](docs/PHOTO_PRINTING.md) · [Printer template](.github/ISSUE_TEMPLATE/new_printer.md) |
| **AI agent / MCP workflow** | `plugins/homeroll/` & `core/internal/mcp/` | [Plugin README](plugins/homeroll/README.md) |
| **Mobile companion client** | External repository implementing `homeroll-pair://v1/lan` | [Mobile protocol](docs/MOBILE_PROTOCOL.md) |

## Before you start

1. Check existing issues and [GitHub Discussions](https://github.com/zhoushoujianwork/rollmori/discussions). State the user task, platform, expected behavior and how to reproduce it with synthetic media. Use the [connector request](.github/ISSUE_TEMPLATE/new_connector.md) for a new photo source or the [printer proposal](.github/ISSUE_TEMPLATE/new_printer.md) for a photo printer plugin.
2. Base your branch on `dev`. Open pull requests against `dev`. Reserve `main` for releases. Use a separate worktree for each parallel change and stage only the intended files.
3. Identify which contract will change. Keep the existing `homeroll-core` CLI, MCP tool names, pairing URI, data directory and persisted source kinds compatible. Document migration and recovery for any necessary format change.

Use temporary catalogs, fake credentials and loopback servers. Never attach private photos, database files, OAuth client files, QR codes, invite URLs, signed requests or credentials to an issue, test fixture or pull request. If a key leaks, disable it at the provider and rotate it. Removing a pairing alone leaves shared cloud access intact.

## Change a guide

Use repository-relative links and runnable commands with a stated working directory. Describe prerequisites, permissions, expected results and recovery after an interrupted operation. Label historical behavior and proposals. Link a new page from [docs/README.md](docs/README.md). Run `make check-docs` on macOS or Linux, then verify external links, heading anchors and example behavior separately.

## Add a photo printer

Follow the [photo printing guide](docs/PHOTO_PRINTING.md). Implement the public Go plugin interface, register it in Core, and test discovery and single-copy submission against a simulated device. Keep printing separate from source scans.

## Add a source

Follow the [source integration guide](docs/SOURCE_PACKAGES.md). Decide whether you need a read-only source, a confirmed download, an archive destination or a sync backend. Document each permission separately.

1. Implement `source.Scanner` in `core/pkg/source/<provider>`. Keep configuration typed and Core CGO-free. Reuse [private adapters](core/internal/connector/) and [ledger ingestion](core/internal/ledger/) for protocol and metadata handling. Scans may update the catalog and must leave source files untouched.
2. Register the persisted [source kind](core/internal/domain/models.go), [public constants](core/pkg/source/source.go) and [capabilities](core/pkg/source/spec.go). Add [directory dispatch](core/pkg/source/builtin/directory.go) for filesystem inputs. Keep login, downloads, archive writes, restores and deletion outside `Scan`.
3. Route applicable [HTTP](core/internal/server/http.go), [CLI](core/cmd/homeroll-core/main.go) and [MCP](core/internal/mcp/server.go) entry points through the package. Borrow the current catalog with `scancatalog.Borrow(db)` inside Core. External callers use `source.Open`. Add a [desktop source card](desktop/src/App.tsx) and localized configuration only when the feature has a desktop entry point.
4. Add synthetic cases to the [consumer tests](core/pkg/source/source_test.go). Check cancellation, duplicate provenance, unsupported input, read-only behavior and a denied write. Test interrupted transfers and retries where applicable. Use `t.TempDir()` or `httptest.NewTLSServer` instead of live accounts.

## Change a family integration

Read the [trust model](docs/FAMILY_CLOUD.md), [object layout](docs/OBJECT_STORAGE.md) and [mobile protocol](docs/MOBILE_PROTOCOL.md). Keep ordinary pairing separate from sharing a key. Test expiry, replay, read-only members, removal and missing credentials. A client-side restriction cannot revoke access to an already shared key. Keep deletion and policy controls in DeskApp.

## Verify and submit

Run from the repository root. The [CI workflow](.github/workflows/ci.yml) defines the platform matrix. Core requires Go 1.25 or later. Helper scripts use Python 3. Desktop checks use pnpm 10 and a current Node.js 22 release. Native macOS checks also need Xcode with Swift and a stable Rust toolchain.

| Scope | Local checks |
| --- | --- |
| Documentation and version metadata | `make check-docs check-version` and `git diff --check` |
| Core and providers | `make test-core cross-win`, then `python3 -B tests/test_source_module.py` using cached dependencies |
| Concurrent jobs and cancellation | `(cd core && go test -race ./...)` on a supported host |
| Desktop | `(cd desktop && pnpm install --frozen-lockfile)`, then `make test-desktop` |
| Native adapters and accounts on macOS | `make build-swift check-tauri test-yike-picker` and `python3 -B tests/test_google_client_build.py` |
| Cross-component behavior and plugins | `make e2e-functional validate-plugin` |
| Update feed | `make e2e-updater UPDATER_E2E_ARGS=--feed-only` |

For UI changes, follow the [hidden-window procedure](.agents/skills/homeroll-verify/SKILL.md). Use a disposable, clean integrated `dev` clone under `/tmp`. Inspect each affected view at 1040×680 and 880×620. Verification must never install software over an existing app or manipulate a user's windows. Report unavailable checks explicitly. Feed checks alone do not exercise a signed upgrade.

Use the [PR template](.github/pull_request_template.md). Include the tested revision, commands, actual outcomes and remaining risks. Distinguish mock data from a device or live service. Only share sanitized evidence.
