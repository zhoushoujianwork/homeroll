# RollMori Mobile v1 LAN Pairing & Append-Only Ingest Protocol

> **Open-Source, Zero-DRM Specification**
>
> The RollMori Mobile v1 protocol is a fully open, MIT-licensed local-network protocol implemented in `homeroll-core`. There are **no proprietary lockouts, client attestations, or DRM checks**. Both the official **RollMori Mobile** companion apps (iOS / Android) and any third-party, community, or self-built clients (e.g., Shortcuts, CLI uploaders, NAS sync tools) are welcome to pair and ingest photos directly into a family's local RollMori ledger.

---

See [家庭共享设计与权限](FAMILY_CLOUD.md) for LAN and direct OSS behavior. An ordinary invitation grants LAN access only. A shared key remains usable until disabled at the storage provider, even after LAN pairing is revoked.

## 1. Design Principles & Security Architecture

1. **Zero-Server / Zero-Account Default**: Pairing and media backup happen directly over the family's local Wi-Fi / LAN between mobile devices and the desktop `homeroll-core` daemon. No central login server or developer cloud relay is required.
2. **Strict Listener Isolation**:
   - The desktop management API binds to loopback (`127.0.0.1:47891`).
   - The mobile ingest API runs on a **dedicated, isolated LAN HTTP listener** (default `0.0.0.0:47892`, configurable via `HOMEROLL_MOBILE_ADDR`) that mounts **only** `/api/v1/mobile/*`. Desktop admin endpoints (`/api/summary`, `/api/archive/*`, `/api/mobile/*`, etc.) are never exposed on the LAN listener.
   - The native desktop holds a loopback-only `POST /api/mobile/desktop-session` (empty body, application/json, no Origin). Its HTTP 200 stream emits a newline every three seconds. First attachment starts reception unless disabled. Last disconnect stops Bonjour, pending invitations, reception and the approved family archive worker. A surviving Core alone cannot reopen the LAN port. This preserves the user's reception switch and paired devices.
3. **Anti-Leak Single-Use X25519 Pairing**:
   - Pairing QR codes use the private scheme `homeroll-pair://v1/lan?d=...` (never `https://`).
   - Each pairing session has a **600-second (10-minute) TTL** and is **single-use** — the session is invalidated immediately upon the first `POST /api/v1/mobile/pairing/complete` attempt, blocking replay attacks.
   - The QR code contains no permanent bearer token. The pairing response delivers the token inside the encrypted grant described below.
   - **Transport after pairing** uses HTTP on the LAN listener. Subsequent requests send the bearer in the Authorization header. Anyone able to observe this traffic may see the token and media. Use a trusted private network, never forward port 47892 to the internet, and redact headers from logs. Use the [HTTPS object storage flow](FAMILY_CLOUD.md) for remote backups.
   - Desktop SQLite stores `SHA-256(bearer_token)` in `mobile_devices.token_hash`. Clients must keep the raw token in secure device storage.
4. **Append-Only, Read-Only Source Guarantee**:
   - Mobile clients read from their photo library without mutating or deleting originals.
   - Desktop ingest streams uploads directly to `<inbox>/.tmp/`, verifies exact SHA-256 integrity, skips family-wide duplicates, and atomically moves new files into `<inbox>/<safe_device_name>/<YYYY-MM>/<collision_safe_name>`. The default inbox is `~/Pictures/RollMori Mobile Inbox`. Upgrades reuse an existing `~/Pictures/HomeRoll Mobile Inbox` directory. The `HOMEROLL_MOBILE_INBOX` override always takes precedence.

---

## 2. Cryptographic Pairing Contract (Frozen v1)

### 2.1 QR Code URI Format

```text
homeroll-pair://v1/lan?d=<base64url-no-pad(JSON)>
```

Decoded JSON payload (`PairingQRPayload`):

```json
{
  "host": "192.168.1.42",
  "port": 47892,
  "session_id": "ps_0123456789abcdef01234567",
  "desktop_pubkey": "<base64url-no-pad(32-byte raw X25519 public key)>",
  "nonce": "<base64url-no-pad(16-byte random salt)>",
  "expires_at": 1798383404
}
```

- All binary fields use RFC 4648 **base64url without `=` padding** (`RawURLEncoding`).
- `expires_at` is Unix timestamp in seconds (`int64`).
- QR code rendering uses ISO/IEC 18004 Byte mode at Error Correction Level **M** with a 4-module quiet zone.

### 2.2 Key Derivation & AES-256-GCM Encryption

