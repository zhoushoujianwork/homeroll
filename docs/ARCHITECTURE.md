# RollMori Architecture

## Boundaries and data flow

```mermaid
flowchart LR
    Desktop[Desktop UI] -->|loopback HTTP and SSE| Core[Go Core]
    CLI[CLI and MCP] --> Core
    Core -->|scan| P[Public source packages]
    P -->|read| Inputs[Folders, PhotoKit, Takeout, YiKe, S3]
    P -->|index| DB[(SQLite catalog)]
    Core -->|review and plan| DB
    Phone[Paired phone] -->|trusted LAN| Core
    Phone -->|explicit shared invitation and HTTPS| Inbox[Cloud inbox]
    Inbox -->|approved import| Core
    Core -->|confirmed writes| Archive[Local or cloud archive]
```

The desktop hosts native access and consent prompts. Go owns domain rules, jobs and the catalog. HTTP handlers, CLI commands and MCP tools share the [source API](SOURCE_PACKAGES.md). Embedders can use the same Go packages with their own catalog. Scans never initiate an account login, download selected Google media or grant cloud write access.

## 1. Core Domain Model (4-Layer Family Ledger)

RollMori models family media without moving or locking files into a proprietary database:

1. **Family & Member (`families`, `members`)**
   - Supports multi-member ownership and shared family timelines from day one.
2. **Source (`sources`)**
   - Any media origin or destination:
     - `local`: Local folder / external drive (read-only scan or structured archive target)
     - `apple-photos`: macOS Apple Photos via native Swift `PhotoKit` bridge
     - `s3-oss`: Aliyun OSS / Tencent COS / S3-compatible buckets
     - `google-photos`: Takeout folder scans or confirmed Google Picker downloads. [Archive uploads need separate authorization](PHOTO_ACCOUNTS.md)
     - `yike-import`: YiKe (一刻相册) read-only folder scan, including user-selected downloads from an isolated macOS WebKit session (temporary by default, optional dedicated persistent store on macOS 14+). Only the destination folder crosses the native bridge.
3. **Asset (`assets`)**
   - Logical photo/video entity:
     - `capture_time`, `date_source` (`exif` | `quicktime` | `filename` | `mtime` | `unknown`), `date_reliable`
     - `media_type` (`photo` | `raw` | `video` | `panorama360`)
     - `pair_group` / `pair_role` (Live Photo, RAW+JPG, Insta360 `.insv`/`.lrv` pairs)
     - `category` (`family` | `non_photo` | `screenshot` | `unclassified`)
     - `canonical_replica_id` (best-quality master selected across all sources)
4. **Replica (`replicas`)**
   - Physical instance of an asset on a specific `source`:
     - `uri`, `original_name`, `size_bytes`, `sha256`, `perceptual_hash`, `width`, `height`, `quality_score`, `status`

## 2. Deduplication and review

A verified SHA-256 of readable file bytes identifies exact copies. A PhotoKit identifier, a metadata placeholder or an object ETag alone cannot establish that two originals are interchangeable. Keep each source and device association when several uploads resolve to one asset.

Perceptual hashes and capture times suggest images for comparison. Resolution, format and metadata help rank available copies. A preferred image is a reversible choice. Similarity does not authorize cleanup.

## 3. Preview, approval and execution

Indexing changes the local catalog while leaving sources untouched. Review selected media and the download directory before a Picker import. Preview archive targets, confirm the plan and check the scope again at execution. An automatic archive may reuse approval only within its authorized scope. See [storage tiers](ARCHIVE_TIERS.md) and [object storage](OBJECT_STORAGE.md).

Because the ledger is SQLite + append-only operation logs, family members can sync metadata through any S3/OSS bucket or an always-on home Go Core node (Mac mini / NAS / Windows PC) without a mandatory SaaS server.

### Archive coverage v1

The optional `layout.workspace` in the desktop archive tiers API names the sole middle node in a three-level layout. It must be a managed local source with retention set to keep. On macOS a fresh profile can select an eligible external SSD source automatically. The tier response reports `workspace_auto` for this choice and `workspace_disabled` for a saved layout without a workspace. Selection stores a local preference only. It does not authorize a transfer, cloud access or cleanup. A disconnected pinned volume is never replaced by another candidate. Manual layout changes still require preview and confirmation. With this setting, POST `/api/archive/tiers/run/preview` accepts `stage` (input to indexed transit copy) and `finish` (workspace to local archive peers) in place of `copy`. Pass the saved revision and optionally the previous page's next_offset as offset. POST `/api/archive/tiers/run/apply` requires preview_id, confirm=true and nonempty unique zero-based selected_indices from that page for these two actions. Release excludes the workspace. Automatic archive and coverage repair remain independent.

