#!/usr/bin/env python3
"""Static site generator for RollMori official bilingual website (Cloudflare Pages ready).

Keeps video binaries strictly OUTSIDE the Git repository: pass --video-dir to copy
local web-compressed MP4/VTT/poster files into the gitignored site/dist/ at build time.

Usage:
  python3 site/build.py [out_dir] [--site-url https://rollmori.app] [--video-dir ~/Movies/RollMori-Media/tour-01]
"""
from __future__ import annotations
import argparse
import hashlib
import html
import json
import shutil
from pathlib import Path

SITE_DIR = Path(__file__).resolve().parent
REPO_ROOT = SITE_DIR.parent
GITHUB_URL = "https://github.com/zhoushoujianwork/rollmori"
RELEASES_URL = f"{GITHUB_URL}/releases"
ISSUES_URL = f"{GITHUB_URL}/issues"
TESTFLIGHT_TARGET = "https://testflight.apple.com/join/7tKVbtwB"

VERSION_DATA = json.loads((REPO_ROOT / "version.json").read_text(encoding="utf-8"))
APP_VERSION = VERSION_DATA.get("version", "0.10.0")
APP_BUILD = VERSION_DATA.get("build", 10)
RELEASE_NOTES = VERSION_DATA.get("release_notes", [])


CONTENT = {
    "en": {
        "html_lang": "en",
        "title": "RollMori — A family photo library you control",
        "desc": "Build one unique, deduplicated family photo library across old drives, Apple Photos, and cloud exports before AI curation. Free & MIT open source, no 24/7 server.",
        "nav_why": "Why RollMori",
        "nav_tour": "Inside the App",
        "nav_compare": "Compare",
        "nav_guides": "Guides",
        "nav_download": "Get RollMori",
        "nav_changelog": "Changelog",
        "lang_switch_label": "中文",
        "lang_switch_href": "/zh/",
        "eyebrow": 'RollMori · Open-source desktop app',
        "h1": 'Give every family photo <span class="accent">a place to call home.</span>',
        "hero_sub": 'Bring family photos from old drives, Apple Photos and cloud exports into one library. Find duplicates without changing your originals, then back up to a drive or storage account you control.',
        "cta_download": "Build from source",
        "cta_github": "View Source on GitHub",
        "hero_meta": [
            "100% Read-Only Sources",
            "No 24/7 Server Required",
            "Zero Telemetry · Local SQLite",
            "Built-in MCP for Claude & Codex",
        ],
        "mode_video": "Watch the product tour",
        "mode_shot": "Live App Runtime",
        "video_file": "/assets/video/story-en.mp4",
        "vtt_file": "/assets/video/story-en.vtt",
        "poster_file": "/assets/video/poster-en.webp",
        "hero_shot": "/assets/screens/library-en.webp",
        "connectors": [
            ("Apple Photos", "Native Swift PhotoKit read-only index; never touches .photoslibrary."),
            ("Drives & Folders", "External hard drives, SD cards & local folders with streaming SHA-256."),
            ("S3 / R2 / OSS / COS", "Native SigV4 scanning, dual-backup archiving & family catalog sync."),
            ("Google Photos", "Takeout sidecar date recovery & official append-only album upload."),
            ("YiKe Export", "Export folder import with compressed-copy downranking & date recovery."),
        ],
        "why_tag": "The Real Problem",
        "why_h2": "Why AI photo cleanup failed—and the right order",
        "why_p": "Asking AI to clean hundreds of gigabytes of overlapping backups fails every time: auto-delete is too risky, and confirming every file by hand never ends.",
        "why_cards": [
            (
                "01",
                "Build one unique catalog first",
                "Scan every drive, Apple Photos library, and cloud export strictly read-only. RollMori hashes every byte, recovers earliest capture dates, and records which family member's device each copy came from.",
            ),
            (
                "02",
                "Let AI work on clean, unique data",
                "Once exact copies and crushed 48 KB chat exports are separated from originals, plug in local Apple Vision / Ollama or your own cloud model to tag scenes and filter blurry clutter safely.",
            ),
            (
                "03",
                "Own your archive—skip subscriptions",
                "Archive straight to your own external drive, optionally mirror to cheap S3 / R2 / Aliyun OSS dual backup, and sync the lightweight family catalog across Mac, Windows, and Linux.",
            ),
        ],
        "tour_tag": "Product tour",
        "tour_h2": "Organize family photos in RollMori",
        "tour_p": f"Explore RollMori v{APP_VERSION} with a sample library. Click any image to zoom.",
        "tour_tabs": [
            (
                "Dual-Backup Flow",
                "Built-in Dual-Backup Flow & 10-Photo Dry-Run Trial",
                "Choose Local Drive, your own S3/R2/OSS bucket, or Both. RollMori visualizes the live sync path and lets you preview a 10-photo dry-run trial before writing a single byte.",
                "/assets/screens/archive-flow-en.webp",
            ),
            (
                "Read-Only Sources",
                "Multi-Source Dashboard & Read-Only Connectors",
                "See total indexed files vs. unique photos retained vs. duplicates merged across Dad's drives, Mom's exports, Apple Photos, and object storage—every source stays strictly read-only.",
                "/assets/screens/sources-en.webp",
            ),
            (
                "Family Provenance",
                "Earliest Date, SHA-256 & Device Provenance",
                "Click any photo to inspect every verified copy across drives and exports with SHA-256 confirmation and exact folder paths—no guesswork before organizing.",
                "/assets/screens/provenance-en.webp",
            ),
            (
                "Exact & Visual Dedupe",
                "Byte-Exact SHA-256 & Visual Similarity Review",
                "Separate identical copies from compressed re-saves automatically. Preview every cleanup group before moving redundant local copies to reversible Trash.",
                "/assets/screens/dedupe-en.webp",
            ),
            (
                "AI Curation",
                "Local Vision, Ollama & Built-in MCP Server",
                "Run on-device Vision/Ollama photo review or connect Claude Code, Codex, and Antigravity via RollMori's built-in local MCP server without uploading originals.",
                "/assets/screens/ai-en.webp",
            ),
            (
                "Family Sync",
                "Serverless BYOS Multi-Device Family Sync",
                "Point your own S3, R2, or OSS bucket to sync lightweight family catalog snapshots across Mac, Windows, and Linux—no always-on NAS or Docker stack to maintain.",
                "/assets/screens/family-en.webp",
            ),
        ],
        "guides_tag": "Practical Guides",
        "guides_h2": "Deep dives on safe photo consolidation",
        "guides_p": "Step-by-step architecture guides written from real multi-hundred-gigabyte family migrations.",
        "guide_cards": [
            (
                "Backup Architecture",
                "Back up 500 GB of family photos without cloud plans or a 24/7 NAS",
                "How to pair an affordable external drive with optional Cloudflare R2 / Aliyun OSS dual backup and verify with a 10-photo dry-run trial.",
                "/guides/byos-backup.html",
                "Read backup guide →",
            ),
            (
                "Deduplication & AI",
                "Why letting AI auto-delete photos fails—and the right two-step workflow",
                "Why deterministic SHA-256 + visual grouping must come before AI quality review, and how device provenance prevents accidental loss.",
                "/guides/safe-dedupe.html",
                "Read dedupe guide →",
            ),
        ],
        "cmp_tag": "Honest Comparison",
        "cmp_h2": "How RollMori fits alongside Immich, PhotoPrism & Cloud Plans",
        "cmp_p": "RollMori isn't trying to replace a 24/7 web gallery server—it's built for families who want a clean, local-first master library without running home infrastructure.",
        "cmp_cols": ["Capability", "RollMori (MIT)", "Immich / PhotoPrism", "iCloud / Cloud Plans"],
        "cmp_rows": [
            ("Requires 24/7 server / Docker", ("No — desktop local-first", "yes"), ("Yes — always-on host", "no"), ("Vendor cloud", "no")),
            ("Bring Your Own Storage (S3/R2/OSS)", ("Native SigV4 + Dual Backup", "yes"), ("Local / mounted disk", "no"), ("Locked to vendor", "no")),
            ("Strictly read-only source scanning", ("100% read-only + native PhotoKit", "yes"), ("Upload / external mount", "no"), ("Syncs & mutates", "no")),
            ("10-photo dry-run trial before write", ("Built-in Plan → Review → Apply", "yes"), ("No", "no"), ("No", "no")),
            ("Multi-device family provenance", ("Labels member & device per copy", "yes"), ("Per-user accounts", "no"), ("Limited", "no")),
            ("Recurring subscription fee", ("$0 forever (MIT)", "yes"), ("$0 self-hosted (+ hardware)", "yes"), ("Monthly / annual tier", "no")),
        ],
        "dl_tag": "Get Started Free",
        "dl_h2": "Get RollMori",
        "dl_p": "Pure-Go core + Tauri 2 native desktop app. Free forever under the MIT License.",
        "dl_mac_title": "macOS (Apple Silicon & Intel)",
        "dl_mac_desc": "Build the desktop app from source on macOS 13 or later. A prebuilt installer is not yet available.",
        "dl_mac_btn": "macOS build guide",
        "dl_win_title": "Windows & Linux / Build from Source",
        "dl_win_desc": "Build the Go core from source. Check GitHub Releases for future desktop installers.",
        "dl_win_btn": "Check release status",
        "dl_ios_title": 'iOS beta · HomeRoll in TestFlight',
        "dl_ios_badge": "Public Beta · Review in progress",
        "dl_ios_desc": "Transfer new iPhone photos over local Wi-Fi straight into your Mac inbox—preserving EXIF and device labels with no cloud middleman.",
        "dl_ios_btn": "View iOS beta status",
        "dl_ios_note": "Up to 100 testers can join after Apple approves the build. Scan the code or open TestFlight to check availability.",
        "dl_privacy_title": "Zero Telemetry. Strictly Local-First.",
        "dl_privacy_desc": "RollMori stores your ledger in a local SQLite database and never phones home with analytics or photo metadata. Outbound connections go only to endpoints you configure (your S3/R2/OSS bucket, optional AI provider, or GitHub Releases update check).",
        "dl_privacy_link": "Read full Privacy Policy →",
        "faq_tag": "FAQ",
        "faq_h2": "Common questions before you scan",
        "faqs": [
            (
                "Will RollMori modify or delete files inside my Apple Photos library or old hard drives?",
                "No. Every source connector is strictly read-only. On macOS, RollMori reads Apple Photos through a native Swift PhotoKit helper and never touches .photoslibrary internals. Cleanup only moves explicitly confirmed redundant local copies to reversible system Trash.",
            ),
            (
                "Why not just run Immich?",
                "Immich is fantastic if you want a 24/7 self-hosted web gallery and enjoy maintaining Docker/Postgres. RollMori is for people who want to unify scattered drives, Apple Photos, Takeout, and cloud exports into one clean local archive + optional cheap S3/R2 backup without keeping a server online.",
            ),
            (
                "Does RollMori require a paid AI API key?",
                "No. All scanning, earliest-date recovery, SHA-256 exact dedupe, visual similarity grouping, local/S3 dual archiving, and family catalog sync run 100% offline with zero AI cost. Optional local Vision/Ollama or cloud AI curation is strictly opt-in.",
            ),
            (
                "What if macOS Gatekeeper warns on an early preview build?",
                "Developer ID signing & Apple Notarization are wired into the release pipeline. If you install an unsigned preview build, verify its SHA-256 from GitHub Releases and open it via Right-Click → Open on first launch.",
            ),
        ],
        "foot_copy": f"RollMori v{APP_VERSION} · MIT Open Source · Local-First Family Photo Hub",
        "privacy_href": "/privacy.html",
        "privacy_label": "Privacy",
        "changelog_href": "/changelog.html",
    },
    "zh": {
        "html_lang": "zh-CN",
        "title": "RollMori 影森 — 全家的照片，自己保管",
        "desc": "先用只读扫描把旧硬盘、苹果相册和各家网盘聚拢归一，建出真正的唯一照片库，再接入 AI 筛质量、告别网盘会员并全家共享。MIT 开源免费，无需 24 小时服务器。",
        "nav_why": "为什么做",
        "nav_tour": "界面导览",
        "nav_compare": "方案对比",
        "nav_guides": "实战指南",
        "nav_download": "获取方式",
        "nav_changelog": "更新日志",
        "lang_switch_label": "English",
        "lang_switch_href": "/",
        "eyebrow": '影森 RollMori · 桌面端免费开源',
        "h1": '让每一张照片，<br><span class="accent">都有归处。</span>',
        "hero_sub": '把旧硬盘、苹果相册和网盘里的家庭照片放在一起看。只读扫描找出重复照片，保留原片，再备份到你自己的硬盘或云存储。',
        "cta_download": "从源码构建",
        "cta_github": "查看 GitHub 开源源码",
        "hero_meta": [
            "源盘与图库 100% 只读",
            "无需 24 小时 NAS / 服务器",
            "零埋点遥测 · 本地 SQLite 台账",
            "内置 MCP 接入 Claude / Codex",
        ],
        "mode_video": "观看产品演示",
        "mode_shot": "查看产品界面",
        "video_file": "/assets/video/story-zh.mp4",
        "vtt_file": "/assets/video/story-zh.vtt",
        "poster_file": "/assets/video/poster-zh.webp",
        "hero_shot": "/assets/screens/library-zh.webp",
        "connectors": [
            ("Mac 苹果相册", "原生 Swift PhotoKit 只读索引系统图库，绝不触碰 .photoslibrary 内部。"),
            ("本地与外接硬盘", "旧移动硬盘、相机卡与本机目录只读流式计算 SHA-256 与视觉指纹。"),
            ("OSS / R2 / COS / S3", "原生 SigV4 只读扫描、本地云端双备份与轻量家庭台账同步。"),
            ("Google Photos", "支持 Takeout sidecar 还原真实拍摄日期及官方追加相册上传。"),
            ("一刻相册导出", "自动识别导出的压缩副本并降权，优先保留高画质原图。"),
        ],
        "why_tag": "真实痛点与解法",
        "why_h2": "为什么让 AI 直接整理会失败？顺序对了才稳",
        "why_p": "面对几百 G 重复照片，直接放手让 AI 删不敢，逐张人工确认又根本点不完。RollMori 先用工程手段建出唯一底账，再把 AI 放在对的位置。",
        "why_cards": [
            (
                "01",
                "先聚拢归一，建「唯一照片库」",
                "只读扫描旧硬盘、苹果相册、Takeout 与一刻导出，计算字节哈希、找回最早真实拍摄时间，并清清楚楚标出每一份来自哪位家人、哪台设备。",
            ),
            (
                "02",
                "基于唯一数据，再让 AI 优中选优",
                "先剥离完全重复的副本和被压糊的 48 KB 缩略图，再按需接入本机 Vision / Ollama 或自有模型审图打标，筛掉模糊杂图，把美好的瞬间留下来。",
            ),
            (
                "03",
                "告别多平台会员，本地 + 云端双保险",
                "不必再给一堆网盘交年费会员。直接归档到本地大硬盘，保险起见配一个自有 OSS / R2 / S3 做双备份，多台电脑共享台账，不用 24 小时开机。",
            ),
        ],
        "tour_tag": "产品导览",
        "tour_h2": "在 RollMori 里整理家庭照片",
        "tour_p": f"以下是 RollMori v{APP_VERSION} 使用演示数据的界面。点击图片可放大查看。",
        "tour_tabs": [
            (
                "双备份流程",
                "归档同步 · 内置双备份流程与 10 张试归档",
                "自由选择本地外接盘、自有 S3/R2/OSS 云端或双备份。在同步路径图中核对目标，先跑最多 10 张试归档预览，确认前绝不写一字节。",
                "/assets/screens/archive-flow-zh.webp",
            ),
            (
                "只读输入源看板",
                "输入源数据看板 · 各源贡献与重复率一目了然",
                "接入爸爸的旧硬盘、妈妈的导出包、苹果相册与对象存储，实时算清总数据、唯一照片留存率与已去重合并量，全程只读不改原文件。",
                "/assets/screens/sources-zh.webp",
            ),
            (
                "家人设备溯源",
                "文件位置与归档 · 找回最早时间并核对 SHA-256",
                "点开任意照片即可追溯它在多块硬盘与云端导出中的全部位置，绿色 SHA-256 一致校验清清楚楚，整理前不用靠猜。",
                "/assets/screens/provenance-zh.webp",
            ),
            (
                "精确与相似去重",
                "去重清理 · 完全相同与画面相似分开核对",
                "自动识别字节完全一致的重复项与画质缩水的压缩副本，优先保留高清主本；清理前必须先预览确认，且仅移入可恢复废纸篓。",
                "/assets/screens/dedupe-zh.webp",
            ),
            (
                "AI 参谋与 MCP",
                "AI 助手 · 本地视觉模型与原生 MCP 工具",
                "在唯一照片库之上按需启用本机模型审图打标，或通过内置 MCP 连接 Claude Code / Codex / Antigravity，原图始终留在本地。",
                "/assets/screens/ai-zh.webp",
            ),
            (
                "家庭多端共享",
                "家庭空间 · 自带对象存储同步台账，全家共享",
                "绑定自己的阿里云 OSS、Cloudflare R2 或 S3 桶，在家里 Mac、Windows、Linux 间双向合并轻量台账，无需维护 24 小时服务器。",
                "/assets/screens/family-zh.webp",
            ),
        ],
        "guides_tag": "实战指南",
        "guides_h2": "几百 G 家庭照片安全整理实战文档",
        "guides_p": "从真实家庭照片大迁徙沉淀出来的操作手册，不讲黑话、按步照做即可。",
        "guide_cards": [
            (
                "双备份归档",
                "告别网盘会员与 24 小时 NAS：用本地大硬盘 + 自有 OSS/R2 搭建双备份",
                "详解如何搭配一块本地归档盘与廉价对象存储，先用 10 张试归档验证再平滑落盘。",
                "/zh/guides/byos-backup.html",
                "阅读双备份指南 →",
            ),
            (
                "去重与 AI 审图",
                "为什么直接让 AI 整理几百 G 照片总会翻车？先唯一去重再 AI 审图",
                "拆解如何先靠 SHA-256 与视觉聚类建立唯一照片库、保留家人设备溯源，再让 AI 筛掉糊图。",
                "/zh/guides/safe-dedupe.html",
                "阅读去重与 AI 指南 →",
            ),
        ],
        "cmp_tag": "客观定位对比",
        "cmp_h2": "RollMori 与 Immich / PhotoPrism / 网盘会员怎么选？",
        "cmp_p": "如果你喜欢折腾 24 小时在线的 Docker 相册服务，Immich 很棒；如果你只想省心把家里几百 G 照片理成唯一主库，RollMori 更轻更稳。",
        "cmp_cols": ["核心维度", "RollMori（MIT 开源）", "Immich / PhotoPrism", "iCloud / 网盘会员"],
        "cmp_rows": [
            ("是否需要 24 小时服务器", ("不需要 · 本地桌面优先", "yes"), ("需要常开主机 / Docker", "no"), ("依赖厂商云端", "no")),
            ("自带对象存储（OSS/R2/S3）", ("原生 SigV4 + 本地云端双备份", "yes"), ("偏本地挂载存储", "no"), ("绑定单一云厂商", "no")),
            ("源盘与苹果相册保护", ("100% 只读 + 原生 PhotoKit", "yes"), ("上传或外部卷挂载", "no"), ("双向同步易误删", "no")),
            ("10 张试归档先验后写", ("内置 Plan → Review → Apply", "yes"), ("无", "no"), ("无", "no")),
            ("多端来源与家人标注", ("每份副本记录设备与原路径", "yes"), ("按账户隔离", "no"), ("支持有限", "no")),
            ("长期订阅成本", ("永久免费（MIT 协议）", "yes"), ("开源免费（含自建运维）", "yes"), ("按月/年持续付费", "no")),
        ],
        "dl_tag": "免费开源获取",
        "dl_h2": "获取 RollMori",
        "dl_p": "纯 Go 无 CGO 核心 + Tauri 2 原生跨端桌面应用，MIT 协议永久免费。",
        "dl_mac_title": "macOS（Apple Silicon / Intel）",
        "dl_mac_desc": "目前需在 macOS 13 或更高版本上从源码构建，暂未提供安装包。",
        "dl_mac_btn": "查看 macOS 构建步骤",
        "dl_win_title": "Windows / Linux 与源码构建",
        "dl_win_desc": "目前可从源码构建 Go 核心。桌面安装包发布后可在 GitHub Releases 获取。",
        "dl_win_btn": "查看发布进度",
        "dl_ios_title": 'iOS 公测 · TestFlight 中仍显示 HomeRoll',
        "dl_ios_badge": "公测限额 100 人 · Build 2 外测审核中",
        "dl_ios_desc": "在家通过局域网把 iPhone 新拍照片直传到 Mac 收件箱，保留原图 EXIF 与设备来源标注，不经第三方云中转。",
        "dl_ios_btn": "查看 iOS 公测状态",
        "dl_ios_note": "苹果审核通过后开放 100 个名额。扫码或点击按钮，在 TestFlight 查看是否可以加入。",
        "dl_privacy_title": "零埋点遥测 · 原图不出家门",
        "dl_privacy_desc": "照片台账完全存在你本机的 SQLite 数据库中，RollMori 不收集任何使用统计、账号信息或照片元数据。程序仅在你明确配置后访问你自己的对象存储、AI 接口或 GitHub Releases 检查更新。",
        "dl_privacy_link": "查看完整隐私说明 →",
        "faq_tag": "常见问题",
        "faq_h2": "开始整理前，大家最关心的 4 个问题",
        "faqs": [
            (
                "扫描我的苹果相册或老移动硬盘，会不会改动或删坏原文件？",
                "绝不会。所有输入源均严格只读。macOS 上通过苹果官方 Swift PhotoKit 接口只读索引系统图库，绝不触碰 .photoslibrary 内部文件；去重清理也必须经你逐项预览确认，且仅移入系统可恢复废纸篓。",
            ),
            (
                "我已经有了 NAS / Immich，还需要 RollMori 吗？",
                "如果你不想维护 24 小时开机的 Docker 服务，或希望先在本地把散落多年的移动硬盘、一刻相册、Google Takeout、苹果相册做一次彻底的只读盘点与去重归一，RollMori 可以作为最稳的前置归档中枢。",
            ),
            (
                "一定要买 AI API Key 才能用吗？",
                "完全不需要。多源只读扫描、最早时间找回、SHA-256 精确去重、画面相似对比、本地/云端双备份和家庭台账同步全部 100% 本地免费运行；本机或云端 AI 审图完全按需可选。",
            ),
            (
                "macOS 首次打开如果提示「无法验证开发者」怎么办？",
                "正式版签名公证已规划接入发布流水线。体验早期未公证版本时，可在 GitHub Releases 核对 SHA-256 校验值，首次通过「右键点击应用 → 打开」放行即可。",
            ),
        ],
        "foot_copy": f"RollMori v{APP_VERSION} · MIT 开源协议 · 本地优先家庭照片中枢",
        "privacy_href": "/zh/privacy.html",
        "privacy_label": "隐私说明",
        "changelog_href": "/zh/changelog.html",
    },
}