1. The mobile client generates a fresh ephemeral X25519 key pair `(mobilePriv, mobilePub)` and sends `mobile_pubkey = base64url_nopad(mobilePub)` to `POST /api/v1/mobile/pairing/complete`.
2. Both sides derive the exact same 32-byte AES-256 key:
   - `shared = X25519(myPriv, peerPub)` (32 bytes)
   - `salt = base64url_decode(nonce)` (16 bytes)
   - `info = UTF8("homeroll-pair-v1:" + session_id)`
   - `key = HKDF-SHA256(ikm = shared, salt = salt, info = info, length = 32)`
3. The desktop encrypts the UTF-8 JSON bytes of `PairingGrant`:
   - `iv` = 12 cryptographically random bytes
   - `aad = UTF8("homeroll-pair-v1:" + session_id)`
   - `sealed = AES-256-GCM.Seal(key = key, iv = iv, plaintext = grantJSON, aad = aad)` (`ciphertext || 16-byte tag`)
4. The desktop returns:

```json
{
  "session_id": "ps_0123456789abcdef01234567",
  "iv": "<base64url-no-pad(12-byte IV)>",
  "ciphertext": "<base64url-no-pad(ct || tag16)>"
}
```

5. The mobile client decrypts `ciphertext` using `(key, iv, aad)` and parses the `PairingGrant` JSON:

```json
{
  "device_id": "mob_a1b2c3d4e5f67890",
  "device_name": "Alex's iPhone 16 Pro",
  "bearer_token": "hr_mob_...",
  "family_id": "fam_default",
  "family_name": "我的家庭",
  "desktop_name": "Mac-mini",
  "host": "192.168.1.42",
  "port": 47892,
  "protocol_version": 1,
  "paired_at": "2026-12-27T15:00:00Z",
  "sync_config": {
    "archive_mode": "both",
    "archive_configured": true,
    "archive_target_label": "/Volumes/FamilySSD/RollMori + s3://family-archive/photos",
    "screenshot_mode": "compress",
    "burst_mode": "best_only",
    "inbox_dir": "/example/Pictures/RollMori Mobile Inbox",
    "cloud_configured": true,
    "cloud_endpoint": "https://oss-cn-hangzhou.aliyuncs.com",
    "cloud_region": "oss-cn-hangzhou",
    "cloud_bucket": "family-archive",
    "cloud_prefix": "photos"
  }
}
```

`sync_config` is an optional non-secret mirror of the desktop's archive settings (`db.GetArchiveConfig()` + mobile `inbox_dir`) so scanning the pairing QR code immediately populates target visibility on mobile. **It NEVER contains any S3/OSS `AccessKeyID` or `SecretAccessKey`.**

Clients MUST persist `bearer_token` in OS-protected secure storage (iOS Keychain / Android EncryptedSharedPreferences).

---

## 3. Isolated LAN Mobile Endpoints (`0.0.0.0:47892`)

All authenticated requests pass:

```http
Authorization: Bearer <bearer_token>
```

Revoked or unknown tokens receive `401 Unauthorized`.

### 3.1 `GET /api/v1/mobile/ping`

Health & optional authentication probe.

**Response (`200 OK`)**:

```json
{
  "service": "homeroll-mobile-ingest",
  "protocol_version": 1,
  "status": "ok",
  "authenticated": true,
  "device_name": "Alex's iPhone 16 Pro"
}
```

### 3.2 `POST /api/v1/mobile/pairing/complete`

Consumes a single-use pairing session and returns the encrypted `PairingGrant`.

**Request Body**:

```json
{
  "session_id": "ps_0123456789abcdef01234567",
  "mobile_pubkey": "<base64url-no-pad(32-byte X25519 pubkey)>",
  "device_name": "Alex's iPhone 16 Pro",
  "platform": "ios",
  "app_version": "0.1.0"
}
```

**Responses**:
- `200 OK`: `{"session_id", "iv", "ciphertext"}`
- `400 Bad Request`: missing fields or invalid 32-byte X25519 public key
- `410 Gone`: unknown, expired, or already-used pairing session

### 3.3 `GET /api/v1/mobile/manifest` *(Authenticated)*

Returns the set of active SHA-256 digests already indexed across the entire family ledger so mobile clients can skip already-backed-up media before transmitting bytes.

**Response (`200 OK`)**:

```json
{
  "protocol_version": 1,
  "family_id": "fam_default",
  "family_name": "我的家庭",
  "desktop_name": "Mac-mini",
  "device_id": "mob_a1b2c3d4e5f67890",
  "device_name": "Alex's iPhone 16 Pro",
  "asset_count": 1240,
  "device_uploaded_count": 85,
  "sha256_hashes": ["0123...abcd"],
  "generated_at": "2026-12-27T15:05:00Z",
  "sync_config": {
    "archive_mode": "local",
    "archive_configured": true,
    "archive_target_label": "/Volumes/FamilySSD/RollMori",
    "screenshot_mode": "compress",
    "burst_mode": "best_only",
    "inbox_dir": "/example/Pictures/RollMori Mobile Inbox",
    "cloud_configured": false
  }
}
```

`sync_config` carries the same non-secret `MobileSyncConfig` schema as `PairingGrant.sync_config`, allowing paired mobile apps to stay in sync whenever the desktop user updates archive mode, screenshot/burst rules, or cloud routing metadata (still never exposing any cloud secret keys).

### 3.4 `POST /api/v1/mobile/ingest` *(Authenticated)*

When the inbox volume would fall below its free-space reserve, the receiver
rejects the upload before staging its body with HTTP 507
`{"error":"桌面暂存盘空间不足，已暂停局域网备份。"}`. Clients should pause
LAN backup. This response is not a network failure or permission to use WAN.

Streams a single raw media file (photo, RAW, Live Photo still/video companion, or video; max 4 GiB per file) directly to disk while computing SHA-256 with bounded memory.

**Request Headers**:
- `Authorization: Bearer <bearer_token>` *(required)*
- `X-HomeRoll-Filename`: Percent-encoded filename (e.g. `IMG_1234.HEIC` or URL-encoded UTF-8). Directory components are stripped and sanitized. *(recommended)*
- `X-HomeRoll-SHA256`: 64-character lowercase hex SHA-256 digest of the raw request body. *(required)*
- `X-HomeRoll-Capture-Time`: RFC 3339 capture timestamp (optional; embedded EXIF/QuickTime takes precedence when present).
- `X-HomeRoll-Pair-Group`: Optional shared pair identifier (e.g. Live Photo `assetIdentifier` or RAW+JPEG stem).
- `X-HomeRoll-Pair-Role`: Optional role within the pair (e.g. `still_image`, `motion_companion`, `raw_master`).

**Request Body**: Raw binary file stream (`application/octet-stream` or media MIME type).

**Responses**:
- `201 Created` (new asset ingested, moved into `<inbox>/<safe_device_name>/<YYYY-MM>/<collision_safe_name>`, registered in SQLite ledger, and broadcast via desktop SSE):
  ```json
  {
    "status": "ingested",
    "sha256": "...",
    "size_bytes": 4194304,
    "asset_id": "ast_...",
    "replica_id": "rep_...",
    "stored_name": "IMG_1234.HEIC",
    "stored_path": "/example/Pictures/RollMori Mobile Inbox/Alex's iPhone 16 Pro/2026-12/IMG_1234.HEIC",
    "pair_group": "live_1234"
  }
  ```
- `200 OK` (exact SHA-256 already exists in family ledger; temp file deleted):
  ```json
  {
    "status": "duplicate_skipped",
    "sha256": "...",
    "size_bytes": 4194304,
    "asset_id": "ast_...",
    "stored_name": "",
    "pair_group": "live_1234"
  }
  ```
- `400 Bad Request`: invalid/missing `X-HomeRoll-SHA256`, empty body, or computed SHA-256 mismatch (temp file immediately deleted)
- `401 Unauthorized`: invalid or revoked bearer token
- `413 Request Entity Too Large`: file exceeds 4 GiB safety cap

---

## 4. Loopback Desktop Management Endpoints (`127.0.0.1:47891`)

These routes are mounted **only** on the loopback desktop HTTP server and guarded against untrusted browser origins:

- `GET /api/mobile/status`: Returns listener status (`running`, `host`, `port`, `listen_addr`, `inbox_dir`, `protocol_version`, `total_ingested`) and all paired `devices` (optional `member_id`, never exposing `token_hash`).
- `POST /api/mobile/pairing/start`: Ensures the isolated LAN listener is running, creates a 600-second single-use X25519 session, and returns `{"session_id","uri","qr_svg","host","port","expires_at","ttl_seconds":600}`.
  - An empty body or `{}` requests generic pairing. Family Space sends `{"member_id":"<id>"}` after a successful member creation or an explicit invitation. The ID must belong to the local family. The response echoes `member_id` for this request. Clients must check it before displaying the invitation. An explicitly disabled listener returns HTTP 409 until the user enables reception.
  - Core binds the ID to the temporary session. The QR payload and LAN completion schema stay unchanged. The phone cannot select the member. On success the registered device and its source belong to that member. Viewer devices can read family photos but receive HTTP 403 on ingest, photo triage and cloud credential requests.
  - Query `GET /api/mobile/status?pairing_session_id=<session_id>` for the matching `paired_device_name`. A failed or expired invitation does not undo member creation. Request a fresh code for each phone.