The desktop-only workspace album uses `GET /api/archive/workspace?ready=false&offset=0`. It returns revision, workspace, pending_count, ready_count, up to 20 items (asset_id, replica_id, sha256, source, original_name, bytes) and optional next_offset. With no workspace configured the ID is empty. Album image requests use the workspace source ID alongside replica_id on GET `/api/media/file` to restrict previews to local working copies. An offline local archive uses recorded coverage for browsing only. POST to the same endpoint with revision, asset_id, sha256 and an explicit boolean ready to set or undo a local mark. The mark is scoped to the workspace and content, without changing originals. An archive batch with action `ready` follows the same preview and selection contract as `finish` and rechecks eligibility against these marks. Existing manual, automatic and cloud flows remain independent.

Batch marking serializes the existing workspace updates and stops on failure. For supported local video and panorama files, append `poster=1` to the workspace media request for an on-demand JPEG frame. This frame carries no verification status. The separate tier action `workspace_release` is restricted to marked, content-addressed workspace transit files with registered archive copies. Apply requires preview_id, confirm=true, nonempty selected_indices and confirm_downloads=true when cloud readback is required. Ordinary release still skips the workspace. Recovery uses existing cleanup batches.

Desktop-only GET /api/archive/coverage returns {"sources":[{"source_id":"…","name":"…","coverage":{"missing":{"count":0,"bytes":0},"cloud_only":{"count":0,"bytes":0},"local_only":{"count":0,"bytes":0},"both":{"count":0,"bytes":0}}}]}. Counts describe active local input replicas and recorded local and cloud destinations, never proof of recoverability. No cloud requests. Desktop POST /api/archive/preview adds optional repair_source_id and repair_group (missing, cloud_only or unregistered) together, no trial. The optional unregistered filter combines missing and cloud_only, excluding exact historical registrations for the same source, asset, path, size and SHA-256. Historical evidence does not establish availability, coverage or release eligibility. This filter and the three advice groups use the tier originals layout for full copies so subsequent tier runs can reuse them. Ordinary repairs and automatic archiving keep their full scope. Select only this source and group for local-only writes to saved local destination. POST /api/jobs/archive uses existing preview_id and confirm=true. No new SSE, MCP, deletion or remote mutation interface.

The existing paired sync_config optionally includes archive_coverage with the same four count and byte objects, strictly for this device’s active staged replicas. Omit if scope or stats unavailable. Older clients ignore the field. Missing data is unknown. Phones receive no other source paths or counts through this field. Refresh using the existing authenticated sync config request. Only the Mac can approve a repair.

Desktop-only GET /api/archive/advice returns missing, mobile, panorama, other, cloud_only, sequence and unavailable totals (count and bytes) and actions (source_id, group, count and bytes). The local input scope follows coverage. Missing counts distinct eligible assets across sources, with mobile, panorama and other mutually exclusive. Sequence frames and unavailable items do not enter actionable totals. Cloud-only counts describe recorded destinations. Advice never grants release permission.

POST /api/archive/preview also accepts advice_mobile, advice_panorama or advice_other as repair_group with repair_source_id. Each preview and confirmation re-evaluates the recommendation scope. The desktop must validate the echoed source, group and local target before enabling confirmation. No changes to SSE, MCP or LAN permissions.

Repair approvals bind the resolved destination and its nearest existing directory identity. Confirmation and execution after queueing both recheck that identity. If the directory changes, review the new destination before retrying. Repair previews echo repair_source_id and repair_group. The desktop must reject unscoped responses from older servers. Archive jobs expose archive_repair_source_id and archive_repair_group so retries never fall back to a full-library sync. Buckets describe records at configured destinations, or historical records of a kind when no destination of that kind is set. Counts are per replica. The write plan deduplicates assets and applies archive policy, so totals can differ.

### Live archive coverage
The existing bearer-authenticated GET /api/v1/mobile/events can send an SSE event named archive_coverage_changed with data {} when an archive_align job ends, including partial failure or cancellation. This invalidation contains no paths, IDs, counts or job metadata. A paired client coalesces notifications and re-reads its own manifest using the existing authenticated request. It must not initiate transfers, cleanup, remote reads or a gallery refresh for this event. Manual refresh and reconnect remain available. No new HTTP endpoint, MCP action or changes to the manifest schema.

Mobile input names in the desktop-only coverage response include the final eight uppercase characters of the assigned mobile device ID. The paired phone shows the same suffix in its archive view for visual matching. This is display text only. Authorization still uses the complete grant and repairs use the complete source ID. No additional wire fields.