def nav_header(lang: str, is_subpage: bool = False) -> str:
    c = CONTENT[lang]
    base = "/zh/" if lang == "zh" else "/"
    prefix = base if is_subpage else ""
    alt_href = c["lang_switch_href"]
    return f"""  <header class="nav">
    <div class="wrap nav-in">
      <a class="brand" href="{base}">
        <img src="/assets/rollmori.svg" alt="RollMori" />
        <span>RollMori</span>
      </a>
      <nav class="nav-links" aria-label="Primary">
        <a href="{prefix}#why">{html.escape(c["nav_why"])}</a>
        <a href="{prefix}#tour">{html.escape(c["nav_tour"])}</a>
        <a href="{prefix}#guides">{html.escape(c["nav_guides"])}</a>
        <a href="{prefix}#compare">{html.escape(c["nav_compare"])}</a>
        <a href="{c["changelog_href"]}">{html.escape(c["nav_changelog"])}</a>
      </nav>
      <div class="nav-actions">
        <a class="lang-pill" href="{alt_href}" data-keep-ref>{html.escape(c["lang_switch_label"])}</a>
        <a class="btn btn-primary btn-sm" href="{prefix}#download">{html.escape(c["nav_download"])}</a>
      </div>
    </div>
  </header>"""


def page_footer(lang: str) -> str:
    c = CONTENT[lang]
    return f"""  <footer>
    <div class="wrap foot-in">
      <div>{html.escape(c["foot_copy"])}</div>
      <div class="foot-links">
        <a href="{GITHUB_URL}" target="_blank" rel="noopener">GitHub</a>
        <a href="{RELEASES_URL}" target="_blank" rel="noopener">Releases</a>
        <a href="{ISSUES_URL}" target="_blank" rel="noopener">Issues</a>
        <a href="{c["changelog_href"]}">{html.escape(c["nav_changelog"])}</a>
        <a href="{c["privacy_href"]}">{html.escape(c["privacy_label"])}</a>
        <a href="{c["lang_switch_href"]}" data-keep-ref>{html.escape(c["lang_switch_label"])}</a>
      </div>
    </div>
  </footer>"""