- `POST /api/mobile/devices/revoke`: Body `{"device_id":"mob_..."}` immediately revokes the device token and returns `{"ok":true,"device_id":"mob_..."}`.

---

## 5. Configuration Environment Variables

| Variable | Default | Purpose |
| :--- | :--- | :--- |
| `HOMEROLL_MOBILE_ADDR` | `0.0.0.0:47892` | Isolated LAN listener bind address (set to `off` / `disabled` to disable). |
| `HOMEROLL_MOBILE_HOST` | Auto-detected LAN IPv4 | Optional explicit IP/hostname advertised in pairing QR payloads (useful for Docker/NAS setups). |
| `HOMEROLL_MOBILE_INBOX` | `~/Pictures/RollMori Mobile Inbox` | Root directory where mobile uploads are stored by `<device>/<YYYY-MM>/`. |
| `HOMEROLL_MOBILE_DISABLE_LAN` | `0` | Set to `1` to prevent `homeroll-core serve` from auto-starting the isolated `:47892` LAN listener. |
| `HOMEROLL_DISABLE_BONJOUR` | `0` | Set to `1` to disable `_homeroll._tcp` mDNS/Bonjour advertisement. |

---

## 6. v1.1 Additive Extensions (LAN Bonjour Discovery, Device Provenance & Family Photo Browsing)

All extensions below are strictly backward-compatible with v1 clients:

1. **Bonjour / mDNS LAN Discovery (`_homeroll._tcp`)**:
   - The attached desktop starts the isolated `:47892` LAN listener and advertises `_homeroll._tcp` (`ver=1`, `family_id`, `family_name`, `desktop`, `port`).
   - Paired clients automatically recover if the desktop's DHCP IP changes.
   - Unpaired clients can initiate QR-free pairing via `POST /api/v1/mobile/discovery/request` + `GET /api/v1/mobile/discovery/status?request_id=...`; both sides independently derive a 6-digit SAS code (`SHA-256(shared_secret || "homeroll-sas-v1:" + request_id)` mod `1_000_000`, formatted `NNN-NNN`), and the desktop user approves via loopback `POST /api/mobile/discovery/approve` (or rejects via `/reject`).
2. **Device Model & Ownership Provenance**:
   - Clients report `device_name`, `device_model`, `device_model_id`, and `os_version` during pairing and via optional `X-HomeRoll-Device-Name`, `X-HomeRoll-Device-Model`, `X-HomeRoll-Device-Model-ID`, `X-HomeRoll-OS-Version` headers on `/api/v1/mobile/manifest` and `/api/v1/mobile/ingest`.
   - Ingested photos are registered under a device-linked source (`手机直传 · <device_name> (<device_model>)`) with provenance metadata stored in `sources.config_json` so every synced/archived photo retains clear device attribution.
3. **Bearer-Authenticated Family Photo/Video Browsing, Similar Clusters & Reversible Triage (`:47892`)**:
   - `GET /api/v1/mobile/photos?limit=60&offset=0&q=&media_type=photo|video&filter=all|favorite|discard` — paginated family photo/video list with `thumb_url`, `file_url`, `video_url` (for video assets), `favorite`, `discarded`, `tags`, metadata, and `source_name`.
   - `GET /api/v1/mobile/thumb/{asset_id}` — lightweight JPEG thumbnail.
   - `GET /api/v1/mobile/photo/{asset_id}` — full-resolution display preview.
   - `GET /api/v1/mobile/video/{asset_id}` — HTTP Range-capable video stream for native mobile playback.
   - `GET /api/v1/mobile/similar?max_distance=8&limit=40&offset=0` — visual perceptual-hash similar clusters (`cluster_id`, `reclaimable_bytes`, `members` with `hamming_distance` & `relation`).
   - `POST /api/v1/mobile/photos/{asset_id}/triage` — body `{"action":"favorite"|"unfavorite"|"discard"|"restore"}` updates Desktop-aligned ledger tags (`收藏` / `待清理`), category (`family` / `non_photo`), and `handled_by` device attribution without mutating source files.
   - `GET /api/v1/mobile/events` — bearer-authenticated Server-Sent Events stream pushing live ledger mutations (`asset_tagged`, `asset_categorized`, `mobile_photo_triaged`, `cleanup_executed`, `cleanup_restored`, `mobile_ingested`, `scan_completed`) so mobile clients stay in real-time sync with Desktop.

