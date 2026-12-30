# RollMori 影森 — Open-Source BYOS Family Photo Hub

**RollMori** brings photos from folders, drives, Apple Photos and cloud services into one local catalog. Review duplicates, preview archive plans and back up to storage you control (Bring Your Own Storage, or BYOS). The desktop and Go Core in this repository are [MIT-licensed](LICENSE).

> 影森把分散在旧硬盘、系统相册和云存储中的家庭照片汇集到本地台账。扫描保留原片，归档前可预览并确认。普通局域网配对无需云账号或独立服务器。

[Website](https://rollmori.app/) · [中文官网](https://rollmori.app/zh/) · [TestFlight](https://rollmori.app/testflight) · [文档索引](docs/README.md)

| I want to… | Start here |
| --- | --- |
| Try a read-only scan | [Quickstart](#quickstart) |
| Connect a phone or invite family | [Pairing and shared cloud access](docs/FAMILY_CLOUD.md) |
| Embed a photo source in a Go project | [Source packages](docs/SOURCE_PACKAGES.md) · [Runnable example](core/examples/source/main.go) |
| Build a mobile client | [Open pairing and ingest protocol](docs/MOBILE_PROTOCOL.md) |
| Contribute or work with an AI agent | [Contributor guide](CONTRIBUTING.md) · [Agent instructions](AGENTS.md) |

**Upgrading from HomeRoll?** Keep the existing data directory in place. RollMori retains the default `~/.homeroll` profile, `homeroll-core` command, `homeroll_*` MCP tool names and `homeroll-pair://` links.

## Quickstart

Use **Go 1.25 or later** from the repository root. Replace the example path with a small folder of test photos. The first run may download Go dependencies.

```sh
cd core
go test ./pkg/source/...
go run ./examples/source "/path/to/test-photos"
```

The example prints counts for indexed, new and duplicate items, then lists sample asset IDs and media types. It reads the selected folder and discards its in-memory catalog on exit. No desktop installation, cloud key or phone is required.

To embed the same scanners, import `github.com/zhoushoujianwork/rollmori/core/pkg/source` and the [provider packages](core/pkg/source/). The [integration guide](docs/SOURCE_PACKAGES.md) shows how to use a local checkout from another module and reuse a catalog across sources.

## Why RollMori?

- **Family backups on your storage.** Archive to a local folder, an S3-compatible bucket or both. Connected desktops can exchange metadata snapshots. Mobile pairing and direct cloud access have [separate permissions](docs/FAMILY_CLOUD.md).
- **Built-in sources**
  - **Mac Apple Photos** (native in-app macOS `PhotoKit` authorization & thumbnails, never touches `.photoslibrary` internals)
  - **Local Folders & External Drives** (read-only streaming SHA-256 + 64-bit perceptual dHash)
  - **Aliyun OSS / Tencent COS / Cloudflare R2 / AWS S3 / MinIO** (read-only scans, confirmed S3-compatible archive uploads and family ledger sync)
  - **Google Photos** — scan extracted Takeout folders, or connect with OAuth and select items in the [Google Photos Picker](https://developers.google.com/photos/picker/guides/media-items). Preconfigured builds offer **Connect Google Account** directly. Other builds accept a Desktop OAuth client in Sources. See [account setup](docs/PHOTO_ACCOUNTS.md). Review the selection and download folder before importing. Videos may be transcoded by Google. Archive uploads require separate permission.
  - **YiKe (一刻相册)** — on macOS, sign in to [YiKe](https://photo.baidu.com/) in an isolated web session. Temporary by default, with optional session retention on macOS 14 and later. Select individual media downloads, choose a destination, then close the window and confirm the read-only scan. You can clear the saved web session without removing downloaded files. Selection is manual. ZIP downloads are unsupported.
- **Duplicate review.** SHA-256 identifies exact copies of readable files. Perceptual fingerprints suggest visually similar images for comparison. Similarity alone never authorizes cleanup.
- **Preview and confirm.** Scans update the local catalog without modifying source files. Review the proposed destinations before archiving and confirm cleanup separately.
- **MCP integration.** The [plugin](plugins/homeroll/README.md) supports Antigravity, Claude Code and Codex. Use `tools/list` on the connected MCP server to see available tools and their current schemas.

## Project layout

| Path | Purpose |
| --- | --- |
| [core/](core/) | Cross-platform Go Core, SQLite catalog, archive jobs, HTTP/SSE, CLI and MCP |
| [core/pkg/source/](core/pkg/source/) | Public Go API for read-only scans and separately confirmed imports |
| [desktop/](desktop/) | Tauri 2, React and TypeScript shell with native macOS integrations |
| [helpers/](helpers/) | PhotoKit and Vision helpers and optional photo-index setup |
| [plugins/homeroll/](plugins/homeroll/) | MCP configuration, skills and safety rules |
| [tests/](tests/) | Integration and end-to-end checks |

## Development checks

Run each block from the repository root. On macOS or Linux, `make check-docs` checks the documentation index, local links, machine-specific paths and agent symlinks. [CI](.github/workflows/ci.yml) tests the Go Core on macOS, Linux and Windows. The external-module check uses cached Go dependencies after the Core tests. The following commands use a POSIX shell and Python 3.

```sh
(cd core && go test ./...)
python3 -B tests/test_source_module.py
```

For the frontend checks, use Make, pnpm 10 and a current Node.js 22 release with TypeScript stripping support. The full macOS checks also use Go, Python 3, stable Rust and Xcode with Swift. See [CONTRIBUTING.md](CONTRIBUTING.md) for the verification steps that apply to your change.

```sh
(cd desktop && pnpm install --frozen-lockfile)
make test-desktop
```

**Installation changes your machine.** `./install-plugin.sh` installs Core and configures local agent tools. On macOS, `make install-dev-app` stops and replaces the installed Dev app and also installs Core and the plugin. Reserve these commands for an intentional installation from a clean, verified `dev` checkout. For isolated visual checks, follow [AGENTS.md](AGENTS.md).

## Using RollMori

### Settings and appearance

Open **Settings** (设置) with ⌘, on macOS or Ctrl+, on Windows. Under
**Appearance** (外观), choose Simplified Chinese, English or your system
language, then select Light, Dark or System. Changes take effect immediately
and stay on this device. Press Esc to return to the same view and scroll position.
The first launch uses Simplified Chinese and follows the system theme.

### 归档同步与家庭空间

在 **归档同步** 选择 **本地**、**云端** 或 **双备份**，设置截图与连拍规则后先预览，再确认写入。双备份会向本地目录和 S3 兼容存储各写一份，两个目标都已记账的照片才会标为已归档。中断后重新预览即可补齐未完成的项目。切换目标会保留旧副本，源文件保持不变。仅有云端或系统图库索引、缺少可读本地副本的照片会列为跳过。

**本地自动归档** 在完整预览中确认开启一次即可。RollMori 运行时分批处理当前来源中已入库的本地文件，后续入库的项目也会按相同规则归档。归档只写入目标目录，保留原片，不会自动清理。

可选择在目标盘预留 10 GB 或 50 GB。磁盘离线或可用空间不足时自动等待。更换磁盘、来源或归档规则后需要重新预览确认。停用会停止后续写入，已经归档的文件保留。试归档、普通云端归档和双备份仍需单次确认。手机上传后的家庭云归档使用[单独的授权流程](docs/FAMILY_CLOUD.md)。

**家庭空间** 共用归档同步中保存的云端设置。即使照片只归档到本地，也可以单独同步家庭台账。台账包含设备、照片和副本信息，不传原片。家庭台账同步与向手机共享云端密钥是两项独立操作。

**Archive Sync** writes local files to a folder, S3-compatible storage, or both after preview and confirmation. A dual backup counts as complete when both destinations have an archive record. Reopen the preview to retry partial transfers. Previously uploaded objects are tracked by the local index. Deleting a remote object outside RollMori does not invalidate that index.

**Automatic local archiving** requires one full preview and approval. While RollMori is running it processes existing and newly indexed items from those sources, in small verified batches. It waits for the same disk to return or for enough space above the selected 10 GB or 50 GB reserve. Changing the sources, destination or rules requires a new approval. No cleanup is scheduled. Trials, ordinary cloud archives and dual backups require separate confirmation. The [family cloud inbox](docs/FAMILY_CLOUD.md) has its own automatic archive approval.

**Trusted households only.** A shared cloud invitation gives the receiving device the same storage credentials as the desktop. App restrictions and folder names do not isolate members at the cloud provider. Never ship a common key in an open-source build. Rotate the key to revoke previously granted cloud access. See the [trust model and rotation guide](docs/FAMILY_CLOUD.md).

**Family Space** uses the same cloud connection for device metadata snapshots, including when photos are archived locally. Sharing credentials with a phone requires a separate invitation. Use an HTTPS service endpoint, region, bucket and optional prefix. The archive uses `<prefix>/homeroll-archive/` and the ledger uses `<prefix>/homeroll-sync/devices/`. Review [bucket permissions and lifecycle rules](docs/OBJECT_STORAGE.md) before sharing access. Files above the provider’s single PUT size limit require a separate transfer.

### Mobile Companion — RollMori Mobile（官方移动端伴侣与开放接入协议）

在桌面端 **家庭空间** 添加成员后，会自动弹出这位成员的手机配对邀请。也可以从已有成员旁的 **配对手机** 重新生成邀请。若已关闭局域网接收，请在弹窗内主动开启。

家人连接同一可信局域网后，主动打开兼容的手机客户端，扫码、识别二维码截图，或复制配对链接后允许客户端读取剪贴板。核对电脑并确认加入。局域网发现不会主动打开客户端。普通邀请不包含云端凭据。

需要在电脑关机时浏览和备份云端照片，可为有写入权限的家人选择「同时共享云端密钥…」。各设备共用同一套 AK/SK，解绑不会撤销已发出的密钥。详见[家庭共享架构、权限和设备撤权](docs/FAMILY_CLOUD.md)。

每个码有效 10 分钟，只供一台设备使用。仅向受邀家人分享，配对后可查看家庭照片。新设备的照片来源归属所选成员，只读成员不能上传或修改照片标记。原有 **连接手机** 页面仍可生成通用配对码。

退出桌面应用后，局域网接收和家庭云归档暂停，已获授权的设备仍可按手机设置直连 OSS。手机上传成功后，其他成员要等电脑完成归档并更新共享索引才能看到新照片。

Add a member in **Family Space** to display a single-use, ten-minute invitation. Share it privately. On the same trusted LAN, open a compatible mobile client, scan the code or paste the link, then verify the desktop and confirm. A paired device can browse family photos. Sharing the household cloud key requires an additional explicit choice.

The [mobile protocol](docs/MOBILE_PROTOCOL.md) documents the `homeroll-pair://v1/lan` handshake, X25519 and AES-256-GCM pairing exchange, and LAN upload endpoints. Mobile clients are developed separately. Check your client's support for direct cloud backups and background transfers.

### Explore your library

Choose **探索** in the sidebar. Pick a year, month, and day, or combine any of those with a nearby place, camera, lens, media type, frame orientation, or date source. Counts include every matching active asset once across its replicas. Search also matches places and equipment. Open a photo and expand its information to see available capture settings and time provenance.

New scans read embedded EXIF and QuickTime data, authorized PhotoKit records, and Google Photos Takeout sidecars. Opening Explore starts a cancellable index pass for older local files and refreshes previously connected, authorized Apple Photos records. Reconnect offline disks and select **补全拍摄信息** to retry. No original is edited. Files with no usable location stay in the unknown group.

Original camera wall times take precedence. Where only a PhotoKit or Takeout instant is available, the display marks whether the time zone was estimated from a nearby city or taken from the computer. File names and modification times are labeled separately. Place matching runs locally with a 40 km search radius using [GeoNames data under CC BY 4.0](core/internal/places/NOTICE.md). Coordinates outside that radius use a rounded area. Precise coordinates are excluded from family snapshots and AI review requests.

### Reviewing copies

In **重复项目 → 精确重复**, green marks the path selected to stay. Select a different path before previewing if needed. A matching hash alone cannot identify the first file created. Overlapping sources count the same path once. The list excludes cloud identifiers, files inside managed Apple photo libraries, and numbered sequences such as `frame_000267.jpg`. Check for other project dependencies before approving a move. The name filter cannot recognize every editing project. After confirmation, RollMori checks file identity and rechecks both local SHA-256 values before moving eligible copies to reversible Trash. Offline, changed and unverifiable pairs are skipped. The size estimate counts file bytes and may differ from space reclaimed on disk.

**视觉相似** lets you compare images and save or clear a local preference. This choice leaves the originals, archive and cleanup queue unchanged. Every pair in a group must meet the distance threshold. Distance is the number of differing bits in a 64-bit brightness fingerprint, measured from the fixed reference image. Even a distance of zero can occur with different content. A possible compressed version needs matching trusted capture times and similar framing, fewer pixels and bytes, and a close fingerprint. Missing evidence leaves the relationship unconfirmed.

Open **文件位置与归档** to check the exact asset's indexed locations. This reads local content on demand. Multiple paths may point to one file or disk. A compressed archive or an offline record cannot establish a verified original backup.

### On-device photo review

On macOS, open **AI 助手 → 本地照片审阅** and select **预览标签**. The
preview checks recent indexed photos from local folders, including local
Takeout and YiKe exports. It skips cloud placeholders and Photos library
packages. Review face counts, screenshot evidence, and quality warnings.
Faces are counted without identifying anyone. Quality warnings never trigger
cleanup. Select the photos you want and confirm to add their suggested tags
in RollMori. Existing tags and original files stay intact. The preview expires
after 30 minutes, a new completed preview, or a core restart.

Use **旧聊天截图标签** to recheck rule-tagged items outside Screenshots
in batches of 24. Unconfirmed tags are flagged for review and left intact.

#### AI 搜图 Beta

In Dev and Beta builds, expand **AI 助手 → AI 搜图** in the sidebar.
**快速搜图** searches one batch on device without building an index. Select
**跨日期抽样 60 张** to sample photos with camera metadata across dates.
**已索引照片** searches the private index and can narrow results by person.
Preview and confirm before creating an index. With the
[offline models](helpers/photo-index/README.md) installed, SigLIP 2 compares
the description with each image and Vision checks for people and screenshots.
A search can return zero matches. Searching never changes tags or replaces
a pending review. Release builds retain regular keyword search, photo review
and people albums.

MCP clients can call `homeroll_review_photos` for recent photos or supply up
to 48 explicit `asset_ids` from `homeroll_search_assets`. Only when the active
tool schema includes `query`, pass a scene description such as
`{"limit":12,"query":"多人合影"}`. Use only `matched_ids` as likely matches.
`search_state: "no_match"` means no reliable result in this batch. The
`items` list retains the full review and `semantic_rank` is the original
literal query position. Unavailable and unscorable photos count as skipped.
This tool generates no face embeddings and never writes tags or runs Ollama.

Apple Vision provides classification, OCR, and face and human detection.
On macOS 15 or later, its aesthetic and utility scores help prioritize review.
The optional **用本机 Ollama 补充场景标签** switch lets a verified local
vision model suggest scene tags for up to three ambiguous photos per run.
The model receives re-encoded JPEGs up to 560 pixels on the long edge.
Filenames, file paths, and extracted text stay out of that request.
Thumbnails may still contain legible text. The ordinary background tag
index uses the native and rule-based classifiers without calling Ollama.

### Setting up Ollama

Open **AI 助手 → 模式 B → 本地 Ollama**. RollMori checks the service on
`127.0.0.1:11434` and lists installed models separately from downloads.
Ollama cloud models are excluded from local review.

1. If the service is offline, choose **启动 Ollama**. On macOS 14 or later,
   **一键安装并启动** can install the signed official app in
   `~/Applications/Ollama.app` without administrator access. If automatic
   installation is unavailable, install Ollama from its website and select **重新检测**.
2. Select a model. **下载并运行** downloads missing files from Ollama.
   **运行模型** uses an installed model. Choose a vision model such as
   `qwen2.5vl:3b` to include thumbnails.
3. RollMori tests the model with a text prompt before replacing the saved AI
   configuration. Only a subsequent review uses your photo metadata and,
   when **视觉看图** is enabled, thumbnails. No API key is required.

On macOS, an independently launched Ollama may reject a download if a proxy
resolves the registry or its storage host to a Fake-IP address. For known
Ollama hosts, RollMori retries the confirmed download once with a temporary
loopback-only Ollama process using the configured HTTPS proxy. It checks the
model lists first and leaves the original service in charge of verification
and inference. If the retry is unavailable, exclude the indicated download
host from Fake-IP DNS in your proxy and retry. Keep TLS verification enabled.

## Contributing & License

For a new source package, a mobile integration or a documentation fix, start with [CONTRIBUTING.md](CONTRIBUTING.md). Keep personal photos, invitation links, tokens and storage credentials out of issues and pull requests.

Licensed under the [MIT License](LICENSE).