def render_home(lang: str, site_url: str, has_video: bool) -> str:
    c = CONTENT[lang]
    canonical = f"{site_url}/" if lang == "en" else f"{site_url}/zh/"
    og_img = f"{site_url}/assets/og-{lang}.png"
    first_tab = c["tour_tabs"][0]
    clone_cmd = "git clone https://github.com/zhoushoujianwork/rollmori.git"
    copied_label = "已复制" if lang == "zh" else "Copied"
    copy_label = "复制" if lang == "zh" else "Copy"

    ld_json = json.dumps({
        "@context": "https://schema.org",
        "@type": "SoftwareApplication",
        "name": "RollMori",
        "applicationCategory": "MultimediaApplication",
        "operatingSystem": "macOS, Windows, Linux",
        "softwareVersion": APP_VERSION,
        "license": "https://opensource.org/licenses/MIT",
        "offers": {"@type": "Offer", "price": "0", "priceCurrency": "USD"},
        "url": canonical,
        "codeRepository": GITHUB_URL,
        "codeRepository": GITHUB_URL,
        "description": c["desc"],
    }, ensure_ascii=False)

    meta_items = "".join(f"<span>✓ {html.escape(m)}</span>" for m in c["hero_meta"])
    connectors_html = "".join(
        f'<div class="conn-item"><strong>{html.escape(n)}</strong><span>{html.escape(d)}</span></div>'
        for n, d in c["connectors"]
    )
    why_cards = "".join(
        f'<div class="card"><span class="card-num">{num}</span><h3>{html.escape(t)}</h3><p>{html.escape(d)}</p></div>'
        for num, t, d in c["why_cards"]
    )
    tour_tabs = "".join(
        f'<button type="button" class="tour-tab{" active" if i == 0 else ""}" role="tab" '
        f'aria-selected="{"true" if i == 0 else "false"}" data-tour-tab '
        f'data-title="{html.escape(title)}" data-desc="{html.escape(desc)}" data-img="{img}">'
        f'{html.escape(label)}</button>'
        for i, (label, title, desc, img) in enumerate(c["tour_tabs"])
    )
    guide_cards = "".join(
        f'<a class="guide-card-link" href="{href}" data-keep-ref>'
        f'<span class="sec-tag" style="margin-bottom:4px;">{html.escape(tag)}</span>'
        f'<h3>{html.escape(title)}</h3><p>{html.escape(desc)}</p><span class="more">{html.escape(cta)}</span></a>'
        for tag, title, desc, href, cta in c["guide_cards"]
    )
    cmp_head = "".join(
        ('<th class="hl">' if i == 1 else "<th>") + html.escape(col) + "</th>"
        for i, col in enumerate(c["cmp_cols"])
    )
    cmp_rows = "".join(
        "<tr>"
        f"<td><strong>{html.escape(row[0])}</strong></td>"
        f'<td class="hl"><span class="{row[1][1]}">{html.escape(row[1][0])}</span></td>'
        f'<td><span class="{row[2][1]}">{html.escape(row[2][0])}</span></td>'
        f'<td><span class="{row[3][1]}">{html.escape(row[3][0])}</span></td>'
        "</tr>"
        for row in c["cmp_rows"]
    )
    faqs_html = "".join(
        f"<details><summary>{html.escape(q)}</summary><p>{html.escape(a)}</p></details>"
        for q, a in c["faqs"]
    )

    if has_video:
        hero_media_html = f"""        <div class="hero-media">
          <div class="media-switch" role="tablist">
            <button type="button" class="active" data-hero-mode="shot">{html.escape(c["mode_shot"])}</button>
            <button type="button" data-hero-mode="video">{html.escape(c["mode_video"])}</button>
          </div>
          <div id="hero-shot-panel" class="frame-box">
            <img class="zoomable" src="{c["hero_shot"]}" alt="RollMori v{APP_VERSION} unified family photo timeline" width="1600" height="875" fetchpriority="high" />
          </div>
          <div id="hero-video-panel" class="frame-box hidden">
            <video controls preload="metadata" playsinline poster="{c["poster_file"]}">
              <source src="{c["video_file"]}" type="video/mp4" />
              <track kind="subtitles" srclang="{c["html_lang"]}" src="{c["vtt_file"]}" default />
            </video>
          </div>
        </div>"""
    else:
        hero_media_html = f"""        <div class="hero-media">
          <div id="hero-shot-panel" class="frame-box">
            <img class="zoomable" src="{c["hero_shot"]}" alt="RollMori v{APP_VERSION} unified family photo timeline" width="1600" height="875" fetchpriority="high" />
          </div>
        </div>"""

    return f"""<!DOCTYPE html>
<html lang="{c["html_lang"]}">
<head>
  <meta charset="UTF-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1.0" />
  <title>{html.escape(c["title"])}</title>
  <meta name="description" content="{html.escape(c["desc"])}" />
  <link rel="canonical" href="{canonical}" />
  <link rel="alternate" hreflang="en" href="{site_url}/" />
  <link rel="alternate" hreflang="zh-Hans" href="{site_url}/zh/" />
  <link rel="alternate" hreflang="x-default" href="{site_url}/" />
  <link rel="icon" type="image/svg+xml" href="/assets/rollmori.svg" />
  <link rel="icon" type="image/png" href="/assets/favicon.png" />
  <link rel="apple-touch-icon" href="/assets/apple-touch-icon.png" />
  <meta property="og:type" content="website" />
  <meta property="og:title" content="{html.escape(c["title"])}" />
  <meta property="og:description" content="{html.escape(c["desc"])}" />
  <meta property="og:url" content="{canonical}" />
  <meta property="og:image" content="{og_img}" />
  <meta property="og:image:width" content="1200" />
  <meta property="og:image:height" content="630" />
  <meta name="twitter:card" content="summary_large_image" />
  <meta name="twitter:title" content="{html.escape(c["title"])}" />
  <meta name="twitter:description" content="{html.escape(c["desc"])}" />
  <meta name="twitter:image" content="{og_img}" />
  <link rel="stylesheet" href="/style.css" />
  <script type="application/ld+json">{ld_json}</script>
</head>
<body>
{nav_header(lang, is_subpage=False)}

  <main>
    <section class="hero">
      <div class="wrap">
        <div class="eyebrow">{html.escape(c["eyebrow"])}</div>
        <h1>{c["h1"]}</h1>
        <p class="hero-sub">{html.escape(c["hero_sub"])}</p>
        <div class="hero-cta">
          <a class="btn btn-primary" href="{GITHUB_URL}#quickstart" target="_blank" rel="noopener" data-keep-ref>{html.escape(c["cta_download"])}</a>
          <a class="btn btn-secondary" href="#ios-beta">{html.escape(c["dl_ios_btn"])}</a>
          <a class="btn btn-secondary" href="{GITHUB_URL}" target="_blank" rel="noopener" data-keep-ref>{html.escape(c["cta_github"])}</a>
        </div>
        <div class="hero-meta">{meta_items}</div>
{hero_media_html}
        <div class="conn-strip">{connectors_html}</div>
      </div>
    </section>

    <section id="why" class="section-alt">
      <div class="wrap">
        <div class="sec-head">
          <span class="sec-tag">{html.escape(c["why_tag"])}</span>
          <h2>{html.escape(c["why_h2"])}</h2>
          <p>{html.escape(c["why_p"])}</p>
        </div>
        <div class="grid-3">{why_cards}</div>
      </div>
    </section>

    <section id="tour">
      <div class="wrap">
        <div class="sec-head">
          <span class="sec-tag">{html.escape(c["tour_tag"])}</span>
          <h2>{html.escape(c["tour_h2"])}</h2>
          <p>{html.escape(c["tour_p"])}</p>
        </div>
        <div class="tour-tabs" role="tablist">{tour_tabs}</div>
        <div class="tour-stage">
          <div class="tour-caption">
            <h3 id="tour-title">{html.escape(first_tab[1])}</h3>
            <p id="tour-desc">{html.escape(first_tab[2])}</p>
          </div>
          <div class="tour-img-wrap">
            <img id="tour-img" class="zoomable" src="{first_tab[3]}" alt="{html.escape(first_tab[1])}" width="1600" height="875" loading="lazy" />
          </div>
        </div>
      </div>
    </section>

    <section id="guides" class="section-alt">
      <div class="wrap">
        <div class="sec-head">
          <span class="sec-tag">{html.escape(c["guides_tag"])}</span>
          <h2>{html.escape(c["guides_h2"])}</h2>
          <p>{html.escape(c["guides_p"])}</p>
        </div>
        <div class="grid-2">{guide_cards}</div>
      </div>
    </section>

    <section id="compare">
      <div class="wrap">
        <div class="sec-head">
          <span class="sec-tag">{html.escape(c["cmp_tag"])}</span>
          <h2>{html.escape(c["cmp_h2"])}</h2>
          <p>{html.escape(c["cmp_p"])}</p>
        </div>
        <div class="table-wrap">
          <table>
            <thead><tr>{cmp_head}</tr></thead>
            <tbody>{cmp_rows}</tbody>
          </table>
        </div>
      </div>
    </section>

    <section id="download" class="section-alt">
      <div class="wrap">
        <div class="sec-head">
          <span class="sec-tag">{html.escape(c["dl_tag"])}</span>
          <h2>{html.escape(c["dl_h2"])}</h2>
          <p>{html.escape(c["dl_p"])}</p>
        </div>
        <div class="grid-3">
          <div class="card">
            <h3>{html.escape(c["dl_mac_title"])}</h3>
            <p>{html.escape(c["dl_mac_desc"])}</p>
            <div style="margin-top:18px;">
              <a class="btn btn-primary btn-sm" href="{GITHUB_URL}#quickstart" target="_blank" rel="noopener" data-keep-ref>{html.escape(c["dl_mac_btn"])}</a>
            </div>
            <div class="pill-list">
              <span class="pill">macOS 13+</span>
              <span class="pill">Apple Silicon &amp; Intel</span>
              <span class="pill">Read-Only PhotoKit</span>
            </div>
          </div>
          <div class="card" id="ios-beta">
            <span class="status-pill">{html.escape(c["dl_ios_badge"])}</span>
            <h3>{html.escape(c["dl_ios_title"])}</h3>
            <p>{html.escape(c["dl_ios_desc"])}</p>
            <div class="ios-row">
              <div class="qr-card">
                <img src="/assets/testflight-qr.svg" alt="QR code for RollMori iOS TestFlight (/testflight)" width="84" height="84" />
              </div>
              <div class="ios-meta">
                <a class="btn btn-primary btn-sm" href="/testflight" target="_blank" rel="noopener">{html.escape(c["dl_ios_btn"])}</a>
                <p class="ios-note">{html.escape(c["dl_ios_note"])}</p>
                <a href="/ios-support/" lang="zh-Hans">{"iOS 隐私与支持" if lang == "zh" else "iOS privacy and support (中文)"}</a>
              </div>
            </div>
          </div>
          <div class="card">
            <h3>{html.escape(c["dl_win_title"])}</h3>
            <p>{html.escape(c["dl_win_desc"])}</p>
            <div style="margin-top:18px;">
              <a class="btn btn-secondary btn-sm" href="{RELEASES_URL}" target="_blank" rel="noopener" data-keep-ref>{html.escape(c["dl_win_btn"])}</a>
            </div>
            <div class="code-box">
              <code>{clone_cmd}</code>
              <button type="button" class="copy-btn" data-copy="{clone_cmd}" data-copied="{copied_label}">{copy_label}</button>
            </div>
          </div>
        </div>
        <div class="card" style="margin-top:22px;background:#fff;">
          <h3>{html.escape(c["dl_privacy_title"])}</h3>
          <p style="margin-top:6px;">{html.escape(c["dl_privacy_desc"])}</p>
          <p style="margin-top:12px;"><a href="{c["privacy_href"]}" style="color:var(--rose);font-weight:700;">{html.escape(c["dl_privacy_link"])}</a></p>
        </div>
      </div>
    </section>

    <section id="faq">
      <div class="wrap">
        <div class="sec-head">
          <span class="sec-tag">{html.escape(c["faq_tag"])}</span>
          <h2>{html.escape(c["faq_h2"])}</h2>
        </div>
        <div class="faq">{faqs_html}</div>
      </div>
    </section>
  </main>

{page_footer(lang)}
  <script src="/app.js" defer></script>
</body>
</html>
"""


