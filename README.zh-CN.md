<div align="center">

<img src="site/assets/icon-512.png" alt="RollMori 影森图标" width="88" height="88" />

# RollMori 影森

**开源、本地优先的 BYOS 家庭相册中枢**<br />
*同一张家庭照片，别再付三份存储费。把分散在旧硬盘、Apple 照片、Google 相册、一刻相册与对象存储中的照片汇集到唯一本地台账，支持安全去重、双备份归档、创意打印与端侧 AI。*

[English](README.md) · [简体中文](README.zh-CN.md) · [中文官网](https://rollmori.app/zh/) · [Website](https://rollmori.app/) · [社区讨论 (Discussions)](https://github.com/zhoushoujianwork/rollmori/discussions) · [完整文档索引](docs/README.md) · [iOS TestFlight](https://rollmori.app/testflight)

[![CI](https://github.com/zhoushoujianwork/rollmori/actions/workflows/ci.yml/badge.svg?branch=dev)](https://github.com/zhoushoujianwork/rollmori/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)
[![Go 1.25+](https://img.shields.io/badge/Go-1.25%2B-00ADD8?logo=go&logoColor=white)](core/)
[![平台支持](https://img.shields.io/badge/Core-macOS%20%7C%20Windows%20%7C%20Linux-555555)](#架构与仓库目录)
[![MCP 兼容](https://img.shields.io/badge/MCP-Antigravity%20%7C%20Claude%20Code%20%7C%20Codex-6f42c1)](plugins/homeroll/README.md)
[![GitHub Discussions](https://img.shields.io/github/discussions/zhoushoujianwork/rollmori)](https://github.com/zhoushoujianwork/rollmori/discussions)

<br />

<img src="site/assets/screens/library-zh.webp" alt="RollMori 影森桌面端家庭照片库实况截图 — 聚合旧硬盘、Google Takeout 与一刻相册导出并标记副本来源" width="960" />

*不改动原片、不绑定云厂商。一份本地 SQLite 家庭台账，理清所有设备与云端照片。*

</div>

---

## 目录

- [为什么选择 RollMori 影森？](#为什么选择-rollmori-影森)
- [桌面版实况截图展示](#桌面版实况截图展示)
- [支持的相册数据来源](#支持的相册数据来源)
- [60 秒只读快速体验](#60-秒只读快速体验)
- [插件体系与开放扩展](#插件体系与开放扩展)
- [核心功能与工作流](#核心功能与工作流)
- [架构与仓库目录](#架构与仓库目录)
- [如何协作开发与贡献](#如何协作开发与贡献)
- [社区讨论、安全与开源协议](#社区讨论安全与开源协议)

---

## 为什么选择 RollMori 影森？

每个家庭的照片往往散落在旧移动硬盘、Mac 系统相册、手机相册、一刻相册、Google 相册和对象存储桶里。**RollMori（影森）** 通过一份轻量、本地优先的 SQLite 台账把它们串起来，让你在**完全不破坏原文件**的前提下完成跨来源去重、按自有存储归档（**BYOS — Bring Your Own Storage**）、局域网家庭协同、实体照片打印和端侧 AI 整理。

| 维度 | RollMori 影森（MIT 开源 BYOS） | 商业云相册订阅 | 传统重型 NAS 相册套件 |
| --- | --- | --- | --- |
| **原片主权** | 只读扫描建账，原片永远留在你的硬盘或存储桶 | 深度绑定厂商，容量越大年费越高 | 通常需要把照片迁入服务端托管目录 |
| **跨源去重能力** | 流式 SHA-256 精确去重 + 64 位 dHash 视觉相似比对，跨旧硬盘与多云 | 仅限单一云厂商内部，无法跨硬盘/多云核对 | 多聚焦于单台服务器内部图库 |
| **存储自由 (BYOS)** | 本地硬盘/SSD、阿里云 OSS、腾讯云 COS、Cloudflare R2、AWS S3、MinIO 或本地+云端双备份 | 单一封闭云存储 | 需要常驻 Docker / Linux 服务器运维 |
| **操作安全性** | 每次归档、下载、空间释放、移入回收站均「先预览、再确认」 | 后台静默同步与删除风险较高 | 依赖具体配置 |
| **隐私与本地 AI** | 零埋点；本地 Apple Vision、离线 SigLIP 2、本机 Ollama 与可选 BYOK | 云端扫描与人脸识别 | 往往需要自建 GPU 容器 |
| **开放插件生态** | 公共 Go 数据源 SDK、Go 打印机插件、38+ 原生 MCP 工具、开放局域网手机协议 | 封闭生态 | 少见桌面原生 MCP 协同 |

### 安全底线

- **只读扫描**：扫描仅更新本地 SQLite 台账，绝不改写源目录或触碰 `.photoslibrary` 私有数据库。
- **先预览再执行**：归档写入、Google Picker 下载、分层空间释放和重复清理均有独立预览与二次确认。
- **可逆清理**：仅凭视觉相似、封面优选、云端占位或对象 ETag 绝不授权删除。精确去重清理前会在磁盘重新校验两份本地文件的 SHA-256，并将冗余副本移至可恢复的回收站。

> **从 HomeRoll 升级？** 保留现有数据目录即可，无需迁移照片。影森保留 `~/.homeroll` 默认目录、`homeroll-core` 命令、`homeroll_*` MCP 工具名和 `homeroll-pair://` 配对协议以保持兼容。

---

## 桌面版实况截图展示

以下截图均在隔离环境中基于合成演示图库实拍，完整呈现桌面端交互体验。

<table>
  <tr>
    <td width="50%">
      <strong>多输入源数据看板</strong><br />
      直观展示旧移动硬盘、Apple 照片、Google Takeout、一刻相册与对象存储的唯一照片贡献占比与重复分布。<br /><br />
      <img src="site/assets/screens/sources-zh.webp" alt="RollMori 输入源看板实况截图，展示多来源唯一照片贡献与重复统计" />
    </td>
    <td width="50%">
      <strong>文件位置与归档溯源</strong><br />
      一键查看单张照片在各来源的 SHA-256 核验路径与已归档记录，清理前心中有数。<br /><br />
      <img src="site/assets/screens/provenance-zh.webp" alt="RollMori 文件位置与归档溯源弹窗截图，显示跨来源 SHA-256 校验副本" />
    </td>
  </tr>
  <tr>
    <td width="50%">
      <strong>精确去重与画面相似比对</strong><br />
      快速识别微信/社交平台压缩图与相机原片；并排比对与局部优选不会自动删除任何原件。<br /><br />
      <img src="site/assets/screens/dedupe-zh.webp" alt="RollMori 去重清理实况截图，展示精确重复与画面相似照片组比对" />
    </td>
    <td width="50%">
      <strong>双备份流转视图（手机 → Mac → 本地 + 云端）</strong><br />
      清晰呈现局域网接收、本地归档盘与 S3/OSS 对象存储之间的备份拓扑与分层策略。<br /><br />
      <img src="site/assets/screens/archive-flow-zh.webp" alt="RollMori 双备份流转示意图，涵盖手机局域网、Mac 中转、本地归档与云端对象存储" />
    </td>
  </tr>
  <tr>
    <td width="50%">
      <strong>归档计划试运行预览（Dry-Run）</strong><br />
      写入前先核对原片、截图压缩、连拍优选与跳过明细，支持小批量试归档验证。<br /><br />
      <img src="site/assets/screens/archive-zh.webp" alt="RollMori 归档同步试运行预览截图，展示计划写入与跳过数量明细" />
    </td>
    <td width="50%">
      <strong>家庭空间与离线台账快照</strong><br />
      按家庭成员生成 10 分钟一次性局域网配对码，或导出轻量 JSON 快照在多台电脑间合并台账。<br /><br />
      <img src="site/assets/screens/family-zh.webp" alt="RollMori 家庭空间实况截图，包含成员配对码与离线快照同步" />
    </td>
  </tr>
  <tr>
    <td width="50%">
      <strong>AI 助手、端侧视觉与 MCP 插件中心</strong><br />
      内置 38+ 原生 MCP 工具，一键接入 Antigravity / Claude Code / Codex，支持 Apple Vision 本地审阅、Ollama 与 BYOK。<br /><br />
      <img src="site/assets/screens/ai-zh.webp" alt="RollMori AI 助手实况截图，展示 MCP 工具数、本地审阅、Harness 一键安装及 Ollama/BYOK 配置" />
    </td>
    <td width="50%">
      <strong>照片打印工坊（深色模式，v0.11）</strong><br />
      离线 300 dpi 纸面预览、留白边框、海报/生日艺术字模板、ICC/偏色微调，支持 Canon SELPHY CP1500 IPP/IPPS 直打。<br /><br />
      <img src="docs/assets/print-studio-dark.webp" alt="RollMori 深色模式照片打印工坊实况截图，展示纸张选择、白边调节、模板与调色" />
    </td>
  </tr>
</table>

---

## 支持的相册数据来源

所有相册来源均通过 [`core/pkg/source/`](core/pkg/source/) 下的强类型只读 Go 扫描器接入。下载、上传、归档写入与清理均与扫描彻底解耦，需单独授权确认。

| 相册数据来源 | 类型标识 (`kind`) | 支持平台 | 已支持能力 | 接入与隐私边界 | 详细文档 |
| --- | --- | --- | --- | --- | --- |
| **本地文件夹 / 外接移动硬盘 / 网络盘** | `local` | macOS · Windows · Linux | 只读扫描 · EXIF 补全 · 归档目标 · 自动归档 · 外置 SSD 中转盘 | 流式 SHA-256 + 64 位 dHash；支持增量重扫；不修改源文件 | [数据源包指南](docs/SOURCE_PACKAGES.md) · [分层归档](docs/ARCHIVE_TIERS.md) |
| **Mac 本地 Apple 照片图库** | `apple-photos` | macOS | 只读扫描 | 通过原生 Swift `PhotoKit` Helper 与系统授权读取元数据与按需原件，绝不触碰 `.photoslibrary` 私有库 | [数据源包指南](docs/SOURCE_PACKAGES.md) |
| **S3 兼容对象存储** *（阿里云 OSS、腾讯云 COS、Cloudflare R2、AWS S3、MinIO）* | `s3-oss` | macOS · Windows · Linux | 只读扫描 · 归档目标 · 家庭台账同步 | 纯 Go SigV4 `ListObjectsV2` 扫描（不删除、不解冻）；凭据存 OS 钥匙串/DPAPI；默认禁止直删云端对象 | [对象存储指南](docs/OBJECT_STORAGE.md) |
| **Google Photos** *（Takeout 与在线 Picker）* | `google-photos` | macOS · Windows · Linux | 只读扫描 · 确认后选片下载 · 独立归档上传 | 扫描解压后的 Takeout 配套 JSON，或通过官方 Google Photos Picker 选片并确认下载目录 | [账号与选片](docs/PHOTO_ACCOUNTS.md) |
| **一刻相册（YiKe）** | `yike-import` | macOS *（选片+扫描）* · Win/Linux *（扫描）* | 只读扫描 · EXIF 补全 | macOS 独立 WebKit 隔离会话（默认临时，macOS 14+ 可选保留登录态），手动下载后只读扫描 | [账号与选片](docs/PHOTO_ACCOUNTS.md) |
| **家庭手机端接入** *（局域网 &amp; 家庭云收件箱）* | `homeroll-pair://v1/lan` | iOS / 兼容客户端 | 可信局域网上传 · 可选直连家庭桶 | 10 分钟一次性局域网配对码（X25519 + AES-256-GCM）；共享云端 AK/SK 需另行明确授权 | [家庭共享](docs/FAMILY_CLOUD.md) · [移动协议](docs/MOBILE_PROTOCOL.md) |

> **希望接入更多相册来源**（如 WebDAV、群晖 Synology Photos、百度网盘、OneDrive、Immich 导出、Backblaze B2）？<br />
> 欢迎提交 [新增数据源 Connector 提案](.github/ISSUE_TEMPLATE/new_connector.md)，或在 [GitHub Discussions](https://github.com/zhoushoujianwork/rollmori/discussions) 发起讨论，也可以直接向 [`core/pkg/source/`](core/pkg/source/) 贡献 Go 包。

---

## 60 秒只读快速体验

只需 **Go 1.25 或更高版本**，无需安装桌面端、无需配置云端密钥或手机，即可在仓库根目录运行只读扫描示例（将路径替换为你的测试照片文件夹）：

```sh
cd core
go test ./pkg/source/...
go run ./examples/source "/path/to/test-photos"
```

示例仅在内存中建立临时台账，输出已索引数量、新增数、重复数和示例资产 ID，退出后自动销毁，源目录保持原样。

### 在你自己的 Go 项目中直接复用数据源包

```go
package main

import (
	"context"

	"github.com/zhoushoujianwork/rollmori/core/pkg/source"
	"github.com/zhoushoujianwork/rollmori/core/pkg/source/local"
	"github.com/zhoushoujianwork/rollmori/core/pkg/source/yike"
)

func scanFamilyPhotos(ctx context.Context, diskDir, yikeDir string) error {
	c, err := source.Open(":memory:")
	if err != nil {
		return err
	}
	defer c.Close()

	for _, s := range []source.Scanner{
		local.Directory{Name: "移动硬盘", Path: diskDir},
		yike.Directory{Name: "一刻下载", Path: yikeDir},
	} {
		if _, err := s.Scan(ctx, c, nil); err != nil {
			return err
		}
	}
	return nil
}
```

持久化 SQLite 台账、对象存储扫描及跨模块引用方式请查看 [docs/SOURCE_PACKAGES.md](docs/SOURCE_PACKAGES.md) 和 [`core/examples/source/main.go`](core/examples/source/main.go)。

---

## 插件体系与开放扩展

影森提供**四类清晰的扩展接口**，方便社区按需贡献新相册源、打印机驱动、AI 工具链与移动端客户端：

### 1. 相册数据源插件（`core/pkg/source`）
- 在 `core/pkg/source/<provider>` 下实现纯 Go、CGO-free、支持取消的只读 `source.Scanner` 接口。
- 在 [`core/pkg/source/spec.go`](core/pkg/source/spec.go) 注册来源能力，并在 [`core/pkg/source/source_test.go`](core/pkg/source/source_test.go) 补充合成数据单测。
- 查看 [数据源集成指南](docs/SOURCE_PACKAGES.md) · [提交新数据源提案](.github/ISSUE_TEMPLATE/new_connector.md)。

### 2. 照片打印机设备插件（`core/pkg/photoprint`）
- 采用随 Core 编译分发的 Go 插件接口（`ID`、`Name`、`Discover`、`Print`），通过面向 `dev` 的 PR 审查合入，不提供从网络动态加载未签名二进制的入口，确保打印安全。
- 首个参考实现：**Canon SELPHY CP1500**（[`core/pkg/photoprint/selphy/`](core/pkg/photoprint/selphy/)），支持 Bonjour/IPP 发现、单张 JPEG 核验提交、任务终态回读、离线纸面预览、海报/生日模板及 ColorSync/ICC 调色。
- 查看 [照片打印与设备插件指南](docs/PHOTO_PRINTING.md) · [提交新打印机驱动提案](.github/ISSUE_TEMPLATE/new_printer.md)。

### 3. AI Agent 与 MCP 插件（`plugins/homeroll`）
- `homeroll-core mcp` 提供 38+ 强类型 **Model Context Protocol (MCP)** 工具，自动桥接正在运行的桌面端（`~/.homeroll/mcp/bridge.sock`）驱动实时 UI 视图，或无头直连本地 SQLite 台账。
- [`plugins/homeroll/`](plugins/homeroll/README.md) 内置 **Antigravity**、**Claude Code** 与 **Codex** 的插件清单、Skills 与安全规则。
- 连接后调用 `tools/list` 查看当前可用工具与实时 schema；如需在本地安装，可运行 `./install-plugin.sh`（会写入本机 Agent 配置，详见[开发检查](#开发与验证命令)）。

### 4. 开放移动端配对与上传协议（`docs/MOBILE_PROTOCOL.md`）
- 完整公开 `homeroll-pair://v1/lan` 的 X25519 + AES-256-GCM 局域网配对握手、Bearer 认证上传接口与归档覆盖 SSE 刷新事件，支持社区构建 iOS / Android / CLI 客户端。

---

## 核心功能与工作流

<details>
<summary><strong>外观、语言与快捷键</strong></summary>

在 macOS 按 `⌘,`（Windows 按 `Ctrl+,`）打开 **设置 → 外观**，可即时切换简体中文 / English / 跟随系统，以及浅色 / 深色 / 跟随系统主题。按 `Esc` 立即返回之前的视图与滚动位置。首次启动默认使用简体中文并跟随系统深浅色。

</details>

<details>
<summary><strong>归档同步、分层存储与自动本地归档</strong></summary>

- **本地 / 云端 / 双备份**：配置截图压缩与连拍优选规则，先预览再写入。双备份仅在本地和云端均有归档记录后才标记完成；中断后重新预览即可断点补齐。
- **分层归档与外置 SSD 中转盘**：支持「输入源 → 外置 SSD 中转待整理 → 本地/云端归档盘」三级布局，配合独立 `stage` / `finish` / `workspace_release` 确认流。详见 [docs/ARCHIVE_TIERS.md](docs/ARCHIVE_TIERS.md)。
- **本地自动归档**：在完整预览确认一次即可开启，影森运行时按小批次自动归档已入库和新增本地照片，自动遵守 10 GB / 50 GB 磁盘预留空间，绝不自动删除原片。
- **识别已有本地备份**：对既有备份盘进行双端 SHA-256 全量核验并登记（>50 MB 大视频支持可暂停、可断点恢复的后台核验），避免重复拷贝。
- **家庭空间**：跨电脑同步轻量台账快照（不含原片）；向手机共享家庭云端密钥为独立显式操作，详见 [docs/FAMILY_CLOUD.md](docs/FAMILY_CLOUD.md)。

</details>

<details>
<summary><strong>图库浏览、实况悬停与沉浸式播放器</strong></summary>

支持按年 / 月 / 日封面分组浏览、缩略图下按标签与来源快速筛选；悬停已验证的本地实况照片可静音预览动态画面（遵循系统「减弱动态效果」设置，绝不触发冷存储取回）；沉浸式大图查看器支持最高 4 倍缩放、单键快捷键（`I` 查看信息/OCR/编辑标签、`J`/`K` 或方向键切换）及视频倍速与进度控制。详见 [docs/PHOTO_VIEWING.md](docs/PHOTO_VIEWING.md)。

</details>

<details>
<summary><strong>探索图库（时间、地点与器材）</strong></summary>

在侧边栏进入 **探索**，可组合筛选年/月/日、拍摄地点、相机型号、镜头、媒体类型、横竖构图和时间来源。本地地点匹配基于 [GeoNames 数据（CC BY 4.0）](core/internal/places/NOTICE.md) 在 40 km 半径内离线运行；精确经纬度绝不上传至家庭快照或 AI 请求。

</details>

<details>
<summary><strong>重复项目核对与可逆恢复</strong></summary>

- **精确重复**：绿色标识默认保留路径（预览前可调整）。自动排除云端占位符、Apple 照片托管内部文件与连续帧序列（如 `frame_000267.jpg`）。确认后重新校验文件身份与双方 SHA-256，移入系统回收站或 `.HomeRoll-Trash`，支持单条与整批预览恢复。
- **视觉相似**：按 64 位 dHash 汉明距离分组展示，支持并排比对与局部优选标记，不影响原片与清理队列。

</details>

<details>
<summary><strong>端侧 AI 照片审阅、AI 搜图 Beta 与本机 Ollama</strong></summary>

- **Apple Vision 本地审阅（macOS）**：在本地统计人数（不做身份识别）、识别截图与画质告警，人工预览确认后再写入标签。
- **AI 搜图 Beta（Dev / Beta 构建）**：结合可选的[离线 SigLIP 2 模型](helpers/photo-index/README.md)与 Vision 检查实现语义搜图，支持按人物筛选且不改动原有标签。
- **本机 Ollama（`127.0.0.1:11434`）与 BYOK**：自动检测或启动本机 Ollama（macOS 14+ 支持免管理员安装官方签名版到 `~/Applications/Ollama.app`），启用视觉模型（如 `qwen2.5vl:3b`）时仅向本机发送重编码缩略图（长边 ≤560 px，不含文件名、路径和 OCR 文本）。

</details>

---

## 架构与仓库目录

```mermaid
flowchart LR
    Desktop["桌面端 UI (Tauri 2 + React)"] -->|本机回环 HTTP & SSE| Core["Go Core (无 CGO)"]
    CLI["CLI 与 MCP 服务"] --> Core
    Core -->|只读扫描| Sources["core/pkg/source/*"]
    Sources -->|读取| Inputs["本地目录 · PhotoKit · Takeout · 一刻 · S3/OSS"]
    Sources -->|建账| DB[("SQLite 台账")]
    Core -->|预览与确认| DB
    Core -->|确认提交| Printers["core/pkg/photoprint/*"]
    Phone["家庭手机端"] -->|X25519 局域网| Core
    Phone -->|显式共享邀请| Cloud["S3 / OSS / R2 / COS"]
    Core -->|确认写入| Archive["本地与云端归档"]
```

| 目录 | 职责说明 |
| --- | --- |
| [`core/`](core/) | 跨平台无 CGO 的 Go Core：SQLite 迁移、台账引擎、去重、分层归档、HTTP/SSE、CLI、MCP 与更新器 |
| [`core/pkg/source/`](core/pkg/source/) | 可独立引用的公共 Go 相册数据源包 |
| [`core/pkg/photoprint/`](core/pkg/photoprint/) | 照片打印机设备插件接口（内置 Canon SELPHY CP1500 驱动） |
| [`desktop/`](desktop/) | Tauri 2 + React + TypeScript 桌面壳与原生系统桥接 |
| [`helpers/`](helpers/) | macOS Swift `PhotoKit` / `Vision` 辅助程序与离线 `photo-index` 安装脚本 |
| [`plugins/homeroll/`](plugins/homeroll/) | Antigravity、Claude Code 与 Codex 的 MCP 配置、Skills 与安全规则 |
| [`docs/`](docs/README.md) | 架构设计、数据源 SDK、照片打印插件、家庭云信任模型、移动协议与发布签名文档 |
| [`tests/`](tests/) | 外部 Go 模块验证、8 阶段功能端到端测试、更新器校验与隐藏窗口视觉巡检 |

---

## 如何协作开发与贡献

非常欢迎社区共同完善影森——无论是新增相册数据源、照片打印机驱动、多语言文案、移动端兼容实现，还是文档与测试改进！

1. **先读 [CONTRIBUTING.md](CONTRIBUTING.md)** 与 [文档索引](docs/README.md)。
2. **基于 `dev` 分支开发**：所有 PR 请提交到 `dev`（`main` 仅用于已验收的带标签发布）。建议按任务拆分独立分支（`feat/`、`fix/`、`docs/`、`chore/`）与独立 Git worktree。
3. **AI 多智能体协作开发**：使用 Claude Code、Codex 或 Antigravity 参与贡献时，请遵循 [`AGENTS.md`](AGENTS.md)（`CLAUDE.md` 为其软链接）与 [`.agents/skills/`](.agents/skills/) 中的接口先行与验证约定。
4. **隐私保护**：提交 Issue、PR 或测试夹具时只使用合成图片、临时台账和假凭据，切勿附上真实家庭照片、邀请链接、Token 或云端密钥。

### 开发与验证命令

以下命令均在仓库根目录运行。[CI 工作流](.github/workflows/ci.yml) 在 macOS、Linux、Windows 上持续验证 Go Core，并在 macOS 上验证前端、Swift Helper、Tauri Rust、功能 E2E 与插件清单。

```sh
# 1. 文档链接、可移植路径与版本号对齐检查
make check-docs check-version

# 2. Go Core 竞态测试（Go 1.25+）与外部 Go 模块引用验证
(cd core && go test -race ./...)
python3 -B tests/test_source_module.py

# 3. 桌面前端单测、类型检查与构建（Node 22 + pnpm 10）
(cd desktop && pnpm install --frozen-lockfile)
make test-desktop

# 4. macOS 原生桥接、插件校验与功能 E2E（需 Xcode/Swift 与稳定版 Rust）
make build-swift check-tauri validate-plugin e2e-functional
```

> **关于影响本机环境的命令**：`./install-plugin.sh` 会安装 `homeroll-core` 并写入本机 Agent 配置；macOS 上的 `make install-dev-app` 会停止并替换 `/Applications/RollMori Dev.app`。这两项仅用于确认安装干净、已验证的 `dev` 构建；日常 UI 校验请遵循 [`.agents/skills/homeroll-verify/SKILL.md`](.agents/skills/homeroll-verify/SKILL.md) 的隔离隐藏窗口流程。

---

## 社区讨论、安全与开源协议

- **社区讨论与交流**：提问、分享你的 BYOS 备份方案、讨论新数据源或打印机支持，欢迎前往 [GitHub Discussions](https://github.com/zhoushoujianwork/rollmori/discussions)。
- **问题反馈与需求提案**：请使用 [Issue 模板](.github/ISSUE_TEMPLATE/config.yml)（[缺陷反馈](.github/ISSUE_TEMPLATE/bug_report.md) · [功能建议](.github/ISSUE_TEMPLATE/feature_request.md) · [新增数据源](.github/ISSUE_TEMPLATE/new_connector.md) · [新增打印机驱动](.github/ISSUE_TEMPLATE/new_printer.md)）。
- **安全漏洞上报**：请先阅读 [SECURITY.md](SECURITY.md)，不要在公开 Issue 中披露未修复漏洞或泄露密钥。
- **行为准则**：社区互动遵循 [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md)。
- **开源协议**：本仓库中的桌面端与 Go Core 代码基于 [MIT License](LICENSE) 开源。
