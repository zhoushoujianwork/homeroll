---
name: homeroll-verify
description: Project-local verification checklist and commands for RollMori (Go Core, React/Tauri 2 desktop shell, macOS Apple Photos helper, single-source version alignment, signed in-app updater, and DeskLoop Track 3 closed-loop checks).
metadata:
  version: "0.3.0"
---

# homeroll-verify

Run these verification stages in order before merging any task branch into `dev`:

## 1. Single-Source Version Alignment (`version.json`)

```bash
make check-version check-release-policy check-docs
```

Verify that all 10 targets (`desktop/package.json`, `desktop/src-tauri/tauri.conf.json`, `desktop/src-tauri/Cargo.toml`, `desktop/src-tauri/Cargo.lock`, `desktop/src-tauri/tauri.release-macos.conf.json`, `desktop/src-tauri/Info.plist`, 3 `plugins/homeroll/**` manifests, and `core/internal/version/version.go`) match `version.json`. Keep version and build fixed for Dev previews. Only after the user explicitly names the release version, run `make sync-version` to propagate the approved update. Follow the release policy in AGENTS.md.

## 2. Go Core Headless Tests & Cross-Platform Check

```bash
(cd core && go test -v -race ./...)
make cross-win
python3 -B tests/test_source_module.py
```

## 3. Desktop Frontend Tests, Typecheck & Production Build

```bash
make test-desktop
```

Run from the repository root after `(cd desktop && pnpm install --frozen-lockfile)`. Tests include shortcuts and updates, followed by typechecking and a production build.

## 4. Tauri Rust Shell & macOS Swift Helpers

```bash
make build-swift
make check-tauri test-yike-picker
python3 -B tests/test_google_client_build.py
make validate-plugin
```

## 5. End-to-End Functional & Updater Verification

```bash
make e2e-functional
make e2e-updater UPDATER_E2E_ARGS=--feed-only
```

- `make e2e-functional` executes the isolated functional test suite (scans, thumbnails, exact+dHash dedupe, Plan/Apply, family snapshot, and live MCP).
- `make e2e-updater` runs `tests/test_updater_upgrade.py` and **reports `feed_checks` and `completed_upgrades` separately**:
  - `feed_checks` (always runs, or `--feed-only` in headless CI): exercises controlled local HTTP feeds with Ed25519 signatures for current, newer, same-version higher-build, older, wrong-channel, incompatible-OS, invalid-signature, offline retry, disabled auto-check/auto-download, duplicate concurrent check coalescing, deferred install, and typed UI/MCP state exposure.
  - `completed_upgrades` (`--signed-upgrade` or auto-enabled on macOS with `/Applications/RollMori Dev.app` + local signing identity): clones the Dev bundle into `/tmp` under an isolated bundle ID, tests both **Restart and Install** and **Install on Quit** from an older signed build, verifies upgraded `Info.plist` + live `app_info`/UI state readback, confirms user data & preferences survived, confirms the same update is no longer offered, and cleans up `/tmp`.

## 6. Mandatory Dual-Size Visual Window Capture Verification

Follow DeskLoop 0.5.1. Run headless checks first. For macOS visual checks use a clean disposable clone of integrated dev in /tmp. Install desktop dependencies there with `pnpm install --frozen-lockfile`, then run `make verify-hidden` from the clone root. Python needs Pillow. The harness signs a temporary Dev copy, starts an isolated loopback Core with synthetic data, verifies MCP identity, and captures overview, cloud details, similar groups and comparison at 880×620 and 1040×680. Inspect each PNG. Extend the capture list and fixtures for other affected tabs. Delete only the disposable checkout and its artifacts after review.

Run `HOMEROLL_VERIFY_APP="$PWD/desktop/src-tauri/target/release/bundle/macos/RollMori Dev.app" make e2e-updater UPDATER_E2E_ARGS=--signed-upgrade` and `make e2e-restart-jobs` with the same environment when verifying restart paths. A missing compatible build or monitor must never cause a visible launch.

- Hide before the first frame, including relaunches. Require a private profile, DB, socket, bundle ID and disabled LAN. Verify focus and visibility through teardown. Never manipulate the pointer, switch Spaces, restore windows or inject keyboard input.
- Do not install, resize, close, activate or replace a user's app for validation. Showing the UI requires an explicit request. If silent checks fail, preserve running services and report the gap.
- For toolbar version badge and in-app updater changes, explicitly inspect the badge and open update popover at **both** window sizes across:
  1. Long version string (checking adjacent toolbar controls and blank drag region)
  2. Download progress indicator
  3. Ready actions (**Restart and Install** and **Install on Quit**)
  4. Error state with retry action
- Keep only run-specific evidence and report feed checks separately from actual signed upgrades.