def render_subpage(lang: str, title: str, desc: str, canonical: str, body_html: str) -> str:
    is_zh = lang == "zh"
    return f"""<!DOCTYPE html>
<html lang="{"zh-CN" if is_zh else "en"}">
<head>
  <meta charset="UTF-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1.0" />
  <title>{html.escape(title)} — RollMori</title>
  <meta name="description" content="{html.escape(desc)}" />
  <link rel="canonical" href="{canonical}" />
  <link rel="icon" type="image/svg+xml" href="/assets/rollmori.svg" />
  <link rel="stylesheet" href="/style.css" />
</head>
<body>
{nav_header(lang, is_subpage=True)}
  <main class="prose">{body_html}</main>
{page_footer(lang)}
  <script src="/app.js" defer></script>
</body>
</html>
"""


def render_privacy_body(lang: str) -> str:
    if lang == "zh":
        return """
        <span class="sec-tag">隐私与本地优先</span>
        <h1>RollMori 隐私说明</h1>
        <p>最后更新：2026-12-29</p>
        <h2>1. 本地优先，零埋点遥测</h2>
        <p>RollMori 是一款 MIT 协议开源桌面应用。你的照片台账、文件哈希、标签与家庭成员记录全部保存在本机 SQLite 数据库中。RollMori <strong>不内置任何统计分析 SDK、不收集设备指纹、不上传照片原图或元数据到作者服务器</strong>。</p>
        <h2>2. 严格只读的输入源访问</h2>
        <p>你接入的本地目录、外接硬盘、Google Takeout / 一刻导出目录及 macOS 苹果相册（通过原生 Swift PhotoKit 接口）均按只读方式索引。RollMori 不会修改任何原始照片文件，也不会直接读取或写入 <code>.photoslibrary</code> 内部数据库。</p>
        <h2>3. 仅在你明确配置时发起的外部网络请求</h2>
        <ul>
          <li><strong>自带对象存储（BYOS）</strong>：当你主动填写并保存自己的阿里云 OSS、腾讯云 COS、Cloudflare R2、AWS S3 或 MinIO 桶信息后，客户端仅与你指定的存储端点直连。</li>
          <li><strong>可选 AI 审图</strong>：默认优先支持本机 Apple Vision 与本机 Ollama；只有当你主动配置云端模型 API Key 并点击执行时，才会向你选择的供应商发送请求。</li>
          <li><strong>Google Photos</strong>：仅当你主动完成 OAuth 授权后与官方 Google Photos API 通信。</li>
          <li><strong>版本更新检查</strong>：定期访问 GitHub Releases 的公开 <code>latest.json</code>，不包含个人身份或相册数据，可在设置中关闭。</li>
        </ul>
        <h2>4. 源码透明可审计</h2>
        <p>所有网络行为均可在开源仓库 <a href="https://github.com/zhoushoujianwork/rollmori" style="color:var(--rose);font-weight:700;">zhoushoujianwork/rollmori</a> 公开审计。</p>
        """
    return """
        <span class="sec-tag">Privacy & Local-First</span>
        <h1>RollMori Privacy Policy</h1>
        <p>Last updated: December 29, 2026</p>
        <h2>1. Local-First, Zero Telemetry</h2>
        <p>RollMori is an MIT-licensed desktop application. Your photo catalog, cryptographic hashes, tags, and family metadata are stored locally in SQLite on your device. RollMori includes <strong>no analytics SDKs, no tracking pixels, and never uploads photos or catalog data to developer-run servers</strong>.</p>
        <h2>2. Strictly Read-Only Source Access</h2>
        <p>Connected local folders, external drives, Google Takeout / YiKe exports, and macOS Apple Photos (accessed via a native Swift PhotoKit helper) are indexed read-only. RollMori never modifies source originals or touches <code>.photoslibrary</code> database internals.</p>
        <h2>3. Outbound Network Connections (Opt-In Only)</h2>
        <ul>
          <li><strong>Bring Your Own Storage (BYOS)</strong>: Connects directly to S3-compatible buckets (Aliyun OSS, Cloudflare R2, Tencent COS, AWS S3, MinIO) only when you configure and confirm them.</li>
          <li><strong>Optional AI Review</strong>: Supports fully local Apple Vision and local Ollama models. Requests go to a cloud AI provider only if you explicitly supply an API key and trigger a review.</li>
          <li><strong>Google Photos</strong>: Connects to official Google APIs only after you complete explicit OAuth sign-in.</li>
          <li><strong>Update Checks</strong>: Reads public release metadata (<code>latest.json</code>) from GitHub Releases with zero personal or library identifiers; can be disabled in Settings.</li>
        </ul>
        <h2>4. Open-Source Auditability</h2>
        <p>Every network call can be inspected directly in the public source repository at <a href="https://github.com/zhoushoujianwork/rollmori" style="color:var(--rose);font-weight:700;">zhoushoujianwork/rollmori</a>.</p>
        """


