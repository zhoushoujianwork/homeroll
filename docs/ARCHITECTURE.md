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

Cleanup has a separate confirmation. Verify the retained master on disk, then move approved redundant local files to reversible Trash. A deletion marker in a family index is distinct from deleting an object in storage.

## 4. Desktop and mobile lifetimes

The desktop session controls LAN reception, Bonjour and family archive work. Other Core jobs may outlive the desktop session. Pairing is initiated by the user on a trusted LAN. The [mobile protocol](MOBILE_PROTOCOL.md) separates the LAN data plane from loopback management.

With an explicit [shared invitation](FAMILY_CLOUD.md), a trusted phone can upload directly to the household bucket while the desktop is offline. Member and device directories record provenance. The provider sees one shared key, so these directories cannot enforce per-device access control. After the desktop resumes, it verifies approved uploads, archives them and publishes the family index. No separate gateway is required.
