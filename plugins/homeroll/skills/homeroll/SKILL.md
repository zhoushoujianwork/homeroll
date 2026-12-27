---
name: homeroll
description: Operate the HomeRoll family photo aggregation hub via its native MCP server (homeroll-core mcp). Use when scanning local drives, Aliyun OSS/S3 buckets, or YiKe exports, inspecting exact SHA-256 and perceptual dHash similar clusters, classifying family vs non-family screenshots, generating and safely applying Dry-Run archive plans, or driving the live HomeRoll desktop UI with DeskLoop App Actions.
metadata:
  version: "0.3.0"
---

# HomeRoll AI-Native Workflow

HomeRoll exposes a native JSON-RPC 2.0 MCP server (`homeroll-core mcp`) that automatically bridges to a running desktop daemon (`~/.homeroll/mcp/bridge.sock`) when open, and seamlessly falls back to headless SQLite access when the desktop app is closed.

## Available MCP Tools (12)

| Tool | Mode | Purpose |
| --- | --- | --- |
| `homeroll_get_summary` | Read-only | Inspect family ledger counts, sources, duplicate groups, and reclaimable bytes |
| `homeroll_list_connectors` | Read-only | Check supported storage connectors (`local`, `apple-photos`, `s3-oss`, `google-photos`, `yike-import`) |
| `homeroll_list_assets` | Read-only | Query deduplicated logical assets filtered by `media_type` or `category` |
| `homeroll_list_duplicates` | Read-only | Inspect exact SHA-256 cross-source duplicate clusters and the chosen canonical master replica |
| `homeroll_list_similar` | Read-only | Find visually similar photos across qualities (e.g. high-res original vs compressed YiKe copy) via 64-bit dHash |
| `homeroll_scan_local` | Read-only source scan | Index a local folder, external drive, or YiKe export directory into the SQLite ledger |
| `homeroll_scan_s3` | Read-only cloud scan | Index an Aliyun OSS / Tencent COS / S3-compatible bucket via SigV4 ListObjectsV2 |
| `homeroll_set_asset_category` | Ledger tag update | Classify an asset as `family`, `non_photo`, `screenshot`, or `unclassified` |
| `homeroll_preview_plan` | Non-destructive Dry-Run | Build a `SyncPlan` showing canonical copies, skipped duplicates, and quarantined non-photos |
| `homeroll_apply_plan` | Confirmed idempotent copy | Execute an approved Dry-Run archive plan (`confirm: true` required; source files remain strictly read-only) |
| `homeroll_get_ui_state` | Read-only | Inspect the live desktop shell's active tab, connected UI count, and latest plan ID |
| `homeroll_trigger_app_action` | DeskLoop UI control | Drive the live desktop UI (`navigate_overview`, `navigate_timeline`, `navigate_dedupe`, `navigate_plan`, `refresh_ledger`) |

## Standard Multi-Source Governance Procedure

1. **Inspect current state**: Call `homeroll_get_summary` and `homeroll_list_connectors`.
2. **Ingest sources (read-only)**: Call `homeroll_scan_local` (`local` / `yike-import`) and/or `homeroll_scan_s3` (Aliyun OSS / COS / S3).
3. **Review exact + visual duplicates**: Call `homeroll_list_duplicates` and `homeroll_list_similar`, and drive the desktop UI with `homeroll_trigger_app_action({"action": "navigate_dedupe"})`.
4. **Isolate non-family clutter**: Filter items via `homeroll_list_assets` and update classifications with `homeroll_set_asset_category`.
5. **Plan → Confirm → Apply**: Call `homeroll_preview_plan`, show copy/skip/quarantine counts to the user, and ONLY call `homeroll_apply_plan(plan_id, confirm=true)` after explicit user approval.
