# Contributing to RollMori

Thank you for helping make **RollMori** a free, open-source, storage-agnostic family photo hub!

RollMori is designed around a **Thin Shell + Thick Core** architecture so community contributors can easily add new **Storage Sources** (WebDAV, OneDrive, Baidu Netdisk, Synology/FnOS NAS, iCloud Drive, Backblaze B2, Immich, etc.) or **Cloud Sync Backends** without touching platform-specific UI code.

## How to Contribute a New Connector

Use the [Go source packages](docs/SOURCE_PACKAGES.md) directly when embedding RollMori. The [example](core/examples/source/main.go) works without a running desktop app. Shared cloud credentials are intended only for trusted households. Read the [security and revocation guide](docs/FAMILY_CLOUD.md) before implementing a client.

1. **Source package (`core/pkg/source/<provider>/`)**:
   - Implement `source.Scanner` with a typed configuration, a stable Kind and context-aware Scan. Keep credentials out of examples, JSON output and logs. Separate confirmed downloads from scans.
   - Use the existing private adapters in `core/internal/connector/` for protocol and ledger operations. App callers borrow the current catalog with `scancatalog.Borrow(db)`. External consumers use `source.Open` and only import public packages.
   - Keep connectors **pure Go (CGO-free)** so macOS, Windows, and Linux builds stay single-binary.
   - Follow RollMori's **Read-Only First** safety contract: scanning must never modify or delete source files.
   - Normalize discovered files into `ledger.IngestItem` (`SourceID`, `URI`, `OriginalName`, `SizeBytes`, `SHA256`, optional `PerceptualHash`/`Width`/`Height`, `CaptureTime`, `DateSource`, `QualityScore`) and call `db.UpsertAssetReplica(...)`.
   - Register the descriptor in `core/pkg/source/spec.go`. Add filesystem dispatch in `core/pkg/source/builtin/` if applicable. Cover every registered source in `core/pkg/source/source_test.go`.
   - Add offline deterministic unit tests using `httptest.NewServer` or `t.TempDir()`.
2. **Expose via HTTP, CLI, and MCP**:
   - Wire the endpoint in `core/internal/server/http.go`, CLI command in `core/cmd/homeroll-core/main.go`, and allowlisted MCP tool in `core/internal/mcp/server.go`.
3. **Desktop UI (`desktop/src/App.tsx`)**:
   - Add a clean built-in source card to `BUILTIN_SOURCE_CARDS` and its minimal Apple HIG Sheet form.

## Verification Checklist Before Opening a PR

```bash
# Run Go Core tests & Windows cross-compile check
make test-core cross-win
python3 -B tests/test_source_module.py

# Run Chrome shortcut tests, TypeScript typecheck & Vite build
make test-desktop

# Run the 8-stage end-to-end functional test suite
make e2e-functional

# Validate 3-harness AI plugin manifests
make validate-plugin
```

If your PR modifies UI layout or CSS, follow `AGENTS.md` and `DeskLoop` Stage 4: capture live screenshots at both standard (`1040×680`) and minimum narrow (`880×620`) window sizes via `homeroll_capture_window` and attach them to your PR.