---

## 7. v1.2 Additive Extensions (Staged Mobile Inbox -> Unified Archive -> Safe Reversible Staging Release)

All v1.2 extensions are strictly additive (`omitempty`) and 100% backward-compatible with v1 and v1.1 clients:

1. **Two-Stage Mobile Storage Pipeline (`staged_inbox_then_archive`)**:
   - **Stage 1 (Per-Device Mobile Inbox Staging)**: Paired devices register their local mobile source (`手机直传 · <device_name>`) immediately at pairing completion (`POST /api/v1/mobile/pairing/complete` and `POST /api/mobile/discovery/approve`) and stream incoming media into `<inbox>/<safe_device_name>/<YYYY-MM>/`.
   - **Stage 2 (Unified Family Archive Aggregation)**: Newly ingested mobile photos immediately wake an enabled background auto-archive worker (instead of waiting for the 5-minute idle timer), deduplicating and writing verified copies into the configured unified family archive directory.
   - **Stage 3 (Post-Archive Reversible Staging Release & Zero-Reupload Continuity)**:
     - Once a staged inbox file is verified on disk inside the unified local archive, desktop users can preview and release the redundant staging copy to reversible OS Trash / `.HomeRoll-Trash` (never permanent `os.Remove`, fully undoable via `cleanup_logs`).
     - `GET /api/v1/mobile/manifest` and `POST /api/v1/mobile/ingest` deduplication union active replicas with `archived_records.primary_sha256`, so phones **never re-upload** photos after their inbox staging copy is released.
     - `/api/v1/mobile/thumb/{asset_id}`, `/api/v1/mobile/photo/{asset_id}`, and `/api/v1/mobile/video/{asset_id}` fall back transparently to verified local `archived_records` files when the inbox staging replica has been released.

2. **Additive `MobileSyncConfig` Fields (`PairingGrant.sync_config` & `GET /api/v1/mobile/manifest`)**:

```json
{
  "storage_pipeline": "staged_inbox_then_archive",
  "inbox_device_subdir": "Alex's iPhone 16 Pro",
  "auto_archive_enabled": true,
  "auto_archive_state": "idle",
  "inbox_staging_count": 12,
  "inbox_staging_bytes": 48234496,
  "inbox_releasable_count": 10,
  "inbox_releasable_bytes": 41943040
}
```

3. **Loopback-Only Desktop Staging Release Endpoints (`127.0.0.1:47891`, NEVER mounted on `:47892`)**:
   - `GET /api/mobile/status` additionally reports `storage_pipeline`, `archive_configured`, `archive_target_label`, `auto_archive_enabled`, `auto_archive_state`, `inbox_staging_count`, `inbox_staging_bytes`, `inbox_releasable_count`, and `inbox_releasable_bytes`.
   - `POST /api/mobile/inbox/release/preview`: Loopback + trusted-origin JSON endpoint accepting optional `{"device_id":"mob_..."}` (or empty body) and returning a strictly read-only Dry-Run `CleanupPlan` (`scope: "mobile_inbox"`). Unarchived files or files whose local archive volume is offline/missing are always marked `skip_unverified`.
   - `POST /api/mobile/inbox/release/apply`: Loopback + trusted-origin JSON endpoint requiring `{"confirm":true,"device_id":"..."}` (`400 Bad Request` if `confirm != true`). Builds a fresh verified release plan, moves only verified archived staging files to reversible OS Trash / `.HomeRoll-Trash` via `ExecuteTrashCleanup`, emits `mobile_inbox_released` SSE when `trashed_count > 0`, and returns `CleanupResult`.

### Paired cloud alignment (v1 additive)

For archive mode `both` or `local`, GET `/api/v1/mobile/manifest` adds
`local_sha256_hashes` (array of lowercase SHA-256 strings, including an explicit
empty array). This is the indexed coverage of active local files and local
archive records only. The iOS LAN planner uses this list instead of the family
hashes and ignores cloud ETag hints when the field is present. LAN ingest checks
the same local coverage before returning `duplicate_skipped`. A missing field
retains legacy behavior, including for cloud-only mode. The original family
count and `sha256_hashes` retain their meaning. Public uploads still consult
the selected bucket's mobile manifest independently. No cross-target transfer
or delete is implied by either manifest.

Legacy behavior and cloud-only mode:

