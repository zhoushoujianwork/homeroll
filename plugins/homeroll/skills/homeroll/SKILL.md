---
name: homeroll
description: Operate the HomeRoll family photo aggregation hub via its native MCP server (homeroll-core mcp). Use when scanning local drives, Mac Apple Photos, Aliyun OSS/S3 buckets, Google Photos Takeout exports, or YiKe exports, inspecting exact SHA-256 and perceptual dHash similar clusters, reviewing recent local photos and ranking them by a scene description, classifying screenshots, generating and safely applying Dry-Run archive plans (local or Google Photos appendonly API), or driving the live HomeRoll desktop UI.
metadata:
  version: "0.9.0"
---

# HomeRoll AI-Native Workflow

HomeRoll exposes a native JSON-RPC 2.0 MCP server (`homeroll-core mcp`) that automatically bridges to a running desktop daemon (`~/.homeroll/mcp/bridge.sock`) when open, and seamlessly falls back to headless SQLite access when the desktop app is closed.

## Available MCP Tools (38)

| Tool | Mode | Purpose |
| --- | --- | --- |
| `homeroll_get_summary` | Read-only | Inspect family ledger counts, members, sources, duplicate groups, and reclaimable bytes |
| `homeroll_list_connectors` | Read-only | Check all 5 storage connectors (`local`, `apple-photos`, `s3-oss`, `google-photos`, `yike-import`) |
| `homeroll_list_members` | Read-only | List registered family members |
| `homeroll_add_member` | Family management | Register a new family member (e.g. Mom, Dad, Grandparents) |
| `homeroll_sync_snapshot` | BYOS file sync | Export or idempotently import a local JSON ledger snapshot |
| `homeroll_cloud_sync` | BYOS cloud sync | Push, pull, or bidirectionally sync family ledger snapshots with any S3-compatible bucket (Aliyun OSS, Tencent COS, Cloudflare R2, AWS S3) |
| `homeroll_list_assets` | Read-only | Query deduplicated logical assets filtered by `media_type` or `category` |
| `homeroll_search_assets` | Read-only | Full-library SQLite search across filenames, paths, App-Level tags, and OCR text (e.g. `证件`, `发票`), with `exclude_clutter` support |
| `homeroll_review_photos` | Read-only | Review up to 48 local photos in memory for tag conflicts, face counts and quality warnings. In Dev and Beta only, a query can match a scene description against a batch. |
| `homeroll_list_tags` | Read-only | List aggregated App-Level photo tags (`证件`, `票据账单`, `人像`, `美食`, `风景`, etc.) with counts and cover assets |
| `homeroll_set_asset_tags` | Tag update | Add or remove custom or AI-detected tags on an asset |
| `homeroll_list_duplicates` | Read-only | Inspect exact SHA-256 cross-source duplicate clusters and the canonical master replica |
| `homeroll_list_similar` | Read-only | Compare 64-bit dHash neighbors for review only. Keep every image, including possible compressed versions |
| `homeroll_list_bursts` | Read-only | Auto-group burst photo sequences (iPhone burstIdentifier, rapid shots, same-scene takes) into collapsible stacks with best-shot cover picks |
| `homeroll_scan_local` | Read-only scan | Index a local folder, external drive, or YiKe export directory into the SQLite ledger (with fast incremental skip on rescan) |
| `homeroll_discover_local` | Read-only discovery | Safely probe standard local photo folders (Pictures, Desktop, Downloads, mounted external drives, Takeout, YiKe exports, Apple Photos library) |
| `homeroll_rescan_sources` | Incremental scan | Fast incremental read-only rescan of one or all connected local/Takeout/YiKe sources, skipping unchanged files |
| `homeroll_scan_s3` | Read-only scan | Index an Aliyun OSS / Tencent COS / S3-compatible bucket via SigV4/OSS4 ListObjectsV2 (auto-uses matching OS Vault credentials when saved) |
| `homeroll_align_s3_archive` | Zero-download OSS align | Preview (`confirm: false`) or apply (`confirm: true`) zero-download Aliyun OSS / S3 cold-archive alignment via single-part ETag/MD5 & multipart name+size matching (safe for `Archive` / `ColdArchive` / `DeepColdArchive`, never triggers restore fees) |
| `homeroll_provision_aliyun_oss` | Cross-platform RAM & Vault | Pure-Go Aliyun RAM least-privilege sub-user provisioning (`readonly` or `backup_full` with explicit `Deny DeleteObject/DeleteBucket`, per-device isolation via `device_label`); auto-discovers `~/.aliyun/config.json`, writes AK/SK straight to OS Vault (macOS Keychain / Windows DPAPI / Linux Secret Service) or passphrase-encrypted `.homeroll-cred` bundle without exposing raw secrets |
| `homeroll_google_photos_status` | Read-only | Inspect Google Photos OAuth config, read-only vs write-enabled backup state, account email, indexed count, and uploaded count (never exposes tokens/secrets) |
| `homeroll_scan_takeout` | Read-only scan | Index an extracted Google Photos Takeout directory, recovering timestamps from sidecar JSON |
| `homeroll_scan_apple_photos` | Read-only scan | Index Mac Apple Photos metadata safely through the native Swift PhotoKit helper |
| `homeroll_set_asset_category` | Ledger tag update | Classify an asset as `family`, `non_photo`, `screenshot`, or `unclassified` |
| `homeroll_preview_cleanup` | Dry-Run cleanup | Preview exact local copies by default. Visual matches have no cleanup candidates. Review bursts and post-alignment separately |
| `homeroll_trash_duplicates` | Reversible Trash | Safely move approved redundant local copies to macOS Trash / `.HomeRoll-Trash` (requires `confirm: true`; rechecks local file hashes and identities before moving exact copies) |
| `homeroll_preview_plan` | Dry-Run | Build a `SyncPlan` showing canonical copies, compressed screenshots, skipped duplicates/bursts, and quarantined non-photos |
| `homeroll_list_storage_volumes` | Read-only | Detect mounted external disks with free/total capacity and suggested aligned archive paths |
| `homeroll_configure_archive_storage` | Storage config | Inspect or save persistent aligned archive storage target (external disk path, screenshot compression quality/max-edge, burst best-only policy) |
| `homeroll_apply_plan` | Confirmed copy | Execute an approved Dry-Run archive plan locally (`confirm: true`; sources remain read-only) |
| `homeroll_sync_google_photos` | Confirmed upload | Upload approved canonical family assets via official `photoslibrary.appendonly` API (`confirm: true`, idempotent) |
| `homeroll_get_ui_state` | Read-only | Inspect the live desktop shell's active tab, connected UI count, and latest plan ID |
| `homeroll_trigger_app_action` | DeskLoop UI control | Drive the live desktop UI (`navigate_overview`, `navigate_timeline`, `navigate_plan`, `refresh_ledger`). Use `navigate_dedupe` when the live action schema advertises it |
| `homeroll_capture_window` | DeskLoop Visual E2E | Capture a zero-permission in-process Retina PNG screenshot of the live HomeRoll window (supports `tab`, `width`, `height`, `include_image`) for multimodal UI inspection |
| `homeroll_get_update_state` | Read-only | Inspect installed version/build, release channel, updater phase, progress, and preferences |
| `homeroll_check_updates` | Read-only | Trigger a coalesced in-app update check against the configured release feed |
| `homeroll_configure_updater` | Updater config | Persist updater preferences and test metadata |
| `homeroll_download_update` | Verified staging | Download and verify an available update after confirmation |