def render_guide_byos(lang: str) -> str:
    if lang == "zh":
        return """
        <span class="sec-tag">实战指南 · 双备份架构</span>
        <h1>告别网盘会员与 24 小时 NAS：用本地大硬盘 + 自有对象存储搭建家庭照片双备份</h1>
        <p>很多家庭同时付着 iCloud、一刻相册与多家网盘的年费会员，但真想把照片导出来自己保管时，又会被 24 小时开机的 NAS 运维、Docker 配置和硬件电费劝退。</p>
        <h2>1. 为什么「本地大硬盘 + 自有对象存储」更适合普通家庭？</h2>
        <ul>
          <li><strong>本地大硬盘</strong>负责日常极速浏览和零月费主归档；</li>
          <li><strong>自有对象存储（如阿里云 OSS、Cloudflare R2、腾讯云 COS 或 AWS S3）</strong>只按实际存储容量计费，不需要 24 小时开着一台家庭主机；</li>
          <li>通过 RollMori 的<strong>双备份引擎</strong>，本地与云端双向核对索引、按需补齐缺失文件，不绑定任何消费级网盘会员。</li>
        </ul>
        <figure class="guide-fig">
          <img class="zoomable" src="/assets/screens/archive-flow-zh.webp" alt="RollMori 双备份流转演示" />
          <figcaption>RollMori「归档同步」内置双备份流转图：手机局域网直传 Mac → 本地归档盘 ↔ 云端对象存储双向核对。</figcaption>
        </figure>
        <h2>2. 四步落地双备份（零风险）</h2>
        <ol>
          <li><strong>只读接入所有旧来源</strong>：在「输入源」添入旧移动硬盘、苹果相册与网盘导出包，在数据看板确认总数据与唯一照片留存率。</li>
          <li><strong>设置归档目的地</strong>：切到「归档同步」，选择「本地」或「双备份」，并设定磁盘预留空间（10 GB / 50 GB）与截图/连拍规则。</li>
          <li><strong>先跑 10 张试归档预览</strong>：点击「预览试归档 · 最多 10 张」，亲眼核对写入目录、数量与跳过项，确认前绝不写一字节。</li>
          <li><strong>跨设备同步台账</strong>：在「家庭空间」绑定同一个对象存储桶，家里另一台 Mac / Windows 即可双向合并家庭台账，保留每位家人的设备来源。</li>
        </ol>
        <figure class="guide-fig">
          <img class="zoomable" src="/assets/screens/family-zh.webp" alt="RollMori 家庭空间跨设备同步" />
          <figcaption>家庭空间仅同步轻量台账（成员、照片元数据与来源位置），无需 24 小时开机。</figcaption>
        </figure>
        <p><a class="btn btn-primary" href="/zh/#download">免费下载 RollMori 开始试归档</a></p>
        """
    return """
        <span class="sec-tag">Guide · Dual-Backup Architecture</span>
        <h1>Back Up 500 GB of Family Photos Without Cloud Plans or a 24/7 NAS</h1>
        <p>Paying recurring iCloud and cloud photo fees adds up fast—yet running an always-on Docker server at home is more maintenance than most families want. RollMori gives you a calm middle ground.</p>
        <h2>1. Local Master Drive + Optional Object Storage (BYOS)</h2>
        <ul>
          <li><strong>Local external drive</strong>: fast, zero-subscription master archive organized cleanly by date.</li>
          <li><strong>Own S3 / R2 / OSS bucket</strong>: pay pennies per gigabyte for off-site resilience without maintaining a 24/7 server.</li>
          <li><strong>Dual-backup reconciliation</strong>: RollMori verifies both destinations and backfills missing files idempotently—never mutating your original source disks.</li>
        </ul>
        <figure class="guide-fig">
          <img class="zoomable" src="/assets/screens/archive-flow-en.webp" alt="RollMori dual backup flow diagram" />
          <figcaption>RollMori's live Archive &amp; Sync flow: Phone over LAN → Mac inbox → Local archive ⇄ Cloud object storage reconciliation.</figcaption>
        </figure>
        <h2>2. Four Safe Steps to Consolidate</h2>
        <ol>
          <li><strong>Connect every legacy source read-only</strong> in Sources (external drives, Apple Photos, Takeout, YiKe) and inspect unique retention counts.</li>
          <li><strong>Pick Local or Both</strong> under Archive &amp; Sync, with space reserve protection (10 GB / 50 GB) and burst/screenshot rules.</li>
          <li><strong>Preview a 10-photo dry-run trial</strong> first—verify exact target paths and counts before moving a single byte.</li>
          <li><strong>Sync the family catalog</strong> under Family so every Mac, Windows, or Linux machine shares the unified catalog without an always-on NAS.</li>
        </ol>
        <figure class="guide-fig">
          <img class="zoomable" src="/assets/screens/family-en.webp" alt="RollMori family catalog sync" />
          <figcaption>Family catalog sync shares lightweight metadata &amp; device provenance over your own bucket.</figcaption>
        </figure>
        <p><a class="btn btn-primary" href="/#download">Download RollMori Free</a></p>
        """


