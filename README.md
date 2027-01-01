<div align="center">

<img src="site/assets/icon-512.png" alt="RollMori App Icon" width="88" height="88" />

# RollMori (影森)

**Open-Source, Local-First BYOS Family Photo Hub**<br />
*Deduplicate, archive, explore, print, and AI-tag family photos across local drives, Apple Photos, Google Photos, YiKe, and S3-compatible object storage — on storage you own.*

[English](README.md) · [简体中文](README.zh-CN.md) · [Website](https://rollmori.app/) · [中文官网](https://rollmori.app/zh/) · [Discussions](https://github.com/zhoushoujianwork/rollmori/discussions) · [Documentation](docs/README.md) · [iOS TestFlight](https://rollmori.app/testflight)

[![CI](https://github.com/zhoushoujianwork/rollmori/actions/workflows/ci.yml/badge.svg?branch=dev)](https://github.com/zhoushoujianwork/rollmori/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)
[![Go 1.25+](https://img.shields.io/badge/Go-1.25%2B-00ADD8?logo=go&logoColor=white)](core/)
[![Platforms](https://img.shields.io/badge/Core-macOS%20%7C%20Windows%20%7C%20Linux-555555)](#architecture--project-layout)
[![MCP Ready](https://img.shields.io/badge/MCP-Antigravity%20%7C%20Claude%20Code%20%7C%20Codex-6f42c1)](plugins/homeroll/README.md)
[![GitHub Discussions](https://img.shields.io/github/discussions/zhoushoujianwork/rollmori)](https://github.com/zhoushoujianwork/rollmori/discussions)

<br />

<img src="site/assets/screens/library-en.webp" alt="RollMori Desktop Family Photo Library — unified timeline across local drives, Google Takeout, and YiKe exports with copy badges" width="960" />

*One unified, local-first family catalog across old drives, system libraries, and clouds — without moving originals or paying three times for the same photo.*

</div>

---

## Table of Contents

- [Why RollMori?](#why-rollmori)
- [Desktop Live Showcase](#desktop-live-showcase)
- [Supported Photo Data Sources](#supported-photo-data-sources)
- [Quickstart (60-Second Read-Only Scan)](#quickstart-60-second-read-only-scan)
- [Plugins & Extensibility](#plugins--extensibility)
- [Core Workflows](#core-workflows)
- [Architecture & Project Layout](#architecture--project-layout)
- [Collaborating & Contributing](#collaborating--contributing)
- [Community, Security & License](#community-security--license)

---

## Why RollMori?

Family photos end up scattered across external hard drives, Mac Apple Photos, Google Photos, YiKe (一刻相册), phones, and cloud buckets. **RollMori** builds one **local-first SQLite ledger** across all of them so you can verify what is unique, back up to storage you control (**Bring Your Own Storage — BYOS**), review duplicates safely, print keepsakes, and run on-device AI without uploading your library to a third-party SaaS.

| Capability | RollMori (MIT BYOS) | Cloud Photo Subscriptions | Heavy Self-Hosted NAS Suites |
| --- | --- | --- | --- |
| **Original Files** | Read-only scans; originals never locked in a proprietary store | Vendor cloud lock-in; recurring fees grow every year | Often requires migrating or importing into server-managed folders |
| **Cross-Source Deduplication** | Streaming SHA-256 exact match + 64-bit dHash visual similarity across drives & clouds | Per-vendor only; cannot dedupe across external drives + multiple clouds | Usually scoped to a single server library |
| **Storage Choice (BYOS)** | Local SSD/HDD, Aliyun OSS, Tencent COS, Cloudflare R2, AWS S3, MinIO, or dual backup | Single provider storage tiers | Requires running an always-on Docker/Linux server |
| **Safety & Auditability** | Preview-before-apply for every archive, download, or reversible Trash cleanup | Silent background sync and opaque deletion rules | Varies by setup |
| **Privacy & On-Device AI** | Zero telemetry; local Apple Vision, offline SigLIP 2, local Ollama, optional BYOK | Cloud-side indexing & facial recognition | GPU/Docker maintenance required |
| **Extensibility & Automation** | Public Go Source SDK, Go Printer Plugin API, 38+ native MCP tools, open Mobile LAN protocol | Closed or restricted APIs | REST APIs; rarely desktop-native MCP |

### Safety Guarantees

- **Read-only scanning**: Indexing writes only to your local SQLite catalog and never modifies source files or `.photoslibrary` internals.
- **Preview and confirm**: Archive writes, Google Picker downloads, tiered space release, and cleanup each require an explicit preview and confirmation.
- **Verified reversible cleanup**: Visual similarity, cover picks, placeholders, or S3 ETags alone never authorize removal. Exact cleanup re-verifies both local SHA-256 digests before moving redundant copies to reversible Trash.

> **Upgrading from HomeRoll?** Keep your existing data directory in place. RollMori preserves `~/.homeroll`, `homeroll-core`, `homeroll_*` MCP tool names, and `homeroll-pair://` pairing URIs for seamless compatibility.

---

## Desktop Live Showcase

All screenshots below are captured from isolated RollMori desktop builds using synthetic demo media.

<table>
  <tr>
    <td width="50%">
      <strong>Multi-Source Input Dashboard</strong><br />
      Track unique photo contribution across external drives, Apple Photos, Google Takeout, YiKe exports, and object storage.<br /><br />
      <img src="site/assets/screens/sources-en.webp" alt="RollMori Multi-Source Input Dashboard showing unique photo contribution share across connected local and cloud sources" />
    </td>
    <td width="50%">
      <strong>Verified File Locations &amp; Provenance</strong><br />
      Inspect every SHA-256 verified replica and archive record for any photo before deciding what to back up or clean up.<br /><br />
      <img src="site/assets/screens/provenance-en.webp" alt="RollMori File Locations and Archives provenance modal showing SHA-256 verified copies across sources" />
    </td>
  </tr>
  <tr>
    <td width="50%">
      <strong>Exact SHA-256 &amp; Visual Similarity Review</strong><br />
      Spot compressed chat re-saves alongside full-resolution originals side by side. Similarity suggestions never delete automatically.<br /><br />
      <img src="site/assets/screens/dedupe-en.webp" alt="RollMori Dedupe and Cleanup view comparing visually similar photos and compressed copies" />
    </td>
    <td width="50%">
      <strong>Dual Backup Topology (Phone → Mac → Local + Cloud)</strong><br />
      Visualize and preview local folder, S3-compatible bucket, or dual-destination backups with tiered storage support.<br /><br />
      <img src="site/assets/screens/archive-flow-en.webp" alt="RollMori Dual Backup flow diagram across Phone, Mac, Local Archive, and S3-compatible Cloud Archive" />
    </td>
  </tr>
  <tr>
    <td width="50%">
      <strong>Dry-Run Archive Preview &amp; Trial</strong><br />
      Inspect exact copy, screenshot compression, burst, and skip counts before writing a single byte to your archive drive or bucket.<br /><br />
      <img src="site/assets/screens/archive-en.webp" alt="RollMori Archive and Sync Dry-Run preview with trial confirmation" />
    </td>
    <td width="50%">
      <strong>Family Space &amp; Offline Catalog Snapshots</strong><br />
      Add family members, generate single-use 10-minute LAN pairing codes, or merge metadata snapshots across computers.<br /><br />
      <img src="site/assets/screens/family-en.webp" alt="RollMori Family Space with per-member phone pairing and offline catalog snapshots" />
    </td>
  </tr>
  <tr>
    <td width="50%">
      <strong>AI Assistant, Local Vision &amp; MCP Hub</strong><br />
      38+ native MCP tools for Antigravity, Claude Code, and Codex, plus on-device Apple Vision review, local Ollama, and BYOK models.<br /><br />
      <img src="site/assets/screens/ai-en.webp" alt="RollMori AI Assistant showing native MCP tools, Apple Vision review, AI harness installer, and Ollama/BYOK configuration" />
    </td>
    <td width="50%">
      <strong>Creative Photo Printing Studio (Dark Mode, v0.11)</strong><br />
      Offline 300 dpi paper proofing, borders, typography templates, ICC/color calibration, and Canon SELPHY CP1500 IPP/IPPS printing.<br /><br />
      <img src="docs/assets/print-studio-dark.webp" alt="RollMori Dark Mode Photo Printing Studio with paper size selection, border slider, templates, and color calibration" />
    </td>
  </tr>
</table>

---

## Supported Photo Data Sources

RollMori treats every photo source through typed, read-only Go scanners in [`core/pkg/source/`](core/pkg/source/). Actions that download, upload, or modify files are strictly separated and require explicit approval.

| Data Source | Kind ID | Platforms | Capabilities | Access &amp; Privacy Model | Guide |
| --- | --- | --- | --- | --- | --- |
| **Local Folders &amp; External Drives** | `local` | macOS · Windows · Linux | Read-only scan · EXIF recovery · Archive target · Auto-archive · Workspace SSD | Streaming SHA-256 + 64-bit dHash; incremental mtime/inode rescan; never mutates originals | [Source Packages](docs/SOURCE_PACKAGES.md) · [Archive Tiers](docs/ARCHIVE_TIERS.md) |
| **Mac Apple Photos** | `apple-photos` | macOS | Read-only scan | Native Swift `PhotoKit` helper (`helpers/apple-photos`) with OS permission; never reads `.photoslibrary` internals | [Source Packages](docs/SOURCE_PACKAGES.md) |
| **S3-Compatible Storage** *(Aliyun OSS, Tencent COS, Cloudflare R2, AWS S3, MinIO)* | `s3-oss` | macOS · Windows · Linux | Read-only scan · Archive target · Family ledger sync | Pure-Go SigV4 `ListObjectsV2` (no thaw/delete on scan); OS Keychain/DPAPI storage; default cloud delete ban | [Object Storage](docs/OBJECT_STORAGE.md) |
| **Google Photos** *(Takeout &amp; OAuth Picker)* | `google-photos` | macOS · Windows · Linux | Read-only scan · Confirmed Picker download · Separate archive upload | Scans Takeout JSON sidecars, or selects items via official Google Photos Picker before confirmed download | [Photo Accounts](docs/PHOTO_ACCOUNTS.md) |
| **YiKe (一刻相册)** | `yike-import` | macOS *(Picker + Scan)* · Win/Linux *(Scan)* | Read-only scan · EXIF recovery | Isolated macOS WebKit session (ephemeral by default, optional retention on macOS 14+); manual download then read-only scan | [Photo Accounts](docs/PHOTO_ACCOUNTS.md) |
| **Mobile Companion** *(LAN &amp; Shared Cloud Inbox)* | `homeroll-pair://v1/lan` | iOS / Compatible clients | Trusted LAN ingest · Optional direct cloud upload | Single-use 10-min LAN invite with X25519 + AES-256-GCM; sharing household AK/SK requires separate explicit consent | [Family Cloud](docs/FAMILY_CLOUD.md) · [Mobile Protocol](docs/MOBILE_PROTOCOL.md) |

> **Need another photo source** (WebDAV, Synology Photos, Immich export, OneDrive, Baidu Netdisk, Backblaze B2)?<br />
> Open a [New Connector Request](.github/ISSUE_TEMPLATE/new_connector.md), discuss it in [GitHub Discussions](https://github.com/zhoushoujianwork/rollmori/discussions), or contribute a Go package under [`core/pkg/source/`](core/pkg/source/).

---

## Quickstart (60-Second Read-Only Scan)

Try RollMori's cataloging and deduplication engine with **Go 1.25+** — no desktop installer, cloud key, or phone required. Replace `/path/to/test-photos` with a small folder of sample photos:

```sh
cd core
go test ./pkg/source/...
go run ./examples/source "/path/to/test-photos"
```

The example opens an in-memory catalog, indexes your test folder read-only, prints indexed / new / duplicate counts and sample asset IDs, and discards the catalog on exit.

### Embed RollMori Scanners in Your Own Go Project

Import `github.com/zhoushoujianwork/rollmori/core/pkg/source` and any provider package directly:

```go
package main

import (
	"context"

	"github.com/zhoushoujianwork/rollmori/core/pkg/source"
	"github.com/zhoushoujianwork/rollmori/core/pkg/source/local"
	"github.com/zhoushoujianwork/rollmori/core/pkg/source/yike"
)

func indexSources(ctx context.Context, diskDir, yikeDir string) error {
	catalog, err := source.Open(":memory:")
	if err != nil {
		return err
	}
	defer catalog.Close()

	for _, scanner := range []source.Scanner{
		local.Directory{Name: "External Drive", Path: diskDir},
		yike.Directory{Name: "YiKe Export", Path: yikeDir},
	} {
		if _, err := scanner.Scan(ctx, catalog, nil); err != nil {
			return err
		}
	}
	return nil
}
```

See [docs/SOURCE_PACKAGES.md](docs/SOURCE_PACKAGES.md) and [`core/examples/source/main.go`](core/examples/source/main.go) for persistent SQLite catalogs, `s3oss.Bucket`, `applephotos`, `googlephotos`, and external-module integration.

---

## Plugins & Extensibility

RollMori is designed around **four clean extension points** so the community can add photo providers, hardware printers, AI workflows, and mobile clients without bloating Core:

### 1. Photo Source Connector Plugins (`core/pkg/source`)
- Implement `source.Scanner` in `core/pkg/source/<provider>` (pure Go, CGO-free, context-cancellable, read-only).
- Register capabilities in [`core/pkg/source/spec.go`](core/pkg/source/spec.go) and extend consumer tests in [`core/pkg/source/source_test.go`](core/pkg/source/source_test.go).
- Read the [Source Integration Guide](docs/SOURCE_PACKAGES.md) or submit a [Connector Proposal](.github/ISSUE_TEMPLATE/new_connector.md).

### 2. Photo Printer Device Plugins (`core/pkg/photoprint`)
- Build-time Go plugin interface (`ID`, `Name`, `Discover(ctx)`, `Print(ctx, device, media, jpeg)`) reviewed via PR against `dev` — RollMori never executes untrusted runtime binaries from the network.
- Reference driver: **Canon SELPHY CP1500** ([`core/pkg/photoprint/selphy/`](core/pkg/photoprint/selphy/)) using local Bonjour/IPP (`ippfind` + `ipptool`), job status readback, offline 300 dpi paper proofing, typography templates, and ColorSync/ICC color calibration.
- Read the [Photo Printing & Device Plugin Guide](docs/PHOTO_PRINTING.md) or open a [Printer Plugin Proposal](.github/ISSUE_TEMPLATE/new_printer.md).

### 3. AI Agent & MCP Plugins (`plugins/homeroll`)
- `homeroll-core mcp` exposes 38+ typed **Model Context Protocol (MCP)** tools, transparently bridging to the live desktop daemon (`~/.homeroll/mcp/bridge.sock`) or falling back to headless SQLite mode.
- Ships ready-to-use manifests, skills, and safety guardrails for **Antigravity**, **Claude Code**, and **Codex** in [`plugins/homeroll/`](plugins/homeroll/README.md).
- Run `tools/list` against the connected MCP server to inspect live schemas, or install locally with `./install-plugin.sh` *(modifies local agent configs; see [Installation note](#development-checks))*.

### 4. Open Mobile Companion Protocol (`docs/MOBILE_PROTOCOL.md`)
- Build custom iOS, Android, or CLI companion apps using the documented `homeroll-pair://v1/lan` X25519 + AES-256-GCM handshake, bearer-authenticated LAN upload endpoints, and live archive-coverage SSE notifications.

---

## Core Workflows

<details>
<summary><strong>Settings, Language &amp; Theme</strong></summary>

Open **Settings** with `⌘,` on macOS or `Ctrl+,` on Windows. Under **Appearance**, switch between **Simplified Chinese**, **English**, or **System**, and select **Light**, **Dark**, or **System** theme. Changes apply immediately and stay local to the device. Press `Esc` to return to your exact view and scroll position.

</details>

<details>
<summary><strong>Archive Sync, Tiered Storage &amp; Automatic Local Archiving</strong></summary>

- **Local, Cloud, or Dual Backup**: Configure screenshot and burst rules, preview exact targets, and confirm before writing. Dual backup marks an asset archived only after both destinations are recorded. Reopen preview to resume interrupted transfers.
- **Tiered Archive &amp; External SSD Workspace**: Organize inputs, an optional middle transit workspace SSD, and local/cloud archive peers with explicit `stage`, `finish`, and verified `workspace_release` steps. See [docs/ARCHIVE_TIERS.md](docs/ARCHIVE_TIERS.md).
- **Automatic Local Archiving**: Approve once in a full preview to archive newly indexed local files in small verified batches while RollMori runs, respecting a 10 GB or 50 GB free-space reserve. Never triggers automatic cleanup.
- **Recognize Existing Local Backups**: Verify an existing drive with two-sided SHA-256 matching (including pausable background scanning for >50 MB videos) without recopying files.
- **Family Space**: Sync lightweight device/photo metadata snapshots over S3/OSS or offline JSON files without uploading originals. See [docs/FAMILY_CLOUD.md](docs/FAMILY_CLOUD.md) and [docs/OBJECT_STORAGE.md](docs/OBJECT_STORAGE.md).

</details>

<details>
<summary><strong>Gallery, Live Photos &amp; Immersive Media Viewer</strong></summary>

Browse grouped Year / Month / Day cover cards, filter inline by tag or source, hover over verified local Live Photos for muted companion playback (respecting system Reduced Motion and never triggering cloud thaws), zoom up to 4× in the photo viewer (`I` for info/OCR/tags, `J`/`K` or arrow keys to step), and control video playback speed and seeking directly. See [docs/PHOTO_VIEWING.md](docs/PHOTO_VIEWING.md).

</details>

<details>
<summary><strong>Explore by Time, Place &amp; Camera</strong></summary>

Open **Explore** in the sidebar to combine year/month/day filters with nearby places, camera model, lens, media type, orientation, or date provenance. Metadata reads embedded EXIF/QuickTime tags, authorized PhotoKit records, and Google Takeout sidecars without editing originals. Local place matching runs offline within a 40 km radius using [GeoNames data (CC BY 4.0)](core/internal/places/NOTICE.md). Precise GPS coordinates are excluded from family snapshots and AI review requests.

</details>

<details>
<summary><strong>Duplicate Review &amp; Reversible Cleanup</strong></summary>

- **Exact Duplicates**: Green highlights the copy selected to keep (adjustable before preview). RollMori excludes cloud placeholders, managed Apple Photos internals, and numbered frame sequences (`frame_000267.jpg`). After confirmation, it re-verifies file identity and both local SHA-256 hashes before moving copies to reversible Trash. Single-item and batch Trash restore both offer dry-run previews.
- **Visually Similar**: Compare images grouped by 64-bit perceptual dHash distance and save a local preference without altering originals, archives, or cleanup queues.

</details>

<details>
<summary><strong>On-Device AI Photo Review, AI Search Beta &amp; Local Ollama</strong></summary>

- **Apple Vision Review (macOS)**: Count faces (no face identification/recognition), detect screenshots, and surface quality warnings locally; preview tags before saving.
- **AI Search Beta (Dev/Beta builds)**: Semantic scene search using optional [offline SigLIP 2 models](helpers/photo-index/README.md) + Vision checks, and MCP `homeroll_review_photos` scene ranking when advertised by the live schema.
- **Local Ollama (`127.0.0.1:11434`) &amp; BYOK**: Auto-detect or launch local Ollama (optional signed official installer on macOS 14+ to `~/Applications/Ollama.app`), pick a vision model such as `qwen2.5vl:3b` for up to 3 ambiguous thumbnails (re-encoded ≤560 px long edge, no filenames/paths/OCR sent), or configure BYOK providers.

</details>

---

## Architecture & Project Layout

```mermaid
flowchart LR
    Desktop["Desktop UI (Tauri 2 + React)"] -->|loopback HTTP & SSE| Core["Go Core (CGO-free)"]
    CLI["CLI & MCP Server"] --> Core
    Core -->|read-only scan| Sources["core/pkg/source/*"]
    Sources -->|read| Inputs["Folders · PhotoKit · Takeout · YiKe · S3/OSS"]
    Sources -->|index| DB[("SQLite Catalog")]
    Core -->|preview & approve| DB
    Core -->|confirmed print| Printers["core/pkg/photoprint/*"]
    Phone["Mobile Companion"] -->|X25519 LAN| Core
    Phone -->|explicit shared invite| Cloud["S3 / OSS / R2 / COS"]
    Core -->|confirmed writes| Archive["Local & Cloud Archive"]
```

| Path | Purpose |
| --- | --- |
| [`core/`](core/) | Cross-platform CGO-free Go Core: SQLite migrations, catalog, dedupe, archive tiers, HTTP/SSE, CLI, MCP, and updater |
| [`core/pkg/source/`](core/pkg/source/) | Public Go SDK for read-only photo scanners and separately confirmed imports |
| [`core/pkg/photoprint/`](core/pkg/photoprint/) | Public Go plugin interface for photo printers (includes Canon SELPHY CP1500 driver) |
| [`desktop/`](desktop/) | Tauri 2, React, and TypeScript desktop shell with native macOS/Windows integrations |
| [`helpers/`](helpers/) | macOS Swift `PhotoKit` and `Vision` helpers + optional offline `photo-index` setup |
| [`plugins/homeroll/`](plugins/homeroll/) | MCP config, skills, and safety rules for Antigravity, Claude Code, and Codex |
| [`docs/`](docs/README.md) | Architecture, source SDK, printing plugins, family cloud trust model, mobile protocol, and release signing |
| [`tests/`](tests/) | External Go module checks, 8-stage functional E2E, updater verification, and hidden-window visual checks |

---

## Collaborating & Contributing

We warmly welcome contributors — whether you are adding a new photo source connector, a photo printer plugin, localization improvements, mobile protocol clients, or bug fixes!

1. **Start with [CONTRIBUTING.md](CONTRIBUTING.md)** and the [Documentation Index](docs/README.md).
2. **Branch from `dev`**: Open all pull requests against `dev` (`main` is reserved for verified tagged releases). Use focused branches (`feat/`, `fix/`, `docs/`, `chore/`).
3. **AI-Assisted Development**: Contributing with Claude Code, Codex, or Antigravity? Read [`AGENTS.md`](AGENTS.md) (`CLAUDE.md` symlinks to it) and [`.agents/skills/`](.agents/skills/) for contract-first multi-agent rules and verification workflows.
4. **Keep private data out of GitHub**: Always reproduce issues and test fixtures with synthetic media, temporary catalogs, and fake credentials.

### Development Checks

Run from the repository root. [CI](.github/workflows/ci.yml) tests Go Core on macOS, Linux, and Windows, plus frontend, Swift helpers, Tauri Rust check, functional E2E, and plugin validation on macOS.

```sh
# 1. Documentation links, portable paths & version alignment
make check-docs check-version

# 2. Go Core tests (Go 1.25+) & external Go module consumer test
(cd core && go test -race ./...)
python3 -B tests/test_source_module.py

# 3. Desktop frontend tests, typecheck & build (Node 22 + pnpm 10)
(cd desktop && pnpm install --frozen-lockfile)
make test-desktop

# 4. Full macOS native & E2E checks (requires Xcode/Swift + stable Rust)
make build-swift check-tauri validate-plugin e2e-functional
```

> **Note on machine-modifying commands**: `./install-plugin.sh` installs `homeroll-core` and configures local AI agent tools. `make install-dev-app` stops and replaces `/Applications/RollMori Dev.app` on macOS. Reserve both for intentional local installation from a clean, verified `dev` checkout. For UI verification without disturbing installed apps, follow [`.agents/skills/homeroll-verify/SKILL.md`](.agents/skills/homeroll-verify/SKILL.md).

---

## Community, Security & License

- **Discussions & Ideas**: Ask questions, share your BYOS backup setup, or propose new sources & printers in [GitHub Discussions](https://github.com/zhoushoujianwork/rollmori/discussions).
- **Bug Reports & Feature Requests**: Use our [Issue Templates](.github/ISSUE_TEMPLATE/config.yml) ([Bug](.github/ISSUE_TEMPLATE/bug_report.md) · [Feature](.github/ISSUE_TEMPLATE/feature_request.md) · [New Source Connector](.github/ISSUE_TEMPLATE/new_connector.md) · [New Photo Printer](.github/ISSUE_TEMPLATE/new_printer.md)).
- **Security**: Please review [SECURITY.md](SECURITY.md) before reporting vulnerabilities or key-handling issues.
- **Code of Conduct**: Participation is governed by our [Code of Conduct](CODE_OF_CONDUCT.md).
- **License**: Desktop and Go Core in this repository are licensed under the [MIT License](LICENSE).
