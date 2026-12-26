---
name: homeroll
description: Operate the HomeRoll family photo aggregation hub via its native MCP server (homeroll-core mcp). Use when scanning local drives or YiKe exports, inspecting cross-source duplicate clusters, classifying family vs non-family screenshots, generating Dry-Run archive plans for Google Photos/OSS/local cold backup, or driving the live HomeRoll desktop UI with DeskLoop App Actions.
metadata:
  version: "0.2.0"
---

# HomeRoll AI-Native Workflow

HomeRoll exposes a native JSON-RPC 2.0 MCP server (`homeroll-core mcp`) that automatically bridges to a running desktop daemon (`~/.homeroll/mcp/bridge.sock`) when open, and seamlessly falls back to headless SQLite access when the desktop app is closed.

## Available MCP Tools

| Tool | Mode | Purpose |
| --- | --- | --- |
| `homeroll_get_summary` | Read-only | Inspect family ledger counts, sources, duplicate groups, and reclaimable bytes |
| `homeroll_list_connectors` | Read-only | Check supported storage connectors (`local`, `apple-photos`, `s3-oss`, `google-photos`, `yike-import`) |
| `homeroll_list_assets` | Read-only | Query deduplicated logical assets filtered by `media_type` or `category` |
| `homeroll_list_duplicates` | Read-only | Inspect cross-source duplicate clusters and the chosen canonical master replica |
| `homeroll_scan_local` | Read-only source scan | Index a local folder, external drive, or YiKe export directory into the SQLite ledger |
| `homeroll_set_asset_category` | Ledger tag update | Classify an asset as `family`, `non_photo`, `screenshot`, or `unclassified` |
| `homeroll_preview_plan` | Non-destructive Dry-Run | Build a `SyncPlan` showing canonical copies, skipped duplicates, and quarantined non-photos |
| `homeroll_get_ui_state` | Read-only | Inspect the live desktop shell's active tab, connected UI count, and latest plan ID |
| `homeroll_trigger_app_action` | DeskLoop UI control | Drive the live desktop UI (`navigate_overview`, `navigate_timeline`, `navigate_dedupe`, `navigate_plan`, `refresh_ledger`) |

## Standard Multi-Source Governance Procedure

1. **Inspect current state**: Call `homeroll_get_summary` and `homeroll_list_connectors`.
2. **Ingest sources (read-only)**: Call `homeroll_scan_local` with `kind: "local"` for drives/exports and `kind: "yike-import"` for YiKe export folders (lower priority so originals win).
3. **Review duplicates**: Call `homeroll_list_duplicates` and, if the desktop shell is running, call `homeroll_trigger_app_action` with `{"action": "navigate_dedupe"}` so the user can inspect clusters visually.
4. **Isolate non-family clutter**: Filter suspicious items via `homeroll_list_assets` and update classifications with `homeroll_set_asset_category`.
5. **Generate Dry-Run archive plan**: Call `homeroll_preview_plan` targeting `google-photos`, `local`, or `s3-oss`, navigate the desktop UI with `navigate_plan`, and summarize counts before the user approves execution.