def render_guide_dedupe(lang: str) -> str:
    if lang == "zh":
        return """
        <span class="sec-tag">实战指南 · 去重与 AI 审图</span>
        <h1>为什么让 AI 直接整理几百 G 照片总会翻车？先唯一去重，再 AI 审图</h1>
        <p>面对散落在多块硬盘、微信导出、一刻和苹果相册里的几百 G 照片，很多人第一反应是交给 AI 直接整理——结果往往陷入两难：<strong>放手让 AI 自动删，怕删坏珍贵原片；让 AI 每步都弹确认，几百 G 根本点不完。</strong></p>
        <h2>第一步：先靠确定性工程建出「唯一照片库」</h2>
        <p>RollMori 先做确定性扫描：用 <strong>SHA-256</strong> 找出字节完全一致的重复副本，自动找回最早真实拍摄时间，并保留每一份副本来自哪位家人、哪台设备的完整溯源。</p>
        <figure class="guide-fig">
          <img class="zoomable" src="/assets/screens/provenance-zh.webp" alt="RollMori 文件位置与 SHA-256 校验" />
          <figcaption>文件位置与归档弹窗：一眼核对来自不同家人设备与目录的 SHA-256 一致副本。</figcaption>
        </figure>
        <h2>第二步：把高清原图和 48 KB 压糊副本分开摆平</h2>
        <p>聊天下发或网盘转存常把 900 KB 原图压到几十 KB。RollMori 的「去重清理 → 画面相似」会把原图与缩水副本并排摆出，默认守住画质最高的主本，且绝不自动删原片。</p>
        <figure class="guide-fig">
          <img class="zoomable" src="/assets/screens/dedupe-zh.webp" alt="RollMori 画面相似去重对比" />
          <figcaption>画面相似对比：894.5 KB 原图与 48.0 KB 压缩副本清晰对照，按需勾选移入可恢复废纸篓。</figcaption>
        </figure>
        <h2>第三步：在唯一底账上再接入 AI 优中选优</h2>
        <p>当底层照片库已经去重归一后，再在「AI 助手」按需接入本机 Apple Vision / Ollama 或云端视觉模型做标签与画质复核——筛掉模糊、误拍与杂图，把真正美好的瞬间留下来。</p>
        <figure class="guide-fig">
          <img class="zoomable" src="/assets/screens/ai-zh.webp" alt="RollMori AI 助手" />
          <figcaption>AI 助手支持本机视觉审图与原生 MCP 工具接入，原图始终只读留在本地。</figcaption>
        </figure>
        <p><a class="btn btn-primary" href="/zh/#download">免费下载 RollMori</a></p>
        """
    return """
        <span class="sec-tag">Guide · Safe Dedupe & AI Curation</span>
        <h1>Why Letting AI Auto-Delete Photos Fails—and the Right Two-Step Order</h1>
        <p>Handing hundreds of gigabytes of overlapping photo backups directly to an AI agent fails for a simple reason: <strong>letting AI delete freely risks irreplaceable originals, while approving thousands of prompts by hand never finishes.</strong></p>
        <h2>Step 1: Deterministic Deduplication &amp; Device Provenance First</h2>
        <p>RollMori builds one clean source of truth before AI ever sees a photo: streaming <strong>SHA-256</strong> finds byte-identical copies across drives and exports, recovers the earliest capture timestamp, and labels exactly which family device each copy came from.</p>
        <figure class="guide-fig">
          <img class="zoomable" src="/assets/screens/provenance-en.webp" alt="RollMori file locations and SHA-256 verification" />
          <figcaption>Locations &amp; Archives dialog: trace verified SHA-256 copies across every family drive and cloud export.</figcaption>
        </figure>
        <h2>Step 2: Protect Sharp Originals from Compressed Chat Copies</h2>
        <p>Re-saved chat or cloud exports often shrink an 894 KB original down to 48 KB. RollMori's Similar view places them side-by-side so you protect the sharpest original and only move explicitly reviewed local copies to reversible Trash.</p>
        <figure class="guide-fig">
          <img class="zoomable" src="/assets/screens/dedupe-en.webp" alt="RollMori visual similarity review" />
          <figcaption>Side-by-side visual review: 894.5 KB original vs. 48.0 KB compressed re-save.</figcaption>
        </figure>
        <h2>Step 3: Bring AI Curation onto Clean, Unique Data</h2>
        <p>Once your catalog is deduplicated and verified, opt into on-device Apple Vision / Ollama or your own model under AI Assistant (or via built-in MCP) to filter blurry clutter and highlight the moments worth keeping.</p>
        <figure class="guide-fig">
          <img class="zoomable" src="/assets/screens/ai-en.webp" alt="RollMori AI Assistant" />
          <figcaption>AI Assistant runs on top of your read-only unique catalog with built-in local MCP support.</figcaption>
        </figure>
        <p><a class="btn btn-primary" href="/#download">Download RollMori Free</a></p>
        """