After QR pairing, authenticated GET `/api/v1/mobile/manifest` may include
`cloud_md5_sizes` (array of lowercase single-part ETag MD5 + ":" + decimal byte count,
e.g. `"d41d8cd98f00b204e9800998ecf8427e:123"`) for media in the selected
S3/OSS prefix in both or s3-oss mode. The desktop reads the active cloud index from the last scan.
Omission or index lookup failure falls back to the existing SHA-256 flow. A match
skips LAN transfer for that pass only, never proves local backup or authorizes
deletion. Multipart ETags and filename matches do not qualify. No QR, grant,
object layout, credentials, SSE or MCP changes.

### Scoped deletion marks (additive v1)

Authenticated GET `/api/v1/mobile/manifest` returns `deletion_marks`, a full
snapshot of `{"local":[...],"cloud":[...]}` containing lowercase file SHA-256
values only. An empty array clears the corresponding prior set. An omitted
snapshot on an older server must not clear cached decisions. Cache by paired
device and cloud destination (endpoint, bucket, prefix), never across families.
Local marks suppress LAN ingest and cloud marks suppress public uploads to the
matching desktop destination. These sets do not count as backed-up files.
A late POST `/api/v1/mobile/ingest` for a locally marked digest returns HTTP
409 with `{"error":"deletion_marked"}` and creates no replica. No mark
authorizes deletion of phone originals, cloud objects or archive files.
Refresh after `cleanup_scope_changed` and `cleanup_restored` ledger mutations
on the existing event stream. No QR or credential format changes.

### OSS handoff v1

LAN pairing and manifest now include cloud_prefix even for the empty root.
An absent legacy prefix preserves the current phone setting. Only a phone with explicitly enabled
public sync and its own Keychain credentials can use this route. Keep Wi-Fi
and backup date restrictions. Manifest refresh never transfers desktop credentials. Only a separate, explicitly approved credential exchange can deliver them. On LAN
return refresh the LAN manifest independently, including local coverage.

All keys below are relative to the configured bucket and normalized prefix.
F is lowercase SHA-256 hex of the exact UTF-8 family_id. H is lowercase
64-character SHA-256 of original bytes. Skip family exchange when unpaired.

* Desktop alone publishes `.homeroll/sync-v1/F/desktop.json` during authorized
  cloud archive (never during preview, read-only scan or LAN manifest GET).
  JSON fields: `{"version":1,"family":"F","updated_at":"2026-12-28T12:00:00Z","cloud_deleted":[],"objects":{"H":{"key":"prefix/path/photo.jpg","size":123}}}`.
  UTC RFC3339, complete cloud deletion snapshot for this target, only
  target-matched cloud objects. Empty deletions mean restored. Ignore snapshots
  older than the last LAN marks for this destination. Never delete originals.
* After successful background PUT, paired phones PUT a separate receipt at
  `.homeroll/sync-v1/F/receipts/H.json` with
  `{"version":1,"family":"F","sha256":"H","key":"prefix/mobile-inbox/path/photo.jpg","size":123}`.
  One hash per key avoids lost updates across phones. The normal desktop
  S3 scan discovers originals, never treating JSON receipts as media.
  Paired clients no longer rewrite the shared legacy mobile-manifest.json.
* Treat object references as hints only. Check family, version, prefix boundary,
  size and live HEAD before skipping. Missing index or receipt (404) is not
  coverage. Other read failures must surface, never silently clear marks.
  Legacy unpaired sync remains independent. Resume at file boundaries, not
  multipart offsets. Offline changes converge on the next successful exchange.

Use one private prefix per family and one publishing desktop per prefix.
The built-in family ID can be identical on different installations. Its hash
is a namespace, not an access control. Grant phones read access to the index
and HEAD access to originals, with writes limited to mobile-inbox and receipts.
Desktop snapshots are published only with an active pairing after successful
cloud archive. Until then a phone retains the last known deletion marks.
A restore or deletion made while away can therefore lag until the next
publication or LAN manifest refresh. Old mobile-only hashes without object
references cannot establish current coverage and may require a fresh upload.

### Paired LAN cloud credential import

Only an already paired phone may POST /api/v1/mobile/credentials/request
with bearer authentication and the existing discovery request body. Reuse
discovery handshake, two-minute expiry, SAS and GET /api/v1/mobile/discovery/status.
Bind the request to the authenticated device server-side. Pending discovery
views add purpose "cloud_credentials" and cloud_target (nonsecret bucket/prefix)
for these requests only. Reject through the existing discovery rejection route.
Loopback POST /api/mobile/discovery/approve for this purpose requires
{"request_id":"...","confirm_credentials":true,"sas_code":"123-456"}.
Require the desktop user to enter the matching phone code after previewing
the receiving device and target. Check device revocation and target again.
Ordinary pairing must never include credentials or approve this purpose.