## Local photo review

For AI Search Beta, check that the live `homeroll_review_photos` schema includes `query` before using it with `{"limit":12,"query":"海边的家庭合影"}` for a quick search of recent local photos without creating an index. To check an old tag, select up to 48 unique IDs from `homeroll_search_assets` and pass them as `asset_ids` with no query. Stop if the selection is empty. A missing selection defaults to the latest 12 local candidates.

Only report IDs from `matched_ids` as possible scene matches. If `search_state` is `no_match`, say the selected batch has no reliable matches. Never substitute the highest-ranked photo. The full review remains in `items` with `semantic_rank` for comparison. Treat quality warnings and tag conflicts as suggestions for human review. No photo, path, OCR text, identity or embedding is returned. Keep originals and saved tags unchanged unless the user approves a separate edit.

## Standard Multi-Source Governance Procedure

1. **Inspect current state**: Call `homeroll_get_summary` and `homeroll_list_connectors`.
2. **Ingest sources (read-only)**: Scan local/YiKe (`homeroll_scan_local`), OSS/S3 (`homeroll_scan_s3`), Google Takeout (`homeroll_scan_takeout`), and/or Mac Apple Photos (`homeroll_scan_apple_photos`).
3. **Review exact copies and visual matches**: Call `homeroll_list_duplicates` and `homeroll_list_similar`, then check the live app action schema. When it advertises `navigate_dedupe`, open **AI 助手 → 重复项目 (Beta)** with `homeroll_trigger_app_action({"action": "navigate_dedupe"})`.
   For exact cleanup, show the kept path and each candidate from the preview before seeking confirmation. A selected copy has no proven origin. Never submit visual matches for cleanup. A separately confirmed burst requires the preview’s `cluster_kind` and `cluster_id` on each frame.
4. **Isolate non-family clutter**: Filter via `homeroll_list_assets` and update with `homeroll_set_asset_category`.
5. **Plan → Confirm → Apply / Sync**: Generate a Dry-Run plan with `homeroll_preview_plan`, confirm counts with the user, and ONLY then execute `homeroll_apply_plan` or `homeroll_sync_google_photos` with `confirm=true`.
6. **Aliyun OSS Provisioning & Cold-Archive Alignment**:
   - Call `homeroll_provision_aliyun_oss` with `confirm: false` first to verify caller RAM privileges, review the exact least-privilege policy JSON (which always explicitly denies `oss:DeleteObject` / `oss:DeleteBucket`), and either apply with `confirm: true` (auto-saving AK/SK into OS Vault or exporting a passphrase-encrypted `.homeroll-cred` bundle for another Mac/Windows device) or hand the user the generated fallback CLI commands if the local profile lacks `AliyunRAMFullAccess`.
   - Call `homeroll_align_s3_archive` with `confirm: false` first to preview zero-download matches against `Archive` / `ColdArchive` / `DeepColdArchive` objects (reusing OS Vault credentials automatically when saved), then apply with `confirm: true` so future cloud/dual-backup plans skip already-archived assets.
