---
name: homeroll-verify
description: Project-local verification checklist and commands for HomeRoll (Go Core, React/Tauri 2 desktop shell, macOS Apple Photos helper, single-source version alignment, signed in-app updater, and DeskLoop Track 3 closed-loop checks).
metadata:
  version: "0.2.0"
---

# homeroll-verify

Run these verification stages in order before merging any task branch into `dev`:

## 1. Single-Source Version Alignment (`version.json`)

```bash
make check-version
```

Verify that all 8 targets (`desktop/package.json`, `desktop/src-tauri/tauri.conf.json`, `desktop/src-tauri/Cargo.toml`, `desktop/src-tauri/Info.plist`, 3 `plugins/homeroll/**` manifests, and `core/internal/version/version.go`) match `version.json`. Run `make sync-version` to propagate updates from `version.json`.

## 2. Go Core Headless Tests & Cross-Platform Check

```bash
cd core
go test -v -race ./...
GOOS=windows GOARCH=amd64 go build ./cmd/homeroll-core
rm -f homeroll-core.exe
```

## 3. Desktop Frontend Tests, Typecheck & Production Build

```bash
make test-desktop
```

Runs `src/shortcuts.test.mjs`, `src/updater.test.mjs`, `pnpm typecheck`, and `pnpm build`.

## 4. Tauri Rust Shell & macOS Swift Helpers

```bash
make build-swift
make check-tauri
make validate-plugin
```

## 5. End-to-End Functional & Updater Verification

```bash
make e2e-functional
make e2e-updater
```

- `make e2e-functional` executes the 8-stage isolated functional test suite (scans, thumbnails, exact+dHash dedupe, Plan/Apply, family snapshot, and 34-tool live MCP).
- `make e2e-updater` runs `tests/test_updater_upgrade.py` and **reports `feed_checks` and `completed_upgrades` separately**:
  - `feed_checks` (always runs, or `--feed-only` in headless CI): exercises controlled local HTTP feeds with Ed25519 signatures for current, newer, same-version higher-build, older, wrong-channel, incompatible-OS, invalid-signature, offline retry, disabled auto-check/auto-download, duplicate concurrent check coalescing, deferred install, and typed UI/MCP state exposure.
  - `completed_upgrades` (`--signed-upgrade` or auto-enabled on macOS with `/Applications/HomeRoll Dev.app` + local signing identity): clones the Dev bundle into `/tmp` under an isolated bundle ID, tests both **Restart and Install** and **Install on Quit** from an older signed build, verifies upgraded `Info.plist` + live `app_info`/UI state readback, confirms user data & preferences survived, confirms the same update is no longer offered, and cleans up `/tmp`.

## 6. Mandatory Dual-Size Visual Window Capture Verification

For ANY UI change, rebuild & launch `/Applications/HomeRoll Dev.app` (`make install-dev-app`), invoke the `homeroll_capture_window` MCP tool across standard (`1040×680` / `1120×740`) and minimum narrow (`880×620`) window sizes, and visually inspect the captured PNG files with multimodal `read_file` before reporting completion:

- For toolbar version badge and in-app updater changes, explicitly inspect the badge and open update popover at **both** window sizes across:
  1. Long version string (checking adjacent toolbar controls and blank drag region)
  2. Download progress indicator
  3. Ready actions (**Restart and Install** and **Install on Quit**)
  4. Error state with retry action
- Keep `/Applications/HomeRoll Dev.app` running after verification for human review.