def render_changelog(lang: str) -> str:
    is_zh = lang == "zh"
    notes_li = "".join(f"<li>{html.escape(n)}</li>" for n in RELEASE_NOTES)
    if is_zh:
        return f"""
        <span class="sec-tag">版本更新日志</span>
        <h1>RollMori 更新日志</h1>
        <p>所有桌面端正式版均由 GitHub Actions 自动构建并附带 <code>SHA256SUMS.txt</code> 校验文件。</p>
        <div class="rel-entry">
          <div class="rel-meta"><span class="rel-ver">v{APP_VERSION}</span><span class="rel-badge">Build {APP_BUILD} · 当前版本</span></div>
          <ul>
            {notes_li}
            <li>新增「归档同步」双备份流转演示框架与双向核对补齐，支持本地盘 + 自有 OSS/R2/S3 双重保障。</li>
            <li>升级「输入源」数据看板与「去重清理」完全相同 / 画面相似双视图，清晰展示各家人设备贡献与重复率。</li>
          </ul>
          <p style="margin-top:16px;"><a class="btn btn-primary btn-sm" href="{RELEASES_URL}" target="_blank" rel="noopener">前往 GitHub Releases 查看发布进度</a></p>
        </div>
        """
    return f"""
        <span class="sec-tag">Release Notes</span>
        <h1>RollMori Changelog</h1>
        <p>Every public release is built transparently via GitHub Actions with verifiable <code>SHA256SUMS.txt</code> checksums.</p>
        <div class="rel-entry">
          <div class="rel-meta"><span class="rel-ver">v{APP_VERSION}</span><span class="rel-badge">Build {APP_BUILD} · Latest</span></div>
          <ul>
            <li>Added interactive Dual-Backup flow visualization and bidirectional local/cloud reconciliation across Local Drive and S3/R2/OSS.</li>
            <li>Upgraded Sources Data Dashboard (total vs. unique retention vs. duplicates merged) and split Dedupe &amp; Cleanup into Exact and Similar views.</li>
            <li>Upgraded background queues for archiving, AI photo review, and Vision tagging with low-impact pacing and instant cancel.</li>
            <li>Added real-time Simplified Chinese / English and Light / Dark appearance switching with Google-style keyboard shortcuts.</li>
          </ul>
          <p style="margin-top:16px;"><a class="btn btn-primary btn-sm" href="{RELEASES_URL}" target="_blank" rel="noopener">Browse GitHub Releases</a></p>
        </div>
        """