### Restore review
Desktop-only POST /api/cleanup/restore/preview accepts {"log_id":"…"} and returns {"log":CleanupLog,"preview_id":"…","blocked":""}. A blocked preview has an empty preview_id and one of occupied, missing, changed, unsafe, archive_trashed, restored in blocked. Verify local content against the indexed digest before offering a restore. Never write during preview. POST /api/cleanup/restore requires {"log_id":"…","preview_id":"…","confirm":true} and returns the restored CleanupLog. Revalidate on apply, reject expired, replayed or changed previews with HTTP 409. Never overwrite the original path. Existing authenticated mobile cleanup_restored SSE is a refresh signal only with data {}. No new mobile command, MCP action or cloud operation.

A successful release of staged files also sends archive_coverage_changed with data {} to the selected phone, or to paired clients when releasing across devices. Restoration sends cleanup_restored with data {} so paired clients can refresh without receiving desktop filenames, paths or log IDs. Only the Mac authorizes the move. Restore previews expire after five minutes and can be used once.

### Restore one cleanup batch
Every new Trash execution has a Core-generated persistent batch_id shared by its successful moves. No inference from timestamps or filenames. Existing ungrouped logs retain individual recovery. Desktop-only GET /api/cleanup/batches returns {"batches":[{"batch_id":"…","created_at":"RFC3339","count":2,"bytes":321}]} for outstanding batches newest first, independent of the recent 60 individual logs. POST /api/cleanup/batches/preview {"batch_id":"…"} returns {"batch_id":"…","preview_id":"…","items":[{"log":CleanupLog,"blocked":""}]} for all outstanding members. Each log includes batch_id. Same blocked values as single restore. Only unblocked items are eligible. Empty preview_id if none. POST /api/cleanup/batches/restore {"batch_id":"…","preview_id":"…","confirm":true} returns {"batch_id":"…","restored_ids":["…"],"skipped":[{"log_id":"…","blocked":"occupied"}]}. Skipped includes all preblocked and newly blocked items, using changed for failed revalidation. No overwrites. Recheck each file and restore only eligible members of the immutable reviewed set. A preview is single-use and expires in five minutes. Partial successes remain restored. Emit cleanup_restored once on any success, mobile data {}. No new mobile or MCP actions.

Cleanup has a separate confirmation. Verify the retained master on disk, then move approved redundant local files to reversible Trash. A deletion marker in a family index is distinct from deleting an object in storage.

## 4. Desktop and mobile lifetimes

The desktop session controls LAN reception, Bonjour and family archive work. Other Core jobs may outlive the desktop session. Pairing is initiated by the user on a trusted LAN. The [mobile protocol](MOBILE_PROTOCOL.md) separates the LAN data plane from loopback management.

With an explicit [shared invitation](FAMILY_CLOUD.md), a trusted phone can upload directly to the household bucket while the desktop is offline. Member and device directories record provenance. The provider sees one shared key, so these directories cannot enforce per-device access control. After the desktop resumes, it verifies approved uploads, archives them and publishes the family index. No separate gateway is required.

## 5. Recognizing an existing local backup

Desktop loopback only. POST `/api/archive/existing/preview` with `{source_id,root,include_large}` checks the selected source's missing and cloud-only assets against a separate directory. Default to files up to 50,000,000 bytes. Return `{source_id,root,preview_id,checked,unmatched,deferred,skipped,items:[{asset_id,source_path,backup_path,bytes}]}`. Each asset appears once. Only independent files with complete matching SHA-256 on both sides qualify. No token if empty. The client can cancel preview. A five-minute single-use token is issued after the scan.
POST `/api/archive/existing/apply` with `{preview_id,confirm:true}` rechecks the approved set before atomic registration. Return `{registered,bytes}`. GET `/api/archive/existing?source_id=…` returns `{items:[{asset_id,source_path,backup_path,bytes,verified_at}]}` as historical evidence. Keep this separate from managed target records, cloud claims, automatic archive and release eligibility. No changes to mobile, SSE or MCP.

### Large-file background review

The desktop loopback endpoint `/api/archive/existing/task` runs a single large-only (>50,000,000 bytes) preview independently of the dialog. POST `{action:"start",source_id,root}` or `{action:"pause"|"resume"|"cancel",task_id}`. GET with `?source_id=…` returns idle for other sources. Commands and queries return `{state,task_id,source_id,root,total,matched,reused,read_bytes,preview?}`. States are idle, running, paused, completed and failed. Report physical bytes read from both files in this run. Only completed results contain a preview. In this mode deferred counts smaller files.

Pause preserves the current in-memory read. After a Core restart the selection is paused until explicit resume. Re-enumerate and validate both file identities and the source catalog before reusing any fully matched pairs. On a restored pause, restored=true indicates historical counts. Restart incomplete reads from the beginning. Resume also retries a failed scan after reconnecting a drive. Expired previews can be resumed to obtain a new review. Explicit cancellation clears checkpoints. Registration uses the same confirm and full two-sided validation as small-file previews. Checkpoints have no authority over archive coverage or cleanup. No phone, SSE or MCP protocol changes.