Only inside the encrypted discovery grant, include existing device_id and
family_id and cloud_credentials {endpoint,bucket,region,prefix,path_style,
access_key_id,secret_access_key}. No new pairing or bearer token. Phone checks
the IDs against its still-active grant and the destination against the paired
desktop config before storing only in Keychain. Never expose credentials in QR,
manifest, plain HTTP, UI, logs or defaults. Do not auto-enable public or
cellular uploads. Import is one-time. Revoking pairing cannot revoke an
exported key, rotate it with the provider if needed.

### Legacy cold gallery previews
Within the authorized prefix, a legacy object's preview is a Standard JPEG at
`homeroll-thumbs/by-key-v1/<hash>.jpg`. Hash = lowercase SHA-256 hex of the
exact UTF-8 object key (including configured prefix, excluding bucket and
leading slash) followed by a single LF then the ASCII decimal object size
in bytes, LF, and the lowercase single-part MD5 ETag without quotes.
Only valid single-part ETags may use this lookup. Browsing never restores or changes originals. One desktop action authorizes
both local generation and publication to the selected destination. POST
`/api/s3/mobile-previews/preview` with `{"publish_when_ready":true,"target":"bucket/prefix"}`
(or just the bucket name for a root prefix) uses verified local copies only.
The empty request remains a dry run. Restoring, downloading and publishing
a cloud-only original's preview require separate approvals.
Phone lists available warm previews and uses them in read-only mode.

对象键、存储等级及历史照片预览发布流程见 [对象存储目录规范](OBJECT_STORAGE.md)。

### Live Photo gallery projection

Desktop GET /api/assets and /api/assets/groups opt in with `collapse_live=1`. LAN mobile photo lists group by default. A unique same-family `primary` photo and `live_video` companion with the same explicit Live Photo group appear once before pagination. Desktop photo rows include `live_video_id` (companion asset ID). Mobile photo rows keep their still ID, `pair_role=primary`, and receive `video_url=/api/v1/mobile/video/{companionID}` for authenticated playback. An absent URL means no playable companion. Never pair by filename alone. Preserve independent hashes, resources, archive and backup accounting.

For local Mac exports, only a matching Apple MakerNote key 17 UUID and QuickTime content identifier can establish a pair. The native helper reads metadata from active local candidates only. The gallery projects verified photos as primary entries with a synthetic group, leaving original ledger roles and file resources unchanged.

### LAN re-invitation (v1, optional)

On explicit confirmation of a QR or pasted invitation, POST `/api/v1/mobile/pairing/complete` may include `previous_proof`, lowercase hex HMAC-SHA256 with key SHA256(previous bearer UTF-8) as 32 raw bytes. The message is UTF-8 of `homeroll-reinvite-v1\n<session_id>\n<mobile_pubkey>` using LF separators, unpadded base64url public key and no trailing newline. No previous ID, bearer or hardware identifier is sent. The one-use session and fresh mobile public key bind the proof to this exchange.

Only an active credential in the same family for the same member can renew its device ID, source and counters with a fresh bearer. An unassigned legacy grant may become the default owner's grant. A generic invitation retains the proven member and permissions. Different explicit members, unmatched or absent proofs and revoked credentials use normal independent enrollment under the invitation. Never merge by name or model. The encrypted response, URI, SSE and MCP schemas are unchanged.

### Desktop family access (LAN)

Desktop builds ignore external gateway settings. An ordinary member invitation returns member_id and a LAN bearer without family_access or storage credentials. The desktop uses its saved credentials to archive verified local inbox replicas for active, write-enabled member devices after preview and confirmation. Only explicitly shared device prefixes can be scanned after a matching archive preview. Moving between LAN and gateway policies requires a new preview.