def build(out_dir: Path, site_url: str, video_dir: Path | None):
    site_url = site_url.rstrip("/")
    if out_dir.exists():
        shutil.rmtree(out_dir)
    for sub in ("", "zh", "guides", "zh/guides"):
        (out_dir / sub).mkdir(parents=True, exist_ok=True)

    # Static CSS / JS / lightweight images from repo (no video binaries in repo!)
    shutil.copyfile(SITE_DIR / "style.css", out_dir / "style.css")
    shutil.copyfile(SITE_DIR / "app.js", out_dir / "app.js")
    shutil.copytree(SITE_DIR / "assets", out_dir / "assets")

    # Optionally bundle local web-compressed videos ONLY into gitignored out_dir
    has_video = False
    media = [f"{stem}-{lang}.{ext}" for lang in ("en", "zh")
             for stem, ext in (("story", "mp4"), ("story", "vtt"), ("poster", "webp"))]
    if video_dir and all((video_dir / name).is_file() for name in media):
        v_dst = out_dir / "assets" / "video"
        v_dst.mkdir(parents=True, exist_ok=True)
        for fname in media:
            shutil.copyfile(video_dir / fname, v_dst / fname)
        has_video = True

    # Generate scannable SVG QR code for {site_url}/testflight (302 -> Apple TestFlight)
    qr_dest = out_dir / "assets" / "testflight-qr.svg"
    try:
        import qrcode
        import qrcode.image.svg
        qr = qrcode.QRCode(border=4, box_size=10, error_correction=qrcode.constants.ERROR_CORRECT_M)
        qr.add_data(f"{site_url}/testflight")
        qr.make(fit=True)
        img = qr.make_image(image_factory=qrcode.image.svg.SvgPathImage)
        img.save(str(qr_dest))
    except ImportError as exc:
        raise SystemExit("Install qrcode with python3 -m pip install qrcode before building the site") from exc

    # Core pages
    (out_dir / "index.html").write_text(render_home("en", site_url, has_video), encoding="utf-8")
    (out_dir / "zh" / "index.html").write_text(render_home("zh", site_url, has_video), encoding="utf-8")
    (out_dir / "privacy.html").write_text(
        render_subpage("en", "Privacy Policy", "RollMori zero-telemetry local-first privacy policy.", f"{site_url}/privacy.html", render_privacy_body("en")),
        encoding="utf-8",
    )
    (out_dir / "zh" / "privacy.html").write_text(
        render_subpage("zh", "隐私说明", "RollMori 零埋点本地优先隐私说明。", f"{site_url}/zh/privacy.html", render_privacy_body("zh")),
        encoding="utf-8",
    )
    (out_dir / "changelog.html").write_text(
        render_subpage("en", "Changelog", f"RollMori v{APP_VERSION} release notes.", f"{site_url}/changelog.html", render_changelog("en")),
        encoding="utf-8",
    )
    (out_dir / "zh" / "changelog.html").write_text(
        render_subpage("zh", "更新日志", f"RollMori v{APP_VERSION} 更新日志。", f"{site_url}/zh/changelog.html", render_changelog("zh")),
        encoding="utf-8",
    )

    # Bilingual SEO Guides
    (out_dir / "guides" / "byos-backup.html").write_text(
        render_subpage("en", "BYOS Family Photo Backup Guide", "Back up 500 GB of family photos without cloud plans or a 24/7 NAS.", f"{site_url}/guides/byos-backup.html", render_guide_byos("en")),
        encoding="utf-8",
    )
    (out_dir / "zh" / "guides" / "byos-backup.html").write_text(
        render_subpage("zh", "家庭照片双备份实战指南", "告别网盘会员与 24 小时 NAS，用本地硬盘 + 自有对象存储搭建双备份。", f"{site_url}/zh/guides/byos-backup.html", render_guide_byos("zh")),
        encoding="utf-8",
    )
    (out_dir / "guides" / "safe-dedupe.html").write_text(
        render_subpage("en", "Safe Deduplication & AI Curation Guide", "Why letting AI auto-delete photos fails and how to build a unique library first.", f"{site_url}/guides/safe-dedupe.html", render_guide_dedupe("en")),
        encoding="utf-8",
    )
    (out_dir / "zh" / "guides" / "safe-dedupe.html").write_text(
        render_subpage("zh", "安全去重与 AI 审图指南", "为什么让 AI 直接整理几百 G 照片总会翻车？先唯一去重再 AI 审图。", f"{site_url}/zh/guides/safe-dedupe.html", render_guide_dedupe("zh")),
        encoding="utf-8",
    )

    (out_dir / "ios-support").mkdir(exist_ok=True)
    shutil.copyfile(SITE_DIR / "ios-support.html", out_dir / "ios-support/index.html")

    # Keep old direct links working while refreshing previously cached media.
    media_urls = {}
    for asset in (out_dir / "assets").rglob("*"):
        if asset.is_file():
            url = "/" + asset.relative_to(out_dir).as_posix()
            digest = hashlib.sha256(asset.read_bytes()).hexdigest()[:12]
            media_urls[url] = f"{url}?v={digest}"
    for page in out_dir.rglob("*.html"):
        source = page.read_text(encoding="utf-8")
        for url, versioned in media_urls.items():
            source = source.replace(url + '"', versioned + '"')
        page.write_text(source, encoding="utf-8")

    # Cloudflare Pages headers & redirects + SEO files
    (out_dir / "_headers").write_text(
        "/*\n"
        "  X-Content-Type-Options: nosniff\n"
        "  X-Frame-Options: DENY\n"
        "  Referrer-Policy: strict-origin-when-cross-origin\n"
        "  Permissions-Policy: camera=(), microphone=(), geolocation=()\n\n"
        "/assets/*\n"
        "  Cache-Control: public, max-age=3600, must-revalidate\n",
        encoding="utf-8",
    )
    (out_dir / "_redirects").write_text(
        "/zh.html /zh/ 301\n"
        "/en.html / 301\n"
        f"/testflight {TESTFLIGHT_TARGET} 302\n"
        f"/download {RELEASES_URL} 302\n",
        encoding="utf-8",
    )
    (out_dir / "robots.txt").write_text(
        f"User-agent: *\nAllow: /\n\nSitemap: {site_url}/sitemap.xml\n",
        encoding="utf-8",
    )
    pages = [
        "/", "/zh/", "/ios-support/",
        "/guides/byos-backup.html", "/zh/guides/byos-backup.html",
        "/guides/safe-dedupe.html", "/zh/guides/safe-dedupe.html",
        "/changelog.html", "/zh/changelog.html",
        "/privacy.html", "/zh/privacy.html",
    ]
    urls_xml = "\n".join(f"  <url><loc>{site_url}{p}</loc></url>" for p in pages)
    (out_dir / "sitemap.xml").write_text(
        '<?xml version="1.0" encoding="UTF-8"?>\n'
        '<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">\n'
        f"{urls_xml}\n"
        "</urlset>\n",
        encoding="utf-8",
    )
    print(f"Built RollMori site -> {out_dir} (pages={len(pages)}, video_bundled={has_video}, site_url={site_url})")


if __name__ == "__main__":
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("out_dir", nargs="?", type=Path, default=SITE_DIR / "dist")
    p.add_argument("--site-url", default="https://rollmori.app")
    p.add_argument("--video-dir", type=Path, default=Path.home() / "Movies/RollMori-Media/tour-01")
    args = p.parse_args()
    build(args.out_dir.resolve(), args.site_url, args.video_dir.expanduser() if args.video_dir else None)
