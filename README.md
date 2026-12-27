# HomeRoll — Open-Source BYOS Family Photo Hub

**HomeRoll** is a free, MIT-licensed, **local-first & BYOS (Bring Your Own Storage)** family photo aggregation, deduplication, and multi-device sync hub.

> 免费开源的本地优先、自带云存储（BYOS）家庭多源照片聚合与跨端同步中枢——不绑架你的云盘，不需要 24 小时自建重型服务器。

## Why HomeRoll?

Family photos are fragmented across devices and clouds — Mac/iPhone Apple Photos, Aliyun OSS / Tencent COS / Cloudflare R2 / AWS S3, Google Photos, YiKe (一刻相册), and old external hard drives.

- **Serverless BYOS Multi-Device Sync**: Point any S3-compatible cloud bucket (**Aliyun OSS, Tencent COS, Cloudflare R2, AWS S3, MinIO**) as your family's cloud sync backend. Every Mac, Windows PC, or family device pushes/pulls lightweight deduplicated metadata snapshots to stay unified.
- **5 Built-in Storage Connectors** (and open Go Connector SDK for community extensions):
  - **Mac Apple Photos** (native in-app macOS `PhotoKit` authorization & thumbnails, never touches `.photoslibrary` internals)
  - **Local Folders & External Drives** (read-only streaming SHA-256 + 64-bit perceptual dHash)
  - **Aliyun OSS / Tencent COS / Cloudflare R2 / AWS S3** (pure-Go SigV4 read-only scan + bidirectional cloud ledger sync)
  - **Google Photos** (compliant dual-channel: Takeout sidecar alignment + official `photoslibrary.appendonly` archive upload)
  - **YiKe (一刻相册)** (export directory importer with compressed-copy downranking & date recovery)
- **Two-Stage Deduplication**: Byte-exact SHA-256 + visual 64-bit dHash clustering (catches high-res originals vs compressed copies) with automatic canonical master selection.
- **Safe Plan → Review → Apply**: Dry-run archive plans with explicit confirmation and idempotent resume; source files are strictly read-only.
- **AI-Native MCP & 3-Harness Plugin**: Built-in JSON-RPC 2.0 MCP server (`homeroll-core mcp`, 20 tools including zero-permission `homeroll_capture_window`) ready for **Antigravity, Claude Code, and Codex**.

## Architecture (DeskLoop Track 3: Thin Shell + Thick Core)

```text
homeroll/
├── core/                   # Pure-Go CGO-free Core (SQLite ledger, dHash, connectors, S3 sync, HTTP/SSE, MCP)
├── desktop/                # Tauri 2 + React + TypeScript Apple-HIG desktop app (macOS / Windows / Linux)
├── helpers/apple-photos/   # Standalone macOS Swift PhotoKit CLI helper
├── plugins/homeroll/       # 3-Harness AI Plugin (Antigravity + Claude Code + Codex)
├── tests/                  # 8-stage end-to-end functional verification suite
└── .github/workflows/      # Cross-platform CI & main-branch automated GitHub Release CI/CD
```

## Quickstart

```bash
# Run Go Core unit tests & Windows cross-compile check
make test-core cross-win

# Run frontend Chrome-shortcut tests, typecheck & Vite build
make test-desktop

# Run 8-stage end-to-end functional test
make e2e-functional

# Build & install local binary + 3-harness AI plugin
./install-plugin.sh

# Build & install macOS Dev app (/Applications/HomeRoll Dev.app)
make install-dev-app
```

## Contributing & License

Contributions for new connectors (WebDAV, OneDrive, NAS, Baidu Netdisk, etc.) and mobile/multi-device companions are warmly welcomed! See [CONTRIBUTING.md](CONTRIBUTING.md).

Licensed under the [MIT License](LICENSE).
