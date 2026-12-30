# RollMori Architecture

## 1. Core Domain Model (4-Layer Family Ledger)

RollMori models family media without moving or locking files into a proprietary database:

1. **Family & Member (`families`, `members`)**
   - Supports multi-member ownership and shared family timelines from day one.
2. **Source (`sources`)**
   - Any media origin or destination:
     - `local`: Local folder / external drive (read-only scan or structured archive target)
     - `apple-photos`: macOS Apple Photos via native Swift `PhotoKit` bridge
     - `s3-oss`: Aliyun OSS / Tencent COS / S3-compatible buckets
     - `google-photos`: Official `photoslibrary.appendonly` + `appcreateddata` archive output, plus Google Takeout / Picker API alignment for legacy items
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

## 2. Deduplication & Quality Ranking

- **Stage 1 (Exact)**: Byte-identical files matched by SHA-256 across all sources.
- **Stage 2 (Perceptual / Cross-quality)**: Visually identical copies (e.g. YiKe compressed JPEG vs Mac/OSS HEIC original) clustered by perceptual hash + capture-time window.
- **Canonical Master Scoring**: Higher resolution + larger uncompressed format (RAW/HEIC/original JPEG) + complete EXIF/GPS metadata + source priority (`apple-photos` / `local` / `s3-oss` > `yike-import`).

## 3. Plan → Review → Apply Safety Contract

Every sync, archive, or cleanup run creates an immutable `sync_plans` record in SQLite with explicit actions (`copy`, `upload`, `skip_duplicate`, `quarantine_nonphoto`). No source file is ever overwritten or deleted without user confirmation.

## 4. BYOS Multi-Device Sync (M4+)

Because the ledger is SQLite + append-only operation logs, family members can sync metadata through any S3/OSS bucket or an always-on home Go Core node (Mac mini / NAS / Windows PC) without a mandatory SaaS server.