### Legacy family access v1 (separate gateway protocol, inactive in desktop builds)
POST /api/v1/mobile/pairing/complete accepts optional family_access_v1=true. Encrypted grant adds member_id and optional family_access {url,token,member_id,device_id,can_upload} (URL is HTTPS origin, opaque bearer, stable IDs). Reuse sync_config for destination. Never share storage secrets. Gateway missing: LAN only. No change to URI/SSE/MCP.
Gateway POST /v1/grant with Authorization: Bearer <admin> and JSON {family_id,member_id,device_id,can_upload,bucket,prefix,endpoint,region,path_style,token_hash} stores SHA256 lowercase hex of fresh random phone token for one device (replace old); POST /v1/revoke {device_id} idempotent. Both respond 204. One configured family/destination per gateway.
Gateway Authorization: Bearer <phone token> with GET/HEAD/PUT /v1/object?key=<percent encoded full key including prefix>, GET /v1/list?list-type=2&prefix=...&max-keys=...&continuation-token=... (XML ListObjectsV2). GET/HEAD managed homeroll-archive/, homeroll-thumbs/, own mobile-inbox/{member_id}/{device_id}/, .homeroll/sync-v1/{sha256(family_id)}/desktop.json and own receipts at .homeroll/sync-v1/{sha256(family_id)}/receipts/{member_id}/{device_id}/{sha256}.json. List only those three media directories, never root. PUT only own receipts and own inbox YYYY/MM/{64 lowercase sha256}_{safe filename}, create-only, require X-Content-SHA256 lowercase hex matching body, repeated identical content accepted 200, conflict 409. No shared mobile manifest writes. Viewer reads only. No redirects. Reject other methods/paths. Admin and gateway provisioning are desktop/operator only.
LAN GET /api/v1/mobile/photos adds optional member_id or device_id filters (member_id=me resolves current member) and top-level origins:[{member_id,member_name,device_id,device_name}] choices, each item includes origins of same shape. POST /api/v1/mobile/origins {hashes:[sha256,...]} authenticated writer only (max 500), records provenance of already-known assets for this device without creating replicas; 200 {recorded:number}. No change to original ownership.

Desktop loopback only: GET /api/mobile/family-inbox returns {ready,enabled,running,failed,pending_revocations}. POST same route {action:"preview"} returns {preview_id,devices,shared_devices,count,bytes,target,local}, no downloads or writes. POST {action:"enable",preview_id,confirm:true} authorizes periodic verified import and configured archive writes for the previewed devices only. POST {action:"disable",confirm:true} stops the policy. Re-preview after membership or destination changes. No SSE or MCP changes.

An approved family archive may add an optional top-level `origins` map to desktop.json, keyed by full lowercase SHA-256. Values use the LAN origins array shape. Only verified archive objects have entries. Consumers match full keys and byte size, never filenames. Older snapshots without the map remain readable.

### Direct family OSS v1
Desktop loopback POST /api/mobile/pairing/start accepts {"member_id":"...","share_cloud":true} on explicit shared invitations only, echoes share_cloud:true. Default invitations remain LAN-only. Reissuing a targeted invitation invalidates older shared invitations for that member. POST /api/v1/mobile/pairing/complete advertises shared_cloud_v1:true and shared_cloud_proof (lowercase hex HMAC-SHA256 keyed by the 16 raw QR nonce bytes on UTF-8 rollmori-shared-cloud-v1\n<session_id>\n<mobile_pubkey> with LF separators, no trailing LF). Missing or invalid proof never releases keys. Preview additionally reports shared_devices (number of remote staging directories included). Only the encrypted grant for a targeted writer may include cloud_credentials {endpoint,bucket,region,prefix,path_style,access_key_id,secret_access_key} with member_id and shared_cloud_v1:true, never family_access simultaneously. Use HTTPS, Keychain, explicit mobile sync opt-in. No secrets in URI, logs or status. Shared keys cannot be individually revoked or enforce per-device permissions in OSS. Rotate on loss. Desktop manages deletion and policies. Mobile reads and writes scoped originals at mobile-inbox/<member_id>/<device_id>/YYYY/MM/<64 lowercase sha256>_<name> and receipts at .homeroll/sync-v1/<family digest>/receipts/<member_id>/<device_id>/<sha256>.json relative to the configured prefix. No mobile deletes, policy changes or shared manifest writes. Re-preview desktop family archive before including remote inboxes. No SSE/MCP change.

### Family synchronization feedback v1

- Loopback GET /api/mobile/status?pairing_session_id=... adds paired_shared_cloud (boolean) alongside paired_device_name. True means the desktop included credentials in the encrypted response, not proof of Keychain persistence.
- Loopback GET /api/mobile/family-inbox adds optional last_success_at (UTC RFC3339, this desktop session). POST same endpoint {"action":"check","confirm":true} queues one check of the already confirmed scope, returning 202 {"queued":true}. Disabled, stale or busy returns 409. No new archive authorization is implied.
- LAN GET /api/v1/mobile/events and desktop events emit family_library_changed with no photo, path, credential or device payload after ingest, origin changes or successful family archive processing. Clients coalesce refreshes, preserve filters, and reload on reconnection. Remote phones refresh directly from OSS when the gallery is reopened or refreshed, without an always-on relay. No change to MCP or pairing URI.
