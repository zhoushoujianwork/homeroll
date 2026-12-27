import { useLibraryGroups } from "./useLibraryGroups";
import { ClusterGrid, PhotoGrid } from "./LibraryGrid";
import { windowDragProps, windowNoDragProps } from "./windowDrag";
import "./windowDrag.css";
import { tr, statusText, candidateLabel } from "./i18n";
import { getAppearance, setAppearance, subscribeAppearance, type Theme } from "./appearance";
import { SettingsDialog, type SettingsSection } from "./SettingsDialog";
import { ShortcutsDialog } from "./ShortcutsDialog";
import React, { useEffect, useMemo, useRef, useState } from "react";
import { invoke } from "@tauri-apps/api/core";
import { listen } from "@tauri-apps/api/event";
import { getCurrentWindow } from "@tauri-apps/api/window";
import {
  AIProviderPreset,
  api,
  AppInfo,
  ApplyResult,
  ArchiveConfig,
  Asset,
  BurstStack,
  CleanupActionItem,
  CleanupAdviceResponse,
  CleanupLog,
  CleanupPlan,
  DedupeCluster,
  getCoreBase,
  HarnessReport,
  HarnessStatus,
  LedgerSummary,
  LocalCandidate,
  SavedAIConfig,
  ScanJob,
  setCoreBase,
  SimilarCluster,
  StorageVolume,
  SyncPlan,
  SyncPlanItem,
  TagListResponse,
  TagSummary,
  UpdateState,
} from "./api";
import {
  BrandLogo,
  IconArchiveCheck,
  IconCopy,
  IconDrive,
  IconExternalLink,
  IconPhotos,
  IconPlay,
  IconPlus,
  IconRefresh,
  IconSettings,
  IconShield,
  IconSparkles,
  IconStack,
  IconSync,
  IconTag,
  IconTerminal,
  IconUsers,
} from "./icons";
import { OllamaPanel, useOllama } from "./OllamaPanel";
import { PhotoReviewPanel, usePhotoReview } from "./PhotoReviewPanel";
import { DiscoveryPanel, useIndexBuild } from "./DiscoveryPanel";
import { LOCAL_OLLAMA_URL } from "./ollama";
import { CaptureInfo, ExploreIcon, PhotoExplorer, useExplorer } from "./PhotoExplore";
import { photoDate } from "./explore";
import { burstWithPick, currentJob, removeFromBursts } from "./libraryRefresh";
import {
  loadSingleKeyShortcutsEnabled,
  resolveShortcut,
  saveSingleKeyShortcutsEnabled,
  type SuggestedShortcutActionId,
} from "./shortcuts";
import {
  applyUpdatePreview,
  formatChannelLabel,
  formatCheckedAt,
  formatToolbarBadge,
  formatUpdateBytes,
  formatVersionDetail,
  formatVersionTag,
  shouldConfirmBeforeQuit,
} from "./updater";

type Tab = "timeline" | "explore" | "dedupe" | "overview" | "plan" | "family" | "ai" | "settings";
type BuiltinSourceKind = "local" | "apple" | "s3" | "takeout" | "yike";

interface PermissionReport {
  platform: string;
  photos_status: string;
  pictures_readable: boolean;
  desktop_readable: boolean;
  downloads_readable: boolean;
  volumes_readable: boolean;
  core_reachable: boolean;
  hostname: string;
}

interface GlobalSettings {
  onboardingCompleted: boolean;
  autoScanEnabled: boolean;
  autoScanMinutes: number;
  autoDiscoverOnLaunch: boolean;
  collapseBursts: boolean;
  hideArchived: boolean;
  appleAutoConnectOptOut: boolean;
  applePhotosLimit: number;
  deviceName: string;
  defaultArchiveDir: string;
  aiBaseUrl: string;
  aiApiKey: string;
  aiModel: string;
  aiSendThumbnails: boolean;
}

const SETTINGS_STORAGE_KEY = "homeroll_global_settings_v1";

function loadGlobalSettings(): GlobalSettings {
  const defaults: GlobalSettings = {
    onboardingCompleted: false,
    autoScanEnabled: true,
    autoScanMinutes: 10,
    autoDiscoverOnLaunch: true,
    collapseBursts: true,
    hideArchived: false,
    appleAutoConnectOptOut: false,
    applePhotosLimit: 5000,
    deviceName: "mac-studio",
    defaultArchiveDir: "/Volumes/1TB/HomeRoll-Archive",
    aiBaseUrl: LOCAL_OLLAMA_URL,
    aiApiKey: "",
    aiModel: "qwen2.5vl:7b",
    aiSendThumbnails: false,
  };
  try {
    const raw = window.localStorage.getItem(SETTINGS_STORAGE_KEY);
    if (!raw) return defaults;
    const parsed = JSON.parse(raw) as Partial<GlobalSettings>;
    return { ...defaults, ...parsed };
  } catch {
    return defaults;
  }
}

function saveGlobalSettings(next: GlobalSettings) {
  try {
    window.localStorage.setItem(SETTINGS_STORAGE_KEY, JSON.stringify(next));
  } catch {
    // ignore storage errors
  }
}

function photosStatusMeta(status: string): { label: string; tone: "ok" | "warn" | "info" | "subtle" } {
  switch (status) {
    case "authorized":
      return { label: tr("已允许完全访问"), tone: "ok" };
    case "limited":
      return { label: tr("已允许所选照片"), tone: "ok" };
    case "not_determined":
      return { label: tr("待首次授权"), tone: "info" };
    case "denied":
      return { label: tr("已拒绝（需在系统设置开启）"), tone: "warn" };
    case "restricted":
      return { label: tr("受系统策略限制"), tone: "warn" };
    case "unsupported_platform":
      return { label: tr("当前系统不适用"), tone: "subtle" };
    default:
      return { label: status || tr("未知状态"), tone: "subtle" };
  }
}

const FALLBACK_AI_PROVIDERS: AIProviderPreset[] = [
  {
    id: "qwen",
    name: "通义千问",
    badge: "国内直连 · 视觉强",
    region: "cn",
    base_url: "https://dashscope.aliyuncs.com/compatible-mode/v1",
    default_model: "qwen-vl-max-latest",
    requires_key: true,
    supports_vision: true,
    key_placeholder: "sk-...",
    console_url: "https://bailian.console.aliyun.com/?apiKey=1",
    key_hint: "前往阿里云百炼网页登录并创建 API Key，回到此处粘贴即可使用（HomeRoll 仅在本地保存 Key，绝不经手账号密码）。",
    models: [
      { id: "qwen-vl-max-latest", label: "Qwen-VL Max（视觉旗舰）", vision: true },
      { id: "qwen-vl-plus-latest", label: "Qwen-VL Plus（高性价比）", vision: true },
      { id: "qwen-plus", label: "Qwen Plus（纯文本）", vision: false },
    ],
  },
  {
    id: "gemini",
    name: "Google Gemini",
    badge: "免费视觉",
    region: "global",
    base_url: "https://generativelanguage.googleapis.com/v1beta/openai",
    default_model: "gemini-2.5-flash",
    requires_key: true,
    supports_vision: true,
    key_placeholder: "AIza...",
    console_url: "https://aistudio.google.com/apikey",
    key_hint: "前往 Google AI Studio 创建免费 API Key，复制后回到此处一键粘贴测试保存。",
    models: [
      { id: "gemini-2.5-flash", label: "Gemini 2.5 Flash（推荐）", vision: true },
      { id: "gemini-2.5-pro", label: "Gemini 2.5 Pro", vision: true },
    ],
  },
  {
    id: "zhipu",
    name: "智谱 GLM",
    badge: "国内直连 · 免费视觉",
    region: "cn",
    base_url: "https://open.bigmodel.cn/api/paas/v4",
    default_model: "glm-4v-flash",
    requires_key: true,
    supports_vision: true,
    key_placeholder: "智谱 API Key",
    console_url: "https://open.bigmodel.cn/usercenter/apikeys",
    key_hint: "前往智谱开放平台创建 API Key（GLM-4V-Flash 支持免费视觉看图），回到此处粘贴即可。",
    models: [
      { id: "glm-4v-flash", label: "GLM-4V-Flash（免费视觉）", vision: true },
      { id: "glm-4v-plus", label: "GLM-4V-Plus", vision: true },
    ],
  },
  {
    id: "openai",
    name: "OpenAI",
    badge: "多模态旗舰",
    region: "global",
    base_url: "https://api.openai.com/v1",
    default_model: "gpt-4.1-mini",
    requires_key: true,
    supports_vision: true,
    key_placeholder: "sk-proj-...",
    console_url: "https://platform.openai.com/api-keys",
    key_hint: "前往 OpenAI Platform 创建 API Key，回到此处一键粘贴测试保存。",
    models: [
      { id: "gpt-4.1-mini", label: "GPT-4.1 mini（推荐）", vision: true },
      { id: "gpt-4.1", label: "GPT-4.1", vision: true },
      { id: "gpt-4o-mini", label: "GPT-4o mini", vision: true },
    ],
  },
  {
    id: "deepseek",
    name: "DeepSeek",
    badge: "国内直连 · 元数据",
    region: "cn",
    base_url: "https://api.deepseek.com/v1",
    default_model: "deepseek-chat",
    requires_key: true,
    supports_vision: false,
    key_placeholder: "sk-...",
    console_url: "https://platform.deepseek.com/api_keys",
    key_hint: "前往 DeepSeek 开放平台创建 API Key（按拍摄时间、分辨率与文件体积审图推荐）。",
    models: [
      { id: "deepseek-chat", label: "DeepSeek Chat", vision: false },
      { id: "deepseek-reasoner", label: "DeepSeek Reasoner", vision: false },
    ],
  },
  {
    id: "siliconflow",
    name: "硅基流动",
    badge: "国内聚合 · 多模型",
    region: "cn",
    base_url: "https://api.siliconflow.cn/v1",
    default_model: "Qwen/Qwen2.5-VL-72B-Instruct",
    requires_key: true,
    supports_vision: true,
    key_placeholder: "sk-...",
    console_url: "https://cloud.siliconflow.cn/account/ak",
    key_hint: "前往硅基流动控制台创建 API Key，支持一键切换 Qwen2.5-VL 等视觉模型。",
    models: [
      { id: "Qwen/Qwen2.5-VL-72B-Instruct", label: "Qwen2.5-VL-72B", vision: true },
      { id: "Qwen/Qwen2.5-VL-7B-Instruct", label: "Qwen2.5-VL-7B", vision: true },
    ],
  },
  {
    id: "openrouter",
    name: "OpenRouter",
    badge: "全球聚合路由",
    region: "global",
    base_url: "https://openrouter.ai/api/v1",
    default_model: "google/gemini-2.5-flash",
    requires_key: true,
    supports_vision: true,
    key_placeholder: "sk-or-v1-...",
    console_url: "https://openrouter.ai/keys",
    key_hint: "前往 OpenRouter 创建统一 API Key，可路由调用 Gemini、Claude、GPT 等视觉模型。",
    models: [
      { id: "google/gemini-2.5-flash", label: "Gemini 2.5 Flash", vision: true },
      { id: "openai/gpt-4.1-mini", label: "GPT-4.1 mini", vision: true },
    ],
  },
  {
    id: "ollama",
    name: "本地 Ollama",
    badge: "本地零 Key",
    region: "local",
    base_url: LOCAL_OLLAMA_URL,
    default_model: "qwen2.5vl:7b",
    requires_key: false,
    supports_vision: true,
    key_placeholder: "本地运行无需 API Key",
    console_url: "https://ollama.com/download",
    key_hint: "完全在 Mac 本机离线运行，无需 API Key，照片数据绝不离开本机。",
    models: [
      { id: "qwen2.5vl:7b", label: "Qwen2.5-VL 7B（推荐）", vision: true },
      { id: "llama3.2-vision:11b", label: "Llama 3.2 Vision 11B", vision: true },
    ],
  },
  {
    id: "custom",
    name: "自定义",
    badge: "OpenAI 兼容端点",
    region: "global",
    base_url: "",
    default_model: "",
    requires_key: true,
    supports_vision: true,
    key_placeholder: "输入你的 API Key（如不需要可留空）",
    key_hint: "支持任意 OpenAI 兼容接口（自建 One API / New API / vLLM / LM Studio / 企业中转）。",
    models: [],
  },
];

function inferAIProviderId(
  providers: AIProviderPreset[],
  cfg?: { provider_id?: string; base_url?: string }
): string {
  // A previously edited Ollama endpoint belongs in the custom provider.
  if (cfg?.provider_id === "ollama" && cfg.base_url && cfg.base_url !== LOCAL_OLLAMA_URL) return "custom";
  if (cfg?.provider_id && providers.some((p) => p.id === cfg.provider_id)) {
    return cfg.provider_id;
  }
  const normalized = (cfg?.base_url || "").trim().replace(/\/+$/, "").toLowerCase();
  if (normalized) {
    for (const p of providers) {
      if (p.id === "custom" || !p.base_url) continue;
      const presetUrl = p.base_url.trim().replace(/\/+$/, "").toLowerCase();
      if (normalized === presetUrl || (p.id !== "ollama" && normalized.startsWith(presetUrl))) {
        return p.id;
      }
    }
    if (normalized.includes("dashscope.aliyuncs.com")) return "qwen";
    if (normalized.includes("generativelanguage.googleapis.com")) return "gemini";
    if (normalized.includes("bigmodel.cn")) return "zhipu";
    if (normalized.includes("api.openai.com")) return "openai";
    if (normalized.includes("api.deepseek.com")) return "deepseek";
    if (normalized.includes("siliconflow")) return "siliconflow";
    if (normalized.includes("openrouter.ai")) return "openrouter";
    if (providers.some((p) => p.id === "custom")) return "custom";
  }
  return providers[0]?.id ?? "qwen";
}

function harnessHealthMeta(status: string): { label: string; tone: "ok" | "info" | "warn" | "subtle" } {
  switch (status) {
    case "healthy":
      return { label: tr("运行正常 · 已识别"), tone: "ok" };
    case "configured_only":
      return { label: tr("已配置"), tone: "info" };
    case "not_installed":
      return { label: tr("未安装插件"), tone: "warn" };
    case "error":
      return { label: tr("配置异常"), tone: "warn" };
    case "not_detected":
      return { label: tr("未检测到本机安装"), tone: "subtle" };
    default:
      return { label: status || tr("未知状态"), tone: "subtle" };
  }
}

interface BuiltinSourceCard {
  id: BuiltinSourceKind;
  title: string;
  subtitle: string;
  tag: string;
  accent: string;
}

const BUILTIN_SOURCE_CARDS: BuiltinSourceCard[] = [
  {
    id: "apple",
    title: "Mac 苹果相册",
    subtitle: "原生 PhotoKit 只读索引系统图库，不碰私有数据库",
    tag: "macOS 原生",
    accent: "#ff2d55",
  },
  {
    id: "local",
    title: "本地文件夹 / 外接硬盘",
    subtitle: "只读扫描电脑目录、旧移动硬盘或相机存储卡",
    tag: "全平台",
    accent: "#007aff",
  },
  {
    id: "s3",
    title: "阿里云 OSS / 腾讯云 COS / S3",
    subtitle: "S3 SigV4 协议只读扫描云端对象存储桶",
    tag: "对象存储",
    accent: "#ff9500",
  },
  {
    id: "yike",
    title: "一刻相册",
    subtitle: "导入一刻导出目录，自动降权压缩版并补全日期",
    tag: "导出导入",
    accent: "#5856d6",
  },
  {
    id: "takeout",
    title: "Google Photos Takeout",
    subtitle: "解析 sidecar JSON 恢复拍摄时间，与本地存量去重对齐",
    tag: "存量对齐",
    accent: "#34c759",
  },
];

const DEFAULT_TILE_SIZE = 160;
const MIN_TILE_SIZE = 104;
const MAX_TILE_SIZE = 280;

const PRESET_QUICK_TAGS = ["证件", "票据账单", "重要原片", "家人", "旅行"];
const PRIORITY_CARD_TAGS = new Set(PRESET_QUICK_TAGS);

function isClutterCategory(category?: string): boolean {
  return category === "screenshot" || category === "non_photo";
}

function tagGroupMeta(group: string): { label: string; tone: "warn" | "info" | "subtle" | "ok" } {
  switch (group) {
    case "document":
      return { label: tr("证件文档"), tone: "warn" };
    case "scene":
      return { label: tr("场景画面"), tone: "info" };
    case "media":
      return { label: tr("媒体类型"), tone: "subtle" };
    case "custom":
      return { label: tr("自定义"), tone: "ok" };
    default:
      return { label: group || tr("标签"), tone: "subtle" };
  }
}

function pickCardDisplayTags(tags?: string[]): string[] {
  if (!tags || tags.length === 0) return [];
  const prioritized = [
    ...tags.filter((t) => PRIORITY_CARD_TAGS.has(t)),
    ...tags.filter((t) => !PRIORITY_CARD_TAGS.has(t)),
  ];
  return prioritized.slice(0, 2);
}

function mergeAssetsById(...lists: Asset[][]): Asset[] {
  const seen = new Set<string>();
  const out: Asset[] = [];
  for (const list of lists) {
    for (const item of list) {
      if (!seen.has(item.id)) {
        seen.add(item.id);
        out.push(item);
      }
    }
  }
  return out;
}

function isTauriRuntime(): boolean {
  return typeof window !== "undefined" && "__TAURI_INTERNALS__" in window;
}

function formatBytes(bytes: number): string {
  if (!bytes) return "0 B";
  const units = ["B", "KB", "MB", "GB", "TB"];
  let idx = 0;
  let val = bytes;
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024;
    idx++;
  }
  return `${val.toFixed(idx === 0 ? 0 : 1)} ${units[idx]}`;
}

function sourceKindLabel(kind: string): string {
  switch (kind) {
    case "local":
      return tr("本地 / 外接盘");
    case "apple-photos":
      return tr("苹果相册");
    case "s3-oss":
      return "OSS / S3";
    case "google-photos":
      return "Google Photos";
    case "yike-import":
      return tr("一刻相册");
    default:
      return kind;
  }
}

function planItemActionMeta(
  action: SyncPlanItem["action"]
): { label: string; tone: "ok" | "info" | "warn" | "subtle" } {
  switch (action) {
    case "archive_copy":
      return { label: tr("归档原片"), tone: "ok" };
    case "archive_compress":
      return { label: tr("压缩截图"), tone: "info" };
    case "skip_burst":
      return { label: tr("跳过连拍"), tone: "subtle" };
    case "skip_duplicate":
      return { label: tr("跳过重复"), tone: "subtle" };
    case "skip_screenshot":
      return { label: tr("跳过截图"), tone: "subtle" };
    case "skip_archived":
      return { label: tr("已归档跳过"), tone: "ok" };
    case "quarantine_nonphoto":
      return { label: tr("隔离杂图"), tone: "warn" };
    default:
      return { label: action, tone: "subtle" };
  }
}

const VIDEO_EXTENSIONS = [
  ".mp4",
  ".mov",
  ".m4v",
  ".webm",
  ".mkv",
  ".avi",
  ".3gp",
  ".mts",
  ".m2ts",
  ".insv",
];

function isVideoAsset(mediaType?: string, name?: string, uri?: string): boolean {
  if (mediaType === "video") return true;
  const lower = (name || uri || "").toLowerCase();
  return VIDEO_EXTENSIONS.some((ext) => lower.endsWith(ext));
}

function canRenderPreview(mediaType?: string, name?: string, uri?: string): boolean {
  if (!uri || uri.includes("://")) return false;
  if (isVideoAsset(mediaType, name, uri)) return true;
  const lower = (name || uri).toLowerCase();
  return [
    ".jpg",
    ".jpeg",
    ".png",
    ".gif",
    ".webp",
    ".bmp",
    ".heic",
    ".heif",
    ".tif",
    ".tiff",
    ".dng",
    ".cr2",
    ".cr3",
    ".nef",
    ".arw",
    ".raf",
    ".orf",
    ".rw2",
  ].some((ext) => lower.endsWith(ext));
}

const appleThumbCache = new Map<string, string>();
const appleThumbQueue: Array<() => void> = [];
let appleThumbInFlight = 0;
const APPLE_THUMB_MAX_CONCURRENCY = 4;

function enqueueAppleThumb(localId: string, maxPx: number, onDone: (dataUrl: string) => void): () => void {
  const cacheKey = `${localId}@${maxPx}`;
  let cancelled = false;
  const runNext = () => {
    while (appleThumbInFlight < APPLE_THUMB_MAX_CONCURRENCY && appleThumbQueue.length > 0) {
      const job = appleThumbQueue.shift();
      job?.();
    }
  };
  const task = () => {
    if (cancelled) {
      runNext();
      return;
    }
    const cached = appleThumbCache.get(cacheKey);
    if (cached) {
      onDone(cached);
      runNext();
      return;
    }
    appleThumbInFlight++;
    void invoke<string>("apple_photos_thumbnail", { localIdentifier: localId, maxPx })
      .then((dataUrl) => {
        if (dataUrl) {
          appleThumbCache.set(cacheKey, dataUrl);
          if (!cancelled) onDone(dataUrl);
        }
      })
      .catch(() => {})
      .finally(() => {
        appleThumbInFlight = Math.max(0, appleThumbInFlight - 1);
        runNext();
      });
  };
  appleThumbQueue.push(task);
  runNext();
  return () => {
    cancelled = true;
  };
}

const MediaThumb = React.memo(function MediaThumb({
  replicaId,
  name,
  uri,
  mediaType,
  highRes = false,
  appleAuthorized = true,
}: {
  replicaId?: string;
  name?: string;
  uri?: string;
  mediaType?: string;
  highRes?: boolean;
  appleAuthorized?: boolean;
}) {
  const maxPx = highRes ? 1600 : 480;
  const hostRef = useRef<HTMLDivElement | null>(null);
  const [failed, setFailed] = useState(false);
  const [visible, setVisible] = useState(highRes);
  const [appleDataUrl, setAppleDataUrl] = useState<string>(() => {
    if (uri && uri.startsWith("apple-photos://")) {
      const id = uri.slice("apple-photos://".length);
      return appleThumbCache.get(`${id}@${maxPx}`) ?? appleThumbCache.get(`${id}@480`) ?? "";
    }
    return "";
  });
  const isAppleURI = Boolean(uri && uri.startsWith("apple-photos://"));
  const isVideo = isVideoAsset(mediaType, name, uri);

  useEffect(() => {
    setFailed(false);
  }, [replicaId, uri]);

  useEffect(() => {
    if (!isAppleURI || !uri) {
      setAppleDataUrl("");
      return;
    }
    const id = uri.slice("apple-photos://".length);
    setAppleDataUrl(appleThumbCache.get(`${id}@${maxPx}`) ?? appleThumbCache.get(`${id}@480`) ?? "");
  }, [isAppleURI, uri, maxPx]);

  useEffect(() => {
    if (!isAppleURI || !uri || highRes || !hostRef.current) return;
    if (typeof IntersectionObserver === "undefined") {
      setVisible(true);
      return;
    }
    const observer = new IntersectionObserver(
      (entries) => {
        if (entries.some((e) => e.isIntersecting)) {
          setVisible(true);
          observer.disconnect();
        }
      },
      { rootMargin: "220px" }
    );
    observer.observe(hostRef.current);
    return () => observer.disconnect();
  }, [isAppleURI, uri, highRes]);

  useEffect(() => {
    if (!isAppleURI || !uri || !visible || !appleAuthorized || !isTauriRuntime()) return;
    const localId = uri.slice("apple-photos://".length);
    const cacheKey = `${localId}@${maxPx}`;
    const cached = appleThumbCache.get(cacheKey);
    if (cached) {
      setAppleDataUrl(cached);
      return;
    }
    setFailed(false);
    return enqueueAppleThumb(localId, maxPx, (dataUrl) => {
      setAppleDataUrl(dataUrl);
    });
  }, [isAppleURI, uri, visible, maxPx, appleAuthorized]);

  if (appleDataUrl && !failed) {
    const imgEl = (
      <img
        className="thumb-img"
        src={appleDataUrl}
        alt={name || "apple photo"}
        loading={highRes ? "eager" : "lazy"}
        decoding="async"
        onError={() => setFailed(true)}
      />
    );
    if (isVideo) {
      return (
        <div className="thumb-media-wrap">
          {imgEl}
          <span className="video-play-badge" aria-label={tr("视频")}>
            <IconPlay />
          </span>
        </div>
      );
    }
    return imgEl;
  }

  const showImg = !failed && replicaId && canRenderPreview(mediaType, name, uri);
  if (showImg) {
    const imgEl = (
      <img
        className="thumb-img"
        src={api.mediaFileURL(replicaId)}
        alt={name || "photo"}
        loading={highRes ? "eager" : "lazy"}
        decoding="async"
        onError={() => setFailed(true)}
      />
    );
    if (isVideo) {
      return (
        <div className="thumb-media-wrap">
          {imgEl}
          <span className="video-play-badge" aria-label={tr("视频")}>
            <IconPlay />
          </span>
        </div>
      );
    }
    return imgEl;
  }
  const badge =
    mediaType === "video" || isVideo
      ? "VIDEO"
      : mediaType === "raw"
      ? "RAW"
      : mediaType === "panorama360"
      ? "360°"
      : "MEDIA";
  return (
    <div ref={hostRef} className="thumb-placeholder">
      <span className="thumb-kind">{badge}</span>
      <span className="thumb-ext">{name ? name.split(".").pop()?.toUpperCase() : "FILE"}</span>
    </div>
  );
});

function LightboxVideoPlayer({
  asset,
  appleAuthorized,
  onOpenExternal,
  onResolvedPath,
}: {
  asset: Asset;
  appleAuthorized: boolean;
  onOpenExternal: (localPath?: string) => void;
  onResolvedPath?: (localPath?: string) => void;
}) {
  const videoRef = useRef<HTMLVideoElement | null>(null);
  const uri = asset.canonical_uri || "";
  const replicaId = asset.canonical_replica_id || "";
  const isApple = uri.startsWith("apple-photos://");
  const localIdentifier = isApple ? uri.slice("apple-photos://".length) : "";

  const [streamUrl, setStreamUrl] = useState<string>("");
  const [posterUrl, setPosterUrl] = useState<string>("");
  const [resolvedLocalPath, setResolvedLocalPath] = useState<string | undefined>(undefined);
  const [loading, setLoading] = useState<boolean>(false);
  const [playbackError, setPlaybackError] = useState<string>("");
  const [errorDetail, setErrorDetail] = useState<string>("");
  const [retryToken, setRetryToken] = useState<number>(0);

  useEffect(() => {
    let cancelled = false;
    setPlaybackError("");
    setErrorDetail("");
    setResolvedLocalPath(undefined);
    onResolvedPath?.(undefined);

    if (!isApple) {
      setLoading(false);
      if (!replicaId) {
        setStreamUrl("");
        setPosterUrl("");
        setPlaybackError(tr("当前视频缺少本地副本索引，暂无法内置播放"));
        return;
      }
      setPosterUrl(api.mediaFileURL(replicaId));
      setStreamUrl(api.mediaVideoURL(replicaId));
      return;
    }

    const cachedPoster =
      appleThumbCache.get(`${localIdentifier}@1600`) ??
      appleThumbCache.get(`${localIdentifier}@480`) ??
      "";
    setPosterUrl(cachedPoster);
    let cancelPoster: (() => void) | undefined;
    if (!cachedPoster && isTauriRuntime() && appleAuthorized && localIdentifier) {
      cancelPoster = enqueueAppleThumb(localIdentifier, 1600, (dataUrl) => {
        if (!cancelled) setPosterUrl(dataUrl);
      });
    }

    if (!isTauriRuntime()) {
      setLoading(false);
      setStreamUrl("");
      setPlaybackError(tr("苹果相册视频播放需要在 macOS 桌面应用中运行"));
      return () => {
        cancelled = true;
        cancelPoster?.();
      };
    }

    if (!appleAuthorized) {
      setLoading(false);
      setStreamUrl("");
      setPlaybackError(tr("尚未获得 Mac 苹果相册访问权限，请先在设置中授权"));
      return () => {
        cancelled = true;
        cancelPoster?.();
      };
    }

    if (!replicaId || !localIdentifier) {
      setLoading(false);
      setStreamUrl("");
      setPlaybackError(tr("当前苹果相册视频缺少有效标识，无法加载"));
      return () => {
        cancelled = true;
        cancelPoster?.();
      };
    }

    setLoading(true);
    setStreamUrl("");
    void (async () => {
      try {
        const localPath = await invoke<string>("apple_photos_video_path", {
          localIdentifier,
        });
        if (cancelled) return;
        setResolvedLocalPath(localPath);
        onResolvedPath?.(localPath);
        await api.registerAppleVideoSession({
          replica_id: replicaId,
          local_path: localPath,
        });
        if (cancelled) return;
        setStreamUrl(api.mediaVideoURL(replicaId));
        setLoading(false);
      } catch (err) {
        if (cancelled) return;
        setLoading(false);
        setPlaybackError(tr("无法加载苹果相册视频（可能尚未从 iCloud 下载或格式受限）"));
        setErrorDetail(err instanceof Error ? err.message : String(err));
      }
    })();

    return () => {
      cancelled = true;
      cancelPoster?.();
    };
  }, [asset.id, replicaId, uri, isApple, localIdentifier, appleAuthorized, retryToken]);

  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.code !== "Space" && e.key !== " ") return;
      if (e.metaKey || e.ctrlKey || e.altKey) return;
      const target = e.target as HTMLElement | null;
      if (
        target &&
        (target.tagName === "INPUT" ||
          target.tagName === "TEXTAREA" ||
          target.tagName === "SELECT" ||
          target.tagName === "BUTTON" ||
          target.isContentEditable)
      ) {
        return;
      }
      const video = videoRef.current;
      if (!video) return;
      e.preventDefault();
      if (video.paused) {
        void video.play().catch(() => {});
      } else {
        video.pause();
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, []);

  if (loading) {
    return (
      <div className="video-loading-overlay">
        {posterUrl && <img className="video-fallback-poster" src={posterUrl} alt="" />}
        <div className="video-overlay-card">
          <div className="video-spinner" aria-hidden="true" />
          <div className="video-overlay-title">{tr("正在加载苹果相册视频...")}</div>
          <div className="video-overlay-detail">{tr("若原片位于 iCloud，系统将自动拉取可播放流")}</div>
        </div>
      </div>
    );
  }

  if (playbackError || !streamUrl) {
    return (
      <div className="video-error-fallback">
        {posterUrl && <img className="video-fallback-poster" src={posterUrl} alt="" />}
        <div className="video-overlay-card">
          <div className="video-overlay-title">
            {playbackError || tr("当前视频编码暂不支持内置播放器解码（如 MKV/全景格式）")}
          </div>
          {errorDetail && <div className="video-overlay-detail mono">{errorDetail}</div>}
          <div className="video-overlay-actions">
            {isApple && !resolvedLocalPath && (
              <button
                className="apple-btn secondary"
                type="button"
                onClick={() => setRetryToken((n) => n + 1)}
              >
                {tr("重试加载")}
              </button>
            )}
            <button
              className="apple-btn primary"
              type="button"
              onClick={() => onOpenExternal(resolvedLocalPath)}
            >
              {tr("用系统播放器打开")}
            </button>
          </div>
        </div>
      </div>
    );
  }

  return (
    <div className="lightbox-video-wrap">
      <video
        ref={videoRef}
        key={streamUrl}
        className="lightbox-video"
        src={streamUrl}
        poster={posterUrl || undefined}
        controls
        autoPlay
        playsInline
        preload="metadata"
        onError={() => {
          setPlaybackError(tr("当前视频编码暂不支持内置播放器解码（如 MKV/全景格式）"));
          setErrorDetail("");
        }}
      />
    </div>
  );
}

function LoadingGrid() {
  return (
    <div className="loading-grid" role="status" aria-label={tr("加载中...")}>
      {Array.from({ length: 12 }, (_, index) => <span key={index} />)}
    </div>
  );
}

function LoadError({ message, retry }: { message: string; retry: () => void }) {
  return <div role="alert" className="library-error">
    {message} <button className="mini-btn" onClick={retry}>{tr("重试")}</button>
  </div>;
}

const replicaCount = (group: DedupeCluster) => group.replicas.length;
const memberCount = (group: SimilarCluster) => group.members.length;

export function App() {
  const { locale, theme } = React.useSyncExternalStore(subscribeAppearance, getAppearance);
  useEffect(() => {
    if (isTauriRuntime()) {
      void invoke("set_ui_preferences", { language: locale, theme })
        .catch(err => console.warn("Native appearance preferences unavailable", err));
    }
  }, [locale, theme]);

  const [settingsSection, setSettingsSection] = useState<SettingsSection | null>(null);
  const settingsRef = useRef<SettingsSection | null>(null);
  const [tab, setTab] = useState<Exclude<Tab, "settings">>("timeline");
  const tabRef = useRef<Exclude<Tab, "settings">>("timeline");
  const historyRef = useRef<Tab[]>(["timeline"]);
  const historyIdxRef = useRef<number>(0);
  const [isDevBuild, setIsDevBuild] = useState<boolean>(
    () => document.title.includes("Dev") || Boolean(import.meta.env.DEV)
  );
  const [appInfo, setAppInfo] = useState<AppInfo>(() => {
    const dev = document.title.includes("Dev") || Boolean(import.meta.env.DEV);
    return {
      name: dev ? "HomeRoll Dev" : "HomeRoll",
      version: "0.9.0",
      build: 9,
      channel: dev ? "dev" : "release",
      prerelease: dev,
      bundle_id: dev ? "com.homeroll.app.dev" : "com.homeroll.app",
      bundle_path: "",
      os_version: "",
      platform: "darwin-aarch64",
      min_macos: "13.0",
      core_url: getCoreBase(),
      core_reachable: false,
    };
  });
  const appInfoRef = useRef<AppInfo>(appInfo);
  const [updateState, setUpdateState] = useState<UpdateState | null>(null);
  const updateStateRef = useRef<UpdateState | null>(null);
  const [updatePreview, setUpdatePreview] = useState<UpdateState | null>(null);
  const [updatePopoverOpen, setUpdatePopoverOpen] = useState(false);
  const updatePopoverOpenRef = useRef(false);
  const [updateActionBusy, setUpdateActionBusy] = useState(false);
  const [confirmRestartWithJobs, setConfirmRestartWithJobs] = useState(false);
  const [feedUrlInput, setFeedUrlInput] = useState("");
  const feedUrlHydratedRef = useRef(false);
  const versionPopoverWrapRef = useRef<HTMLDivElement | null>(null);
  const checkInFlightRef = useRef<Promise<void> | null>(null);
  const launchUpdateCheckDoneRef = useRef(false);
  const runningJobsCountRef = useRef(0);

  useEffect(() => {
    tabRef.current = tab;
  }, [tab]);

  useEffect(() => {
    appInfoRef.current = appInfo;
  }, [appInfo]);

  useEffect(() => {
    updateStateRef.current = updateState;
  }, [updateState]);

  useEffect(() => {
    updatePopoverOpenRef.current = updatePopoverOpen;
  }, [updatePopoverOpen]);

  useEffect(() => {
    if (!isTauriRuntime()) return;
    void getCurrentWindow()
      .title()
      .then((winTitle) => {
        if (winTitle.includes("Dev")) {
          setIsDevBuild(true);
        }
      })
      .catch(() => {});
  }, []);

  const [coreOnline, setCoreOnline] = useState(false);
  const [summary, setSummary] = useState<LedgerSummary | null>(null);
  const [assets, setAssets] = useState<Asset[]>([]);
  const [groupRevision, setGroupRevision] = useState(0);
  const [plan, setPlan] = useState<SyncPlan | null>(null);
  const [applyRes, setApplyRes] = useState<ApplyResult | null>(null);
  const [toast, setToast] = useState<string>("");
  const [busy, setBusy] = useState(false);
  const [jobs, setJobs] = useState<ScanJob[]>([]);
  const [cleanupLogs, setCleanupLogs] = useState<CleanupLog[]>([]);
  const [keepOverrides, setKeepOverrides] = useState<Record<string, string>>({});
  const [pendingCleanup, setPendingCleanup] = useState<{
    title: string;
    items: CleanupActionItem[];
    totalBytes: number;
    note?: string;
    strategyBadge?: string;
    previewItems?: Array<{ name: string; uri: string; sizeBytes: number; keepSummary?: string }>;
  } | null>(null);
  const [aiAdvice, setAiAdvice] = useState<CleanupAdviceResponse | null>(null);
  const [aiAdviceScope, setAiAdviceScope] = useState<"all" | "bursts">("all");
  const [aiBusy, setAiBusy] = useState(false);
  const [aiProviders, setAiProviders] = useState<AIProviderPreset[]>(FALLBACK_AI_PROVIDERS);
  const [selectedProviderId, setSelectedProviderId] = useState<string>(() =>
    inferAIProviderId(FALLBACK_AI_PROVIDERS, { base_url: loadGlobalSettings().aiBaseUrl })
  );
  const [savedAIConfig, setSavedAIConfig] = useState<SavedAIConfig | null>(null);
  const [fetchedModels, setFetchedModels] = useState<string[]>([]);
  const [fetchingModels, setFetchingModels] = useState(false);
  const [showApiKey, setShowApiKey] = useState(false);
  const [showAdvancedAI, setShowAdvancedAI] = useState(false);
  const [useCustomModelInput, setUseCustomModelInput] = useState(false);
  const aiKeyInputRef = useRef<HTMLInputElement | null>(null);
  const aiConfigHydratedRef = useRef(false);
  const providerChangeRef = useRef(0);
  const aiProvidersRef = useRef<AIProviderPreset[]>(FALLBACK_AI_PROVIDERS);
  aiProvidersRef.current = aiProviders;
  const [harnessReport, setHarnessReport] = useState<HarnessReport | null>(null);
  const [harnessBusyId, setHarnessBusyId] = useState<string | null>(null);
  const [showManualMcpCode, setShowManualMcpCode] = useState(false);
  const [mcpFormat, setMcpFormat] = useState<"toml" | "json">("toml");
  const mcpSectionRef = useRef<HTMLDivElement | null>(null);
  const providerSectionRef = useRef<HTMLDivElement | null>(null);
  const lastLiveRefreshRef = useRef<number>(0);
  const finishedCleanupRef = useRef("");

  // Filters, search, tags, zoom & overlays
  const [timelineFilter, setTimelineFilter] = useState<"all" | "bursts" | "tags" | "clutter">("all");
  const [tagData, setTagData] = useState<TagListResponse | null>(null);
  const [activeTag, setActiveTag] = useState<string | null>(null);
  const [queryAssets, setQueryAssets] = useState<Asset[] | null>(null);
  const [queryLoading, setQueryLoading] = useState(false);
  const [queryRefreshTick, setQueryRefreshTick] = useState(0);
  const [customTagInput, setCustomTagInput] = useState("");
  const [tagSaving, setTagSaving] = useState(false);
  const searchReqIdRef = useRef(0);
  const prevActiveTagRef = useRef<string | null>(null);
  const scrollMainRef = useRef<HTMLElement | null>(null);
  const [activeBurstId, setActiveBurstId] = useState<string | null>(null);
  const [activeBurstIndex, setActiveBurstIndex] = useState(0);
  const [dedupeMode, setDedupeMode] = useState<"exact" | "similar">("exact");
  const [searchQuery, setSearchQuery] = useState("");
  const [tileSize, setTileSize] = useState(DEFAULT_TILE_SIZE);
  const groups = useLibraryGroups(groupRevision, tab, dedupeMode, timelineFilter);
  const { items: clusters } = groups.exact;
  const { items: similarClusters } = groups.similar;
  const { items: burstStacks } = groups.bursts;
  const selectedGroups = groups[dedupeMode];
  const reclaimableBytes = useMemo(() => dedupeMode === "exact"
    ? clusters.reduce((total, c) => total + c.reclaimable_bytes, 0)
    : similarClusters.reduce((total, c) => total + c.reclaimable_bytes, 0),
    [dedupeMode, clusters, similarClusters]);
  const [lightboxAssetId, setLightboxAssetId] = useState<string | null>(null);
  const [lightboxVideoLocalPath, setLightboxVideoLocalPath] = useState<string | undefined>(undefined);
  const [showShortcuts, setShowShortcuts] = useState(false);
  const [singleKeyShortcuts, setSingleKeyShortcuts] = useState<boolean>(() =>
    loadSingleKeyShortcutsEnabled()
  );
  const [showLightboxInfo, setShowLightboxInfo] = useState(true);
  const pendingChordRef = useRef<{ key: string; timer: number } | null>(null);
  const searchInputRef = useRef<HTMLInputElement | null>(null);

  // Add Source Sheet Modal
  const [activeSheet, setActiveSheet] = useState<BuiltinSourceKind | null>(null);
  const [sheetError, setSheetError] = useState<string>("");
  const [sheetProgress, setSheetProgress] = useState<string>("");
  const [appleAuthStatus, setAppleAuthStatus] = useState<string>("");
  const [scanName, setScanName] = useState("");
  const [scanPath, setScanPath] = useState("");
  const [pickedPaths, setPickedPaths] = useState<string[]>([]);
  const [candidates, setCandidates] = useState<LocalCandidate[]>([]);
  const [discovering, setDiscovering] = useState(false);
  const [showAllCandidates, setShowAllCandidates] = useState(false);
  const [selectedCandidates, setSelectedCandidates] = useState<Record<string, boolean>>({});
  const [globalSettings, setGlobalSettings] = useState<GlobalSettings>(() => loadGlobalSettings());
  const [permissions, setPermissions] = useState<PermissionReport | null>(null);
  const [checkingPerms, setCheckingPerms] = useState(false);
  const [showOnboarding, setShowOnboarding] = useState(false);
  const [permBannerDismissed, setPermBannerDismissed] = useState(false);
  const appleAutoSyncStartedRef = useRef(false);

  const autoScanEnabled = globalSettings.autoScanEnabled;
  const collapseBursts = globalSettings.collapseBursts;
  const hideArchivedRef = useRef(globalSettings.hideArchived);
  hideArchivedRef.current = globalSettings.hideArchived;

  const scrollPositions = useRef(new Map<string, number>());
  const pageKey = tab === "timeline" ? tab + ":" + timelineFilter : tab === "dedupe" ? tab + ":" + dedupeMode : tab;
  const initialOffset = scrollPositions.current.get(pageKey) ?? 0;
  React.useLayoutEffect(() => {
    const main = scrollMainRef.current;
    if (!main) return;
    main.scrollTop = initialOffset;
    const save = () => scrollPositions.current.set(pageKey, main.scrollTop);
    main.addEventListener("scroll", save, { passive: true });
    return () => main.removeEventListener("scroll", save);
  }, [pageKey]);
  React.useLayoutEffect(() => {
    scrollPositions.current.clear();
    scrollMainRef.current?.scrollTo({ top: 0 });
  }, [searchQuery, activeTag, globalSettings.hideArchived]);

  function updateGlobalSettings(patch: Partial<GlobalSettings>) {
    setGlobalSettings((prev) => {
      const next = { ...prev, ...patch };
      saveGlobalSettings(next);
      return next;
    });
  }

  function handleToggleHideArchived(nextOverride?: boolean) {
    const target =
      typeof nextOverride === "boolean" ? nextOverride : !globalSettings.hideArchived;
    hideArchivedRef.current = target;
    updateGlobalSettings({ hideArchived: target });
    const archivedCount = summary?.archived_assets_count ?? 0;
    if (target) {
      showToast(
        archivedCount > 0
          ? tr("已隐藏 {0} 张已归档照片，仅展示待归档内容", archivedCount)
          : tr("已开启「隐藏已归档」：完成归档对齐的照片将自动从全局照片流中隐去")
      );
    } else {
      showToast(tr("已恢复展示全部照片（含已归档项）"));
    }
    if (coreOnline) {
      void refreshAll(false, "filter");
    }
  }

  const [s3Endpoint, setS3Endpoint] = useState("https://oss-cn-hangzhou.aliyuncs.com");
  const [s3Region, setS3Region] = useState("oss-cn-hangzhou");
  const [s3Bucket, setS3Bucket] = useState("");
  const [s3Prefix, setS3Prefix] = useState("");
  const [s3AK, setS3AK] = useState("");
  const [s3SK, setS3SK] = useState("");

  // Plan, Aligned Storage & Family controls
  const [storageVolumes, setStorageVolumes] = useState<StorageVolume[]>([]);
  const [loadingVolumes, setLoadingVolumes] = useState(false);
  const [archiveConfig, setArchiveConfig] = useState<ArchiveConfig | null>(null);
  const [targetKind, setTargetKind] = useState("local");
  const [targetLoc, setTargetLoc] = useState(() => loadGlobalSettings().defaultArchiveDir);
  const [volumeName, setVolumeName] = useState("");
  const [screenshotMode, setScreenshotMode] = useState<"compress" | "original" | "skip">("compress");
  const [screenshotQuality, setScreenshotQuality] = useState<number>(78);
  const [screenshotMaxEdge, setScreenshotMaxEdge] = useState<number>(1920);
  const [burstMode, setBurstMode] = useState<"best_only" | "all">("best_only");
  const [keepOneSource, setKeepOneSource] = useState<boolean>(true);
  const [postAlignCleanup, setPostAlignCleanup] = useState<CleanupPlan | null>(null);
  const [postAlignPreviewBusy, setPostAlignPreviewBusy] = useState<boolean>(false);
  const keepOneSourceRef = useRef(keepOneSource);
  keepOneSourceRef.current = keepOneSource;
  const targetLocRef = useRef(targetLoc);
  targetLocRef.current = targetLoc;
  const archiveConfigRef = useRef(archiveConfig);
  archiveConfigRef.current = archiveConfig;
  const postAlignReqIdRef = useRef(0);
  const postAlignAutoLoadedKeyRef = useRef("");
  const [alignNudgeDismissed, setAlignNudgeDismissed] = useState(false);
  const [savingArchiveConfig, setSavingArchiveConfig] = useState(false);
  const archiveConfigHydratedRef = useRef(false);
  const [newMemberName, setNewMemberName] = useState("");
  const [newMemberRole, setNewMemberRole] = useState("member");
  const [snapshotPath, setSnapshotPath] = useState("/tmp/homeroll-family-snapshot.json");
  const [cloudDevice, setCloudDevice] = useState(() => loadGlobalSettings().deviceName);
  const [cloudEndpoint, setCloudEndpoint] = useState("https://oss-cn-hangzhou.aliyuncs.com");
  const [cloudRegion, setCloudRegion] = useState("oss-cn-hangzhou");
  const [cloudBucket, setCloudBucket] = useState("");
  const [cloudPrefix, setCloudPrefix] = useState("family");
  const [cloudAK, setCloudAK] = useState("");
  const [cloudSK, setCloudSK] = useState("");

  function showToast(msg: string) {
    setToast(msg);
  }

  useEffect(() => {
    if (!toast) return;
    const t = window.setTimeout(() => setToast(""), 4000);
    return () => window.clearTimeout(t);
  }, [toast]);

  function hydrateAIConfig(
    cfg: SavedAIConfig | null,
    providers: AIProviderPreset[],
    force = false
  ) {
    if (cfg) {
      setSavedAIConfig(cfg);
    }
    if (cfg && cfg.configured && (force || !aiConfigHydratedRef.current)) {
      aiConfigHydratedRef.current = true;
      const pid = inferAIProviderId(providers, cfg);
      setSelectedProviderId(pid);
      if (pid === "custom") {
        setShowAdvancedAI(true);
      }
      const patch: Partial<GlobalSettings> = {
        aiBaseUrl: cfg.base_url || "",
        aiModel: cfg.model || "",
        aiSendThumbnails: Boolean(cfg.send_thumbnails),
      };
      if (cfg.api_key) {
        patch.aiApiKey = cfg.api_key;
      } else if (!cfg.has_api_key) {
        patch.aiApiKey = "";
      }
      updateGlobalSettings(patch);
    } else if (!aiConfigHydratedRef.current && providers.length > 0) {
      aiConfigHydratedRef.current = true;
      const pid = inferAIProviderId(providers, { base_url: globalSettings.aiBaseUrl });
      setSelectedProviderId(pid);
      if (pid === "custom") {
        setShowAdvancedAI(true);
      }
    }
  }

  const photoReview = usePhotoReview();
  const indexBuild = useIndexBuild();
  const ollama = useOllama(
    selectedProviderId === "ollama" && (tab === "ai" || tab === "dedupe"),
    coreOnline,
    savedAIConfig,
    config => hydrateAIConfig(config, aiProvidersRef.current, true)
  );

  function hydrateArchiveConfig(cfg: ArchiveConfig, vols: StorageVolume[], force = false) {
    setArchiveConfig(cfg);
    if (force || !archiveConfigHydratedRef.current) {
      archiveConfigHydratedRef.current = true;
      if (cfg.target_kind) setTargetKind(cfg.target_kind);
      if (cfg.configured && cfg.target_location) {
        setTargetLoc(cfg.target_location);
        setVolumeName(cfg.volume_name || "");
      } else if (!cfg.configured && vols.length > 0 && !force) {
        const topVol = vols.find((v) => v.writable) ?? vols[0];
        if (topVol?.suggested_path) {
          setTargetLoc(topVol.suggested_path);
          setVolumeName(topVol.name);
        }
      }
      if (cfg.screenshot_mode) setScreenshotMode(cfg.screenshot_mode);
      if (cfg.screenshot_quality) setScreenshotQuality(cfg.screenshot_quality);
      if (typeof cfg.screenshot_max_edge === "number") {
        setScreenshotMaxEdge(cfg.screenshot_max_edge);
      }
      if (cfg.burst_mode) setBurstMode(cfg.burst_mode);
      setKeepOneSource(cfg.keep_one_source ?? true);
    }
  }

  async function refreshStorageVolumes(announce = false) {
    setLoadingVolumes(true);
    try {
      const res = await api.storageVolumes();
      const vols = res.volumes ?? [];
      setStorageVolumes(vols);
      if (announce) {
        showToast(
          vols.length > 0
            ? tr("已检测到 {0} 块外接磁盘", vols.length)
            : tr("未检测到已挂载的外接磁盘，请插入后重试或选择本地目录")
        );
      }
    } catch (err) {
      if (announce) showToast(err instanceof Error ? err.message : String(err));
    } finally {
      setLoadingVolumes(false);
    }
  }

  const tagRead = useRef(0);
  async function refreshTags() {
    const id = ++tagRead.current;
    try {
      const res = await api.tags(false);
      if (tagRead.current === id) setTagData(res);
    } catch {
      // ignore if endpoint unavailable
    }
  }

  // Keep the common navigation path independent of disks, AI services,
  // tag extraction and the three multi-megabyte grouping responses.
  const libraryRead = useRef<AbortController | null>(null);
  const extrasRead = useRef(0);
  const summaryRead = useRef(0);
  const refreshTimer = useRef<number | undefined>(undefined);
  const [initialPhotos, setInitialPhotos] = useState(true);
  const [initialClutter, setInitialClutter] = useState(true);
  const [photoError, setPhotoError] = useState("");

  function refreshExtras() {
    const id = ++extrasRead.current;
    void api.listJobs().then(res => {
      if (extrasRead.current !== id) return;
      setJobs(prev => (res.jobs ?? []).map(job => currentJob(prev.find(j => j.id === job.id), job)));
    }).catch(() => {});
    void api.cleanupLogs().then(res => {
      if (extrasRead.current === id) setCleanupLogs(res.logs ?? []);
    }).catch(() => {});
    void api.harnesses(false).then(report => {
      if (extrasRead.current === id && report) setHarnessReport(report);
    }).catch(() => {});
    void Promise.all([
      api.storageVolumes().catch(() => null),
      api.getArchiveConfig().catch(() => null),
    ]).then(([volumes, cfg]) => {
      if (extrasRead.current !== id) return;
      const vols = volumes?.volumes ?? [];
      if (volumes) setStorageVolumes(vols);
      if (cfg) hydrateArchiveConfig(cfg, vols, false);
    });
    void Promise.all([
      api.aiProviders().catch(() => null),
      api.getAIConfig().catch(() => null),
    ]).then(([providers, config]) => {
      if (extrasRead.current !== id) return;
      const presets = providers?.providers?.length ? providers.providers : aiProvidersRef.current;
      if (providers?.providers?.length) setAiProviders(presets);
      if (config || providers) hydrateAIConfig(config, presets, false);
    });
  }

  async function refreshAll(announce = false, mode: "full" | "startup" | "progress" | "filter" = "full") {
    if (mode === "progress" && (libraryRead.current || refreshTimer.current !== undefined)) return;
    if (mode === "full") {
      window.clearTimeout(refreshTimer.current);
      refreshTimer.current = undefined;
    }
    libraryRead.current?.abort();
    const controller = new AbortController();
    libraryRead.current = controller;
    const { signal } = controller;
    const exclude_archived = hideArchivedRef.current;
    try {
      if (mode === "full") await api.health();
      if (signal.aborted) return;
      setCoreOnline(true);
      const photos = api.assets({ limit: 300, exclude_clutter: true, exclude_archived }, signal);
      if (mode !== "filter") {
        const id = ++summaryRead.current;
        void api.summary().then(sum => {
          if (summaryRead.current === id) setSummary(sum);
        }).catch(error => {
          if (summaryRead.current === id) showToast(String(error));
        });
      }
      if (mode === "startup" || mode === "full") {
        setGroupRevision(n => n + 1);
        void refreshTags();
        refreshExtras();
      }
      const normal = (await photos).assets ?? [];
      if (signal.aborted) return;
      setAssets(prev => mergeAssetsById(normal, prev.filter(a => isClutterCategory(a.category))));
      setPhotoError("");
      setInitialPhotos(false);
      if (mode === "progress") return;
      const others = Promise.all([
        api.assets({ limit: 200, category: "screenshot", exclude_archived }, signal),
        api.assets({ limit: 100, category: "non_photo", exclude_archived }, signal),
      ]);
      setQueryRefreshTick(n => n + 1);
      const [screenshots, other] = await others;
      if (signal.aborted) return;
      setInitialClutter(false);
      setAssets(prev => mergeAssetsById(prev.filter(a => !isClutterCategory(a.category)),
        screenshots.assets ?? [], other.assets ?? []));
      if (announce) showToast(tr("已刷新照片台账"));
    } catch (error) {
      if (signal.aborted) return;
      setInitialPhotos(false);
      setInitialClutter(false);
      setPhotoError(error instanceof Error ? error.message : String(error));
      void api.health().catch(() => {
        if (!signal.aborted) setCoreOnline(false);
      });
    } finally {
      if (libraryRead.current === controller) libraryRead.current = null;
    }
  }

  // job_completed and scan_completed commonly describe the same mutation.
  function scheduleRefresh() {
    if (refreshTimer.current !== undefined) return;
    refreshTimer.current = window.setTimeout(() => void refreshAll(), 90);
  }

  function syncAppUIState(overrides?: { active_tab?: Tab; update_popover_open?: boolean }) {
    const info = appInfoRef.current;
    const nextTab = overrides?.active_tab ?? (settingsRef.current ? "settings" : tabRef.current);
    const nextPopover = overrides?.update_popover_open ?? updatePopoverOpenRef.current;
    void api
      .syncUIState({
        active_tab: nextTab,
        update_popover_open: nextPopover,
        app_version: info.version,
        app_build: info.build,
        app_channel: info.channel,
        bundle_id: info.bundle_id,
      })
      .catch(() => {});
  }

  function setPopoverOpen(nextOpen: boolean) {
    if (nextOpen && settingsRef.current) {
      openSettings("updates");
      return;
    }
    updatePopoverOpenRef.current = nextOpen;
    setUpdatePopoverOpen(nextOpen);
    if (!nextOpen) {
      setConfirmRestartWithJobs(false);
    }
    syncAppUIState({ update_popover_open: nextOpen });
  }

  function applyIncomingUpdateState(st: UpdateState) {
    setUpdateState(st);
    updateStateRef.current = st;
    if (!feedUrlHydratedRef.current && typeof st.feed_url === "string") {
      feedUrlHydratedRef.current = true;
      setFeedUrlInput(st.feed_url);
    }
  }

  async function handleCheckUpdates(manual = true, force = false) {
    if (checkInFlightRef.current) {
      return checkInFlightRef.current;
    }
    const run = (async () => {
      setUpdateActionBusy(true);
      setConfirmRestartWithJobs(false);
      if (manual) {
        setUpdatePreview(null);
      }
      try {
        const st = await api.checkUpdates(manual, force);
        applyIncomingUpdateState(st);
        if (manual) {
          if (st.phase === "available") {
            showToast(tr("发现新版本 {0}，可点击下载更新", formatVersionTag(st.target_version)));
          } else if (st.phase === "up_to_date") {
            showToast(tr("当前已是最新版本（{0}）", formatVersionDetail(st.installed_version, st.installed_build)));
          } else if (st.phase === "disabled") {
            showToast(tr("Dev 通道默认关闭自更新，可在「软件更新设置」中填写测试 Feed URL"));
          } else if (st.phase === "error" && st.error) {
            showToast(tr("检查更新失败：{0}", st.error));
          }
        }
      } catch (err) {
        if (manual) {
          showToast(tr("检查更新失败：{0}", err instanceof Error ? err.message : String(err)));
        }
      } finally {
        setUpdateActionBusy(false);
        checkInFlightRef.current = null;
      }
    })();
    checkInFlightRef.current = run;
    return run;
  }

  async function handleDownloadUpdate() {
    if (updatePreview) {
      setUpdatePreview((prev) =>
        prev
          ? {
              ...prev,
              phase: "downloading",
              progress: prev.progress ?? 42,
              downloaded_bytes: prev.downloaded_bytes ?? 5242880,
              total_bytes: prev.total_bytes ?? 12478054,
            }
          : prev
      );
      return;
    }
    setUpdateActionBusy(true);
    setConfirmRestartWithJobs(false);
    try {
      const st = await api.downloadUpdate(false);
      applyIncomingUpdateState(st);
      if (st.phase === "ready") {
        showToast(tr("{0} 已校验就绪，可重启并安装", formatVersionTag(st.target_version)));
      } else if (st.phase === "downloading" || st.phase === "verifying") {
        showToast(tr("正在后台下载 {0}…", formatVersionTag(st.target_version)));
      } else if (st.phase === "error" && st.error) {
        showToast(tr("下载更新失败：{0}", st.error));
      }
    } catch (err) {
      showToast(tr("下载更新失败：{0}", err instanceof Error ? err.message : String(err)));
    } finally {
      setUpdateActionBusy(false);
    }
  }

  async function handleDeferUpdate() {
    const targetVer = (updatePreview ?? updateState)?.target_version ?? "";
    if (updatePreview) {
      setUpdatePreview(null);
      setPopoverOpen(false);
      return;
    }
    setUpdateActionBusy(true);
    try {
      const st = await api.deferUpdate(targetVer);
      applyIncomingUpdateState(st);
      setPopoverOpen(false);
      showToast(tr("已暂缓本次更新提醒，可随时在版本徽章中再次查看"));
    } catch (err) {
      showToast(err instanceof Error ? err.message : String(err));
    } finally {
      setUpdateActionBusy(false);
    }
  }

  async function handleInstallNow(force = false) {
    if (!force && shouldConfirmBeforeQuit(runningJobsCountRef.current)) {
      setConfirmRestartWithJobs(true);
      return;
    }
    setConfirmRestartWithJobs(false);
    if (updatePreview) {
      showToast(tr("当前为 Dev 更新预览态，不会执行真实重启替换"));
      return;
    }
    let active = updateStateRef.current;
    if (!active?.staged_artifact_path) {
      active = await api.getUpdateState().catch(() => active);
      if (active) applyIncomingUpdateState(active);
    }
    const artifactPath = active?.staged_artifact_path;
    if (!artifactPath) {
      showToast(tr("未找到已验证的更新包路径，请重新下载更新"));
      return;
    }
    if (!isTauriRuntime()) {
      showToast(tr("原位重启并安装仅在 macOS 桌面端应用中可用"));
      return;
    }
    setUpdateActionBusy(true);
    try {
      await invoke("stage_update_install", { artifactPath, mode: "restart" });
      showToast(tr("签名校验通过，正在重启并安装更新…"));
    } catch (err) {
      showToast(tr("安装失败：{0}", err instanceof Error ? err.message : String(err)));
    } finally {
      setUpdateActionBusy(false);
    }
  }

  async function handleToggleInstallOnQuit(enabled: boolean) {
    setConfirmRestartWithJobs(false);
    if (updatePreview) {
      setUpdatePreview((prev) => (prev ? { ...prev, install_on_quit: enabled } : prev));
      return;
    }
    let active = updateStateRef.current;
    setUpdateActionBusy(true);
    try {
      if (enabled) {
        if (isTauriRuntime()) {
          if (!active?.staged_artifact_path) {
            active = await api.getUpdateState().catch(() => active);
            if (active) applyIncomingUpdateState(active);
          }
          const artifactPath = active?.staged_artifact_path;
          if (!artifactPath) {
            showToast(tr("未找到已验证的更新包路径，请重新下载更新"));
            return;
          }
          await invoke("stage_update_install", { artifactPath, mode: "on_quit" });
        }
        const st = await api.setInstallOnQuit(true);
        applyIncomingUpdateState(st);
        showToast(tr("已预约退出 HomeRoll 时自动安装更新"));
      } else {
        if (isTauriRuntime()) {
          await invoke("cancel_install_on_quit").catch(() => {});
        }
        const st = await api.setInstallOnQuit(false);
        applyIncomingUpdateState(st);
        showToast(tr("已取消退出时安装预约"));
      }
    } catch (err) {
      showToast(tr("设置退出时安装失败：{0}", err instanceof Error ? err.message : String(err)));
    } finally {
      setUpdateActionBusy(false);
    }
  }

  async function handleRetryUpdate() {
    if (updatePreview) {
      setUpdatePreview(null);
      return;
    }
    setUpdateActionBusy(true);
    try {
      const resetState = await api.resetUpdateError();
      applyIncomingUpdateState(resetState);
    } catch {
      // continue to re-check
    } finally {
      setUpdateActionBusy(false);
    }
    await handleCheckUpdates(true, true);
  }

  async function handleUpdatePrefs(patch: {
    auto_check?: boolean;
    auto_download?: boolean;
    feed_url?: string;
  }) {
    setUpdateActionBusy(true);
    try {
      const st = await api.configureUpdater(patch);
      applyIncomingUpdateState(st);
      if (typeof st.feed_url === "string") {
        setFeedUrlInput(st.feed_url);
      }
      if (patch.feed_url !== undefined) {
        showToast(patch.feed_url ? tr("已保存自定义更新源 Feed URL") : tr("已恢复默认更新源设置"));
      } else if (patch.auto_check !== undefined) {
        showToast(patch.auto_check ? tr("已开启自动检查更新") : tr("已关闭自动检查更新"));
      } else if (patch.auto_download !== undefined) {
        showToast(patch.auto_download ? tr("已开启自动下载更新") : tr("已关闭自动下载更新"));
      }
    } catch (err) {
      showToast(tr("保存更新设置失败：{0}", err instanceof Error ? err.message : String(err)));
    } finally {
      setUpdateActionBusy(false);
    }
  }

  // The dialog has its own section state. Opening it never replaces the
  // current view or adds an entry to the sidebar navigation history.
  function openSettings(section: SettingsSection = "appearance") {
    if (updatePopoverOpenRef.current) {
      updatePopoverOpenRef.current = false;
      setUpdatePopoverOpen(false);
      setConfirmRestartWithJobs(false);
    }
    const previous = settingsRef.current;
    settingsRef.current = section;
    setSettingsSection(section);
    if (section === "permissions" && previous !== section) void runPermissionCheck(false);
    if (!previous) syncAppUIState({ active_tab: "settings", update_popover_open: false });
  }

  function closeSettings() {
    settingsRef.current = null;
    setSettingsSection(null);
    setConfirmRestartWithJobs(false);
    syncAppUIState({ active_tab: tabRef.current });
  }

  function navigateTab(next: Tab, recordHistory = true) {
    if (next === "settings") {
      openSettings(settingsRef.current ?? "appearance");
      return;
    }
    if (settingsRef.current) {
      settingsRef.current = null;
      setSettingsSection(null);
      setConfirmRestartWithJobs(false);
    }
    if (tabRef.current !== next) setLightboxAssetId(null);
    setTab(next);
    tabRef.current = next;
    if (recordHistory) {
      const curr = historyRef.current[historyIdxRef.current];
      if (curr !== next) {
        historyRef.current = [...historyRef.current.slice(0, historyIdxRef.current + 1), next];
        historyIdxRef.current = historyRef.current.length - 1;
      }
    }
    if (coreOnline) {
      syncAppUIState({ active_tab: next });
    }
  }

  function openSourceConfig(kind: BuiltinSourceKind) {
    setScanName("");
    setScanPath("");
    setPickedPaths([]);
    setSheetError("");
    setSheetProgress("");
    setActiveSheet(kind);
    if (kind === "apple") {
      if (isTauriRuntime()) {
        void invoke<{ authorizationStatus: string }>("apple_photos_status")
          .then((st) => setAppleAuthStatus(st.authorizationStatus))
          .catch(() => setAppleAuthStatus("unknown"));
      } else {
        setAppleAuthStatus("desktop_required");
      }
    }
  }

  async function runDiscoverLocal(silent = false) {
    setDiscovering(true);
    try {
      const res = await api.discoverLocal();
      const list = res.candidates ?? [];
      setCandidates(list);
      setSelectedCandidates((prev) => {
        const next: Record<string, boolean> = {};
        for (const c of list) {
          if (c.already_connected || c.kind === "apple-photos") continue;
          if (prev[c.path] !== undefined) {
            next[c.path] = prev[c.path];
          }
        }
        return next;
      });
      if (!silent) {
        showToast(list.length > 0 ? tr("自动发现 {0} 个本机/外接盘候选源", list.length) : tr("未自动探测到新的照片目录，可手动选择目录"));
      }
    } catch (err) {
      if (!silent) {
        showToast(err instanceof Error ? err.message : String(err));
      }
    } finally {
      setDiscovering(false);
    }
  }

  async function pickNativeFolders(allowMultiple: boolean, allowCreate: boolean, message: string): Promise<string[]> {
    if (!isTauriRuntime()) {
      showToast(tr("原生系统目录选择器仅在 macOS 桌面端可用，请直接输入路径"));
      return [];
    }
    try {
      return await invoke<string[]>("pick_folders", {
        allowMultiple,
        allowCreate,
        message,
      });
    } catch (err) {
      showToast(err instanceof Error ? err.message : String(err));
      return [];
    }
  }

  async function handlePickSourceFolders() {
    const multi = activeSheet === "local";
    const msg =
      activeSheet === "takeout"
        ? tr("选择 Google Takeout 解压目录（HomeRoll 仅只读扫描）")
        : activeSheet === "yike"
        ? tr("选择一刻相册导出目录（HomeRoll 仅只读扫描）")
        : tr("选择一个或多个照片目录 / 外接硬盘（HomeRoll 仅只读扫描）");
    const paths = await pickNativeFolders(multi, false, msg);
    if (paths.length === 0) return;
    if (multi && paths.length > 1) {
      setPickedPaths(paths);
      setScanPath(paths[0]);
    } else {
      setPickedPaths([]);
      setScanPath(paths[0]);
    }
  }

  const isAppleAuthorized =
    (permissions?.photos_status ?? appleAuthStatus) === "authorized" ||
    (permissions?.photos_status ?? appleAuthStatus) === "limited";

  const explorer = useExplorer({
    active: tab === "explore", online: coreOnline, search: searchQuery,
    hideArchived: globalSettings.hideArchived, refreshTick: queryRefreshTick,
    busy: busy || !!activeSheet || !!pendingCleanup || !!settingsSection || showOnboarding,
    previewOpen: !!lightboxAssetId, job: jobs.find(j => j.kind === "photo_metadata"),
    onJob: upsertJobState,
    onApple: isTauriRuntime() && isAppleAuthorized && !globalSettings.appleAutoConnectOptOut &&
      summary?.sources?.some(source => source.kind === "apple-photos")
      ? () => scanApplePhotosDirect({ navigateToTimeline: false, auto: true }) : undefined,
    scrollTop: () => scrollMainRef.current?.scrollTo({ top: 0 }),
  });

  async function scanApplePhotosDirect(options?: { navigateToTimeline?: boolean; auto?: boolean }) {
    const navigateToTimeline = options?.navigateToTimeline ?? true;
    const isAuto = options?.auto ?? false;
    if (!isTauriRuntime()) {
      if (!isAuto) openSourceConfig("apple");
      return;
    }
    updateGlobalSettings({ appleAutoConnectOptOut: false });
    setBusy(true);
    showToast(
      isAuto
        ? tr("已获得苹果相册权限，正在自动接入系统图库（上限 {0} 项）...", globalSettings.applePhotosLimit)
        : tr("正在只读索引 Mac 苹果相册（上限 {0} 项）...", globalSettings.applePhotosLimit)
    );
    try {
      const records = await invoke<unknown[]>("apple_photos_authorize_and_list", {
        limit: globalSettings.applePhotosLimit,
      });
      await invoke("ensure_core_running").catch(() => {});
      const res = await api.ingestApplePhotos({
        source_name: "Mac 苹果相册",
        records,
      });
      showToast(tr("Mac 苹果相册已自动接入：索引 {0} 项（新增 {1}，去重 {2}）", res.media_indexed, res.new_assets, res.duplicate_hits));
      await refreshAll();
      await runDiscoverLocal(true);
      if (navigateToTimeline) {
        navigateTab("timeline", true);
      }
    } catch (err) {
      const msg = err instanceof Error ? err.message : String(err);
      showToast(tr("苹果相册索引失败：{0}", msg));
    } finally {
      setBusy(false);
    }
  }

  function upsertJobState(job: ScanJob) {
    setJobs((prev) => {
      const idx = prev.findIndex((j) => j.id === job.id);
      if (idx >= 0) {
        const next = [...prev];
        next[idx] = currentJob(prev[idx], job);
        return next;
      }
      return [job, ...prev].slice(0, 16);
    });
  }

  async function handleConfirmCleanup() {
    if (!pendingCleanup || pendingCleanup.items.length === 0) return;
    const items = pendingCleanup.items;
    const label = pendingCleanup.title;
    setBusy(true);
    try {
      const job = await api.startCleanupJob({ items, confirm: true, label });
      setPendingCleanup(null);
      upsertJobState(job);
      if (finishedCleanupRef.current !== job.id) {
        showToast(tr("已加入后台低占用清理队列（{0} 份），可自由切换页面浏览照片", items.length));
      }
    } catch (err) {
      showToast(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  async function handleRestoreCleanup(logId: string, name: string) {
    setBusy(true);
    try {
      await api.restoreCleanupLog(logId);
      showToast(tr("已将「{0}」恢复回原目录并重新加入台账", name));
      await refreshAll();
    } catch (err) {
      showToast(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  function queueExactClusterCleanup(c: DedupeCluster) {
    const keepId = keepOverrides[c.asset_id] || c.canonical_replica_id;
    const localRedundant = c.replicas.filter((r) => r.id !== keepId && !r.uri.includes("://"));
    if (localRedundant.length === 0) {
      showToast(tr("该组没有可移入废纸篓的本地冗余文件（远程/苹果图库原片仅在归档时跳过）"));
      return;
    }
    setPendingCleanup({
      title: tr("清理本组 {0} 份完全重复副本", localRedundant.length),
      items: localRedundant.map((r) => ({
        replica_id: r.id,
        keep_replica_id: keepId,
        reason: "精确重复一键清理",
      })),
      totalBytes: localRedundant.reduce((acc, r) => acc + r.size_bytes, 0),
    });
  }

  function queueSimilarClusterCleanup(sc: SimilarCluster) {
    const keepId = keepOverrides[sc.cluster_id] || sc.canonical_replica_id;
    const localRedundant = sc.members
      .map((m) => m.replica)
      .filter((r) => r.id !== keepId && !r.uri.includes("://"));
    if (localRedundant.length === 0) {
      showToast(tr("该组没有可移入废纸篓的本地相似副本"));
      return;
    }
    setPendingCleanup({
      title: tr("清理本组 {0} 张视觉相似冗余副本", localRedundant.length),
      items: localRedundant.map((r) => ({
        replica_id: r.id,
        keep_replica_id: keepId,
        reason: "视觉相似一键清理",
      })),
      totalBytes: localRedundant.reduce((acc, r) => acc + r.size_bytes, 0),
    });
  }

  function queueAllCurrentModeCleanup() {
    const items: CleanupActionItem[] = [];
    let totalBytes = 0;
    if (dedupeMode === "exact") {
      for (const c of clusters) {
        const keepId = keepOverrides[c.asset_id] || c.canonical_replica_id;
        for (const r of c.replicas) {
          if (r.id !== keepId && !r.uri.includes("://")) {
            items.push({ replica_id: r.id, keep_replica_id: keepId, reason: "批量精确重复清理" });
            totalBytes += r.size_bytes;
          }
        }
      }
    } else {
      for (const sc of similarClusters) {
        const keepId = keepOverrides[sc.cluster_id] || sc.canonical_replica_id;
        for (const m of sc.members) {
          if (m.replica.id !== keepId && !m.replica.uri.includes("://")) {
            items.push({
              replica_id: m.replica.id,
              keep_replica_id: keepId,
              reason: "批量视觉相似清理",
            });
            totalBytes += m.replica.size_bytes;
          }
        }
      }
    }
    if (items.length === 0) {
      showToast(tr("当前页没有可移入废纸篓的本地冗余文件"));
      return;
    }
    setPendingCleanup({
      title: tr("一键清理当前全部 {0} 份冗余副本", items.length),
      items,
      totalBytes,
    });
  }

  function handleSelectAIProvider(p: AIProviderPreset) {
    providerChangeRef.current++;
    aiConfigHydratedRef.current = true;
    setSelectedProviderId(p.id);
    setFetchedModels([]);
    setUseCustomModelInput(p.id === "custom");
    setShowAdvancedAI(p.id === "custom");
    // Keep local selections as drafts until a successful run has saved them.
    if (p.id === "ollama") {
      ollama.refresh();
      return;
    }
    const nextModel = p.default_model || "";
    const nextKey =
      !p.requires_key
        ? ""
        : savedAIConfig?.provider_id === p.id && savedAIConfig.api_key
        ? savedAIConfig.api_key
        : selectedProviderId === p.id
        ? globalSettings.aiApiKey
        : "";
    updateGlobalSettings({
      aiBaseUrl: p.base_url,
      aiModel: nextModel,
      aiSendThumbnails: p.supports_vision,
      aiApiKey: nextKey,
    });
    showToast(tr("已一键套用「{0}」配置（推荐模型：{1}）", tr(p.name), nextModel || tr("自定义")));
  }

  async function handleOpenAIProviderConsole(p: AIProviderPreset) {
    if (!p.console_url) return;
    try {
      await api.openAIProviderConsole({ provider_id: p.id, url: p.console_url });
      if (p.id === "ollama") {
        showToast(tr("已在系统浏览器打开 Ollama 页面"));
      } else {
        showToast(tr("已在系统浏览器打开 {0} 控制台，创建 Key 后回到此处粘贴即可", tr(p.name)));
      }
    } catch (err) {
      showToast(tr("无法打开浏览器：{0}", err instanceof Error ? err.message : String(err)));
    }
  }

  async function handleTestBYOK(options?: { apiKeyOverride?: string; saveOnSuccess?: boolean }) {
    const baseUrl = globalSettings.aiBaseUrl.trim();
    const model = globalSettings.aiModel.trim();
    const apiKey =
      options?.apiKeyOverride !== undefined
        ? options.apiKeyOverride.trim()
        : globalSettings.aiApiKey.trim();
    const activePreset = aiProviders.find((p) => p.id === selectedProviderId);
    const hasSavedServerKey = Boolean(
      savedAIConfig?.has_api_key && savedAIConfig.provider_id === selectedProviderId
    );
    if (!baseUrl || !model) {
      showToast(tr("请先选择供应商并确认 Base URL 和模型名称"));
      return;
    }
    if (activePreset?.requires_key && selectedProviderId !== "custom" && !apiKey && !hasSavedServerKey) {
      aiKeyInputRef.current?.focus();
      showToast(tr("请先粘贴或输入「{0}」的 API Key", tr(activePreset.name)));
      return;
    }
    const saveOnSuccess = options?.saveOnSuccess ?? true;
    setAiBusy(true);
    try {
      const res = await api.testAI({
        base_url: baseUrl,
        api_key: apiKey,
        model,
        send_thumbnails: globalSettings.aiSendThumbnails,
        provider_id: selectedProviderId,
        save_on_success: saveOnSuccess,
      });
      if (saveOnSuccess) {
        if (res.config) {
          setSavedAIConfig(res.config);
        } else {
          const refreshed = await api.getAIConfig().catch(() => null);
          if (refreshed) {
            setSavedAIConfig(refreshed);
          } else {
            setSavedAIConfig({
              configured: true,
              provider_id: selectedProviderId,
              base_url: baseUrl,
              api_key: apiKey,
              has_api_key: Boolean(apiKey || hasSavedServerKey),
              model: res.model || model,
              send_thumbnails: globalSettings.aiSendThumbnails,
              verified_at: new Date().toISOString(),
              last_test_reply: res.reply,
            });
          }
        }
      }
      showToast(
        tr("{0}（{1}）：{2}", saveOnSuccess ? tr("已保存并连通") : tr("模型连接成功"), res.model, res.reply.slice(0, 48))
      );
    } catch (err) {
      showToast(tr("模型连接失败：{0}", err instanceof Error ? err.message : String(err)));
    } finally {
      setAiBusy(false);
    }
  }

  async function handlePasteAndTestAI() {
    if (!navigator.clipboard?.readText) {
      aiKeyInputRef.current?.focus();
      showToast(tr("请在输入框中按 ⌘V 粘贴 API Key，然后点击「一键测试并保存」"));
      return;
    }
    try {
      const raw = await navigator.clipboard.readText();
      const pasted = raw.trim();
      if (!pasted) {
        aiKeyInputRef.current?.focus();
        showToast(tr("剪贴板为空，请先复制 API Key，或在输入框按 ⌘V 粘贴"));
        return;
      }
      updateGlobalSettings({ aiApiKey: pasted });
      await handleTestBYOK({ apiKeyOverride: pasted, saveOnSuccess: true });
    } catch {
      aiKeyInputRef.current?.focus();
      showToast(tr("无法自动读取剪贴板，请在输入框中按 ⌘V 粘贴 API Key 后测试保存"));
    }
  }

  async function handleFetchAIModels() {
    const baseUrl = globalSettings.aiBaseUrl.trim();
    if (!baseUrl) {
      showToast(tr("请先选择供应商或填写 Base URL"));
      return;
    }
    setFetchingModels(true);
    try {
      const res = await api.fetchAIModels({
        base_url: baseUrl,
        api_key: globalSettings.aiApiKey.trim(),
        model: globalSettings.aiModel.trim(),
        send_thumbnails: globalSettings.aiSendThumbnails,
      });
      const list = res.models ?? [];
      setFetchedModels(list);
      if (!globalSettings.aiModel.trim() && list.length > 0) {
        updateGlobalSettings({ aiModel: list[0] });
        setUseCustomModelInput(false);
      }
      showToast(
        list.length > 0 ? tr("已拉取 {0} 个可用模型", res.count || list.length) : tr("端点未返回可用模型列表")
      );
    } catch (err) {
      showToast(tr("拉取模型列表失败：{0}", err instanceof Error ? err.message : String(err)));
    } finally {
      setFetchingModels(false);
    }
  }

  function openAIModels() {
    navigateTab("ai", true);
    // The provider controls are below the MCP section, outside the initial viewport.
    requestAnimationFrame(() => {
      providerSectionRef.current?.scrollIntoView({ block: "end" });
    });
  }

  async function handleRunBYOKAdvisor(
    scopeOverride?: "all" | "bursts" | "exact" | "similar"
  ) {
    const local = selectedProviderId === "ollama";
    if (local && !ollama.ready) {
      openAIModels();
      showToast(tr("请先在「AI 助手」中选择并运行本机模型"));
      return;
    }
    const model = local ? ollama.id : globalSettings.aiModel.trim();
    const baseUrl = local ? LOCAL_OLLAMA_URL : globalSettings.aiBaseUrl.trim();
    if (!baseUrl || !model) {
      openAIModels();
      showToast(tr("请先在「AI 助手」一键配置 AI 模型供应商（通义千问 / Gemini / OpenAI / Ollama 等）"));
      return;
    }
    const targetScope = scopeOverride ?? dedupeMode;
    const bannerScope: "all" | "bursts" = targetScope === "bursts" ? "bursts" : "all";
    setAiBusy(true);
    try {
      const job = await api.startAIAdviseJob({
        base_url: baseUrl,
        api_key: local ? "" : globalSettings.aiApiKey.trim(),
        model,
        send_thumbnails: local ? ollama.sendThumbnails : globalSettings.aiSendThumbnails,
        scope: targetScope,
        max_distance: targetScope === "bursts" ? 14 : 8,
      });
      setAiAdviceScope(bannerScope);
      upsertJobState(job);
      showToast(tr("已启动 AI 后台审图任务（低占用运行），可自由切换页面"));
    } catch (err) {
      showToast(tr("AI 审图失败：{0}", err instanceof Error ? err.message : String(err)));
    } finally {
      setAiBusy(false);
    }
  }

  function copyTextToClipboard(text: string, label: string) {
    if (navigator.clipboard) {
      void navigator.clipboard
        .writeText(text)
        .then(() => showToast(tr("已复制 {0} 到剪贴板", label)))
        .catch(() => showToast(tr("复制失败，请手动选中文本复制")));
    }
  }

  async function handleVerifyHarnesses(harnessId = "all") {
    setHarnessBusyId(harnessId === "all" ? "verify" : harnessId);
    try {
      const rep = await api.verifyHarnesses(harnessId);
      setHarnessReport(rep);
      if (rep.detected_count === 0) {
        showToast(tr("未检测到本机 AI 工具"));
      } else if (harnessId === "all") {
        showToast(
          tr("运行状态体检完成：{0} / {1} 个 Harness 运行正常（MCP 桥接{2}）", rep.healthy_count, rep.detected_count, rep.bridge_live ? tr("在线") : tr("未连接"))
        );
      } else {
        const target = rep.harnesses.find((h) => h.id === harnessId);
        showToast(
          target?.detected
            ? tr("{0}：{1}", target.name, statusText(target.health_detail) || harnessHealthMeta(target.health_status).label)
            : tr("体检完成")
        );
      }
    } catch (err) {
      showToast(tr("检测运行状态失败：{0}", err instanceof Error ? err.message : String(err)));
    } finally {
      setHarnessBusyId(null);
    }
  }

  async function handleInstallHarness(harnessId: string, name?: string) {
    setHarnessBusyId(harnessId);
    try {
      const res = await api.installHarness(harnessId);
      if (res.report) {
        setHarnessReport(res.report);
      }
      if (harnessId === "all") {
        const count = res.installed?.length ?? 0;
        showToast(
          count > 0
            ? tr("已为 {0} 个本机 Harness 安装 HomeRoll 插件（{1} / {2} 运行正常）", count, res.report.healthy_count, res.report.detected_count)
            : tr("已完成本机 Harness 插件安装校验（{0} / {1} 运行正常）", res.report.healthy_count, res.report.detected_count)
        );
      } else {
        const target = res.report?.harnesses.find((h) => h.id === harnessId);
        const targetName = name || target?.name || harnessId;
        showToast(
          target?.health_status === "healthy"
            ? tr("{0} 插件安装完成，已识别就绪", targetName)
            : tr("{0} 插件配置已更新", targetName)
        );
      }
    } catch (err) {
      showToast(tr("安装插件失败：{0}", err instanceof Error ? err.message : String(err)));
    } finally {
      setHarnessBusyId(null);
    }
  }

  async function handleLaunchHarnessTerminal(harnessId: string, name?: string) {
    setHarnessBusyId(`launch:${harnessId}`);
    try {
      const res = await api.launchHarnessTerminal({ harness_id: harnessId });
      const toolCount = harnessReport?.mcp_tool_count || 34;
      if (harnessId === "shell") {
        showToast(tr("已在 {0}打开 HomeRoll 工作终端", res.terminal || tr("macOS 终端")));
      } else {
        showToast(
          tr("已在 macOS 终端启动 {0}（HomeRoll {1} 个 MCP 工具已就绪）", name || harnessId, toolCount)
        );
      }
    } catch (err) {
      showToast(tr("打开终端失败：{0}", err instanceof Error ? err.message : String(err)));
    } finally {
      setHarnessBusyId(null);
    }
  }

  async function handleCancelJob(jobId: string) {
    try {
      const target = jobs.find((j) => j.id === jobId);
      await api.cancelJob(jobId);
      if (target?.kind === "cleanup_trash") {
        showToast(tr("正在停止后台清理任务（已移入废纸篓的项目随时可恢复）"));
      } else if (target?.kind === "ai_advise") {
        showToast(tr("正在停止 AI 后台审图任务"));
      } else {
        showToast(tr("正在停止该后台扫描任务（已索引的照片会保留）"));
      }
    } catch (err) {
      showToast(err instanceof Error ? err.message : String(err));
    }
  }

  async function handleScanSingleCandidate(c: LocalCandidate) {
    if (c.kind === "apple-photos") {
      if (isAppleAuthorized) {
        await scanApplePhotosDirect();
      } else {
        openSourceConfig("apple");
      }
      return;
    }
    try {
      const job =
        c.kind === "google-photos"
          ? await api.startTakeoutScanJob({ source_name: c.name, path: c.path })
          : await api.startLocalScanJob({ source_name: c.name, kind: c.kind, path: c.path });
      upsertJobState(job);
      showToast(tr("已加入后台扫描：「{0}」，可继续自由浏览或其他操作", c.name));
    } catch (err) {
      showToast(err instanceof Error ? err.message : String(err));
    }
  }

  async function handleScanSelectedCandidates() {
    const chosen = candidates.filter(
      (c) => !c.already_connected && c.kind !== "apple-photos" && selectedCandidates[c.path]
    );
    if (chosen.length === 0) return;
    try {
      for (const c of chosen) {
        const job =
          c.kind === "google-photos"
            ? await api.startTakeoutScanJob({ source_name: c.name, path: c.path })
            : await api.startLocalScanJob({ source_name: c.name, kind: c.kind, path: c.path });
        upsertJobState(job);
      }
      setSelectedCandidates({});
      showToast(tr("已将 {0} 个目录加入后台独立扫描，无需等待", chosen.length));
    } catch (err) {
      showToast(err instanceof Error ? err.message : String(err));
    }
  }

  async function handleRescanSources(sourceId = "", silent = false) {
    try {
      const job = await api.startRescanJob(sourceId);
      upsertJobState(job);
      if (!silent) {
        showToast(tr("已在后台启动「{0}」，未变更文件自动极速跳过", job.source_name));
      }
    } catch (err) {
      if (!silent) showToast(err instanceof Error ? err.message : String(err));
    }
  }

  async function handleDeleteSource(sourceId: string, sourceName: string, sourceKind?: string) {
    setBusy(true);
    try {
      if (sourceKind === "apple-photos") {
        updateGlobalSettings({ appleAutoConnectOptOut: true });
      }
      const res = await api.deleteSource(sourceId);
      showToast(tr("已从台账移除「{0}」（清理 {1} 条索引，未改动磁盘原文件）", sourceName, res.removed_replicas));
      await refreshAll();
      await runDiscoverLocal(true);
    } catch (err) {
      showToast(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  async function runPermissionCheck(announce = false): Promise<PermissionReport | null> {
    setCheckingPerms(true);
    try {
      if (isTauriRuntime()) {
        const rep = await invoke<PermissionReport>("check_permissions");
        setPermissions(rep);
        setAppleAuthStatus(rep.photos_status);
        if (rep.hostname && globalSettings.deviceName === "mac-studio") {
          updateGlobalSettings({ deviceName: rep.hostname });
          setCloudDevice(rep.hostname);
        }
        if (announce) {
          const pMeta = photosStatusMeta(rep.photos_status);
          showToast(tr("权限体检完成 · 苹果相册：{0}，本地引擎：{1}", pMeta.label, rep.core_reachable ? tr("正常") : tr("离线")));
        }
        return rep;
      } else {
        const st = await api.applePhotosStatus().catch(() => ({
          platform: "web",
          authorizationStatus: "desktop_required",
        }));
        const rep: PermissionReport = {
          platform: st.platform,
          photos_status: st.authorizationStatus,
          pictures_readable: true,
          desktop_readable: true,
          downloads_readable: true,
          volumes_readable: true,
          core_reachable: coreOnline,
          hostname: globalSettings.deviceName,
        };
        setPermissions(rep);
        if (announce) showToast(tr("已完成本地服务状态检查"));
        return rep;
      }
    } catch (err) {
      if (announce) showToast(err instanceof Error ? err.message : String(err));
      return null;
    } finally {
      setCheckingPerms(false);
    }
  }

  async function handleRequestApplePhotosPermission() {
    if (!isTauriRuntime()) {
      showToast(tr("请在 HomeRoll macOS 桌面端中发起系统照片授权"));
      return;
    }
    setBusy(true);
    try {
      const nextStatus = await invoke<string>("apple_photos_request_auth");
      setAppleAuthStatus(nextStatus);
      await runPermissionCheck(false);
      if (nextStatus === "authorized" || nextStatus === "limited") {
        appleAutoSyncStartedRef.current = true;
        await scanApplePhotosDirect({ navigateToTimeline: false, auto: true });
      } else if (nextStatus === "denied" || nextStatus === "restricted") {
        showToast(tr("照片权限被拒绝，可点击「打开系统照片设置」手动开启"));
      }
    } catch (err) {
      showToast(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  async function handleOpenPrivacyPane(pane: "Privacy_Photos" | "Privacy_FilesAndFolders" | "Privacy_AllFiles") {
    if (!isTauriRuntime()) return;
    try {
      await invoke("open_privacy_settings", { pane });
      showToast(tr("已打开 macOS 系统隐私设置，授权后切回 HomeRoll 会自动刷新状态"));
    } catch (err) {
      showToast(err instanceof Error ? err.message : String(err));
    }
  }

  async function handleEnsureCoreHealthy() {
    setBusy(true);
    try {
      if (isTauriRuntime()) {
        await invoke("ensure_core_running");
      }
      await refreshAll(true);
      await runPermissionCheck(false);
    } catch (err) {
      showToast(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  function finishOnboarding() {
    updateGlobalSettings({ onboardingCompleted: true });
    setShowOnboarding(false);
    showToast(tr("全局配置已保存，可随时在「设置与权限 (⌘,)」中补检授权"));
  }

  function toggleAutoScan() {
    const next = !globalSettings.autoScanEnabled;
    updateGlobalSettings({ autoScanEnabled: next });
    showToast(
      next
        ? tr("已开启自动增量扫描（每 {0} 分钟检查新照片）", globalSettings.autoScanMinutes)
        : tr("已关闭自动增量扫描")
    );
  }

  useEffect(() => {
    let active = true;
    let retryTimer: number | undefined;
    let es: EventSource | null = null;

    const connect = async () => {
      try {
        let resolvedInfo = appInfoRef.current;
        if (isTauriRuntime()) {
          try {
            const realInfo = await invoke<AppInfo>("app_info");
            if (!active) return;
            if (realInfo.core_url) {
              setCoreBase(realInfo.core_url);
            }
            resolvedInfo = realInfo;
            appInfoRef.current = realInfo;
            setAppInfo(realInfo);
            setIsDevBuild(realInfo.channel === "dev" || Boolean(realInfo.prerelease));
          } catch {
            // fallback to initial appInfo
          }
        }
        await api.health();
        if (!active) return;

        void refreshAll(false, "startup");
        try {
          const configured = await api.configureUpdater({
            installed_version: resolvedInfo.version,
            installed_build: resolvedInfo.build,
            channel: resolvedInfo.channel,
            prerelease: resolvedInfo.prerelease,
            platform: resolvedInfo.platform,
            os_version: resolvedInfo.os_version,
            bundle_id: resolvedInfo.bundle_id,
          });
          if (active) {
            applyIncomingUpdateState(configured);
            if (
              !launchUpdateCheckDoneRef.current &&
              configured.auto_check &&
              (configured.channel !== "dev" || Boolean(configured.feed_url)) &&
              configured.phase !== "downloading" &&
              configured.phase !== "verifying" &&
              configured.phase !== "ready"
            ) {
              launchUpdateCheckDoneRef.current = true;
              void handleCheckUpdates(false, false);
            }
          }
        } catch {
          const fallbackSt = await api.getUpdateState().catch(() => null);
          if (active && fallbackSt) {
            applyIncomingUpdateState(fallbackSt);
          }
        }

        syncAppUIState({
          active_tab: settingsRef.current ? "settings" : tabRef.current,
          update_popover_open: updatePopoverOpenRef.current,
        });

        es = new EventSource(api.eventsURL());
        // The stream has no replay buffer. Reconcile missed changes on reconnect.
        let disconnected = false;
        es.addEventListener("error", () => { disconnected = true; });
        es.addEventListener("open", () => {
          if (disconnected) scheduleRefresh();
          disconnected = false;
        });
        es.addEventListener("update_state", (e) => {
          try {
            const ev = JSON.parse((e as MessageEvent).data) as {
              payload?: UpdateState & { state?: UpdateState };
            };
            const st = ev.payload?.state ?? (ev.payload?.phase ? (ev.payload as UpdateState) : null);
            if (st) {
              applyIncomingUpdateState(st);
            }
          } catch {
            // ignore
          }
        });
        es.addEventListener("app_action", (e) => {
          try {
            const ev = JSON.parse((e as MessageEvent).data) as {
              actor: string;
              payload?: {
                action?: string;
                active_tab?: Tab;
                preview?: Record<string, unknown> | null;
                open_popover?: boolean;
                [key: string]: unknown;
              };
            };
            const action = ev.payload?.action;
            const nextTab = ev.payload?.active_tab;
            if (action === "navigate_family") {
              navigateTab("family", true);
            } else if (action === "check_updates") {
              setPopoverOpen(true);
              void handleCheckUpdates(true, false);
            } else if (action === "open_update_popover") {
              setPopoverOpen(true);
            } else if (action === "close_update_popover") {
              setPopoverOpen(false);
            } else if (action === "restart_and_install") {
              void handleInstallNow(true);
            } else if (action === "install_on_quit") {
              void handleToggleInstallOnQuit(true);
            } else if (action === "set_update_preview") {
              if (appInfoRef.current.channel === "dev" || !isTauriRuntime()) {
                const rawPreview =
                  ev.payload && "preview" in ev.payload
                    ? ((ev.payload.preview ?? null) as Record<string, unknown> | null)
                    : (ev.payload as Record<string, unknown>);
                const nextPreview = applyUpdatePreview(
                  updateStateRef.current,
                  appInfoRef.current,
                  rawPreview
                );
                setUpdatePreview(nextPreview);
                if (typeof ev.payload?.open_popover === "boolean") {
                  setPopoverOpen(ev.payload.open_popover);
                }
              }
            } else if (
              nextTab === "overview" ||
              nextTab === "timeline" ||
              nextTab === "explore" ||
              nextTab === "dedupe" ||
              nextTab === "plan" ||
              nextTab === "family" ||
              nextTab === "ai" ||
              nextTab === "settings"
            ) {
              navigateTab(nextTab, true);
            }
            if (
              action !== "set_update_preview" &&
              action !== "open_update_popover" &&
              action !== "close_update_popover"
            ) {
              showToast(tr("AI 协同 · {0}", action ?? tr("已更新视图")));
              // Match sidebar navigation. A full refresh would queue large similarity
              // queries ahead of model detection every time the user changes tabs.
              if (!action?.startsWith("navigate_")) void refreshAll();
            }
          } catch {
            // ignore
          }
        });
        es.addEventListener("capture_window", (e) => {
          void (async () => {
            let reqId = "";
            try {
              const ev = JSON.parse((e as MessageEvent).data) as {
                payload?: {
                  request_id?: string;
                  tab?: Tab | "timeline_bursts" | "timeline_tags" | "ai_models" | "explore_places";
                  filter?: "all" | "bursts" | "tags" | "clutter";
                  width?: number;
                  height?: number;
                };
              };
              reqId = ev.payload?.request_id ?? "";
              if (!reqId) return;
              const nextTab = ev.payload?.tab;
              if (nextTab === "explore" || nextTab === "explore_places") {
                explorer.reset(nextTab === "explore_places" ? "place" : "year");
                navigateTab("explore", true);
              } else if (nextTab === "timeline_bursts") {
                navigateTab("timeline", true);
                setTimelineFilter("bursts");
              } else if (nextTab === "timeline_tags") {
                navigateTab("timeline", true);
                setTimelineFilter("tags");
              } else if (nextTab === "ai_models") {
                openAIModels();
              } else if (
                nextTab === "overview" ||
                nextTab === "timeline" ||
                nextTab === "dedupe" ||
                nextTab === "plan" ||
                nextTab === "family" ||
                nextTab === "ai" ||
                nextTab === "settings"
              ) {
                navigateTab(nextTab, true);
                if (nextTab === "timeline") {
                  setTimelineFilter(ev.payload?.filter ?? "all");
                }
              }
              if (isTauriRuntime() && ev.payload?.width && ev.payload?.height) {
                await invoke("resize_window", {
                  width: ev.payload.width,
                  height: ev.payload.height,
                });
              }
              // Wait two paint cycles so layout & segmented controls settle before snapshot
              await new Promise((resolve) => window.setTimeout(resolve, 220));
              if (!isTauriRuntime()) {
                await api.submitCaptureResult({
                  request_id: reqId,
                  error: "capture_window requires running inside HomeRoll Tauri desktop app",
                });
                return;
              }
              const cap = await invoke<{
                path: string;
                width: number;
                height: number;
                bytes: number;
                base64: string;
              }>("capture_window");
              await api.submitCaptureResult({
                request_id: reqId,
                ...cap,
              });
            } catch (err) {
              if (reqId) {
                await api.submitCaptureResult({
                  request_id: reqId,
                  error: err instanceof Error ? err.message : String(err),
                });
              }
            }
          })();
        });
        es.addEventListener("job_progress", (e) => {
          try {
            const ev = JSON.parse((e as MessageEvent).data) as { payload?: { job?: ScanJob } };
            const job = ev.payload?.job;
            if (!job) return;
            upsertJobState(job);
            if (job.kind === "photo_metadata" || job.kind === "cleanup_trash") return;
            const now = Date.now();
            if (now - lastLiveRefreshRef.current > 2400) {
              lastLiveRefreshRef.current = now;
              void refreshAll(false, "progress");
            }
          } catch {
            // ignore
          }
        });
        es.addEventListener("job_completed", (e) => {
          try {
            const ev = JSON.parse((e as MessageEvent).data) as { payload?: { job?: ScanJob } };
            const job = ev.payload?.job;
            if (!job) return;
            upsertJobState(job);
            if (job.kind === "archive_align") {
              if (job.status === "completed") {
                showToast(
                  tr("后台对齐完成：写入原片 {0}，压缩截图 {1}{2}，跳过已有 {3}", job.copied_count ?? 0, job.compressed_count ?? 0, job.bytes_saved ? tr("（已省 {0}）", formatBytes(job.bytes_saved)) : "", job.skipped_existing ?? 0)
                );
                void loadPostAlignCleanupPreview({ silent: true });
              } else if (job.status === "cancelled") {
                showToast(
                  tr("已停止后台对齐（已处理 {0} / {1} 项）", job.processed_items ?? 0, job.total_items ?? 0)
                );
              } else if (job.status === "failed") {
                showToast(tr("后台对齐失败：{0}", job.error || tr("未知错误")));
              }
            } else if (job.kind === "cleanup_trash") {
              finishedCleanupRef.current = job.id;
              if (job.status === "completed") {
                if ((job.trashed_count ?? 0) > 0) {
                  showToast(
                    tr("已安全移入废纸篓 {0} 份（释放 {1}），随时可一键恢复", job.trashed_count ?? 0, formatBytes(job.reclaimed_bytes ?? 0))
                  );
                } else {
                  showToast(tr("没有可清理的本地冗余副本（远程/苹果图库副本默认不删除）"));
                }
              } else if (job.status === "cancelled") {
                showToast(
                  tr("已停止后台清理（已处理 {0} / {1} 项，已移入废纸篓 {2} 份）", job.processed_items ?? 0, job.total_items ?? 0, job.trashed_count ?? 0)
                );
              } else if (job.status === "failed") {
                showToast(tr("后台清理失败：{0}", job.error || tr("未知错误")));
              }
              void loadPostAlignCleanupPreview({ silent: true });
            } else if (job.kind === "ai_advise") {
              if (job.status === "completed") {
                const res = job.advice_result;
                if (res) {
                  setAiAdvice(res);
                  const nextOverrides: Record<string, string> = {};
                  for (const adv of res.advices ?? []) {
                    if (adv.cluster_id && adv.recommended_keep_replica_id) {
                      nextOverrides[adv.cluster_id] = adv.recommended_keep_replica_id;
                    }
                  }
                  if (Object.keys(nextOverrides).length > 0) {
                    setKeepOverrides((prev) => ({ ...prev, ...nextOverrides }));
                  }
                  showToast(
                    tr("AI 后台审图完成（{0}）：已为 {1} 组给出保留建议", res.model, res.advices?.length ?? 0)
                  );
                } else {
                  showToast(tr("AI 后台审图已完成"));
                }
              } else if (job.status === "cancelled") {
                showToast(tr("已停止 AI 后台审图任务"));
              } else if (job.status === "failed") {
                showToast(tr("AI 后台审图失败：{0}", job.error || tr("未知错误")));
              }
            } else if (job.kind === "photo_metadata") {
              if (job.status === "failed") showToast(tr("拍摄信息读取失败 · {0}", job.error || tr("未知错误")));
              if (job.status === "cancelled") showToast(tr("已停止补全拍摄信息"));
              if (job.status === "completed") showToast(tr("拍摄信息已更新"));
              return; // scan_completed refreshes the ledger after a successful pass.
            } else if (job.kind === "tag_index") {
              if (job.status === "completed") {
                showToast(
                  tr("智能标签识别完成：已处理 {0} 张，新增标签 {1} 项", job.processed_items ?? 0, job.tagged_count ?? 0)
                );
              } else if (job.status === "cancelled") {
                showToast(
                  tr("已停止标签识别（已处理 {0} / {1} 张）", job.processed_items ?? 0, job.total_items ?? 0)
                );
              } else if (job.status === "failed") {
                showToast(tr("标签识别失败：{0}", job.error || tr("未知错误")));
              }
            } else if (job.status === "completed") {
              showToast(
                tr("后台扫描完成「{0}」：索引 {1} 项（新增 {2}，去重 {3}）", job.source_name, job.media_indexed, job.new_assets, job.duplicate_hits)
              );
            } else if (job.status === "cancelled") {
              showToast(tr("已停止扫描「{0}」（已保存 {1} 项索引）", job.source_name, job.media_indexed));
            } else if (job.status === "failed") {
              showToast(tr("扫描失败「{0}」：{1}", job.source_name, job.error || tr("未知错误")));
            }
            scheduleRefresh();
            void runDiscoverLocal(true);
          } catch {
            // ignore
          }
        });
        es.addEventListener("archive_config_updated", () => {
          void Promise.all([
            api.getArchiveConfig().catch(() => null),
            api.storageVolumes().catch(() => ({ count: 0, volumes: [] })),
          ]).then(([cfg, volRes]) => {
            const vols = volRes.volumes ?? [];
            setStorageVolumes(vols);
            if (cfg) {
              hydrateArchiveConfig(cfg, vols, true);
              if (cfg.configured) {
                void loadPostAlignCleanupPreview({
                  targetLocation: cfg.target_location,
                  keepOneSourceOverride: cfg.keep_one_source ?? true,
                  silent: true,
                });
              }
            }
          });
        });
        es.addEventListener("harnesses_updated", () => {
          void api
            .harnesses(false)
            .then((rep) => setHarnessReport(rep))
            .catch(() => {});
        });
        es.addEventListener("ai_config_updated", () => {
          const revision = providerChangeRef.current;
          void Promise.all([
            api.aiProviders().catch(() => null),
            api.getAIConfig().catch(() => null),
          ]).then(([provRes, cfg]) => {
            if (providerChangeRef.current !== revision) return;
            const nextProviders =
              provRes?.providers && provRes.providers.length > 0
                ? provRes.providers
                : aiProvidersRef.current;
            if (provRes?.providers && provRes.providers.length > 0) {
              setAiProviders(provRes.providers);
            }
            if (cfg) {
              hydrateAIConfig(cfg, nextProviders, true);
            }
          });
        });
        es.addEventListener("cleanup_executed", (e) => {
          try {
            const ev = JSON.parse((e as MessageEvent).data) as { payload?: { removed_asset_ids?: string[] } };
            const removed = new Set(ev.payload?.removed_asset_ids);
            if (removed.size) {
              // Invalidate older reads before the coalesced refresh, including
              // a search still in its debounce window.
              libraryRead.current?.abort();
              ++summaryRead.current;
              ++searchReqIdRef.current;
              const remaining = (list: Asset[]) => list.filter(asset => !removed.has(asset.id));
              setAssets(remaining);
              setQueryAssets(prev => prev && remaining(prev));
              explorer.setAssets(remaining);
              groups.bursts.patchItems(prev => removeFromBursts(prev, removed));
              setSummary(prev => prev && { ...prev, assets_count: Math.max(0, prev.assets_count - removed.size) });
              setLightboxAssetId(id => id && removed.has(id) ? null : id);
            }
          } catch {
            // Older cores may only send counts. A full read still reconciles the UI.
          }
          scheduleRefresh();
        });
        for (const evName of [
          "scan_completed",
          "source_removed",
          "cleanup_restored",
          "plan_generated",
          "plan_applied",
          "asset_categorized",
          "asset_tagged",
          "tags_indexed",
          "member_added",
          "snapshot_merged",
        ]) {
          es.addEventListener(evName, scheduleRefresh);
        }
      } catch {
        if (active) {
          setCoreOnline(false);
          retryTimer = window.setTimeout(() => void connect(), 800);
        }
      }
    };

    void connect();
    return () => {
      active = false;
      if (retryTimer !== undefined) window.clearTimeout(retryTimer);
      window.clearTimeout(refreshTimer.current);
      refreshTimer.current = undefined;
      libraryRead.current?.abort();
      ++extrasRead.current;
      ++summaryRead.current;
      ++tagRead.current;
      es?.close();
    };
  }, []);

  // Native macOS App Menu ("检查更新…") listener -> routes through the exact same controller
  useEffect(() => {
    if (!isTauriRuntime()) return;
    let unlisten: (() => void) | null = null;
    void listen("homeroll://check-for-updates", () => {
      setPopoverOpen(true);
      void handleCheckUpdates(true, false);
    }).then((fn) => {
      unlisten = fn;
    });
    return () => {
      unlisten?.();
    };
  }, []);

  // Periodic 4-hour quiet update check when auto_check is enabled
  useEffect(() => {
    if (!coreOnline || !updateState?.auto_check) return;
    if (updateState.channel === "dev" && !updateState.feed_url) return;
    const timer = window.setInterval(() => {
      const cur = updateStateRef.current;
      if (
        cur &&
        cur.phase !== "downloading" &&
        cur.phase !== "verifying" &&
        cur.phase !== "ready"
      ) {
        void handleCheckUpdates(false, false);
      }
    }, 4 * 60 * 60 * 1000);
    return () => window.clearInterval(timer);
  }, [coreOnline, updateState?.auto_check, updateState?.channel, updateState?.feed_url]);

  // Close update popover on outside click
  useEffect(() => {
    if (!updatePopoverOpen) return;
    const onPointerDown = (e: MouseEvent) => {
      if (
        versionPopoverWrapRef.current &&
        e.target instanceof Node &&
        !versionPopoverWrapRef.current.contains(e.target)
      ) {
        setPopoverOpen(false);
      }
    };
    document.addEventListener("mousedown", onPointerDown);
    return () => document.removeEventListener("mousedown", onPointerDown);
  }, [updatePopoverOpen]);

  // Launch permission check + first-run onboarding trigger + auto re-check on window focus
  useEffect(() => {
    void runPermissionCheck(false).then((rep) => {
      if (rep && isTauriRuntime() && !globalSettings.onboardingCompleted) {
        setShowOnboarding(true);
      }
    });
    const onFocus = () => {
      void runPermissionCheck(false);
    };
    window.addEventListener("focus", onFocus);
    return () => window.removeEventListener("focus", onFocus);
  }, []);

  // Auto-discover local photo candidates once core is online (respecting global setting)
  useEffect(() => {
    if (!coreOnline || !globalSettings.autoDiscoverOnLaunch) return;
    void runDiscoverLocal(true);
  }, [coreOnline, globalSettings.autoDiscoverOnLaunch]);

  // Run a live harness verification pass + refresh AI providers & config whenever opening the AI Hub tab
  useEffect(() => {
    if (tab !== "ai" || !coreOnline) return;
    let cancelled = false;
    void Promise.all([
      api.harnesses(true).catch(() => null),
      api.aiProviders().catch(() => null),
      api.getAIConfig().catch(() => null),
    ]).then(([rep, provRes, aiCfg]) => {
      if (cancelled) return;
      if (rep) setHarnessReport(rep);
      const nextProviders =
        provRes?.providers && provRes.providers.length > 0
          ? provRes.providers
          : aiProvidersRef.current;
      if (provRes?.providers && provRes.providers.length > 0) {
        setAiProviders(provRes.providers);
      }
      if (aiCfg || provRes) {
        hydrateAIConfig(aiCfg, nextProviders, false);
      }
    });
    return () => {
      cancelled = true;
    };
  }, [tab, coreOnline]);

  // Auto-connect Mac Apple Photos once authorized and not yet connected (unless user explicitly removed it)
  useEffect(() => {
    if (
      !coreOnline ||
      !summary ||
      !isTauriRuntime() ||
      !isAppleAuthorized ||
      globalSettings.appleAutoConnectOptOut ||
      appleAutoSyncStartedRef.current
    ) {
      return;
    }
    const alreadyConnected = (summary.sources ?? []).some((s) => s.kind === "apple-photos");
    if (alreadyConnected) {
      appleAutoSyncStartedRef.current = true;
      return;
    }
    appleAutoSyncStartedRef.current = true;
    void scanApplePhotosDirect({ navigateToTimeline: false, auto: true });
  }, [coreOnline, summary, isAppleAuthorized, globalSettings.appleAutoConnectOptOut]);

  // Periodic background incremental rescan when enabled and local sources exist
  useEffect(() => {
    if (!coreOnline || !globalSettings.autoScanEnabled) return;
    const hasLocal = (summary?.sources ?? []).some(
      (s) => s.kind === "local" || s.kind === "yike-import" || s.kind === "google-photos"
    );
    if (!hasLocal) return;
    const intervalMs = Math.max(1, globalSettings.autoScanMinutes) * 60 * 1000;
    const timer = window.setInterval(() => {
      void handleRescanSources("", true);
    }, intervalMs);
    return () => window.clearInterval(timer);
  }, [coreOnline, globalSettings.autoScanEnabled, globalSettings.autoScanMinutes, summary?.sources_count]);

  // Debounced full-library SQLite search & tag query (searches filename, tags, and OCR text)
  useEffect(() => {
    const trimmedQ = searchQuery.trim();
    const reqId = ++searchReqIdRef.current;
    if (!coreOnline || tab !== "timeline" || timelineFilter === "bursts" || (!trimmedQ && !activeTag)) {
      prevActiveTagRef.current = activeTag;
      setQueryAssets(null);
      setQueryLoading(false);
      return;
    }

    const tagChanged = prevActiveTagRef.current !== activeTag;
    prevActiveTagRef.current = activeTag;
    const delayMs = tagChanged ? 0 : 220;

    const controller = new AbortController();
    const timer = window.setTimeout(() => {
      if (reqId !== searchReqIdRef.current) return;
      setQueryLoading(true);
      void api
        .assets({
          limit: 300,
          q: trimmedQ || undefined,
          tag: activeTag || undefined,
          exclude_clutter: timelineFilter === "all" && !activeTag,
          exclude_archived: globalSettings.hideArchived || undefined,
        }, controller.signal)
        .then((res) => {
          if (searchReqIdRef.current === reqId) {
            setQueryAssets(res.assets ?? []);
          }
        })
        .catch(() => {
          if (searchReqIdRef.current === reqId) {
            setQueryAssets(null);
          }
        })
        .finally(() => {
          if (searchReqIdRef.current === reqId) {
            setQueryLoading(false);
          }
        });
    }, delayMs);

    return () => {
      window.clearTimeout(timer);
      controller.abort();
    };
  }, [
    coreOnline,
    tab,
    searchQuery,
    activeTag,
    timelineFilter,
    globalSettings.hideArchived,
    queryRefreshTick,
  ]);

  useEffect(() => {
    setCustomTagInput("");
    setLightboxVideoLocalPath(undefined);
  }, [lightboxAssetId]);

  async function handleOpenMediaExternal(asset: Asset, localPath?: string) {
    if (!asset.canonical_replica_id) {
      showToast(tr("该视频缺少本地副本索引，无法调用系统播放器"));
      return;
    }
    try {
      let resolvedPath = localPath;
      if (
        !resolvedPath &&
        asset.canonical_uri?.startsWith("apple-photos://") &&
        isTauriRuntime() &&
        isAppleAuthorized
      ) {
        const localIdentifier = asset.canonical_uri.slice("apple-photos://".length);
        resolvedPath = await invoke<string>("apple_photos_video_path", {
          localIdentifier,
        });
        setLightboxVideoLocalPath(resolvedPath);
      }
      await api.openMediaExternal({
        replica_id: asset.canonical_replica_id,
        local_path: resolvedPath,
      });
      showToast(tr("已使用系统播放器打开视频"));
    } catch (err) {
      showToast(tr("打开系统播放器失败：{0}", err instanceof Error ? err.message : String(err)));
    }
  }

  const clutterCount = useMemo(
    () => assets.filter((a) => isClutterCategory(a.category)).length,
    [assets]
  );

  const sortedTagSummaries = useMemo<TagSummary[]>(() => {
    return [...(tagData?.tags ?? [])].sort((a, b) => b.count - a.count);
  }, [tagData]);

  const filteredTagSummaries = useMemo<TagSummary[]>(() => {
    const q = searchQuery.trim().toLowerCase();
    if (!q) return sortedTagSummaries;
    return sortedTagSummaries.filter((t) => {
      const groupLabel = tagGroupMeta(t.group).label.toLowerCase();
      return t.tag.toLowerCase().includes(q) || groupLabel.includes(q);
    });
  }, [sortedTagSummaries, searchQuery]);

  const filteredAssets = useMemo(() => {
    const q = searchQuery.trim().toLowerCase();
    if (queryAssets !== null) {
      return queryAssets.filter((a) => {
        if (globalSettings.hideArchived && a.archived) {
          return false;
        }
        if (timelineFilter === "clutter" && !isClutterCategory(a.category)) {
          return false;
        }
        if (timelineFilter === "all" && !activeTag && isClutterCategory(a.category)) {
          return false;
        }
        return true;
      });
    }
    return assets.filter((a) => {
      if (globalSettings.hideArchived && a.archived) {
        return false;
      }
      if (timelineFilter === "clutter" && !isClutterCategory(a.category)) {
        return false;
      }
      if (timelineFilter === "all" && isClutterCategory(a.category)) {
        return false;
      }
      if (!q) return true;
      const hay = `${a.original_name || ""} ${a.canonical_uri || ""} ${a.capture_time || ""} ${a.media_type} ${(a.tags ?? []).join(" ")} ${a.ocr_snippet || ""}`.toLowerCase();
      return hay.includes(q);
    });
  }, [assets, queryAssets, timelineFilter, activeTag, searchQuery, globalSettings.hideArchived]);

  const filteredSources = useMemo(() => {
    const q = searchQuery.trim().toLowerCase();
    const list = summary?.sources ?? [];
    if (!q) return list;
    return list.filter((s) => `${s.name} ${s.location} ${s.kind}`.toLowerCase().includes(q));
  }, [summary, searchQuery]);

  const cleanBurstStacks = useMemo(() => {
    const clutterIds = new Set(
      assets.filter((a) => isClutterCategory(a.category)).map((a) => a.id)
    );
    const archivedIds = new Set(assets.filter((a) => a.archived).map((a) => a.id));
    return burstStacks.map(st => burstWithPick(st, keepOverrides)).filter((st) => {
      const cover = st.assets.find((a) => a.id === st.cover_asset_id) ?? st.assets[0];
      if (!cover) return false;
      if (isClutterCategory(cover.category) || clutterIds.has(cover.id)) return false;
      if (globalSettings.hideArchived) {
        const coverArchived = Boolean(cover.archived) || archivedIds.has(cover.id);
        const allArchived = st.assets.every(
          (m) => Boolean(m.archived) || archivedIds.has(m.id)
        );
        if (coverArchived || allArchived) return false;
      }
      return true;
    });
  }, [burstStacks, keepOverrides, assets, globalSettings.hideArchived]);

  const burstByAssetId = useMemo(() => {
    const map = new Map<string, BurstStack>();
    for (const st of cleanBurstStacks) {
      for (const a of st.assets) {
        map.set(a.id, st);
      }
    }
    return map;
  }, [cleanBurstStacks]);

  const activeBurst = useMemo(
    () => (activeBurstId ? cleanBurstStacks.find((s) => s.stack_id === activeBurstId) ?? null : null),
    [cleanBurstStacks, activeBurstId]
  );

  const filteredBurstStacks = useMemo(() => {
    if (tab !== "timeline" || timelineFilter !== "bursts") return [];
    const q = searchQuery.trim().toLowerCase();
    if (!q) return cleanBurstStacks;
    return cleanBurstStacks.filter((st) =>
      st.assets.some((a) =>
        `${a.original_name || ""} ${a.canonical_uri || ""} ${a.capture_time || ""} ${st.reason} ${(a.tags ?? []).join(" ")}`
          .toLowerCase()
          .includes(q)
      )
    );
  }, [cleanBurstStacks, searchQuery, tab, timelineFilter]);

  const displayTimelineEntries = useMemo(() => {
    if (timelineFilter === "bursts") {
      return filteredBurstStacks.map((st) => {
        const cover = st.assets.find((a) => a.id === st.cover_asset_id) ?? st.assets[0];
        return { asset: cover, burst: st };
      });
    }
    if (!collapseBursts || timelineFilter === "clutter" || timelineFilter === "tags" || Boolean(activeTag)) {
      return filteredAssets.map((a) => ({ asset: a, burst: undefined as BurstStack | undefined }));
    }
    const emittedStackIds = new Set<string>();
    const out: Array<{ asset: Asset; burst?: BurstStack }> = [];
    for (const a of filteredAssets) {
      const st = burstByAssetId.get(a.id);
      if (st) {
        if (emittedStackIds.has(st.stack_id)) {
          continue;
        }
        emittedStackIds.add(st.stack_id);
        const cover = st.assets.find((m) => m.id === st.cover_asset_id) ?? a;
        out.push({ asset: cover, burst: st });
      } else {
        out.push({ asset: a });
      }
    }
    return out;
  }, [filteredAssets, filteredBurstStacks, timelineFilter, activeTag, collapseBursts, burstByAssetId]);

  function openBurstPicker(stack: BurstStack) {
    const coverIdx = Math.max(
      0,
      stack.assets.findIndex((a) => a.id === stack.cover_asset_id)
    );
    setActiveBurstId(stack.stack_id);
    setActiveBurstIndex(coverIdx);
  }

  function queueBurstKeepSelectedCleanup(stack: BurstStack, keepAsset: Asset) {
    const keepRepId = keepAsset.canonical_replica_id;
    if (!keepRepId) return;
    const localOthers = stack.assets.filter(
      (a) =>
        a.id !== keepAsset.id &&
        a.canonical_replica_id &&
        a.canonical_uri &&
        !a.canonical_uri.includes("://")
    );
    const remoteOthers = stack.assets.filter(
      (a) => a.id !== keepAsset.id && (!a.canonical_uri || a.canonical_uri.includes("://"))
    );
    if (localOthers.length === 0) {
      showToast(tr("该连拍组位于只读苹果相册，请在「归档同步」开启「仅归档连拍最佳张」自动筛选"));
      return;
    }
    setActiveBurstId(null);
    setPendingCleanup({
      title: tr("保留精选「{0}」，清理其余 {1} 张连拍", keepAsset.original_name || tr("当前照片"), localOthers.length),
      items: localOthers.map((a) => ({
        replica_id: a.canonical_replica_id!,
        keep_replica_id: keepRepId,
        reason: `连拍精选保留 ${keepAsset.original_name || keepAsset.id}`,
      })),
      totalBytes: localOthers.reduce((acc, a) => acc + (a.size_bytes ?? 0), 0),
      note:
        remoteOthers.length > 0
          ? tr("另有 {0} 张只读系统相册/远程连拍帧已自动跳过，可在「归档同步」开启「仅归档最佳张」统一筛选。", remoteOthers.length)
          : undefined,
    });
  }

  function queueBurstKeepBest(stack: BurstStack) {
    const best = stack.assets.find((a) => a.id === stack.cover_asset_id);
    if (!best) return;
    const keepRepId = best.canonical_replica_id;
    if (!keepRepId) return;
    const localOthers = stack.assets.filter(
      (a) =>
        a.id !== best.id &&
        a.canonical_replica_id &&
        a.canonical_uri &&
        !a.canonical_uri.includes("://")
    );
    const remoteOthers = stack.assets.filter(
      (a) => a.id !== best.id && (!a.canonical_uri || a.canonical_uri.includes("://"))
    );
    if (localOthers.length === 0) {
      showToast(tr("该连拍组位于只读苹果相册，请在「归档同步」开启「仅归档连拍最佳张」自动筛选"));
      return;
    }
    setActiveBurstId(null);
    setPendingCleanup({
      title: tr("保留推荐最佳「{0}」，清理其余 {1} 张连拍", best.original_name || tr("封面照片"), localOthers.length),
      items: localOthers.map((a) => ({
        replica_id: a.canonical_replica_id!,
        keep_replica_id: keepRepId,
        reason: `连拍一键保留最佳 ${best.original_name || best.id}`,
      })),
      totalBytes: localOthers.reduce((acc, a) => acc + (a.size_bytes ?? 0), 0),
      note:
        remoteOthers.length > 0
          ? tr("另有 {0} 张只读系统相册/远程连拍帧已自动跳过，可在「归档同步」开启「仅归档最佳张」统一筛选。", remoteOthers.length)
          : undefined,
    });
  }

  async function handleBatchBurstKeepBest() {
    setBusy(true);
    try {
      const res = await api.previewCleanup({ scope: "bursts", keep_overrides: keepOverrides });
      const items: CleanupActionItem[] = [];
      for (const g of res.groups ?? []) {
        for (const cand of g.redundant ?? []) {
          if (cand.action === "move_to_trash") {
            items.push({
              replica_id: cand.replica_id,
              keep_replica_id: cand.keep_replica_id,
              reason: cand.reason || "连拍一键保留全部最佳",
            });
          }
        }
      }
      if (items.length === 0 || res.trashable_count === 0) {
        showToast(
          res.skipped_remote_count > 0
            ? tr("全部 {0} 张冗余连拍位于只读苹果相册，可点击「归档仅留最佳」在「归档同步」自动筛选", res.skipped_remote_count)
            : tr("当前连拍组暂无可移入废纸篓的本地冗余帧")
        );
        return;
      }
      setPendingCleanup({
        title: tr("一键保留全部 {0} 组连拍最佳（清理 {1} 张）", res.group_count, items.length),
        items,
        totalBytes: res.reclaimable_bytes,
        note:
          res.skipped_remote_count > 0
            ? tr("另有 {0} 张只读苹果相册/远程连拍帧已安全跳过，绝不修改系统图库；可在「归档同步」开启「仅归档最佳张」统一筛选。", res.skipped_remote_count)
            : undefined,
      });
    } catch (err) {
      showToast(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  const previewAssets = tab === "explore" ? explorer.assets : filteredAssets;
  const lightboxIndex = useMemo(
    () => (lightboxAssetId ? previewAssets.findIndex((a) => a.id === lightboxAssetId) : -1),
    [previewAssets, lightboxAssetId]
  );
  const lightboxAsset = lightboxIndex >= 0 ? previewAssets[lightboxIndex] : null;

  function handleToggleSingleKeyShortcuts(next: boolean) {
    setSingleKeyShortcuts(next);
    saveSingleKeyShortcutsEnabled(next);
    showToast(
      next
        ? tr("已开启 Google 风格单键快捷操作（/、G+键、J/K、I）")
        : tr("已关闭单键快捷操作（⌘ / Ctrl 组合键与 Esc / ⌘W 仍保持有效）")
    );
  }

  function handleCycleTheme() {
    const order: Theme[] = ["light", "dark", "system"];
    const cur = getAppearance().theme;
    const next = order[(order.indexOf(cur) + 1) % order.length];
    setAppearance({ theme: next });
    const label = next === "dark" ? tr("深色") : next === "light" ? tr("浅色") : tr("跟随系统");
    showToast(tr("已切换主题：{0}", label));
  }

  function handleRunSuggestedAction(actionId: SuggestedShortcutActionId) {
    if (actionId === "cycle_theme") {
      handleCycleTheme();
      return;
    }
    setShowShortcuts(false);
    if (settingsRef.current) closeSettings();
    switch (actionId) {
      case "focus_search":
        if (tab !== "timeline" && tab !== "explore") {
          navigateTab("timeline", true);
        }
        window.setTimeout(() => {
          searchInputRef.current?.focus();
          searchInputRef.current?.select();
        }, 40);
        break;
      case "goto_dedupe":
        navigateTab("dedupe", true);
        break;
      case "goto_plan":
        navigateTab("plan", true);
        break;
      case "goto_explore":
        navigateTab("explore", true);
        break;
      case "new_source":
        navigateTab("overview", true);
        showToast(tr("选择下方内置数据源卡片即可接入"));
        break;
      case "open_settings":
        openSettings("appearance");
        break;
    }
  }

  // Global Chrome + Google Photos style keyboard shortcuts
  useEffect(() => {
    const clearPendingChord = () => {
      if (pendingChordRef.current) {
        window.clearTimeout(pendingChordRef.current.timer);
        pendingChordRef.current = null;
      }
    };

    const onKeyDown = (e: KeyboardEvent) => {
      if (e.defaultPrevented) return;
      const target = e.target as HTMLElement | null;
      const isTypingTarget = Boolean(
        target &&
          (target.tagName === "INPUT" ||
            target.tagName === "TEXTAREA" ||
            target.tagName === "SELECT" ||
            target.isContentEditable)
      );

      const mod = e.metaKey || e.ctrlKey;
      const lightboxOpen = lightboxAssetId !== null || activeBurst !== null;
      const hasFrontModal = Boolean(
        settingsRef.current ||
          showShortcuts ||
          pendingCleanup ||
          activeSheet ||
          showOnboarding ||
          lightboxOpen ||
          updatePopoverOpen
      );

      const activeChord = pendingChordRef.current?.key ?? null;
      if (activeChord) {
        clearPendingChord();
      } else if (
        singleKeyShortcuts &&
        !mod &&
        !e.altKey &&
        !e.shiftKey &&
        !isTypingTarget &&
        !hasFrontModal &&
        e.key.toLowerCase() === "g"
      ) {
        pendingChordRef.current = {
          key: "g",
          timer: window.setTimeout(() => {
            pendingChordRef.current = null;
          }, 900),
        };
        return;
      }

      const cmd = resolveShortcut({
        key: e.key,
        metaKey: e.metaKey,
        ctrlKey: e.ctrlKey,
        altKey: e.altKey,
        shiftKey: e.shiftKey,
        isTypingTarget,
        lightboxOpen,
        pendingChord: activeChord,
        singleKeyEnabled: singleKeyShortcuts,
      });
      if (!cmd) return;
      if (settingsRef.current && cmd.type !== "minimize") {
        e.preventDefault();
        if (cmd.type === "escape" || cmd.type === "close_or_dismiss") closeSettings();
        else if (cmd.type === "cycle_theme") handleCycleTheme();
        return;
      }
      if (showShortcuts && cmd.type !== "minimize") {
        e.preventDefault();
        if (cmd.type === "escape" || cmd.type === "close_or_dismiss" || cmd.type === "toggle_help") {
          setShowShortcuts(false);
        } else if (cmd.type === "cycle_theme") {
          handleCycleTheme();
        }
        return;
      }

      e.preventDefault();
      switch (cmd.type) {
        case "switch_tab":
          navigateTab(cmd.tab, true);
          break;
        case "open_settings":
          openSettings(cmd.section ?? "appearance");
          break;
        case "cycle_theme":
          handleCycleTheme();
          break;
        case "toggle_lightbox_info":
          setShowLightboxInfo((v) => !v);
          break;
        case "history_back":
          if (historyIdxRef.current > 0) {
            historyIdxRef.current -= 1;
            navigateTab(historyRef.current[historyIdxRef.current], false);
          }
          break;
        case "history_forward":
          if (historyIdxRef.current < historyRef.current.length - 1) {
            historyIdxRef.current += 1;
            navigateTab(historyRef.current[historyIdxRef.current], false);
          }
          break;
        case "refresh":
          void refreshAll(true);
          break;
        case "new_source":
          navigateTab("overview", true);
          showToast(tr("选择下方内置数据源卡片即可接入"));
          break;
        case "focus_search":
          searchInputRef.current?.focus();
          searchInputRef.current?.select();
          break;
        case "zoom_in":
          setTileSize((s) => Math.min(MAX_TILE_SIZE, s + 28));
          break;
        case "zoom_out":
          setTileSize((s) => Math.max(MIN_TILE_SIZE, s - 28));
          break;
        case "zoom_reset":
          setTileSize(DEFAULT_TILE_SIZE);
          showToast(tr("照片网格已重置为默认尺寸"));
          break;
        case "toggle_help":
          setShowShortcuts((v) => !v);
          break;
        case "escape":
          if (updatePopoverOpen) {
            setPopoverOpen(false);
          } else if (pendingCleanup) {
            setPendingCleanup(null);
          } else if (activeBurstId) {
            setActiveBurstId(null);
          } else if (showOnboarding) {
            finishOnboarding();
          } else if (showShortcuts) {
            setShowShortcuts(false);
          } else if (activeSheet) {
            setActiveSheet(null);
          } else if (lightboxAssetId) {
            setLightboxAssetId(null);
          } else if (searchQuery) {
            setSearchQuery("");
          } else if (activeTag) {
            setActiveTag(null);
          }
          break;
        case "close_or_dismiss":
          if (updatePopoverOpen) {
            setPopoverOpen(false);
          } else if (pendingCleanup) {
            setPendingCleanup(null);
          } else if (activeBurstId) {
            setActiveBurstId(null);
          } else if (showOnboarding) {
            finishOnboarding();
          } else if (showShortcuts) {
            setShowShortcuts(false);
          } else if (activeSheet) {
            setActiveSheet(null);
          } else if (lightboxAssetId) {
            setLightboxAssetId(null);
          } else if (isTauriRuntime()) {
            void getCurrentWindow().close().catch(() => {});
          }
          break;
        case "minimize":
          if (isTauriRuntime()) {
            void getCurrentWindow().minimize().catch(() => {});
          }
          break;
        case "lightbox_prev":
          if (activeBurst && activeBurstIndex > 0) {
            setActiveBurstIndex((i) => Math.max(0, i - 1));
          } else if (lightboxIndex > 0) {
            setLightboxAssetId(previewAssets[lightboxIndex - 1].id);
          }
          break;
        case "lightbox_next":
          if (activeBurst && activeBurstIndex < activeBurst.assets.length - 1) {
            setActiveBurstIndex((i) => Math.min(activeBurst.assets.length - 1, i + 1));
          } else if (lightboxIndex >= 0 && lightboxIndex < previewAssets.length - 1) {
            setLightboxAssetId(previewAssets[lightboxIndex + 1].id);
          }
          break;
      }
    };

    window.addEventListener("keydown", onKeyDown);
    return () => {
      clearPendingChord();
      window.removeEventListener("keydown", onKeyDown);
    };
  }, [activeSheet, activeTag, previewAssets, lightboxAssetId, lightboxIndex, activeBurst, activeBurstId, activeBurstIndex, pendingCleanup, searchQuery, showShortcuts, showOnboarding, updatePopoverOpen, coreOnline, singleKeyShortcuts, tab]);

  const totalDupCount = (summary?.duplicate_groups ?? 0) + similarClusters.length;
  const detectedHarnesses: HarnessStatus[] = useMemo(
    () => (harnessReport?.harnesses ?? []).filter((h) => h.detected),
    [harnessReport]
  );
  const pendingInstallCount = useMemo(
    () =>
      detectedHarnesses.filter(
        (h) => h.can_install && (!h.plugin_installed || h.health_status === "error")
      ).length,
    [detectedHarnesses]
  );
  const activeAIProvider = useMemo<AIProviderPreset>(
    () =>
      aiProviders.find((p) => p.id === selectedProviderId) ??
      aiProviders[0] ??
      FALLBACK_AI_PROVIDERS[0],
    [aiProviders, selectedProviderId]
  );
  const aiModelOptions = useMemo(() => {
    const out: Array<{ id: string; label: string; vision?: boolean }> = [];
    const seen = new Set<string>();
    for (const m of activeAIProvider.models ?? []) {
      if (!m.id || seen.has(m.id)) continue;
      seen.add(m.id);
      out.push({
        id: m.id,
        label: m.label ? tr(m.label) : m.id,
        vision: m.vision,
      });
    }
    for (const id of activeAIProvider.local_models ?? []) {
      if (!id || seen.has(id)) continue;
      seen.add(id);
      out.push({ id, label: tr("{0}（本机已下载）", id) });
    }
    for (const id of fetchedModels) {
      if (!id || seen.has(id)) continue;
      seen.add(id);
      out.push({ id, label: id });
    }
    const curr = globalSettings.aiModel.trim();
    if (curr && !seen.has(curr)) {
      seen.add(curr);
      out.push({ id: curr, label: tr("{0}（当前）", curr) });
    }
    return out;
  }, [activeAIProvider, fetchedModels, globalSettings.aiModel, locale]);
  const coreBinCmd = harnessReport?.core_binary || "homeroll-core";
  const mcpTomlSnippet = `[mcp_servers.homeroll]\ncommand = "${coreBinCmd}"\nargs = ["mcp"]`;
  const mcpJsonSnippet = JSON.stringify(
    { mcpServers: { homeroll: { command: coreBinCmd, args: ["mcp"] } } },
    null,
    2
  );
  const aiOrganizePrompt =
    tr("请使用 HomeRoll MCP 工具帮我整理家庭照片库：1) 先调用 homeroll_get_summary 查看整体统计；2) 用 homeroll_preview_cleanup 和 homeroll_list_bursts 检查重复项、相似图与连拍组，逐组给出推荐保留的原片理由，等我确认后再移入废纸篓；3) 用 homeroll_search_assets 帮我核对已识别的「证件」「票据账单」等重要照片；4) 用 homeroll_list_storage_volumes 与 homeroll_preview_plan 检查外接归档盘对齐计划并汇报预计写入与节省空间。");

  async function handleSubmitSource(e: React.FormEvent) {
    e.preventDefault();
    if (!activeSheet) return;
    setBusy(true);
    try {
      if (activeSheet === "local" || activeSheet === "yike") {
        const pathsToScan =
          activeSheet === "local" && pickedPaths.length > 0
            ? pickedPaths
            : scanPath.trim()
            ? [scanPath.trim()]
            : [];
        if (pathsToScan.length === 0) return;
        const kind = activeSheet === "yike" ? "yike-import" : "local";
        for (const p of pathsToScan) {
          const fallbackName =
            activeSheet === "yike"
              ? "一刻相册导出"
              : p.split("/").filter(Boolean).pop() || "本地文件夹";
          const job = await api.startLocalScanJob({
            source_name: pathsToScan.length === 1 && scanName.trim() ? scanName.trim() : fallbackName,
            kind,
            path: p,
          });
          upsertJobState(job);
        }
        showToast(
          pathsToScan.length > 1
            ? tr("已将 {0} 个目录加入后台独立扫描，无需等待", pathsToScan.length)
            : tr("已加入后台独立扫描，可继续浏览照片或接入其他源")
        );
        setPickedPaths([]);
        setActiveSheet(null);
      } else if (activeSheet === "takeout") {
        if (!scanPath.trim()) return;
        const job = await api.startTakeoutScanJob({
          source_name: scanName.trim() || "Google Takeout",
          path: scanPath.trim(),
        });
        upsertJobState(job);
        showToast(tr("已将 Google Takeout 加入后台扫描"));
        setActiveSheet(null);
      } else if (activeSheet === "s3") {
        if (!s3Endpoint.trim() || !s3Bucket.trim()) return;
        const res = await api.scanS3({
          source_name: scanName.trim() || `OSS · ${s3Bucket.trim()}`,
          endpoint: s3Endpoint.trim(),
          region: s3Region.trim() || "oss-cn-hangzhou",
          bucket: s3Bucket.trim(),
          prefix: s3Prefix.trim(),
          access_key_id: s3AK.trim(),
          secret_access_key: s3SK.trim(),
        });
        showToast(tr("对象存储扫描完成：{0} 项", res.media_indexed));
        setActiveSheet(null);
      } else if (activeSheet === "apple") {
        setSheetError("");
        setSheetProgress("");
        if (isTauriRuntime()) {
          let records: unknown[] = [];
          try {
            setSheetProgress(tr("正在通过 macOS 原生 PhotoKit 读取相册元数据（上限 {0} 项）...", globalSettings.applePhotosLimit));
            records = await invoke<unknown[]>("apple_photos_authorize_and_list", {
              limit: globalSettings.applePhotosLimit,
            });
            const st = await invoke<{ authorizationStatus: string }>("apple_photos_status").catch(() => ({
              authorizationStatus: "authorized",
            }));
            setAppleAuthStatus(st.authorizationStatus);
          } catch (appleErr) {
            setSheetProgress("");
            const msg = appleErr instanceof Error ? appleErr.message : String(appleErr);
            if (msg.includes("status:denied") || msg.includes("status:restricted")) {
              setAppleAuthStatus("denied");
              setSheetError(tr("照片访问权限已被拒绝，请点击下方「打开系统照片设置」为 HomeRoll Dev 开启权限。"));
            } else {
              setSheetError(tr("读取 Mac 苹果相册失败：{0}", msg));
            }
            return;
          }

          try {
            setSheetProgress(tr("已从系统相册读取 {0} 项，正在写入本地台账...", records.length));
            await invoke("ensure_core_running").catch(() => {});
            const res = await api.ingestApplePhotos({
              source_name: "Mac 苹果相册",
              records,
            });
            setSheetProgress("");
            showToast(tr("Mac 苹果相册索引完成：{0} 项（新增 {1}）", res.media_indexed, res.new_assets));
            setActiveSheet(null);
            navigateTab("timeline", true);
            await runDiscoverLocal(true);
          } catch (ingestErr) {
            setSheetProgress("");
            const msg = ingestErr instanceof Error ? ingestErr.message : String(ingestErr);
            setSheetError(
              tr("相册已授权并读取 {0} 项，但写入本地台账时连接中断（{1}），请直接再点一次「开始只读扫描」重试。", records.length, msg)
            );
            return;
          }
        } else {
          const st = await api.applePhotosStatus();
          if (st.authorizationStatus !== "authorized" && st.authorizationStatus !== "limited") {
            setSheetError(tr("请在 HomeRoll 桌面端中发起系统照片授权（当前：{0}）", st.authorizationStatus));
            return;
          }
          const res = await api.scanApplePhotos({ source_name: "Mac 苹果相册", limit: 2000 });
          showToast(tr("苹果相册索引完成：{0} 项", res.media_indexed));
          setActiveSheet(null);
        }
      }
      await refreshAll();
    } catch (err) {
      const msg = err instanceof Error ? err.message : String(err);
      setSheetError(msg);
      showToast(msg);
    } finally {
      setBusy(false);
    }
  }

  async function handleToggleCategory(asset: Asset) {
    const isCurrentlyClutter = isClutterCategory(asset.category);
    const next = isCurrentlyClutter ? "family" : "screenshot";
    // Optimistic UI update so marking clutter removes it from 「全部」 instantaneously
    const applyCat = (list: Asset[]) =>
      list.map((item) => (item.id === asset.id ? { ...item, category: next } : item));
    setAssets(applyCat);
    if (tab === "explore") explorer.setAssets(applyCat);
    setQueryAssets((prev) => (prev ? applyCat(prev) : prev));
    if (
      tab === "timeline" && lightboxAssetId === asset.id &&
      ((timelineFilter === "all" && !isCurrentlyClutter) ||
        (timelineFilter === "clutter" && isCurrentlyClutter))
    ) {
      setLightboxAssetId(null);
    }
    try {
      await api.setCategory({ asset_id: asset.id, category: next });
      showToast(
        next === "family"
          ? tr("已移回「全部」照片")
          : tr("已移入「杂图」（不再在全部中展示，可在「杂图」随时恢复）")
      );
      await refreshAll();
    } catch (err) {
      showToast(err instanceof Error ? err.message : String(err));
      await refreshAll();
    }
  }

  async function handleStartTagIndex() {
    try {
      const job = await api.startTagIndexJob({ mode: "smart", limit: 300 });
      upsertJobState(job);
      showToast(tr("已启动本机智能标签识别，后台运行不阻塞浏览"));
    } catch (err) {
      showToast(err instanceof Error ? err.message : String(err));
    }
  }

  async function handleUpdateAssetTags(
    asset: Asset,
    payload: { add?: string[]; remove?: string[] }
  ) {
    setTagSaving(true);
    try {
      const res = await api.setAssetTags({
        asset_id: asset.id,
        add: payload.add,
        remove: payload.remove,
        source: "user",
      });
      const applyTags = (list: Asset[]) =>
        list.map((item) => (item.id === asset.id ? { ...item, tags: res.tags } : item));
      setAssets(applyTags);
      if (tab === "explore") explorer.setAssets(applyTags);
      setQueryAssets((prev) => {
        if (!prev) return prev;
        const updated = applyTags(prev);
        if (activeTag && payload.remove?.includes(activeTag)) {
          return updated.filter((item) => item.id !== asset.id);
        }
        return updated;
      });
      if (payload.add && payload.add.length > 0) {
        showToast(tr("已添加标签「{0}」", payload.add.join(tr("、"))));
      } else if (payload.remove && payload.remove.length > 0) {
        showToast(tr("已移除标签「{0}」", payload.remove.join(tr("、"))));
      }
      void refreshTags();
    } catch (err) {
      showToast(err instanceof Error ? err.message : String(err));
    } finally {
      setTagSaving(false);
    }
  }

  async function handleAddCustomTag(e: React.FormEvent, asset: Asset) {
    e.preventDefault();
    const cleaned = customTagInput.trim();
    if (!cleaned) return;
    setCustomTagInput("");
    await handleUpdateAssetTags(asset, { add: [cleaned] });
  }

  function openTagAlbum(tag: string) {
    setTimelineFilter("tags");
    setActiveTag(tag);
    scrollMainRef.current?.scrollTo({ top: 0, behavior: "smooth" });
  }

  async function loadPostAlignCleanupPreview(opts?: {
    targetLocation?: string;
    keepOneSourceOverride?: boolean;
    openModalIfFound?: boolean;
    silent?: boolean;
  }) {
    const reqId = ++postAlignReqIdRef.current;
    const target = (
      opts?.targetLocation ??
      (targetLocRef.current.trim() || archiveConfigRef.current?.target_location || "")
    ).trim();
    const keepOne = opts?.keepOneSourceOverride ?? keepOneSourceRef.current;
    setPostAlignPreviewBusy(true);
    try {
      const res = await api.previewCleanup({
        scope: "post_align",
        target_location: target,
        keep_one_source: keepOne,
      });
      if (reqId !== postAlignReqIdRef.current) return null;
      setPostAlignCleanup(res);
      if (opts?.openModalIfFound) {
        if (res.trashable_count > 0) {
          queuePostAlignCleanup(res);
        } else if ((res.skipped_offline_count ?? 0) > 0) {
          showToast(
            tr(
              "归档盘当前未在线或文件未校验落盘，已安全跳过 {0} 份本地源（不执行清理）",
              res.skipped_offline_count ?? 0
            )
          );
        } else {
          showToast(tr("当前策略下没有需要清理的多余本地源副本"));
        }
      } else if (!opts?.silent) {
        if (res.trashable_count > 0) {
          showToast(
            tr(
              "已生成清理预览：可移入废纸篓 {0} 份本地副本（预计释放 {1}）",
              res.trashable_count,
              formatBytes(res.reclaimable_bytes)
            )
          );
        } else if ((res.skipped_offline_count ?? 0) > 0) {
          showToast(
            tr(
              "归档盘当前未在线或文件未校验落盘，已安全跳过 {0} 份本地源（不执行清理）",
              res.skipped_offline_count ?? 0
            )
          );
        } else {
          showToast(tr("当前策略下没有需要清理的多余本地源副本"));
        }
      }
      return res;
    } catch (err) {
      if (!opts?.silent) {
        showToast(err instanceof Error ? err.message : String(err));
      }
      return null;
    } finally {
      if (reqId === postAlignReqIdRef.current) {
        setPostAlignPreviewBusy(false);
      }
    }
  }

  function queuePostAlignCleanup(cp: CleanupPlan) {
    const effectiveKeepOne = cp.keep_one_source ?? keepOneSourceRef.current;
    const items: CleanupActionItem[] = [];
    const previewItems: Array<{ name: string; uri: string; sizeBytes: number; keepSummary?: string }> = [];
    for (const g of cp.groups ?? []) {
      for (const cand of g.redundant ?? []) {
        if (cand.action !== "move_to_trash") continue;
        const keepReplicaId = cand.keep_replica_id || g.keep_replica_id;
        const keepArchivePath = cand.keep_archive_path || g.keep_archive_path;
        items.push({
          replica_id: cand.replica_id,
          ...(keepReplicaId ? { keep_replica_id: keepReplicaId } : {}),
          ...(keepArchivePath ? { keep_archive_path: keepArchivePath } : {}),
          reason:
            cand.reason ||
            (effectiveKeepOne ? "对齐后保留一份源清理多余副本" : "对齐归档已落盘清理本地源"),
        });
        const keepSummary = keepReplicaId
          ? tr("保留源原件：{0}", g.keep_uri || g.keep_original_name || keepReplicaId)
          : keepArchivePath
          ? tr("已校验归档盘：{0}", keepArchivePath)
          : undefined;
        previewItems.push({
          name: cand.original_name || cand.uri.split("/").pop() || cand.replica_id,
          uri: cand.uri,
          sizeBytes: cand.size_bytes,
          keepSummary,
        });
      }
    }
    if (items.length === 0 || cp.trashable_count === 0) {
      if ((cp.skipped_offline_count ?? 0) > 0) {
        showToast(
          tr(
            "归档盘当前未在线或文件未校验落盘，已安全跳过 {0} 份本地源（不执行清理）",
            cp.skipped_offline_count ?? 0
          )
        );
      } else {
        showToast(tr("当前策略下没有需要清理的多余本地源副本"));
      }
      return;
    }

    const noteParts: string[] = [];
    if (effectiveKeepOne) {
      noteParts.push(
        tr(
          "已自动保护 {0} 份本地主原件源不被移动，仅清理其余多余本地副本；移入可恢复废纸篓后仍可随时撤销。",
          cp.kept_source_count ?? 0
        )
      );
    } else {
      noteParts.push(
        tr("仅对归档盘上已校验存在的文件执行源清理，所有移除项均进入可恢复废纸篓，随时可一键撤销恢复。")
      );
    }
    if (cp.skipped_remote_count > 0) {
      noteParts.push(tr("另有 {0} 份只读苹果相册/远程源已自动跳过。", cp.skipped_remote_count));
    }
    if ((cp.skipped_offline_count ?? 0) > 0) {
      noteParts.push(tr("另有 {0} 份因归档文件未校验落盘已安全跳过。", cp.skipped_offline_count ?? 0));
    }

    setPendingCleanup({
      title: tr("对齐后清理 {0} 份本地源副本", items.length),
      strategyBadge: effectiveKeepOne ? tr("保留归档盘 + 1 份源") : tr("仅保留归档盘"),
      items,
      totalBytes: cp.reclaimable_bytes,
      note: noteParts.join(" "),
      previewItems,
    });
  }

  async function handleToggleKeepOneSource(next: boolean) {
    setKeepOneSource(next);
    keepOneSourceRef.current = next;
    if (archiveConfig?.configured && coreOnline) {
      setSavingArchiveConfig(true);
      try {
        const saved = await api.saveArchiveConfig({ keep_one_source: next });
        setArchiveConfig(saved);
        if ((summary?.archived_assets_count ?? 0) > 0) {
          void loadPostAlignCleanupPreview({
            targetLocation: saved.target_location || targetLoc.trim() || archiveConfig?.target_location || "",
            keepOneSourceOverride: next,
            silent: true,
          });
        }
      } catch (err) {
        showToast(err instanceof Error ? err.message : String(err));
      } finally {
        setSavingArchiveConfig(false);
      }
    }
  }

  async function handleSaveArchiveConfig(announce = true) {
    if (!targetLoc.trim()) {
      if (announce) showToast(tr("请先选择或填写对齐存储目标路径"));
      return null;
    }
    setSavingArchiveConfig(true);
    try {
      const saved = await api.saveArchiveConfig({
        configured: true,
        target_kind: targetKind,
        target_location: targetLoc.trim(),
        volume_name: targetKind === "local" ? volumeName : "",
        screenshot_mode: screenshotMode,
        screenshot_quality: screenshotQuality,
        screenshot_max_edge: screenshotMaxEdge,
        burst_mode: burstMode,
        keep_one_source: keepOneSource,
      });
      setArchiveConfig(saved);
      if (targetKind === "local") {
        updateGlobalSettings({ defaultArchiveDir: targetLoc.trim() });
      }
      void refreshStorageVolumes(false);
      if ((summary?.archived_assets_count ?? 0) > 0) {
        void loadPostAlignCleanupPreview({
          targetLocation: saved.target_location,
          keepOneSourceOverride: saved.keep_one_source ?? keepOneSource,
          silent: true,
        });
      }
      if (announce) {
        showToast(tr("已保存对齐存储配置：{0}", saved.target_location));
      }
      return saved;
    } catch (err) {
      if (announce) showToast(err instanceof Error ? err.message : String(err));
      return null;
    } finally {
      setSavingArchiveConfig(false);
    }
  }

  async function handlePreviewPlan() {
    if (!targetLoc.trim()) {
      showToast(tr("请先选择外接磁盘或填写对齐存储目录"));
      return;
    }
    setBusy(true);
    setApplyRes(null);
    try {
      await handleSaveArchiveConfig(false);
      const p = await api.previewPlan({
        target_kind: targetKind,
        target_location: targetLoc.trim(),
        persist: true,
        screenshot_mode: screenshotMode,
        screenshot_quality: screenshotQuality,
        screenshot_max_edge: screenshotMaxEdge,
        burst_mode: burstMode,
      });
      setPlan(p);
      showToast(
        tr("已生成对齐预览 · 原片 {0} 项{1}", p.copy_count, p.compress_count ? tr(" · 压缩截图 {0} 项", p.compress_count) : "")
      );
    } catch (err) {
      showToast(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  async function handleStartApplyPlanJob() {
    if (!plan) return;
    setBusy(true);
    try {
      const job = await api.startApplyPlanJob({ plan_id: plan.id, confirm: true });
      upsertJobState(job);
      setApplyRes(null);
      showToast(tr("已启动后台对齐归档（源目录只读），可自由切换页面浏览照片"));
    } catch (err) {
      showToast(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  async function handleAddMember(e: React.FormEvent) {
    e.preventDefault();
    if (!newMemberName.trim()) return;
    setBusy(true);
    try {
      const m = await api.addMember({ name: newMemberName.trim(), role: newMemberRole });
      setNewMemberName("");
      showToast(tr("已添加成员「{0}」", m.name));
      await refreshAll();
    } catch (err) {
      showToast(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  async function handleSnapshot(mode: "export" | "import") {
    if (!snapshotPath.trim()) return;
    setBusy(true);
    try {
      await api.syncSnapshot({ mode, file_path: snapshotPath.trim() });
      showToast(mode === "export" ? tr("家庭台账快照已导出") : tr("已合并跨设备家庭台账"));
      await refreshAll();
    } catch (err) {
      showToast(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  async function handleCloudSync(action: "push" | "pull" | "both") {
    if (!cloudEndpoint.trim() || !cloudBucket.trim()) {
      showToast(tr("请先填写云端同步桶的 Endpoint 和 Bucket"));
      return;
    }
    setBusy(true);
    try {
      const res = await api.cloudSync({
        action,
        endpoint: cloudEndpoint.trim(),
        region: cloudRegion.trim() || "oss-cn-hangzhou",
        bucket: cloudBucket.trim(),
        prefix: cloudPrefix.trim(),
        access_key_id: cloudAK.trim(),
        secret_access_key: cloudSK.trim(),
        device_name: cloudDevice.trim(),
      });
      showToast(
        tr("云端同步完成 · 拉取 {0} 台设备，新增 {1} 项，跨端去重 {2}", res.pulled_devices, res.merged_new_assets, res.cross_device_duplicates)
      );
      await refreshAll();
    } catch (err) {
      showToast(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  const pageTitle: Record<Exclude<Tab, "settings">, string> = {
    timeline: tr("照片"),
    explore: tr("探索"),
    dedupe: tr("重复项目"),
    overview: tr("输入源"),
    plan: tr("归档同步"),
    family: tr("家庭空间"),
    ai: tr("AI 助手"),
  };

  const needsPhotoAuth = Boolean(
    permissions &&
      permissions.platform === "macos" &&
      permissions.photos_status !== "authorized" &&
      permissions.photos_status !== "limited"
  );
  const permAttentionCount = (needsPhotoAuth ? 1 : 0) + (!coreOnline ? 1 : 0);

  const timelinePending = timelineFilter === "bursts" ? groups.bursts.pending
    : timelineFilter === "clutter" ? initialClutter : initialPhotos;
  const timelineError = timelineFilter === "bursts" ? groups.bursts.error : photoError;
  const runningJobs = useMemo(() => jobs.filter((j) => j.status === "running"), [jobs]);
  useEffect(() => {
    runningJobsCountRef.current = runningJobs.length;
  }, [runningJobs.length]);

  const effectiveUpdate = updatePreview ?? updateState;
  const effectiveInstalledVersion = effectiveUpdate?.installed_version || appInfo.version;
  const effectiveInstalledBuild = effectiveUpdate?.installed_build || appInfo.build;
  const effectiveInstalledChannel = effectiveUpdate?.channel || appInfo.channel;
  const badgeView = useMemo(
    () => formatToolbarBadge(appInfo, effectiveUpdate),
    [appInfo, effectiveUpdate, locale]
  );
  const updatePhase = effectiveUpdate?.phase ?? "idle";
  const updateBusyNow =
    updateActionBusy ||
    updatePhase === "checking" ||
    updatePhase === "downloading" ||
    updatePhase === "verifying";
  const activeReleaseNotes = useMemo(() => {
    if (
      updatePhase === "available" ||
      updatePhase === "downloading" ||
      updatePhase === "verifying" ||
      updatePhase === "ready"
    ) {
      return effectiveUpdate?.release_notes ?? [];
    }
    return effectiveUpdate?.installed_release_notes ?? [];
  }, [effectiveUpdate, updatePhase]);
  const runningAlignJobs = useMemo(
    () => runningJobs.filter((j) => j.kind === "archive_align"),
    [runningJobs]
  );
  const runningTagJobs = useMemo(
    () => runningJobs.filter((j) => j.kind === "tag_index"),
    [runningJobs]
  );
  const runningCleanupJobs = useMemo(
    () => runningJobs.filter((j) => j.kind === "cleanup_trash"),
    [runningJobs]
  );
  const runningAIAdviseJobs = useMemo(
    () => runningJobs.filter((j) => j.kind === "ai_advise"),
    [runningJobs]
  );
  const runningScanJobs = useMemo(
    () =>
      runningJobs.filter(
        (j) =>
          j.kind !== "archive_align" &&
          j.kind !== "tag_index" &&
          j.kind !== "cleanup_trash" &&
          j.kind !== "ai_advise"
      ),
    [runningJobs]
  );

  const archivedAssetsCount = summary?.archived_assets_count ?? 0;
  useEffect(() => {
    if (tab !== "plan") {
      postAlignAutoLoadedKeyRef.current = "";
      return;
    }
    if (!coreOnline || !archiveConfig?.configured || archivedAssetsCount <= 0) {
      return;
    }
    if (postAlignCleanup || postAlignPreviewBusy) {
      return;
    }
    const effectiveTarget = (targetLoc.trim() || archiveConfig.target_location || "").trim();
    const key = `${effectiveTarget}|${archivedAssetsCount}|${keepOneSource ? "1" : "0"}`;
    if (postAlignAutoLoadedKeyRef.current === key) {
      return;
    }
    postAlignAutoLoadedKeyRef.current = key;
    void loadPostAlignCleanupPreview({ silent: true });
  }, [
    tab,
    coreOnline,
    archiveConfig?.configured,
    archiveConfig?.target_location,
    archivedAssetsCount,
    targetLoc,
    keepOneSource,
    postAlignCleanup,
    postAlignPreviewBusy,
  ]);
  const latestFinishedAlignJob = useMemo(
    () => jobs.find((j) => j.kind === "archive_align" && j.status !== "running") ?? null,
    [jobs]
  );
  const runningLocations = useMemo(() => new Set(runningJobs.map((j) => j.location)), [runningJobs]);

  const needsAlignConfig = Boolean(
    (summary?.sources_count ?? 0) > 0 && archiveConfig && !archiveConfig.configured
  );
  const totalBurstFrames = useMemo(
    () => cleanBurstStacks.reduce((acc, s) => acc + s.count, 0),
    [cleanBurstStacks]
  );
  const hasReadOnlyBursts = useMemo(
    () =>
      cleanBurstStacks.some((st) =>
        st.assets.some((a) => !a.canonical_uri || a.canonical_uri.includes("://"))
      ),
    [cleanBurstStacks]
  );
  const selectedVolume = useMemo(
    () =>
      storageVolumes.find(
        (v) =>
          targetLoc === v.suggested_path ||
          (v.mount_path && targetLoc.startsWith(v.mount_path))
      ) ?? null,
    [storageVolumes, targetLoc]
  );
  const effectiveFreeBytes = selectedVolume
    ? selectedVolume.free_bytes
    : archiveConfig?.volume_online
    ? archiveConfig.free_bytes
    : 0;

  const activeCardMeta = BUILTIN_SOURCE_CARDS.find((c) => c.id === activeSheet);

  return (
    <div className="mac-app">
      <aside className="mac-sidebar">
        <div
          className="traffic-spacer"
          {...windowDragProps}
        />

        <div
          className="sidebar-brand"
          {...windowDragProps}
        >
          <BrandLogo size={32} className="sidebar-brand-logo" />
          <div className="sidebar-brand-info">
            <div className="sidebar-brand-title">
              <span className="sidebar-brand-name">HomeRoll</span>
              {isDevBuild && <span className="sidebar-dev-badge">DEV</span>}
            </div>
            <div className="version-badge-anchor no-drag" {...windowNoDragProps} ref={versionPopoverWrapRef}>
              <button
                type="button"
                className={`version-badge tone-${badgeView.tone}${updatePopoverOpen ? " open" : ""}`}
                aria-label={badgeView.ariaLabel}
                aria-expanded={updatePopoverOpen}
                aria-haspopup="dialog"
                title={badgeView.title}
                onClick={() => setPopoverOpen(!updatePopoverOpen)}
              >
                {badgeView.showDot && <span className={`version-dot tone-${badgeView.tone}`} aria-hidden="true" />}
                <span className="version-badge-text">
                  {badgeView.tone === "neutral" ? formatVersionTag(effectiveInstalledVersion) : badgeView.label}
                </span>
              </button>

              {updatePopoverOpen && (
                <div
                  className="update-popover"
                  role="dialog"
                  aria-label={tr("版本信息与软件更新")}
                  onClick={(e) => e.stopPropagation()}
                >
                  <div className="update-pop-head">
                    <div className="update-pop-brand">
                      <BrandLogo size={26} />
                      <div className="update-pop-identity">
                        <div className="update-pop-title-row">
                          <span className="update-pop-appname">HomeRoll</span>
                          <span
                            className={`pill ${
                              formatChannelLabel(effectiveInstalledChannel, appInfo.prerelease) === "Dev"
                                ? "info"
                                : "subtle"
                            }`}
                          >
                            {formatChannelLabel(effectiveInstalledChannel, appInfo.prerelease)}
                          </span>
                        </div>
                        <div className="update-pop-version">
                          {formatVersionDetail(
                            effectiveInstalledVersion,
                            effectiveInstalledBuild,
                            effectiveInstalledChannel
                          )}
                        </div>
                      </div>
                    </div>
                    <button
                      type="button"
                      className="sheet-close"
                      aria-label={tr("关闭版本与更新面板")}
                      onClick={() => setPopoverOpen(false)}
                    >
                      ✕
                    </button>
                  </div>

                  <div className="update-pop-body">
                    {(updatePhase === "idle" || updatePhase === "up_to_date") && (
                      <div className="update-status-card ok">
                        <div className="update-status-title">{tr("已是最新版本")}</div>
                        <div className="update-status-sub">
                          {tr("上次检查：")}{formatCheckedAt(effectiveUpdate?.last_checked_at)}
                        </div>
                      </div>
                    )}

                    {updatePhase === "disabled" && (
                      <div className="update-status-card subtle">
                        <div className="update-status-title">{tr("Dev 通道默认关闭自更新")}</div>
                        <div className="update-status-sub">
                          {tr("开发版本不自动接入生产更新源；如需调试升级流程，可在「软件更新设置」中配置本地测试 Feed URL。")}
                        </div>
                      </div>
                    )}

                    {updatePhase === "checking" && (
                      <div className="update-status-card info">
                        <div className="update-status-row">
                          <span className="update-spinner" aria-hidden="true" />
                          <span className="update-status-title">{tr("正在检查更新…")}</span>
                        </div>
                        <div className="update-status-sub">{tr("正在核对当前通道的签名发布清单。")}</div>
                      </div>
                    )}

                    {updatePhase === "available" && (
                      <div className="update-status-card info">
                        <div className="update-status-row">
                          <span className="update-status-title">
                            {tr("发现新版本")}{" "}
                            {formatVersionDetail(
                              effectiveUpdate?.target_version,
                              effectiveUpdate?.target_build
                            )}
                          </span>
                          <span className="pill info">{tr("可更新")}</span>
                        </div>
                        <div className="update-status-sub">
                          {tr("确认后将下载更新包并自动执行 Ed25519 签名与 SHA-256 校验。")}
                        </div>
                        <div className="update-pop-actions">
                          <button
                            type="button"
                            className="apple-btn primary compact-btn"
                            disabled={updateActionBusy}
                            onClick={() => void handleDownloadUpdate()}
                          >
                            {tr("下载更新")}
                          </button>
                          <button
                            type="button"
                            className="mini-btn"
                            disabled={updateActionBusy}
                            onClick={() => void handleDeferUpdate()}
                          >
                            {tr("稍后")}
                          </button>
                        </div>
                      </div>
                    )}

                    {(updatePhase === "downloading" || updatePhase === "verifying") && (() => {
                      const pct = Math.max(0, Math.min(100, Math.round(effectiveUpdate?.progress ?? 0)));
                      return (
                        <div className="update-status-card info">
                          <div className="update-status-row">
                            <span className="update-status-title">
                              {updatePhase === "verifying" ? tr("正在校验签名…") : tr("正在下载更新…")}
                            </span>
                            <span className="update-progress-num">
                              {updatePhase === "verifying" ? "100%" : `${pct}%`}
                            </span>
                          </div>
                          <div className="update-status-sub">
                            {tr("目标版本：")}
                            {formatVersionDetail(
                              effectiveUpdate?.target_version,
                              effectiveUpdate?.target_build
                            )}
                            {effectiveUpdate?.total_bytes
                              ? ` · ${formatUpdateBytes(effectiveUpdate.downloaded_bytes)} / ${formatUpdateBytes(
                                  effectiveUpdate.total_bytes
                                )}`
                              : ""}
                          </div>
                          <div className="update-progress-track">
                            <div
                              className={`update-progress-fill${
                                updatePhase === "verifying" ? " verifying" : ""
                              }`}
                              style={{ width: `${updatePhase === "verifying" ? 100 : pct}%` }}
                            />
                          </div>
                        </div>
                      );
                    })()}

                    {updatePhase === "ready" && (
                      <div className="update-status-card ok">
                        <div className="update-status-row">
                          <span className="update-status-title">
                            {formatVersionDetail(
                              effectiveUpdate?.target_version,
                              effectiveUpdate?.target_build
                            )}{" "}
                            {tr("已就绪")}
                          </span>
                          <span className="pill ok">{tr("已验证")}</span>
                        </div>
                        <div className="update-status-sub">
                          {tr("Ed25519 签名与 SHA-256 已通过，安装过程支持失败自动回滚。")}
                        </div>

                        {confirmRestartWithJobs && (
                          <div className="update-quit-warn">
                            <div className="update-quit-warn-text">
                              {tr("当前仍有")} {runningJobs.length} {tr("项后台任务运行中（扫描/对齐/标签识别），立即重启将中断当前任务。")}
                            </div>
                            <div className="update-pop-actions">
                              <button
                                type="button"
                                className="apple-btn primary compact-btn"
                                disabled={updateActionBusy}
                                onClick={() => void handleInstallNow(true)}
                              >
                                {tr("仍然重启安装")}
                              </button>
                              <button
                                type="button"
                                className="mini-btn"
                                onClick={() => setConfirmRestartWithJobs(false)}
                              >
                                {tr("取消")}
                              </button>
                            </div>
                          </div>
                        )}

                        <div className="update-pop-actions">
                          <button
                            type="button"
                            className="apple-btn primary compact-btn"
                            disabled={updateActionBusy}
                            onClick={() => void handleInstallNow(false)}
                          >
                            {tr("立即重启并安装")}
                          </button>
                          {effectiveUpdate?.install_on_quit ? (
                            <>
                              <span className="pill ok">{tr("已预约退出时安装")}</span>
                              <button
                                type="button"
                                className="mini-btn"
                                disabled={updateActionBusy}
                                onClick={() => void handleToggleInstallOnQuit(false)}
                              >
                                {tr("取消预约")}
                              </button>
                            </>
                          ) : (
                            <button
                              type="button"
                              className="mini-btn"
                              disabled={updateActionBusy}
                              onClick={() => void handleToggleInstallOnQuit(true)}
                            >
                              {tr("退出时安装")}
                            </button>
                          )}
                          <button
                            type="button"
                            className="mini-btn"
                            disabled={updateActionBusy}
                            onClick={() => void handleDeferUpdate()}
                          >
                            {tr("稍后")}
                          </button>
                        </div>
                      </div>
                    )}

                    {updatePhase === "error" && (
                      <div className="update-status-card warn">
                        <div className="update-status-row">
                          <span className="update-status-title">{tr("更新失败")}</span>
                          <span className="pill warn">{tr("未改动当前安装")}</span>
                        </div>
                        <div className="update-status-sub">
                          {effectiveUpdate?.error || tr("检查或下载更新时出现错误，当前运行版本完好无损。")}
                        </div>
                        <div className="update-pop-actions">
                          <button
                            type="button"
                            className="apple-btn primary compact-btn"
                            disabled={updateActionBusy}
                            onClick={() => void handleRetryUpdate()}
                          >
                            {tr("重试")}
                          </button>
                        </div>
                      </div>
                    )}

                    {activeReleaseNotes.length > 0 && (
                      <div className="update-notes-box">
                        <div className="update-notes-heading">
                          {updatePhase === "available" ||
                          updatePhase === "downloading" ||
                          updatePhase === "verifying" ||
                          updatePhase === "ready"
                            ? tr("{0} 更新内容", formatVersionTag(effectiveUpdate?.target_version))
                            : tr("{0} 版本说明", formatVersionTag(effectiveInstalledVersion))}
                        </div>
                        <ul className="update-notes-list">
                          {activeReleaseNotes.map((line, idx) => (
                            <li key={idx}>{tr(line)}</li>
                          ))}
                        </ul>
                      </div>
                    )}
                  </div>

                  <div className="update-pop-foot">
                    <button
                      type="button"
                      className="mini-btn"
                      disabled={updateBusyNow || !coreOnline}
                      onClick={() => void handleCheckUpdates(true, true)}
                    >
                      {updatePhase === "checking" ? tr("检查中…") : tr("检查更新…")}
                    </button>
                    <button
                      type="button"
                      className="mini-btn"
                      onClick={() => openSettings("updates")}
                    >
                      {tr("软件更新设置…")}
                    </button>
                  </div>
                </div>
              )}
            </div>
          </div>
        </div>

        <div className="sidebar-section">
          <button
            className={`nav-item ${tab === "timeline" ? "active" : ""}`}
            onClick={() => navigateTab("timeline")}
            title={tr("照片 (⌘1)")}
          >
            <span className="nav-icon"><IconPhotos /></span>
            <span className="nav-label">{tr("照片")}</span>
            <span className="nav-count">{summary?.assets_count ?? 0}</span>
          </button>
          <button
            className={`nav-item ${tab === "explore" ? "active" : ""}`}
            onClick={() => navigateTab("explore")}
            title={tr("按时间、地点和相机浏览")}
          >
            <span className="nav-icon"><ExploreIcon /></span>
            <span className="nav-label">{tr("探索")}</span>
          </button>
          <button
            className={`nav-item ${tab === "dedupe" ? "active" : ""}`}
            onClick={() => navigateTab("dedupe")}
            title={tr("重复项目 (⌘2)")}
          >
            <span className="nav-icon"><IconCopy /></span>
            <span className="nav-label">{tr("重复项目")}</span>
            {totalDupCount > 0 && <span className="nav-count">{totalDupCount}</span>}
          </button>
        </div>

        <div className="sidebar-section">
          <div className="sidebar-heading">{tr("数据源与同步")}</div>
          <button
            className={`nav-item ${tab === "overview" ? "active" : ""}`}
            onClick={() => navigateTab("overview")}
            title={tr("输入源 (⌘3)")}
          >
            <span className="nav-icon"><IconDrive /></span>
            <span className="nav-label">{tr("输入源")}</span>
            <span className="nav-count">{summary?.sources_count ?? 0}</span>
          </button>
          <button
            className={`nav-item ${tab === "plan" ? "active" : ""}`}
            onClick={() => navigateTab("plan")}
            title={tr("归档同步 (⌘4)")}
          >
            <span className="nav-icon"><IconSync /></span>
            <span className="nav-label">{tr("归档同步")}</span>
            {needsAlignConfig && <span className="pill warn nav-pill">{tr("待配置")}</span>}
          </button>
          <button
            className={`nav-item ${tab === "family" ? "active" : ""}`}
            onClick={() => navigateTab("family")}
            title={tr("家庭空间 (⌘5)")}
          >
            <span className="nav-icon"><IconUsers /></span>
            <span className="nav-label">{tr("家庭空间")}</span>
            <span className="nav-count">{summary?.members_count ?? 1}</span>
          </button>
        </div>

        <div className="sidebar-section">
          <div className="sidebar-heading">{tr("AI 与系统")}</div>
          <button
            className={`nav-item ${tab === "ai" ? "active" : ""}`}
            onClick={() => navigateTab("ai")}
            title={tr("AI 助手 (⌘6)")}
          >
            <span className="nav-icon"><IconSparkles /></span>
            <span className="nav-label">{tr("AI 助手")}</span>
            {aiAdvice && <span className="pill info nav-pill">{tr("已审")}</span>}
          </button>
          <button
            className="nav-item"
            aria-haspopup="dialog"
            aria-expanded={!!settingsSection}
            onClick={() => openSettings()}
            title={tr("设置与权限 (⌘7 / ⌘,)")}
          >
            <span className="nav-icon"><IconSettings /></span>
            <span className="nav-label">{tr("设置")}</span>
            {permAttentionCount > 0 && <span className="nav-alert-dot" title={tr("有待补检授权项")} />}
          </button>
        </div>

        <div className="sidebar-footer">
          {runningAlignJobs.length > 0 ? (
            <button
              className="footer-job-pill"
              onClick={() => navigateTab("plan")}
              title={tr("点击查看后台对齐进度")}
            >
              <span className="status-dot scanning" />
              <span>{tr("后台对齐 (")}{runningAlignJobs.length})</span>
            </button>
          ) : runningCleanupJobs.length > 0 ? (
            <button
              className="footer-job-pill"
              onClick={() => navigateTab(tab === "plan" ? "plan" : "dedupe")}
              title={tr("点击查看后台清理进度")}
            >
              <span className="status-dot scanning" />
              <span>{tr("后台清理 (")}{runningCleanupJobs.length})</span>
            </button>
          ) : runningAIAdviseJobs.length > 0 ? (
            <button
              className="footer-job-pill"
              onClick={() => {
                if (aiAdviceScope === "bursts") {
                  setTimelineFilter("bursts");
                  navigateTab("timeline");
                } else {
                  navigateTab("dedupe");
                }
              }}
              title={tr("点击查看 AI 后台审图进度")}
            >
              <span className="status-dot scanning" />
              <span>{tr("AI 审图 (")}{runningAIAdviseJobs.length})</span>
            </button>
          ) : runningTagJobs.length > 0 ? (
            <button
              className="footer-job-pill"
              onClick={() => {
                navigateTab("timeline");
                setTimelineFilter("tags");
              }}
              title={tr("点击查看智能标签识别进度")}
            >
              <span className="status-dot scanning" />
              <span>{tr("标签识别 (")}{runningTagJobs.length})</span>
            </button>
          ) : runningJobs.length > 0 ? (
            <button
              className="footer-job-pill"
              onClick={() => navigateTab("overview")}
              title={tr("点击查看后台扫描进度")}
            >
              <span className="status-dot scanning" />
              <span>{tr("后台扫描 (")}{runningJobs.length})</span>
            </button>
          ) : (
            <div className="footer-status">
              <span className={`status-dot ${coreOnline ? "online" : "offline"}`} />
              <span>{coreOnline ? tr("MCP 就绪") : tr("连接中...")}</span>
            </div>
          )}
          <button
            className="kbd-trigger"
            onClick={() => setShowShortcuts(true)}
            title={tr("快捷键一览 (⌘/)")}
          >
            ⌘/
          </button>
        </div>
      </aside>

      <div className="mac-main">
        <header
          className="mac-toolbar"
          {...windowDragProps}
        >
          <div className="toolbar-left">
            <h1 className="page-title">{pageTitle[tab]}</h1>

            {tab === "timeline" && (
              <div className="segmented no-drag" {...windowNoDragProps}>
                <button
                  className={timelineFilter === "all" ? "active" : ""}
                  onClick={() => {
                    setActiveTag(null);
                    setTimelineFilter("all");
                  }}
                >
                  {tr("全部")}
                </button>
                <button
                  className={timelineFilter === "bursts" ? "active" : ""}
                  onClick={() => {
                    setActiveTag(null);
                    setTimelineFilter("bursts");
                  }}
                >
                  {tr("连拍")}{cleanBurstStacks.length > 0 ? ` (${cleanBurstStacks.length})` : ""}
                </button>
                <button
                  className={timelineFilter === "tags" ? "active" : ""}
                  onClick={() => setTimelineFilter("tags")}
                >
                  {tr("标签")}
                </button>
                <button
                  className={timelineFilter === "clutter" ? "active" : ""}
                  onClick={() => {
                    setActiveTag(null);
                    setTimelineFilter("clutter");
                  }}
                >
                  {tr("杂图")}{clutterCount > 0 ? ` (${clutterCount})` : ""}
                </button>
              </div>
            )}

            {(tab === "explore" || (tab === "timeline" && timelineFilter !== "tags")) && (
              <button
                type="button"
                className={`toolbar-toggle-pill no-drag ${globalSettings.hideArchived ? "active" : ""}`}
                aria-pressed={globalSettings.hideArchived}
                onClick={() => handleToggleHideArchived()}
                title={
                  globalSettings.hideArchived
                    ? tr("已隐藏已归档照片（点击恢复显示全部）")
                    : tr("一键隐藏已归档到外接盘的照片，仅观察未归档新照片")
                }
              >
                <IconArchiveCheck />
                <span className="toggle-label-full">{tr("隐藏已归档")}</span>
                <span className="toggle-label-compact">{tr("隐归档")}</span>
              </button>
            )}

            {tab === "dedupe" && (
              <div className="segmented no-drag" {...windowNoDragProps}>
                <button
                  className={dedupeMode === "exact" ? "active" : ""}
                  onClick={() => setDedupeMode("exact")}
                >
                  {tr("精确重复 (")}{summary?.duplicate_groups ?? (groups.exact.ready ? clusters.length : "…")})
                </button>
                <button
                  className={dedupeMode === "similar" ? "active" : ""}
                  onClick={() => setDedupeMode("similar")}
                >
                  {tr("视觉相似 (")}{groups.similar.ready || similarClusters.length ? similarClusters.length : "…"})
                </button>
              </div>
            )}
          </div>

          <div className="toolbar-right">
            <div className="search-wrap" {...windowNoDragProps}>
              <input
                ref={searchInputRef}
                className="apple-search"
                value={searchQuery}
                onChange={(e) => setSearchQuery(e.target.value)}
                placeholder={tab === "explore" ? tr("搜索地点、相机、日期") : tr("搜索照片/证件 (⌘F)")}
              />
              {searchQuery && (
                <button
                  className="search-clear"
                  onClick={() => setSearchQuery("")}
                  title={tr("清空 (Esc)")}
                >
                  ✕
                </button>
              )}
            </div>

            <button
              className="icon-btn"
              title={tr("刷新 (⌘R)")}
              onClick={() => void refreshAll(true)}
            >
              <IconRefresh />
            </button>
            <button
              className="apple-btn primary"
              onClick={() => navigateTab("overview")}
              disabled={!coreOnline}
              title={tr("新增输入源 (⌘T)")}
            >
              <IconPlus />
              <span>{tr("新增源")}</span>
            </button>
          </div>
        </header>

        {toast && !settingsSection && (
          <div className="apple-toast" onClick={() => setToast("")}>
            {toast}
          </div>
        )}

        {/* 启动时授权提醒条（仅当首次引导完成后且仍有未完成权限时显示，可一键补检或关闭） */}
        {needsPhotoAuth && !showOnboarding && !permBannerDismissed && (
          <div className="perm-banner">
            <div className="perm-banner-left">
              <span className="perm-banner-icon"><IconShield /></span>
              <span>
                {tr("Mac 苹果相册权限状态：")}{photosStatusMeta(permissions?.photos_status ?? "").label}{tr("，补全授权后即可只读聚合系统图库。")}
              </span>
            </div>
            <div className="perm-banner-actions">
              {permissions?.photos_status === "not_determined" ? (
                <button
                  className="mini-btn primary-lite"
                  onClick={() => void handleRequestApplePhotosPermission()}
                  disabled={busy}
                >
                  {tr("立即授权")}
                </button>
              ) : (
                <button
                  className="mini-btn primary-lite"
                  onClick={() => void handleOpenPrivacyPane("Privacy_Photos")}
                >
                  {tr("前往系统设置")}
                </button>
              )}
              <button
                className="mini-btn"
                onClick={() => openSettings("permissions")}
              >
                {tr("补检权限")}
              </button>
              <button
                className="banner-close"
                onClick={() => setPermBannerDismissed(true)}
                title={tr("本次暂不提醒")}
              >
                ✕
              </button>
            </div>
          </div>
        )}

        <main className="mac-scroll" ref={scrollMainRef}>
          {tab === "explore" && (
            <PhotoExplorer state={explorer} onOpen={setLightboxAssetId} tileSize={tileSize}
              onCancel={handleCancelJob}
              thumb={a => <MediaThumb replicaId={a.canonical_replica_id} name={a.original_name}
                uri={a.canonical_uri} mediaType={a.media_type} appleAuthorized={isAppleAuthorized} />}
            />
          )}
          {/* 主页：聚合照片浏览（含连拍组图、App 级智能标签聚合墙、杂图隔离与全库搜索） */}
          {tab === "timeline" && (() => {
            const renderPhotoGrid = (entries: Array<{ asset: Asset; burst?: BurstStack }>) => (
              <PhotoGrid key={pageKey} initialOffset={initialOffset} scroll={scrollMainRef} items={entries} size={tileSize}>
                {({ asset: a, burst }) => {
                  const isClutter = isClutterCategory(a.category);
                  const displayTags = burst ? [] : pickCardDisplayTags(a.tags);
                  const frameEl = (
                    <div
                      className={`photo-frame clickable ${burst ? "burst-stacked" : ""}`}
                      onClick={() => {
                        if (burst) {
                          openBurstPicker(burst);
                        } else {
                          setLightboxAssetId(a.id);
                        }
                      }}
                    >
                      <MediaThumb
                        replicaId={a.canonical_replica_id}
                        name={a.original_name}
                        uri={a.canonical_uri}
                        mediaType={a.media_type}
                        appleAuthorized={isAppleAuthorized}
                      />
                      {burst ? (
                        <>
                          <span className="burst-pill">
                            <IconStack />
                            <span>{tr("连拍 ·")} {burst.count}</span>
                          </span>
                          <button
                            className="tile-action burst-keep-btn"
                            type="button"
                            disabled={!burst.cover_asset_id || runningCleanupJobs.length > 0}
                            onClick={(e) => {
                              e.stopPropagation();
                              queueBurstKeepBest(burst);
                            }}
                            title={tr("保留推荐最佳封面，其余本地连拍帧移入废纸篓")}
                          >
                            {tr("保留最佳")}
                          </button>
                        </>
                      ) : (
                        <>
                          {displayTags.length > 0 && (
                            <div className="tile-tag-pills">
                              {displayTags.map((tag) => (
                                <button
                                  key={tag}
                                  type="button"
                                  className="tile-tag-pill"
                                  title={tr("查看标签「{0}」全部照片", tag)}
                                  onClick={(e) => {
                                    e.stopPropagation();
                                    openTagAlbum(tag);
                                  }}
                                >
                                  {tag}
                                </button>
                              ))}
                            </div>
                          )}
                          <button
                            className="tile-action"
                            type="button"
                            onClick={(e) => {
                              e.stopPropagation();
                              void handleToggleCategory(a);
                            }}
                          >
                            {isClutter ? tr("移回照片") : tr("标为杂图")}
                          </button>
                        </>
                      )}
                      <span className="tile-date">
                        {photoDate(a)}
                      </span>
                      {!burst && a.archived && (
                        <span
                          className="tile-archived-badge"
                          title={a.archived_path ? tr("已归档至：{0}", a.archived_path) : tr("已归档")}
                        >
                          {tr("已归档")}
                        </span>
                      )}
                    </div>
                  );
                  return (
                    <div className="photo-tile" key={burst ? burst.stack_id : a.id}>
                      {burst ? (
                        <div className="burst-stack-shell">
                          <div className="stack-card-back stack-back-2" aria-hidden="true" />
                          <div className="stack-card-back stack-back-1" aria-hidden="true" />
                          {frameEl}
                        </div>
                      ) : (
                        <div className="single-frame-shell">{frameEl}</div>
                      )}
                      <div className="tile-caption">
                        <span className="tile-name">
                          {burst
                            ? `${burst.reason} · ${a.original_name || ""}`
                            : a.original_name || a.primary_sha256.slice(0, 10)}
                        </span>
                        <span className="tile-size">
                          {burst
                            ? tr("{0} 张", burst.count)
                            : a.size_bytes
                            ? formatBytes(a.size_bytes)
                            : a.media_type}
                        </span>
                      </div>
                    </div>
                  );
                }}
              </PhotoGrid>
            );

            return (
              <div className="page-stack">
                {timelineFilter === "tags" ? (
                  <>
                    {/* App 级智能标签操作栏 */}
                    <div className="tag-header-bar">
                      <div className="tag-header-left">
                        <span className="tag-header-title">
                          {tr("App 级内容标签 · 已索引")} {tagData?.total_tagged_assets ?? 0} {tr("张照片")}
                        </span>
                        <span className={`pill ${tagData?.vision_available ? "ok" : "subtle"}`}>
                          {tagData?.vision_available ? tr("Apple Vision 本地识别") : tr("本地规则引擎")}
                        </span>
                        {(tagData?.untagged_local_assets ?? 0) > 0 && (
                          <span className="tag-header-sub">
                            {tr("待识别")} {tagData?.untagged_local_assets} {tr("张")}
                          </span>
                        )}
                      </div>
                      <button
                        className="apple-btn primary compact-btn"
                        type="button"
                        onClick={() => void handleStartTagIndex()}
                        disabled={!coreOnline || runningTagJobs.length > 0}
                      >
                        {runningTagJobs.length > 0 ? tr("正在识别标签...") : tr("开始智能标签识别")}
                      </button>
                    </div>

                    {/* 后台标签识别进度条 */}
                    {runningTagJobs.length > 0 &&
                      runningTagJobs.map((job) => {
                        const total = job.total_items ?? 0;
                        const done = job.processed_items ?? 0;
                        const pct = total > 0 ? Math.min(100, Math.round((done / total) * 100)) : 0;
                        return (
                          <div className="align-job-card" key={job.id}>
                            <div className="align-job-top">
                              <div className="job-title-row">
                                <span className="status-dot scanning" />
                                <span className="row-title">
                                  {tr("正在本地识别标签与证件文字：")}{done} / {total} {tr("· 新增标签")}{" "}
                                  {job.tagged_count ?? 0}
                                </span>
                                {total > 0 && <span className="pill info">{pct}%</span>}
                              </div>
                              <button
                                className="mini-btn danger"
                                type="button"
                                onClick={() => void handleCancelJob(job.id)}
                              >
                                {tr("停止")}
                              </button>
                            </div>
                            <div className="align-progress-track">
                              <div
                                className={`align-progress-fill ${total === 0 ? "indeterminate" : ""}`}
                                style={{ width: total > 0 ? `${pct}%` : "38%" }}
                              />
                            </div>
                            {job.current_file && (
                              <div className="row-sub mono">{tr("当前处理：")}{job.current_file}</div>
                            )}
                          </div>
                        );
                      })}

                    {activeTag ? (
                      <>
                        {/* 已选中标签的面包屑筛选条 */}
                        <div className="tag-breadcrumb-bar">
                          <div className="tag-breadcrumb-left">
                            <button
                              className="mini-btn"
                              type="button"
                              onClick={() => setActiveTag(null)}
                            >
                              {tr("← 返回标签聚合")}
                            </button>
                            <span className="tag-breadcrumb-title">{tr("标签：")}{activeTag}</span>
                            <span className="pill info">
                              {queryLoading ? tr("加载中...") : tr("共 {0} 张", filteredAssets.length)}
                            </span>
                            {searchQuery.trim() && (
                              <span className="pill subtle">
                                {tr("关键词：")}{searchQuery.trim()}
                              </span>
                            )}
                          </div>
                          <button
                            className="mini-btn"
                            type="button"
                            onClick={() => {
                              setActiveTag(null);
                              setSearchQuery("");
                            }}
                          >
                            {tr("清除筛选")}
                          </button>
                        </div>

                        {displayTimelineEntries.length === 0 ? (
                          <div className="empty-card">
                            <div className="empty-icon"><IconTag /></div>
                            <div className="empty-title">
                              {queryLoading ? tr("正在检索标签照片...") : tr("标签「{0}」下暂无匹配照片", activeTag)}
                            </div>
                            <p className="empty-desc">
                              {searchQuery.trim()
                                ? tr("可清除顶部搜索词查看该标签下的全部照片。")
                                : globalSettings.hideArchived
                                ? tr("当前已开启「隐藏已归档」，该标签下的照片可能均已归档至外接盘。")
                                : tr("在任意照片灯箱中均可随时添加或移除标签。")}
                            </p>
                            {globalSettings.hideArchived && !queryLoading && (
                              <button
                                className="apple-btn secondary"
                                type="button"
                                onClick={() => handleToggleHideArchived(false)}
                              >
                                {tr("显示已归档照片")}
                              </button>
                            )}
                          </div>
                        ) : (
                          renderPhotoGrid(displayTimelineEntries)
                        )}
                      </>
                    ) : searchQuery.trim() ? (
                      <>
                        {filteredTagSummaries.length > 0 && (
                          <div className="group-section">
                            <div className="group-header">
                              {tr("匹配标签 (")}{filteredTagSummaries.length})
                            </div>
                            <div className="tag-album-grid">
                              {filteredTagSummaries.map((t) => {
                                const grp = tagGroupMeta(t.group);
                                return (
                                  <button
                                    key={t.tag}
                                    type="button"
                                    className="tag-album-card"
                                    onClick={() => openTagAlbum(t.tag)}
                                  >
                                    <div className="tag-album-cover">
                                      <MediaThumb
                                        replicaId={t.cover_replica_id}
                                        name={t.cover_name}
                                        uri={t.cover_uri}
                                        mediaType={t.cover_media_type}
                                        appleAuthorized={isAppleAuthorized}
                                      />
                                      <span className={`tag-group-badge ${grp.tone}`}>
                                        {grp.label}
                                      </span>
                                    </div>
                                    <div className="tag-album-body">
                                      <span className="tag-album-name">{t.tag}</span>
                                      <span className="tag-album-count">{t.count} {tr("张")}</span>
                                    </div>
                                  </button>
                                );
                              })}
                            </div>
                          </div>
                        )}

                        <div className="group-section">
                          <div className="group-header-row">
                            <span className="group-header">
                              {tr("全库搜索「")}{searchQuery.trim()}{tr("」·")}{" "}
                              {queryLoading
                                ? tr("检索中...")
                                : tr("{0} 张（含文件名、标签与 OCR 文字）", filteredAssets.length)}
                            </span>
                            <button
                              className="mini-btn"
                              type="button"
                              onClick={() => setSearchQuery("")}
                            >
                              {tr("清除搜索")}
                            </button>
                          </div>
                          {displayTimelineEntries.length === 0 ? (
                            <div className="empty-card">
                              <div className="empty-icon"><IconPhotos /></div>
                              <div className="empty-title">
                                {queryLoading ? tr("正在全库检索...") : tr("未找到匹配照片")}
                              </div>
                              <p className="empty-desc">
                                {tr("可尝试点击右上角「开始智能标签识别」先为本地照片建立证件文字与场景标签索引。")}
                              </p>
                            </div>
                          ) : (
                            renderPhotoGrid(displayTimelineEntries)
                          )}
                        </div>
                      </>
                    ) : sortedTagSummaries.length === 0 ? (
                      <div className="empty-card hero-empty">
                        <div className="empty-icon"><IconTag /></div>
                        <div className="empty-title">{tr("还没有生成智能内容标签")}</div>
                        <p className="empty-desc">
                          {tr("纯本机运行（零云端上传、零 API 费用），自动识别证件、票据账单、人像、美食、风景与聊天截图，支持全库秒搜「证件」等关键词。")}
                        </p>
                        <button
                          className="apple-btn primary"
                          type="button"
                          onClick={() => void handleStartTagIndex()}
                          disabled={!coreOnline || runningTagJobs.length > 0}
                        >
                          <IconSparkles />
                          <span>{tr("开始本机智能标签索引（支持证件/票据/人像/美食）")}</span>
                        </button>
                      </div>
                    ) : (
                      <div className="tag-album-grid">
                        {sortedTagSummaries.map((t) => {
                          const grp = tagGroupMeta(t.group);
                          return (
                            <button
                              key={t.tag}
                              type="button"
                              className="tag-album-card"
                              onClick={() => openTagAlbum(t.tag)}
                            >
                              <div className="tag-album-cover">
                                <MediaThumb
                                  replicaId={t.cover_replica_id}
                                  name={t.cover_name}
                                  uri={t.cover_uri}
                                  mediaType={t.cover_media_type}
                                  appleAuthorized={isAppleAuthorized}
                                />
                                <span className={`tag-group-badge ${grp.tone}`}>
                                  {grp.label}
                                </span>
                              </div>
                              <div className="tag-album-body">
                                <span className="tag-album-name">{t.tag}</span>
                                <span className="tag-album-count">{t.count} {tr("张")}</span>
                              </div>
                            </button>
                          );
                        })}
                      </div>
                    )}
                  </>
                ) : (
                  <>
                    {timelineFilter === "bursts" && runningAIAdviseJobs.length > 0 && (
                      <div className="group-section" style={{ marginBottom: 12 }}>
                        {runningAIAdviseJobs.map((job) => {
                          const total = job.total_items ?? 0;
                          const done = job.processed_items ?? 0;
                          const pct = total > 0 ? Math.min(100, Math.round((done / total) * 100)) : 0;
                          return (
                            <div className="align-job-card" key={job.id}>
                              <div className="align-job-top">
                                <div className="job-title-row">
                                  <span className="status-dot scanning" />
                                  <span className="row-title">
                                    {tr("AI 后台审图 ·")} {job.source_name || tr("低占用执行")}
                                  </span>
                                  <span className={`pill ${job.queued ? "warn" : "info"}`}>
                                    {job.queued ? tr("排队等待标签识别完成") : total > 0 ? `${pct}%` : tr("后台审图中")}
                                  </span>
                                </div>
                                <button
                                  className="mini-btn danger"
                                  type="button"
                                  onClick={() => void handleCancelJob(job.id)}
                                >
                                  {tr("停止审图")}
                                </button>
                              </div>
                              <div className="align-progress-track">
                                <div
                                  className={`align-progress-fill ${job.queued || total === 0 ? "indeterminate" : ""}`}
                                  style={{ width: !job.queued && total > 0 ? `${pct}%` : "38%" }}
                                />
                              </div>
                              {job.current_file && (
                                <div className="row-sub mono">{job.current_file}</div>
                              )}
                            </div>
                          );
                        })}
                      </div>
                    )}

                    {timelineFilter === "bursts" && cleanBurstStacks.length > 0 && (
                      <div className="burst-action-bar">
                        <span className="burst-action-summary">
                          {tr("共")} {cleanBurstStacks.length} {tr("组连拍（")}{totalBurstFrames} {tr("张）· 支持逐组精选或一键保留每组推荐最佳")}
                        </span>
                        <div className="header-actions">
                          {hasReadOnlyBursts && (
                            <button
                              className="mini-btn"
                              type="button"
                              onClick={() => navigateTab("plan", true)}
                              title={tr("对只读苹果相册连拍，可在归档同步开启仅归档最佳张")}
                            >
                              {tr("归档仅留最佳")}
                            </button>
                          )}
                          <button
                            className="apple-btn primary compact-btn"
                            type="button"
                            onClick={() => void handleBatchBurstKeepBest()}
                            disabled={busy || !groups.bursts.ready || !coreOnline || runningCleanupJobs.length > 0}
                          >
                            {tr("一键保留全部最佳")}
                          </button>
                        </div>
                      </div>
                    )}

                    {searchQuery.trim() && timelineFilter !== "bursts" && (
                      <div className="search-result-bar">
                        <span className="burst-action-summary">
                          {tr("全库搜索「")}{searchQuery.trim()}{tr("」·")}{" "}
                          {queryLoading
                            ? tr("正在检索标签与证件文字...")
                            : tr("找到 {0} 张（匹配文件名、标签与 OCR 文字）", filteredAssets.length)}
                        </span>
                        <button
                          className="mini-btn"
                          type="button"
                          onClick={() => setSearchQuery("")}
                        >
                          {tr("清除搜索")}
                        </button>
                      </div>
                    )}

                    {timelineError && (
                      <LoadError message={timelineError} retry={timelineFilter === "bursts" ? groups.bursts.retry : () => void refreshAll()} />
                    )}
                    {displayTimelineEntries.length === 0 && (timelinePending || timelineError) ? (
                      timelinePending && <LoadingGrid />
                    ) : displayTimelineEntries.length === 0 ? (() => {
                      const allHiddenByArchive =
                        globalSettings.hideArchived &&
                        !searchQuery &&
                        timelineFilter !== "clutter" &&
                        ((summary?.archived_assets_count ?? 0) > 0 ||
                          (summary?.assets_count ?? 0) > 0);
                      return (
                        <div className="empty-card hero-empty">
                          <div className="empty-icon">
                            {allHiddenByArchive ? <IconArchiveCheck /> : <IconPhotos />}
                          </div>
                          <div className="empty-title">
                            {allHiddenByArchive
                              ? tr("所有照片均已归档对齐")
                              : timelineFilter === "bursts"
                              ? tr("暂未检测到连拍组图")
                              : timelineFilter === "clutter"
                              ? tr("杂图收纳区是空的")
                              : searchQuery
                              ? tr("没有匹配搜索条件的照片")
                              : tr("所有分散的照片，聚合在这里")}
                          </div>
                          <p className="empty-desc">
                            {allHiddenByArchive
                              ? tr("当前已开启「隐藏已归档」，已归档至外接盘的照片已从全局照片流中隐去；新拍摄或新接入的待归档照片会自动出现在此处。")
                              : timelineFilter === "bursts"
                              ? tr("接入包含 iPhone 连拍、相机快速连拍或同场景多拍的照片目录后，会自动聚合成组图卡片。")
                              : timelineFilter === "clutter"
                              ? tr("在「全部」中把截图或杂图点击「标为杂图」后，会移入此处统一管理，随时可一键移回照片。")
                              : searchQuery
                              ? tr("按 Esc 清空搜索词，或尝试搜索年份（如 2025）、标签（如 证件/票据账单）或文件名关键词。")
                              : tr("添加 Mac 苹果相册、本地硬盘、阿里云 OSS、一刻或 Google Takeout 输入源后，这里会自动按时间聚合展示并剔除重复。")}
                          </p>
                          {allHiddenByArchive ? (
                            <button
                              className="apple-btn primary"
                              type="button"
                              onClick={() => handleToggleHideArchived(false)}
                            >
                              {tr("显示已归档照片")}
                            </button>
                          ) : (
                            !searchQuery &&
                            timelineFilter === "all" && (
                              <button
                                className="apple-btn primary"
                                onClick={() => navigateTab("overview")}
                                disabled={!coreOnline}
                              >
                                <IconPlus />
                                <span>{tr("配置输入源")}</span>
                              </button>
                            )
                          )}
                        </div>
                      );
                    })() : (
                      renderPhotoGrid(displayTimelineEntries)
                    )}
                  </>
                )}
              </div>
            );
          })()}

          {/* 输入源配置页：已接入数量 + 内置各种数据源卡片 */}
          {tab === "overview" && (
            <div className="page-stack">
              <div className="metrics-strip">
                <div className="metric-cell">
                  <div className="metric-num">{summary?.sources_count ?? 0}</div>
                  <div className="metric-label">{tr("已接入输入源")}</div>
                </div>
                <div className="metric-divider" />
                <div className="metric-cell">
                  <div className="metric-num">{summary?.assets_count ?? 0}</div>
                  <div className="metric-label">{tr("聚合后唯一照片")}</div>
                </div>
                <div className="metric-divider" />
                <div className="metric-cell">
                  <div className="metric-num">{formatBytes(summary?.reclaimable_bytes ?? 0)}</div>
                  <div className="metric-label">{tr("可释放重复空间")}</div>
                </div>
              </div>

              {/* 推动配置对齐存储（仅已接入输入源且未配置对齐目标时展示，可随时关闭） */}
              {needsAlignConfig && !alignNudgeDismissed && (
                <div className="align-nudge-card">
                  <div className="align-nudge-body">
                    <div className="align-nudge-icon">
                      <IconDrive />
                    </div>
                    <div className="row-main">
                      <div className="row-title">{tr("下一步：配置本地外接磁盘作为对齐存储")}</div>
                      <div className="align-nudge-sub">
                        {storageVolumes.length > 0
                          ? tr("已检测到 {0} 块外接磁盘（如「{1}」剩余 {2}），开启归档对齐可自动去重、按年月整理，并在写入时压缩截图节省空间。", storageVolumes.length, storageVolumes[0].name, formatBytes(
                              storageVolumes[0].free_bytes
                            ))
                          : tr("插入外接硬盘或选择本地冷备目录作为对齐存储，开启后可自动去重、按年月整理，并在写入时压缩截图节省空间。")}
                      </div>
                    </div>
                  </div>
                  <div className="align-nudge-actions">
                    <button
                      className="apple-btn primary compact-btn"
                      type="button"
                      onClick={() => navigateTab("plan", true)}
                    >
                      {tr("去配置外接盘")}
                    </button>
                    <button
                      className="banner-close"
                      type="button"
                      onClick={() => setAlignNudgeDismissed(true)}
                      title={tr("暂不提醒")}
                    >
                      ✕
                    </button>
                  </div>
                </div>
              )}

              {/* 后台独立运行中的扫描任务（不阻塞界面，可随时停止） */}
              {runningScanJobs.length > 0 && (
                <div className="group-section">
                  <div className="group-header">{tr("后台扫描任务 (")}{runningScanJobs.length}{tr(") · 不阻塞界面，可自由切换页面")}</div>
                  <div className="inset-list">
                    {runningScanJobs.map((job) => (
                      <div className="list-row" key={job.id}>
                        <div className="row-main">
                          <div className="job-title-row">
                            <span className="status-dot scanning" />
                            <span className="row-title">{job.source_name}</span>
                            <span className="pill info">{tr("后台运行中")}</span>
                          </div>
                          <div className="row-sub mono">
                            {tr("已索引")} {job.media_indexed} {tr("项（新增")} {job.new_assets} {tr("· 去重")} {job.duplicate_hits} {tr("· 跳过")}{" "}
                            {job.skipped_unchanged}{tr("）")}
                            {job.bytes_hashed > 0 ? tr(" · 已读取 {0}", formatBytes(job.bytes_hashed)) : ""}
                            {job.current_file ? ` · ${job.current_file}` : ""}
                          </div>
                        </div>
                        <div className="row-meta">
                          <button
                            className="mini-btn danger"
                            onClick={() => void handleCancelJob(job.id)}
                          >
                            {tr("停止")}
                          </button>
                        </div>
                      </div>
                    ))}
                  </div>
                </div>
              )}

              {filteredSources.length > 0 && (
                <div className="group-section">
                  <div className="group-header-row">
                    <span className="group-header">{tr("已接入 (")}{filteredSources.length})</span>
                    <div className="header-actions">
                      <button
                        className={`mini-btn ${autoScanEnabled ? "active-toggle" : ""}`}
                        onClick={toggleAutoScan}
                        title={tr("开启后每 10 分钟自动增量扫描已接入的本地目录")}
                      >
                        {autoScanEnabled ? tr("自动增量扫描：开") : tr("自动增量扫描：关")}
                      </button>
                      <button
                        className="mini-btn"
                        onClick={() => void handleRescanSources("")}
                        disabled={busy || !coreOnline}
                      >
                        {tr("全部重扫")}
                      </button>
                    </div>
                  </div>
                  <div className="inset-list">
                    {filteredSources.map((s) => {
                      const canRescanLocal =
                        s.kind === "local" || s.kind === "yike-import" || s.kind === "google-photos";
                      const isAppleSource = s.kind === "apple-photos";
                      return (
                        <div className="list-row" key={s.id}>
                          <div className="row-main">
                            <div className="row-title">{s.name}</div>
                            <div className="row-sub mono">
                              {s.location}
                              {s.last_scan_at ? tr(" · 更新于 {0}", s.last_scan_at.slice(0, 16).replace("T", " ")) : ""}
                            </div>
                          </div>
                          <div className="row-meta">
                            <span className="pill subtle">{sourceKindLabel(s.kind)}</span>
                            <span className="pill ok">{tr("只读")}</span>
                            {(canRescanLocal || isAppleSource) && (
                              <button
                                className="mini-btn"
                                onClick={() =>
                                  void (isAppleSource
                                    ? scanApplePhotosDirect({ navigateToTimeline: false })
                                    : handleRescanSources(s.id))
                                }
                                disabled={busy || !coreOnline}
                              >
                                {tr("重扫")}
                              </button>
                            )}
                            <button
                              className="mini-btn danger"
                              onClick={() => void handleDeleteSource(s.id, s.name, s.kind)}
                              disabled={busy || !coreOnline}
                              title={tr("仅移除台账索引，不删除磁盘原文件")}
                            >
                              {tr("移除")}
                            </button>
                          </div>
                        </div>
                      );
                    })}
                  </div>
                </div>
              )}

              {/* 自动发现本机与外接盘照片目录 */}
              <div className="group-section">
                <div className="group-header-row">
                  <span className="group-header">
                    {tr("自动发现本机照片源")} {candidates.length > 0 ? `(${candidates.length})` : ""}
                  </span>
                  <div className="header-actions">
                    <button
                      className="mini-btn"
                      onClick={() => void runDiscoverLocal(false)}
                      disabled={discovering || busy || !coreOnline}
                    >
                      {discovering ? tr("探测中...") : tr("重新探测")}
                    </button>
                    {candidates.some(
                      (c) => !c.already_connected && c.kind !== "apple-photos" && selectedCandidates[c.path]
                    ) && (
                      <button
                        className="apple-btn primary compact-btn"
                        onClick={() => void handleScanSelectedCandidates()}
                        disabled={busy || !coreOnline}
                      >
                        {tr("一键接入选中 (")}
                        {
                          candidates.filter(
                            (c) =>
                              !c.already_connected &&
                              c.kind !== "apple-photos" &&
                              selectedCandidates[c.path]
                          ).length
                        }
                        )
                      </button>
                    )}
                  </div>
                </div>

                {candidates.length === 0 ? (
                  <div className="inset-panel discover-empty">
                    <span className="muted">
                      {discovering
                        ? tr("正在只读探测图片目录、桌面、下载及外接硬盘...")
                        : tr("暂未自动探测到待接入目录，你可点击「重新探测」或下方「本地文件夹」用系统选择器挑选任意目录。")}
                    </span>
                  </div>
                ) : (
                  <div className="inset-list">
                    {(showAllCandidates ? candidates : candidates.slice(0, 5)).map((c) => {
                      const isApple = c.kind === "apple-photos";
                      const isRunningThis = runningLocations.has(c.path);
                      const checked = Boolean(selectedCandidates[c.path]);
                      return (
                        <div className="list-row" key={c.path}>
                          <div className="discover-left">
                            {!isApple && !c.already_connected && !isRunningThis ? (
                              <input
                                type="checkbox"
                                className="discover-check"
                                checked={checked}
                                onChange={(e) =>
                                  setSelectedCandidates((prev) => ({
                                    ...prev,
                                    [c.path]: e.target.checked,
                                  }))
                                }
                              />
                            ) : (
                              <span className={`discover-dot ${isRunningThis ? "scanning" : ""}`} />
                            )}
                            <div className="row-main">
                              <div className="row-title">{candidateLabel(c.name)}</div>
                              <div className="row-sub mono">
                                {isApple && isAppleAuthorized
                                  ? tr("已获得系统照片权限，无需重新探测，点右侧直接只读索引系统图库")
                                  : c.note
                                  ? tr(c.note)
                                  : tr("{0} · 约 {1}{2} 项 ({3})", c.path, c.media_count, c.has_more ? "+" : "", formatBytes(
                                      c.total_bytes
                                    ))}
                              </div>
                            </div>
                          </div>
                          <div className="row-meta">
                            <span className={`pill ${isApple && isAppleAuthorized ? "ok" : "subtle"}`}>
                              {isApple && isAppleAuthorized ? tr("已授权") : tr(c.tag)}
                            </span>
                            {isRunningThis ? (
                              <span className="pill info">{tr("后台扫描中…")}</span>
                            ) : c.already_connected ? (
                              <span className="pill ok">{tr("已接入")}</span>
                            ) : (
                              <button
                                className="mini-btn primary-lite"
                                onClick={() => void handleScanSingleCandidate(c)}
                                disabled={(isApple && busy) || !coreOnline}
                              >
                                {isApple && !isAppleAuthorized ? tr("去授权") : isApple && busy ? tr("接入中...") : tr("一键接入")}
                              </button>
                            )}
                          </div>
                        </div>
                      );
                    })}
                    {candidates.length > 5 && (
                      <button
                        className="list-expand-btn"
                        type="button"
                        onClick={() => setShowAllCandidates((v) => !v)}
                      >
                        {showAllCandidates ? tr("收起候选列表") : tr("展开其余 {0} 个候选目录", candidates.length - 5)}
                      </button>
                    )}
                  </div>
                )}
              </div>

              <div className="group-section">
                <div className="group-header">{tr("新增输入源 · 选择内置数据源")}</div>
                <div className="source-card-grid">
                  {BUILTIN_SOURCE_CARDS.map((card) => (
                    <button
                      key={card.id}
                      className="source-card"
                      onClick={() => openSourceConfig(card.id)}
                      disabled={!coreOnline}
                    >
                      <div className="source-card-top">
                        <span
                          className="source-dot-badge"
                          style={{ background: card.accent }}
                        />
                        <span className="pill subtle">{tr(card.tag)}</span>
                      </div>
                      <div className="source-card-title">{tr(card.title)}</div>
                      <div className="source-card-desc">{tr(card.subtitle)}</div>
                      <div className="source-card-cta">
                        <IconPlus />
                        <span>{tr("配置接入")}</span>
                      </div>
                    </button>
                  ))}
                </div>
              </div>
            </div>
          )}

          {/* 重复项目（支持切换主原件、安全移入废纸篓一键清理、撤销恢复与 BYOK AI 审图） */}
          {tab === "dedupe" && (
            <div className="page-stack">
              {((dedupeMode === "exact" && clusters.length > 0) ||
                (dedupeMode === "similar" && similarClusters.length > 0)) && (
                <div className="cleanup-bar">
                  <div className="cleanup-bar-left">
                    <strong>
                      {dedupeMode === "exact"
                        ? tr("{0} 组完全重复", clusters.length)
                        : tr("{0} 组视觉相似", similarClusters.length)}
                    </strong>
                    <span className="muted">
                      {tr("预计可释放")}{" "}
                      {formatBytes(reclaimableBytes)}
                      {" · "}{tr("点任意照片可切换「保留原图」")}
                    </span>
                  </div>
                  <div className="header-actions">
                    <button
                      className="mini-btn"
                      onClick={() => void handleRunBYOKAdvisor()}
                      disabled={aiBusy || runningAIAdviseJobs.length > 0 || ollama.busy || !coreOnline}
                      title={tr("使用「AI 助手」中配置的模式 B 自带模型辅助审图挑原件")}
                    >
                      {runningAIAdviseJobs.length > 0
                        ? tr("AI 后台审图中...")
                        : aiBusy
                        ? tr("AI 审图中...")
                        : tr("AI 参谋审图")}
                    </button>
                    <button
                      className="apple-btn primary compact-btn"
                      onClick={queueAllCurrentModeCleanup}
                      disabled={busy || !selectedGroups.ready || !coreOnline}
                    >
                      {tr("一键清理全部冗余 → 废纸篓")}
                    </button>
                  </div>
                </div>
              )}

              {runningCleanupJobs.length > 0 && (
                <div className="group-section">
                  {runningCleanupJobs.map((job) => {
                    const total = job.total_items ?? 0;
                    const done = job.processed_items ?? 0;
                    const pct = total > 0 ? Math.min(100, Math.round((done / total) * 100)) : 0;
                    return (
                      <div className="align-job-card" key={job.id}>
                        <div className="align-job-top">
                          <div className="job-title-row">
                            <span className="status-dot scanning" />
                            <span className="row-title">
                              {tr("后台清理 ·")} {job.source_name || tr("低占用移入废纸篓")}
                            </span>
                            <span className={`pill ${job.queued ? "warn" : "info"}`}>
                              {job.queued ? tr("排队中") : total > 0 ? `${pct}%` : tr("准备中")}
                            </span>
                          </div>
                          <button
                            className="mini-btn danger"
                            type="button"
                            onClick={() => void handleCancelJob(job.id)}
                          >
                            {tr("停止清理")}
                          </button>
                        </div>
                        <div className="align-progress-track">
                          <div
                            className={`align-progress-fill ${job.queued || total === 0 ? "indeterminate" : ""}`}
                            style={{ width: !job.queued && total > 0 ? `${pct}%` : "38%" }}
                          />
                        </div>
                        <div className="row-sub mono">
                          {tr(
                            "已处理 {0} / {1} · 已移入废纸篓 {2} 份（释放 {3}）",
                            done,
                            total,
                            job.trashed_count ?? 0,
                            formatBytes(job.reclaimed_bytes ?? 0)
                          )}
                        </div>
                        {job.current_file && (
                          <div className="row-sub mono">{tr("当前文件：")}{job.current_file}</div>
                        )}
                      </div>
                    );
                  })}
                </div>
              )}

              {runningAIAdviseJobs.length > 0 && (
                <div className="group-section">
                  {runningAIAdviseJobs.map((job) => {
                    const total = job.total_items ?? 0;
                    const done = job.processed_items ?? 0;
                    const pct = total > 0 ? Math.min(100, Math.round((done / total) * 100)) : 0;
                    return (
                      <div className="align-job-card" key={job.id}>
                        <div className="align-job-top">
                          <div className="job-title-row">
                            <span className="status-dot scanning" />
                            <span className="row-title">
                              {tr("AI 后台审图 ·")} {job.source_name || tr("低占用执行")}
                            </span>
                            <span className={`pill ${job.queued ? "warn" : "info"}`}>
                              {job.queued ? tr("排队等待标签识别完成") : total > 0 ? `${pct}%` : tr("后台审图中")}
                            </span>
                          </div>
                          <button
                            className="mini-btn danger"
                            type="button"
                            onClick={() => void handleCancelJob(job.id)}
                          >
                            {tr("停止审图")}
                          </button>
                        </div>
                        <div className="align-progress-track">
                          <div
                            className={`align-progress-fill ${job.queued || total === 0 ? "indeterminate" : ""}`}
                            style={{ width: !job.queued && total > 0 ? `${pct}%` : "38%" }}
                          />
                        </div>
                        {job.current_file && (
                          <div className="row-sub mono">{job.current_file}</div>
                        )}
                      </div>
                    );
                  })}
                </div>
              )}

              {aiAdvice && (
                <div className="ai-advice-banner">
                  <div className="row-main">
                    <div className="row-title">{tr("AI 审图建议（")}{aiAdvice.model}{tr("）")}</div>
                    <div className="row-sub">{aiAdvice.summary}</div>
                  </div>
                  <button className="mini-btn" onClick={() => setAiAdvice(null)}>
                    {tr("收起")}
                  </button>
                </div>
              )}

              {selectedGroups.error && <LoadError message={selectedGroups.error} retry={selectedGroups.retry} />}
              {!selectedGroups.ready && !selectedGroups.items.length ? (
                selectedGroups.pending && <LoadingGrid />
              ) : dedupeMode === "exact" ? (
                clusters.length === 0 ? (
                  <div className="empty-card">
                    <div className="empty-icon"><IconCopy /></div>
                    <div className="empty-title">{tr("没有发现完全重复的照片")}</div>
                    <p className="empty-desc">{tr("接入多个输入源后，字节完全一致的跨源副本会自动聚合在此并标出主原件。")}</p>
                  </div>
                ) : (
                  <ClusterGrid key="clusters" initialOffset={initialOffset} scroll={scrollMainRef} items={clusters} count={replicaCount}>
                    {(c, start, end) => {
                      const keepId = keepOverrides[c.asset_id] || c.canonical_replica_id;
                      const adv = aiAdvice?.advices?.find((a) => a.cluster_id === c.asset_id);
                      return (
                        <>
                          {start === 0 && <div className="dedupe-card-head">
                            <div className="dedupe-head-left">
                              <span>{c.replica_count} {tr("份完全一致副本")}</span>
                              <span className="muted">{tr("可节省")} {formatBytes(c.reclaimable_bytes)}</span>
                              {adv && <span className="pill info">{tr("AI：")}{adv.reason}</span>}
                            </div>
                            <button
                              className="mini-btn danger"
                              onClick={() => queueExactClusterCleanup(c)}
                              disabled={busy || !selectedGroups.ready}
                            >
                              {tr("清理本组冗余")}
                            </button>
                          </div>}
                          <div className="dedupe-grid">
                            {c.replicas.slice(start, end).map((r) => {
                              const isMaster = r.id === keepId;
                              return (
                                <div
                                  className={`dedupe-item clickable-card ${isMaster ? "master" : ""}`}
                                  key={r.id}
                                  onClick={() =>
                                    setKeepOverrides((prev) => ({ ...prev, [c.asset_id]: r.id }))
                                  }
                                  title={isMaster ? tr("当前将保留此原图") : tr("点击设为保留主原件")}
                                >
                                  <div className="dedupe-thumb">
                                    <MediaThumb
                                      replicaId={r.id}
                                      name={r.original_name}
                                      uri={r.uri}
                                      appleAuthorized={isAppleAuthorized}
                                    />
                                  </div>
                                  <div className="dedupe-info">
                                    <div className="dedupe-top">
                                      <span className={`pill ${isMaster ? "ok" : "subtle"}`}>
                                        {isMaster ? tr("保留主原件") : tr("冗余副本 · 点此改保留")}
                                      </span>
                                      <span className="muted">{formatBytes(r.size_bytes)}</span>
                                    </div>
                                    <div className="row-title">{r.original_name}</div>
                                    <div className="row-sub mono">{r.uri}</div>
                                  </div>
                                </div>
                              );
                            })}
                          </div>
                        </>
                      );
                    }}
                  </ClusterGrid>
                )
              ) : similarClusters.length === 0 ? (
                <div className="empty-card">
                  <div className="empty-icon"><IconCopy /></div>
                  <div className="empty-title">{tr("没有发现视觉相似照片")}</div>
                  <p className="empty-desc">{tr("当高清原图与一刻/微信压缩缩放图同时存在时，系统会用感知哈希自动配对并排展示。")}</p>
                </div>
              ) : (
                <ClusterGrid key="similarClusters" initialOffset={initialOffset} scroll={scrollMainRef} items={similarClusters} count={memberCount}>
                  {(sc, start, end) => {
                    const keepId = keepOverrides[sc.cluster_id] || sc.canonical_replica_id;
                    const adv = aiAdvice?.advices?.find((a) => a.cluster_id === sc.cluster_id);
                    return (
                      <>
                        {start === 0 && <div className="dedupe-card-head">
                          <div className="dedupe-head-left">
                            <span>{sc.members.length} {tr("张视觉相似照片 · 汉明距离 ≤")} {sc.max_distance}</span>
                            <span className="muted">{tr("预计可省")} {formatBytes(sc.reclaimable_bytes)}</span>
                            {adv && <span className="pill info">{tr("AI：")}{adv.reason}</span>}
                          </div>
                          <button
                            className="mini-btn danger"
                            onClick={() => queueSimilarClusterCleanup(sc)}
                            disabled={busy || !selectedGroups.ready}
                          >
                            {tr("清理本组冗余")}
                          </button>
                        </div>}
                        <div className="dedupe-grid">
                          {sc.members.slice(start, end).map((m) => {
                            const isMaster = m.replica.id === keepId;
                            return (
                              <div
                                className={`dedupe-item clickable-card ${isMaster ? "master" : ""}`}
                                key={m.replica.id}
                                onClick={() =>
                                  setKeepOverrides((prev) => ({
                                    ...prev,
                                    [sc.cluster_id]: m.replica.id,
                                  }))
                                }
                                title={isMaster ? tr("当前将保留此原图") : tr("点击设为保留主原件")}
                              >
                                <div className="dedupe-thumb">
                                  <MediaThumb
                                    replicaId={m.replica.id}
                                    name={m.replica.original_name}
                                    uri={m.replica.uri}
                                    appleAuthorized={isAppleAuthorized}
                                  />
                                </div>
                                <div className="dedupe-info">
                                  <div className="dedupe-top">
                                    <span className={`pill ${isMaster ? "ok" : "warn"}`}>
                                      {isMaster ? tr("推荐保留原图") : tr("相似距离 {0}", m.hamming_distance)}
                                    </span>
                                    <span className="muted">
                                      {m.replica.width && m.replica.height
                                        ? `${m.replica.width}×${m.replica.height} · `
                                        : ""}
                                      {formatBytes(m.replica.size_bytes)}
                                    </span>
                                  </div>
                                  <div className="row-title">{m.replica.original_name}</div>
                                  <div className="row-sub mono">{m.replica.uri}</div>
                                </div>
                              </div>
                            );
                          })}
                        </div>
                      </>
                    );
                  }}
                </ClusterGrid>
              )}

              {/* 安全废纸篓撤销恢复区 */}
              {cleanupLogs.length > 0 && (
                <div className="group-section">
                  <div className="group-header">
                    {tr("最近移入废纸篓 (")}{cleanupLogs.length}{tr(") · 随时可一键恢复原处")}
                  </div>
                  <div className="inset-list">
                    {cleanupLogs.slice(0, 12).map((log) => (
                      <div className="list-row" key={log.id}>
                        <div className="row-main">
                          <div className="row-title">
                            {log.original_name} · {formatBytes(log.size_bytes)}
                          </div>
                          <div className="row-sub mono">
                            {tr("原路径：")}{log.original_uri}
                          </div>
                        </div>
                        <div className="row-meta">
                          <span className="pill subtle">{tr("废纸篓")}</span>
                          <button
                            className="mini-btn"
                            onClick={() => void handleRestoreCleanup(log.id, log.original_name)}
                            disabled={busy}
                          >
                            {tr("撤销恢复")}
                          </button>
                        </div>
                      </div>
                    ))}
                  </div>
                </div>
              )}
            </div>
          )}

          {/* 归档同步：对齐存储目标 (v1 外接盘) + 后台存储压缩策略 + 后台对齐进度与计划预览 */}
          {tab === "plan" && (
            <div className="page-stack">
              {/* Section 1 · 对齐存储目标（首个版本：本地外接磁盘） */}
              <div className="group-section">
                <div className="group-header-row">
                  <span className="group-header">{tr("对齐存储目标 · 本地外接磁盘 (v1)")}</span>
                  <div className="header-actions">
                    <div className="segmented compact-seg">
                      <button
                        type="button"
                        className={targetKind === "local" ? "active" : ""}
                        onClick={() => setTargetKind("local")}
                      >
                        {tr("本地外接盘")}
                      </button>
                      <button
                        type="button"
                        className={targetKind === "google-photos" ? "active" : ""}
                        onClick={() => setTargetKind("google-photos")}
                      >
                        Google Photos
                      </button>
                      <button
                        type="button"
                        className={targetKind === "s3-oss" ? "active" : ""}
                        onClick={() => setTargetKind("s3-oss")}
                      >
                        {tr("阿里云 OSS")}
                      </button>
                    </div>
                    {targetKind === "local" && (
                      <button
                        className="mini-btn"
                        type="button"
                        onClick={() => void refreshStorageVolumes(true)}
                        disabled={loadingVolumes || !coreOnline}
                      >
                        {loadingVolumes ? tr("检测中...") : tr("重新检测外接盘")}
                      </button>
                    )}
                  </div>
                </div>

                <div className="inset-panel">
                  {targetKind === "local" ? (
                    <>
                      {storageVolumes.length > 0 ? (
                        <div className="volume-cards">
                          {storageVolumes.map((vol) => {
                            const usedPct =
                              vol.total_bytes > 0
                                ? Math.min(100, Math.round((vol.used_bytes / vol.total_bytes) * 100))
                                : 0;
                            const isSelected =
                              targetLoc === vol.suggested_path ||
                              (Boolean(vol.mount_path) && targetLoc.startsWith(vol.mount_path));
                            return (
                              <button
                                key={vol.mount_path}
                                type="button"
                                className={`volume-card ${isSelected ? "selected" : ""}`}
                                onClick={() => {
                                  setTargetLoc(vol.suggested_path);
                                  setVolumeName(vol.name);
                                }}
                              >
                                <div className="volume-card-top">
                                  <span className="volume-name" title={vol.name}>
                                    {vol.name}
                                  </span>
                                  <span
                                    className={`pill ${
                                      vol.already_configured
                                        ? "ok"
                                        : vol.writable
                                        ? "info"
                                        : "warn"
                                    }`}
                                  >
                                    {vol.already_configured
                                      ? tr("已配置")
                                      : vol.writable
                                      ? tr("已挂载")
                                      : tr("只读")}
                                  </span>
                                </div>
                                <div className="volume-bar" aria-hidden="true">
                                  <div
                                    className="volume-bar-fill"
                                    style={{ width: `${usedPct}%` }}
                                  />
                                </div>
                                <div className="volume-space">
                                  {tr("剩余")} {formatBytes(vol.free_bytes)} {tr("/ 共")} {formatBytes(vol.total_bytes)}
                                </div>
                                <div className="volume-path mono" title={vol.suggested_path}>
                                  {vol.suggested_path}
                                </div>
                              </button>
                            );
                          })}
                        </div>
                      ) : (
                        <div className="volume-empty-hint">
                          {tr("未检测到已挂载的外接磁盘 · 插入 USB / 雷雳移动硬盘后点右上角「重新检测外接盘」，或直接选择下方自定义目录。")}
                        </div>
                      )}

                      <div className="form-row" style={{ marginTop: 12 }}>
                        <input
                          className="apple-input grow"
                          value={targetLoc}
                          onChange={(e) => {
                            setTargetLoc(e.target.value);
                            const matched = storageVolumes.find(
                              (v) => v.mount_path && e.target.value.startsWith(v.mount_path)
                            );
                            setVolumeName(matched?.name ?? "");
                          }}
                          placeholder="/Volumes/1TB/HomeRoll-Archive"
                        />
                        <button
                          className="apple-btn secondary"
                          type="button"
                          onClick={() => {
                            void pickNativeFolders(
                              false,
                              true,
                              tr("选择对齐归档写入的目标文件夹（支持新建文件夹）")
                            ).then((paths) => {
                              if (paths[0]) {
                                setTargetLoc(paths[0]);
                                const matched = storageVolumes.find(
                                  (v) => v.mount_path && paths[0].startsWith(v.mount_path)
                                );
                                setVolumeName(matched?.name ?? "");
                              }
                            });
                          }}
                        >
                          {tr("选择自定义目录…")}
                        </button>
                        <button
                          className="apple-btn primary"
                          type="button"
                          onClick={() => void handleSaveArchiveConfig(true)}
                          disabled={savingArchiveConfig || !coreOnline || !targetLoc.trim()}
                        >
                          {savingArchiveConfig ? tr("保存中...") : tr("保存为对齐目标")}
                        </button>
                      </div>

                      {archiveConfig?.configured && (
                        <div className="align-status-line">
                          <span
                            className={`status-dot ${
                              archiveConfig.volume_online ? "online" : "offline"
                            }`}
                          />
                          <span className="align-status-text">
                            {tr("当前对齐目标：")}<code className="mono">{archiveConfig.target_location}</code>
                            {" · "}
                            {archiveConfig.volume_online
                              ? tr("外接盘在线 · 剩余 {0}", formatBytes(archiveConfig.free_bytes))
                              : tr("外接盘未连接，请插入后同步")}
                            {archiveConfig.last_aligned_at
                              ? tr(" · 上次对齐 {0}", archiveConfig.last_aligned_at.slice(0, 16).replace("T", " "))
                              : ""}
                          </span>
                        </div>
                      )}
                    </>
                  ) : (
                    <div className="form-row">
                      <input
                        className="apple-input grow"
                        value={targetLoc}
                        onChange={(e) => setTargetLoc(e.target.value)}
                        placeholder={
                          targetKind === "google-photos"
                            ? "HomeRoll Family Archive"
                            : "s3://your-bucket/homeroll-archive"
                        }
                      />
                      <button
                        className="apple-btn primary"
                        type="button"
                        onClick={() => void handleSaveArchiveConfig(true)}
                        disabled={savingArchiveConfig || !coreOnline || !targetLoc.trim()}
                      >
                        {savingArchiveConfig ? tr("保存中...") : tr("保存为对齐目标")}
                      </button>
                    </div>
                  )}

                  {(() => {
                    const archivedCount = summary?.archived_assets_count ?? 0;
                    const pendingCount = Math.max(0, (summary?.assets_count ?? 0) - archivedCount);
                    return (
                      <div className="align-status-line archive-index-strip">
                        <span className={`status-dot ${archivedCount > 0 ? "online" : "idle"}`} />
                        <span className="align-status-text">
                          {tr("归档索引台账：已归档")} {archivedCount} {tr("张 · 待归档")} {pendingCount} {tr("张（再次对齐将自动毫秒级跳过已归档项，不重复处理）")}
                        </span>
                      </div>
                    );
                  })()}
                </div>
              </div>

              {/* Section 2 · 后台存储策略（截图压缩与连拍筛选） */}
              <div className="group-section archive-options">
                <div className="group-header">{tr("后台存储策略 · 截图压缩与连拍筛选")}</div>
                <div className="inset-list">
                  <div className="list-row">
                    <div className="row-main">
                      <div className="row-title">{tr("截图归档压缩（后台写入时压缩，不改源文件）")}</div>
                      <div className="row-sub">
                        {archiveConfig && archiveConfig.screenshot_count > 0
                          ? tr("当前已识别 {0} 张截图（共 {1}），开启压缩预计可省 {2}", archiveConfig.screenshot_count, formatBytes(
                              archiveConfig.screenshot_bytes
                            ), formatBytes(
                              archiveConfig.estimated_screenshot_savings
                            ))
                          : tr("后台写入对齐磁盘时自动将大体积 PNG 截图转为紧凑 JPG，原始目录保持只读不变。")}
                      </div>
                    </div>
                    <div className="row-meta">
                      <select
                        className="apple-input compact-select"
                        value={screenshotMode}
                        onChange={(e) =>
                          setScreenshotMode(e.target.value as "compress" | "original" | "skip")
                        }
                      >
                        <option value="compress">{tr("压缩为紧凑 JPG（推荐）")}</option>
                        <option value="original">{tr("原样归档")}</option>
                        <option value="skip">{tr("跳过不归档")}</option>
                      </select>
                    </div>
                  </div>

                  {screenshotMode === "compress" && (
                    <div className="list-row">
                      <div className="row-main">
                        <div className="row-title">{tr("压缩画质与分辨率上限")}</div>
                        <div className="row-sub">
                          {tr("平衡截图文字锐度与外接盘空间占用，仅对归档副本生效。")}
                        </div>
                      </div>
                      <div className="row-meta">
                        <select
                          className="apple-input compact-select"
                          value={screenshotQuality}
                          onChange={(e) => setScreenshotQuality(Number(e.target.value))}
                        >
                          <option value={70}>{tr("70% 极致省空间")}</option>
                          <option value={78}>{tr("78% 清晰平衡（推荐）")}</option>
                          <option value={85}>{tr("85% 高画质")}</option>
                        </select>
                        <select
                          className="apple-input compact-select"
                          value={screenshotMaxEdge}
                          onChange={(e) => setScreenshotMaxEdge(Number(e.target.value))}
                        >
                          <option value={1920}>{tr("1920px（推荐）")}</option>
                          <option value={2560}>2560px 2K</option>
                          <option value={0}>{tr("保持原尺寸")}</option>
                        </select>
                      </div>
                    </div>
                  )}

                  <div className="list-row">
                    <div className="row-main">
                      <div className="row-title">{tr("连拍组图归档策略")}</div>
                      <div className="row-sub">
                        {tr("仅归档每组连拍推荐最佳封面（兼容只读苹果相册与本地目录），避免外接盘堆积重复连拍。")}
                      </div>
                    </div>
                    <div className="row-meta">
                      <button
                        type="button"
                        className={`mini-btn ${burstMode === "best_only" ? "active-toggle" : ""}`}
                        onClick={() =>
                          setBurstMode((m) => (m === "best_only" ? "all" : "best_only"))
                        }
                      >
                        {burstMode === "best_only" ? tr("仅归档最佳张（推荐）") : tr("归档全部连拍")}
                      </button>
                    </div>
                  </div>

                  <div className="list-row">
                    <div className="row-main">
                      <div className="row-title">{tr("对齐后自动保留一份源（其他地方做清理）")}</div>
                      <div className="row-sub">
                        {keepOneSource
                          ? tr("默认开启：对齐到归档盘后，仍原地保留 1 份主原件源，其余地方的本地重复副本在对齐完成后生成可清理清单。")
                          : tr("已关闭：归档盘写入并校验落盘后，其他所有本地源副本都可移入可恢复废纸篓，仅保留归档盘一份。")}
                      </div>
                    </div>
                    <div className="row-meta">
                      <label
                        className={`archive-check-toggle ${keepOneSource ? "checked" : ""} ${!coreOnline || savingArchiveConfig ? "disabled" : ""}`}
                      >
                        <input
                          type="checkbox"
                          checked={keepOneSource}
                          onChange={(e) => void handleToggleKeepOneSource(e.target.checked)}
                          disabled={!coreOnline || savingArchiveConfig}
                        />
                        <span>{keepOneSource ? tr("保留 1 份源") : tr("仅留归档盘")}</span>
                      </label>
                    </div>
                  </div>
                </div>

                <div className="plan-strategy-actions">
                  <span className="muted">{tr("源目录始终只读，先预览再执行后台对齐")}</span>
                  <div className="header-actions">
                    <button
                      className="apple-btn secondary"
                      type="button"
                      onClick={() => void handleSaveArchiveConfig(true)}
                      disabled={savingArchiveConfig || busy || !coreOnline || !targetLoc.trim()}
                    >
                      {tr("保存存储配置")}
                    </button>
                    <button
                      className="apple-btn primary"
                      type="button"
                      onClick={() => void handlePreviewPlan()}
                      disabled={busy || !coreOnline || !targetLoc.trim()}
                    >
                      {busy ? tr("计算中...") : tr("预览对齐计划 (Dry-Run)")}
                    </button>
                  </div>
                </div>
              </div>

              {/* Section 3 · 后台对齐任务进度 & 计划预览明细 */}
              {runningAlignJobs.length > 0 && (
                <div className="group-section">
                  <div className="group-header">{tr("后台对齐进度 · 不阻塞界面，可随时停止")}</div>
                  {runningAlignJobs.map((job) => {
                    const total = job.total_items ?? 0;
                    const done = job.processed_items ?? 0;
                    const pct = total > 0 ? Math.min(100, Math.round((done / total) * 100)) : 0;
                    return (
                      <div className="align-job-card" key={job.id}>
                        <div className="align-job-top">
                          <div className="job-title-row">
                            <span className="status-dot scanning" />
                            <span className="row-title">
                              {tr("后台对齐 ·")} {job.source_name || job.location}
                            </span>
                            <span className="pill info">
                              {total > 0 ? `${pct}%` : tr("准备中")}
                            </span>
                          </div>
                          <button
                            className="mini-btn danger"
                            type="button"
                            onClick={() => void handleCancelJob(job.id)}
                          >
                            {tr("停止对齐")}
                          </button>
                        </div>
                        <div className="align-progress-track">
                          <div
                            className={`align-progress-fill ${total === 0 ? "indeterminate" : ""}`}
                            style={{ width: total > 0 ? `${pct}%` : "38%" }}
                          />
                        </div>
                        <div className="row-sub mono">
                          {tr("已处理")} {done} / {total} {tr("· 写入原片")} {job.copied_count ?? 0} {tr("· 压缩截图")}{" "}
                          {job.compressed_count ?? 0}
                          {job.bytes_saved ? tr("（已省 {0}）", formatBytes(job.bytes_saved)) : ""} {tr("· 跳过已有")}{" "}
                          {job.skipped_existing ?? 0}
                        </div>
                        {job.current_file && (
                          <div className="row-sub mono">{tr("当前文件：")}{job.current_file}</div>
                        )}
                      </div>
                    );
                  })}
                </div>
              )}

              {runningAlignJobs.length === 0 && latestFinishedAlignJob && (
                <div
                  className={
                    latestFinishedAlignJob.status === "completed"
                      ? "result-pill"
                      : "align-warn-pill"
                  }
                >
                  {latestFinishedAlignJob.status === "completed"
                    ? tr("最近后台对齐完成：写入原片 {0} · 压缩截图 {1}{2} · 跳过已有 {3}{4}（共写入 {5}）", latestFinishedAlignJob.copied_count ?? 0, latestFinishedAlignJob.compressed_count ?? 0, latestFinishedAlignJob.bytes_saved
                          ? tr("（已省 {0}）", formatBytes(latestFinishedAlignJob.bytes_saved))
                          : "", latestFinishedAlignJob.skipped_existing ?? 0, latestFinishedAlignJob.skipped_non_local
                          ? tr(" · 只读跳过 {0}", latestFinishedAlignJob.skipped_non_local)
                          : "", formatBytes(latestFinishedAlignJob.bytes_written ?? 0))
                    : latestFinishedAlignJob.status === "cancelled"
                    ? tr("最近后台对齐已停止（已处理 {0} / {1} 项）", latestFinishedAlignJob.processed_items ?? 0, latestFinishedAlignJob.total_items ?? 0)
                    : tr("最近后台对齐失败：{0}", latestFinishedAlignJob.error || tr("请检查外接盘连接状态"))}
                </div>
              )}

              {archiveConfig?.configured && (summary?.archived_assets_count ?? 0) > 0 && (
                <div className="group-section archive-options">
                  <div className="group-header-row">
                    <span className="group-header">{tr("对齐后源清理 · 可逆废纸篓")}</span>
                    <button
                      className="mini-btn"
                      type="button"
                      onClick={() => void loadPostAlignCleanupPreview({ openModalIfFound: false, silent: false })}
                      disabled={postAlignPreviewBusy || !coreOnline}
                    >
                      {postAlignPreviewBusy
                        ? tr("计算中...")
                        : postAlignCleanup
                        ? tr("刷新预览")
                        : tr("预览可清理源 (Dry-Run)")}
                    </button>
                  </div>
                  <div className="inset-list">
                    <div className="list-row post-align-cleanup-row">
                      <div className="row-main">
                        <div className="row-title">
                          {postAlignCleanup
                            ? postAlignCleanup.trashable_count > 0
                              ? tr(
                                  "可清理 {0} 份本地副本 · 预计释放 {1}",
                                  postAlignCleanup.trashable_count,
                                  formatBytes(postAlignCleanup.reclaimable_bytes)
                                )
                              : (postAlignCleanup.skipped_offline_count ?? 0) > 0
                              ? tr("归档盘未在线 · 已安全跳过 {0} 份", postAlignCleanup.skipped_offline_count ?? 0)
                              : tr("当前无多余本地源")
                            : postAlignPreviewBusy
                            ? tr("正在计算对齐后可清理源...")
                            : tr("点击右上角生成对齐后源清理预览")}
                        </div>
                        <div className="post-align-cleanup-meta">
                          <span className={`pill ${keepOneSource ? "info" : "warn"}`}>
                            {keepOneSource ? tr("策略：归档盘 + 1 份源") : tr("策略：仅留归档盘")}
                          </span>
                          {postAlignCleanup && keepOneSource && (postAlignCleanup.kept_source_count ?? 0) > 0 && (
                            <span className="pill ok">
                              {tr("自动保护 {0} 份源原件", postAlignCleanup.kept_source_count ?? 0)}
                            </span>
                          )}
                          {postAlignCleanup && postAlignCleanup.skipped_remote_count > 0 && (
                            <span className="pill subtle">
                              {tr("只读跳过 {0} 份", postAlignCleanup.skipped_remote_count)}
                            </span>
                          )}
                          {postAlignCleanup && (postAlignCleanup.skipped_offline_count ?? 0) > 0 && (
                            <span className="pill warn">
                              {tr("未校验落盘跳过 {0} 份", postAlignCleanup.skipped_offline_count ?? 0)}
                            </span>
                          )}
                        </div>
                      </div>
                      <div className="row-meta">
                        {postAlignCleanup && postAlignCleanup.trashable_count > 0 ? (
                          <button
                            className="apple-btn danger compact-btn"
                            type="button"
                            onClick={() => queuePostAlignCleanup(postAlignCleanup)}
                            disabled={busy || runningCleanupJobs.length > 0 || !coreOnline}
                          >
                            {tr("查看清单并清理 → 废纸篓")}
                          </button>
                        ) : postAlignCleanup ? (
                          <span
                            className={`pill ${(postAlignCleanup.skipped_offline_count ?? 0) > 0 ? "warn" : "ok"}`}
                          >
                            {(postAlignCleanup.skipped_offline_count ?? 0) > 0
                              ? tr("归档盘未在线 · 已安全跳过 {0} 份", postAlignCleanup.skipped_offline_count ?? 0)
                              : tr("当前无多余本地源")}
                          </span>
                        ) : (
                          <button
                            className="apple-btn secondary compact-btn"
                            type="button"
                            onClick={() => void loadPostAlignCleanupPreview({ openModalIfFound: true })}
                            disabled={postAlignPreviewBusy || !coreOnline}
                          >
                            {tr("预览可清理源 (Dry-Run)")}
                          </button>
                        )}
                      </div>
                    </div>
                  </div>
                </div>
              )}

              {runningCleanupJobs.length > 0 && (
                <div className="group-section">
                  {runningCleanupJobs.map((job) => {
                    const total = job.total_items ?? 0;
                    const done = job.processed_items ?? 0;
                    const pct = total > 0 ? Math.min(100, Math.round((done / total) * 100)) : 0;
                    return (
                      <div className="align-job-card" key={job.id}>
                        <div className="align-job-top">
                          <div className="job-title-row">
                            <span className="status-dot scanning" />
                            <span className="row-title">
                              {tr("后台清理 ·")} {job.source_name || tr("低占用移入废纸篓")}
                            </span>
                            <span className={`pill ${job.queued ? "warn" : "info"}`}>
                              {job.queued ? tr("排队中") : total > 0 ? `${pct}%` : tr("准备中")}
                            </span>
                          </div>
                          <button
                            className="mini-btn danger"
                            type="button"
                            onClick={() => void handleCancelJob(job.id)}
                          >
                            {tr("停止清理")}
                          </button>
                        </div>
                        <div className="align-progress-track">
                          <div
                            className={`align-progress-fill ${job.queued || total === 0 ? "indeterminate" : ""}`}
                            style={{ width: !job.queued && total > 0 ? `${pct}%` : "38%" }}
                          />
                        </div>
                        <div className="row-sub mono">
                          {tr(
                            "已处理 {0} / {1} · 已移入废纸篓 {2} 份（释放 {3}）",
                            done,
                            total,
                            job.trashed_count ?? 0,
                            formatBytes(job.reclaimed_bytes ?? 0)
                          )}
                        </div>
                        {job.current_file && (
                          <div className="row-sub mono">{tr("当前文件：")}{job.current_file}</div>
                        )}
                      </div>
                    );
                  })}
                </div>
              )}

              {plan && (() => {
                const compressCount = plan.compress_count ?? plan.quarantine_count;
                const alreadyArchivedCount = plan.already_archived_count ?? 0;
                const skippedTotal =
                  alreadyArchivedCount +
                  (plan.skip_count ?? 0) +
                  (plan.burst_skipped_count ?? 0);
                const writeBytes = plan.estimated_write_bytes ?? plan.total_copy_bytes;
                const hasFreeInfo = targetKind === "local" && effectiveFreeBytes > 0;
                const enoughSpace = !hasFreeInfo || writeBytes <= effectiveFreeBytes;
                return (
                  <>
                    <div className="metrics-strip four-col">
                      <div className="metric-cell">
                        <div className="metric-num">{plan.copy_count}</div>
                        <div className="metric-label">{tr("归档原片")}</div>
                      </div>
                      <div className="metric-divider" />
                      <div className="metric-cell">
                        <div className="metric-num">{compressCount}</div>
                        <div className="metric-label">{tr("压缩截图")}</div>
                        {(plan.estimated_saved_bytes ?? 0) > 0 && (
                          <div className="metric-sub ok">
                            {tr("预计省")} {formatBytes(plan.estimated_saved_bytes ?? 0)}
                          </div>
                        )}
                      </div>
                      <div className="metric-divider" />
                      <div className="metric-cell">
                        <div className="metric-num">{skippedTotal}</div>
                        <div className="metric-label">{tr("跳过冗余与已归档")}</div>
                        {alreadyArchivedCount > 0 && (
                          <div className="metric-sub ok">
                            {tr("含已归档跳过")} {alreadyArchivedCount}
                          </div>
                        )}
                      </div>
                      <div className="metric-divider" />
                      <div className="metric-cell">
                        <div className="metric-num">{formatBytes(writeBytes)}</div>
                        <div className="metric-label">{tr("预计写入")}</div>
                        {hasFreeInfo && (
                          <div className={`metric-sub ${enoughSpace ? "ok" : "warn"}`}>
                            {enoughSpace
                              ? tr("空间充足（余 {0}）", formatBytes(effectiveFreeBytes))
                              : tr("空间不足（余 {0}）", formatBytes(effectiveFreeBytes))}
                          </div>
                        )}
                      </div>
                    </div>

                    <div className="group-section">
                      <div className="group-header-row">
                        <span className="group-header">{tr("计划预览明细 ·")} {plan.id}</span>
                        {(plan.target_kind === "local" || plan.target_kind === "google-photos") && (
                          <button
                            className="apple-btn success"
                            type="button"
                            onClick={() => void handleStartApplyPlanJob()}
                            disabled={busy || runningAlignJobs.length > 0 || !coreOnline}
                          >
                            {runningAlignJobs.length > 0
                              ? tr("后台对齐执行中...")
                              : tr("开始后台对齐归档（源目录只读）")}
                          </button>
                        )}
                      </div>

                      {applyRes && (
                        <div className="result-pill">
                          {tr("已安全写入")} {applyRes.copied_count} {tr("项、压缩")}{" "}
                          {applyRes.compressed_count ?? applyRes.quarantined_count} {tr("项、幂等跳过")}{" "}
                          {applyRes.skipped_existing} {tr("项")}
                          {(applyRes.skipped_archived ?? 0) > 0
                            ? tr("、已归档跳过 {0} 项", applyRes.skipped_archived)
                            : ""}
                          {tr("（共")} {formatBytes(applyRes.bytes_written)}{tr("）")}
                        </div>
                      )}

                      <div className="inset-list">
                        {plan.items.slice(0, 60).map((it, i) => {
                          const badge = planItemActionMeta(it.action);
                          return (
                            <div className="list-row" key={`${it.replica_id}-${i}`}>
                              <div className="row-main">
                                <div className="row-title mono">
                                  {it.target_rel_path || it.reason || badge.label}
                                </div>
                                <div className="row-sub mono">{it.source_uri}</div>
                              </div>
                              <div className="row-meta">
                                {it.action === "archive_compress" &&
                                  it.estimated_bytes &&
                                  it.estimated_bytes < it.size_bytes && (
                                    <span className="muted mono">
                                      {formatBytes(it.size_bytes)} → ~{formatBytes(it.estimated_bytes)}
                                    </span>
                                  )}
                                <span className={`pill ${badge.tone}`}>{badge.label}</span>
                              </div>
                            </div>
                          );
                        })}
                      </div>
                    </div>
                  </>
                );
              })()}
            </div>
          )}

          {/* 家庭空间 */}
          {tab === "family" && (
            <div className="page-stack">
              <div className="group-section">
                <div className="group-header">{tr("家庭成员")}</div>
                <div className="inset-list">
                  {(summary?.members ?? []).map((m) => (
                    <div className="list-row" key={m.id}>
                      <div className="member-row-left">
                        <div className="avatar">{m.name.slice(0, 1)}</div>
                        <div className="row-main">
                          <div className="row-title">{m.name}</div>
                          <div className="row-sub">
                            {m.role === "owner" ? tr("家庭管理员") : m.role === "viewer" ? tr("只读查看") : tr("家庭成员")}
                          </div>
                        </div>
                      </div>
                      <span className="pill subtle">{m.role}</span>
                    </div>
                  ))}
                </div>
                <form className="inset-panel form-row" style={{ marginTop: 10 }} onSubmit={handleAddMember}>
                  <input
                    className="apple-input grow"
                    value={newMemberName}
                    onChange={(e) => setNewMemberName(e.target.value)}
                    placeholder={tr("添加家人姓名（如：妈妈 / 爷爷）")}
                  />
                  <select
                    className="apple-input"
                    value={newMemberRole}
                    onChange={(e) => setNewMemberRole(e.target.value)}
                  >
                    <option value="member">{tr("家庭成员")}</option>
                    <option value="owner">{tr("管理员")}</option>
                    <option value="viewer">{tr("只读查看")}</option>
                  </select>
                  <button className="apple-btn secondary" type="submit" disabled={busy || !coreOnline}>
                    {tr("添加")}
                  </button>
                </form>
              </div>

              <div className="group-section">
                <div className="group-header">{tr("云端同步后端（将阿里云 OSS / 腾讯云 COS / R2 / S3 设为多端同步中枢）")}</div>
                <div className="inset-panel">
                  <p className="panel-hint">
                    {tr("将本机整理好的台账推送到你的云端桶，家人手机或其他 Mac / Windows 接入同一个桶即可自动合并查看，无需自建服务器。")}
                  </p>
                  <div className="form-row" style={{ marginBottom: 8 }}>
                    <input
                      className="apple-input grow"
                      value={cloudEndpoint}
                      onChange={(e) => setCloudEndpoint(e.target.value)}
                      placeholder="https://oss-cn-hangzhou.aliyuncs.com"
                    />
                    <input
                      className="apple-input"
                      value={cloudRegion}
                      onChange={(e) => setCloudRegion(e.target.value)}
                      placeholder="Region"
                    />
                    <input
                      className="apple-input"
                      value={cloudBucket}
                      onChange={(e) => setCloudBucket(e.target.value)}
                      placeholder={tr("Bucket 名称")}
                    />
                  </div>
                  <div className="form-row" style={{ marginBottom: 10 }}>
                    <input
                      className="apple-input"
                      value={cloudDevice}
                      onChange={(e) => setCloudDevice(e.target.value)}
                      placeholder={tr("本机设备名（如 dad-mac）")}
                    />
                    <input
                      className="apple-input"
                      value={cloudPrefix}
                      onChange={(e) => setCloudPrefix(e.target.value)}
                      placeholder={tr("目录前缀（如 family）")}
                    />
                    <input
                      className="apple-input"
                      value={cloudAK}
                      onChange={(e) => setCloudAK(e.target.value)}
                      placeholder="AccessKey ID"
                    />
                    <input
                      className="apple-input"
                      type="password"
                      value={cloudSK}
                      onChange={(e) => setCloudSK(e.target.value)}
                      placeholder="SecretAccessKey"
                    />
                  </div>
                  <div className="form-row">
                    <button
                      className="apple-btn secondary"
                      type="button"
                      onClick={() => void handleCloudSync("push")}
                      disabled={busy || !coreOnline}
                    >
                      {tr("推送本机到云端")}
                    </button>
                    <button
                      className="apple-btn secondary"
                      type="button"
                      onClick={() => void handleCloudSync("pull")}
                      disabled={busy || !coreOnline}
                    >
                      {tr("从云端拉取合并")}
                    </button>
                    <button
                      className="apple-btn primary"
                      type="button"
                      onClick={() => void handleCloudSync("both")}
                      disabled={busy || !coreOnline}
                    >
                      {tr("双向云端同步")}
                    </button>
                  </div>
                </div>
              </div>

              <div className="group-section">
                <div className="group-header">{tr("离线快照文件同步（适合 U 盘 / 共享盘手动交换）")}</div>
                <div className="inset-panel">
                  <p className="panel-hint">
                    {tr("将本机台账导出为轻量化 JSON 快照放到共享网盘或 OSS，另一台电脑导入后会自动按哈希跨设备去重合并。")}
                  </p>
                  <div className="form-row">
                    <input
                      className="apple-input grow"
                      value={snapshotPath}
                      onChange={(e) => setSnapshotPath(e.target.value)}
                      placeholder="/Volumes/1TB/family-snapshot.json"
                    />
                    <button
                      className="apple-btn secondary"
                      type="button"
                      onClick={() => void handleSnapshot("export")}
                      disabled={busy || !coreOnline}
                    >
                      {tr("导出快照")}
                    </button>
                    <button
                      className="apple-btn primary"
                      type="button"
                      onClick={() => void handleSnapshot("import")}
                      disabled={busy || !coreOnline}
                    >
                      {tr("合并快照")}
                    </button>
                  </div>
                </div>
              </div>
            </div>
          )}

          {/* AI 助手：状态概览 + 审图结果 + 模式 A (本机 AI Harness 插件中心) + 模式 B (内置 BYOK) */}
          {tab === "ai" && (
            <div className="page-stack">
              <DiscoveryPanel task={indexBuild} online={coreOnline} />

              <div className="metrics-strip">
                <button
                  type="button"
                  className="metric-cell clickable"
                  onClick={() => {
                    mcpSectionRef.current?.scrollIntoView({ behavior: "smooth", block: "start" });
                  }}
                  title={tr("原生 MCP 工具")}
                >
                  <div className="metric-num">{harnessReport?.mcp_tool_count || 34}</div>
                  <div className="metric-label">{tr("原生 MCP 工具")}</div>
                </button>
                {detectedHarnesses.length > 0 && (
                  <>
                    <div className="metric-divider" />
                    <button
                      type="button"
                      className="metric-cell clickable"
                      onClick={() => void handleVerifyHarnesses("all")}
                      disabled={harnessBusyId !== null || !coreOnline}
                      title={tr("点击立即实时检测本机 AI Harness 接入与运行状态")}
                    >
                      <div className="metric-num">
                        {harnessReport?.healthy_count ?? 0} / {detectedHarnesses.length}
                      </div>
                      <div className="metric-label">{tr("本机已接入 Harness")}</div>
                    </button>
                  </>
                )}
                <div className="metric-divider" />
                <button
                  type="button"
                  className="metric-cell clickable"
                  onClick={() => navigateTab("dedupe", true)}
                  title={tr("前往重复项目查看与清理")}
                >
                  <div className="metric-num">{totalDupCount}</div>
                  <div className="metric-label">{tr("待审重复与相似")}</div>
                </button>
              </div>

              <PhotoReviewPanel state={photoReview} online={coreOnline} configure={openAIModels}
                model={selectedProviderId === "ollama" && ollama.ready && ollama.sendThumbnails
                  ? ollama.id : ""} />

              {runningAIAdviseJobs.length > 0 && (
                <div className="group-section">
                  {runningAIAdviseJobs.map((job) => {
                    const total = job.total_items ?? 0;
                    const done = job.processed_items ?? 0;
                    const pct = total > 0 ? Math.min(100, Math.round((done / total) * 100)) : 0;
                    return (
                      <div className="align-job-card" key={job.id}>
                        <div className="align-job-top">
                          <div className="job-title-row">
                            <span className="status-dot scanning" />
                            <span className="row-title">
                              {tr("AI 后台审图 ·")} {job.source_name || tr("低占用执行")}
                            </span>
                            <span className={`pill ${job.queued ? "warn" : "info"}`}>
                              {job.queued ? tr("排队等待标签识别完成") : total > 0 ? `${pct}%` : tr("后台审图中")}
                            </span>
                          </div>
                          <button
                            className="mini-btn danger"
                            type="button"
                            onClick={() => void handleCancelJob(job.id)}
                          >
                            {tr("停止审图")}
                          </button>
                        </div>
                        <div className="align-progress-track">
                          <div
                            className={`align-progress-fill ${job.queued || total === 0 ? "indeterminate" : ""}`}
                            style={{ width: !job.queued && total > 0 ? `${pct}%` : "38%" }}
                          />
                        </div>
                        {job.current_file && (
                          <div className="row-sub mono">{job.current_file}</div>
                        )}
                      </div>
                    );
                  })}
                </div>
              )}

              {aiAdvice && (
                <div className="ai-advice-banner">
                  <div className="row-main">
                    <div className="row-title">{tr("AI 审图建议（")}{aiAdvice.model}{tr("）")}</div>
                    <div className="row-sub">{aiAdvice.summary}</div>
                  </div>
                  <div className="row-meta">
                    {aiAdviceScope === "bursts" ? (
                      <button
                        className="mini-btn primary-lite"
                        type="button"
                        onClick={() => {
                          setTimelineFilter("bursts");
                          navigateTab("timeline", true);
                        }}
                      >
                        {tr("前往照片连拍查看精选")}
                      </button>
                    ) : (
                      <button
                        className="mini-btn primary-lite"
                        type="button"
                        onClick={() => navigateTab("dedupe", true)}
                      >
                        {tr("前往重复项目查看与清理")}
                      </button>
                    )}
                    <button className="mini-btn" type="button" onClick={() => setAiAdvice(null)}>
                      {tr("收起")}
                    </button>
                  </div>
                </div>
              )}

              {/* 模式 A：本机 AI Harness 插件中心 */}
              <div className="group-section harness-section" ref={mcpSectionRef}>
                <div className="group-header-row">
                  <div className="group-header-left">
                    <span className="group-header">
                      {detectedHarnesses.length > 0 ? tr("模式 A · 本机 AI Harness 插件中心") : tr("原生 MCP 工具")}
                    </span>
                    <span className={`pill ${harnessReport?.bridge_live ? "ok" : "warn"}`}>
                      {harnessReport?.bridge_live ? tr("MCP 桥接在线") : tr("桥接未连接")}
                    </span>
                  </div>
                  <div className="header-actions">
                    <button
                      className="mini-btn"
                      type="button"
                      onClick={() => void handleVerifyHarnesses("all")}
                      disabled={harnessBusyId !== null || !coreOnline}
                    >
                      {harnessBusyId === "verify" ? tr("检测中...") : tr("检测运行状态")}
                    </button>
                    {pendingInstallCount > 0 && (
                      <button
                        className="mini-btn primary-lite"
                        type="button"
                        onClick={() => void handleInstallHarness("all")}
                        disabled={harnessBusyId !== null || !coreOnline}
                      >
                        {harnessBusyId === "all"
                          ? tr("安装中...")
                          : tr("一键安装全部 ({0})", pendingInstallCount)}
                      </button>
                    )}
                  </div>
                </div>

                {detectedHarnesses.length > 0 && (
                  <div className="inset-list">
                    {detectedHarnesses.map((h) => {
                      const meta = harnessHealthMeta(h.health_status);
                      const needsInstall = !h.plugin_installed || h.health_status === "error";
                      const rowTooltip = h.config_path
                        ? `${statusText(h.health_detail)} · ${h.config_path}`
                        : statusText(h.health_detail);
                      const isRowBusy = harnessBusyId === h.id;
                      const isLaunchBusy = harnessBusyId === `launch:${h.id}`;

                      return (
                        <div className="list-row harness-row" key={h.id}>
                          <div className="row-main">
                            <div className="harness-title-row">
                              <span className="harness-name">{h.name}</span>
                              <span className="harness-kind-badge">
                                {(h.kind || "cli").toUpperCase()}
                              </span>
                              <span className={`pill ${meta.tone}`}>{meta.label}</span>
                            </div>
                            <div className="row-sub" title={rowTooltip}>
                              {statusText(h.health_detail) || h.config_path || tr("已检测到本机安装")}
                            </div>
                          </div>
                          <div className="row-meta">
                            {needsInstall ? (
                              <button
                                className="mini-btn primary-lite"
                                type="button"
                                onClick={() => void handleInstallHarness(h.id, h.name)}
                                disabled={!h.can_install || harnessBusyId !== null || !coreOnline}
                              >
                                {isRowBusy ? tr("安装中...") : tr("一键安装")}
                              </button>
                            ) : (
                              <>
                                <button
                                  className="mini-btn"
                                  type="button"
                                  onClick={() => void handleVerifyHarnesses(h.id)}
                                  disabled={harnessBusyId !== null || !coreOnline}
                                >
                                  {isRowBusy ? tr("体检中...") : tr("体检")}
                                </button>
                                <button
                                  className="mini-btn"
                                  type="button"
                                  onClick={() => void handleInstallHarness(h.id, h.name)}
                                  disabled={!h.can_install || harnessBusyId !== null || !coreOnline}
                                  title={tr("重新同步 HomeRoll MCP 配置与 Skill")}
                                >
                                  {tr("更新")}
                                </button>
                              </>
                            )}
                            {h.can_launch_terminal && (
                              <button
                                className="mini-btn terminal-btn"
                                type="button"
                                onClick={() => void handleLaunchHarnessTerminal(h.id, h.name)}
                                disabled={harnessBusyId !== null || !coreOnline}
                                title={
                                  h.launch_command
                                    ? tr("启动命令：{0}", h.launch_command)
                                    : tr("在 macOS 终端打开 {0}", h.name)
                                }
                              >
                                <IconTerminal />
                                <span>{isLaunchBusy ? tr("启动中...") : tr("终端打开")}</span>
                              </button>
                            )}
                          </div>
                        </div>
                      );
                    })}
                  </div>
                )}

                {/* 模式 A 底部快捷工具条 */}
                <div className="harness-utility-bar">
                  <div className="harness-utility-actions">
                    <button
                      className="mini-btn terminal-btn"
                      type="button"
                      onClick={() => void handleLaunchHarnessTerminal("shell")}
                      disabled={harnessBusyId !== null || !coreOnline}
                      title={tr("在 macOS 终端中打开带 HomeRoll 环境的工作目录")}
                    >
                      <IconTerminal />
                      <span>{harnessBusyId === "launch:shell" ? tr("打开中...") : tr("打开系统终端")}</span>
                    </button>
                    <button
                      className="mini-btn"
                      type="button"
                      onClick={() => copyTextToClipboard(aiOrganizePrompt, tr("AI 整理提示词"))}
                    >
                      {tr("复制 AI 整理提示词")}
                    </button>
                    <button
                      className={`mini-btn ${showManualMcpCode ? "active-toggle" : ""}`}
                      type="button"
                      onClick={() => setShowManualMcpCode((v) => !v)}
                    >
                      {showManualMcpCode ? tr("收起手动配置") : tr("手动配置代码")}
                    </button>
                  </div>
                </div>

                {/* 可折叠手动配置代码面板 */}
                {showManualMcpCode && (
                  <div className="inset-panel harness-manual-panel">
                    <div className="harness-manual-header">
                      <span className="panel-hint" style={{ margin: 0 }}>
                        {tr("支持手动写入配置文件，已暴露")} {harnessReport?.mcp_tool_count || 34} {tr("个原生 MCP 工具")}
                      </span>
                      <div className="header-actions">
                        <button
                          className={`mini-btn ${mcpFormat === "toml" ? "active-toggle" : ""}`}
                          type="button"
                          onClick={() => setMcpFormat("toml")}
                        >
                          TOML
                        </button>
                        <button
                          className={`mini-btn ${mcpFormat === "json" ? "active-toggle" : ""}`}
                          type="button"
                          onClick={() => setMcpFormat("json")}
                        >
                          JSON
                        </button>
                        <button
                          className="mini-btn primary-lite"
                          type="button"
                          onClick={() =>
                            copyTextToClipboard(
                              mcpFormat === "toml" ? `${mcpTomlSnippet}\n` : mcpJsonSnippet,
                              mcpFormat === "toml" ? tr("MCP TOML 配置") : tr("MCP JSON 配置")
                            )
                          }
                        >
                          {tr("复制代码")}
                        </button>
                      </div>
                    </div>
                    <pre className="code-snippet">
                      {mcpFormat === "toml" ? mcpTomlSnippet : mcpJsonSnippet}
                    </pre>
                  </div>
                )}
              </div>

              {/* 模式 B：一键配置 AI 模型供应商 (BYOK) */}
              <div className="group-section" ref={providerSectionRef}>
                <div className="group-header-row">
                  <div className="group-header-left">
                    <span className="group-header">{tr("模式 B · 一键配置 AI 模型供应商 (BYOK)")}</span>
                    {selectedProviderId === "ollama" ? (
                      <span className={`pill provider-status-pill ${ollama.ready ? "ok" : "subtle"}`}>
                        {ollama.ready ? tr("已验证 · {0}", ollama.id) : tr("本机推理")}
                      </span>
                    ) : savedAIConfig?.provider_id === selectedProviderId && savedAIConfig.verified_at ? (
                      <span
                        className="pill ok provider-status-pill"
                        title={tr("已验证连通：{0}", savedAIConfig.model)}
                      >
                        {tr("已连通 ·")} {savedAIConfig.model}
                      </span>
                    ) : savedAIConfig?.provider_id === selectedProviderId && savedAIConfig.configured ? (
                      <span className="pill info provider-status-pill">{tr("已配置")}</span>
                    ) : (
                      <span className="pill subtle provider-status-pill">{tr("未配置")}</span>
                    )}
                  </div>
                </div>

                {/* Step 1 · 选择模型供应商（一键填入端点与推荐视觉模型） */}
                <div className="provider-grid" role="radiogroup" aria-label={tr("AI 模型供应商")}>
                  {aiProviders.map((p) => {
                    const isSelected = p.id === activeAIProvider.id;
                    const localStatus = isSelected && p.id === "ollama" ? ollama.status : null;
                    const isOllamaRunning = p.id === "ollama" && (localStatus?.online ?? p.local_detected);
                    const localCount = localStatus?.models.filter(m => m.installed).length ?? p.local_models?.length ?? 0;
                    const badgeText = isOllamaRunning
                      ? tr("本机服务已启动 · {0} 个模型", localCount)
                      : tr(p.badge);
                    return (
                      <button
                        key={p.id}
                        type="button"
                        role="radio"
                        aria-checked={isSelected}
                        disabled={ollama.busy || aiBusy || fetchingModels}
                        className={`provider-card ${isSelected ? "selected" : ""}`}
                        onClick={() => handleSelectAIProvider(p)}
                        title={`${tr(p.name)} · ${badgeText}${p.default_model ? tr(" · 推荐 {0}", p.default_model) : ""}`}
                      >
                        <div className="provider-card-top">
                          <span className="provider-card-name">{tr(p.name)}</span>
                          {isSelected && <span className="provider-selected-dot" aria-hidden="true" />}
                        </div>
                        <span
                          className={`provider-card-badge ${isOllamaRunning ? "ok" : ""}`}
                        >
                          {badgeText}
                        </span>
                      </button>
                    );
                  })}
                </div>

                {selectedProviderId === "ollama" ? (
                  <OllamaPanel
                    state={ollama}
                    advising={aiBusy || runningAIAdviseJobs.length > 0}
                    openDownload={() => void handleOpenAIProviderConsole(activeAIProvider)}
                    advise={scope => void handleRunBYOKAdvisor(scope)}
                  />
                ) : (
                <div className="inset-panel provider-config-panel">
                  <div className="provider-key-guide">
                    <div className="provider-key-guide-hint">
                      {tr(activeAIProvider.key_hint || "") ||
                        tr("填写 OpenAI 兼容端点与模型名称即可直接审图（严格只读参谋，最终清理仍需你点确认）。")}
                    </div>
                    {activeAIProvider.console_url && (
                      <button
                        type="button"
                        className="apple-btn secondary compact-btn provider-console-btn"
                        onClick={() => void handleOpenAIProviderConsole(activeAIProvider)}
                        disabled={!coreOnline}
                        title={activeAIProvider.console_url}
                      >
                        <span>{tr("前往")} {tr(activeAIProvider.name)} {tr("获取 Key")}</span>
                        <IconExternalLink />
                      </button>
                    )}
                  </div>

                  {(activeAIProvider.requires_key || selectedProviderId === "custom") && (
                    <div className="provider-key-row">
                      <input
                        ref={aiKeyInputRef}
                        className="apple-input provider-flex-input"
                        type={showApiKey ? "text" : "password"}
                        value={globalSettings.aiApiKey}
                        onChange={(e) => updateGlobalSettings({ aiApiKey: e.target.value })}
                        placeholder={
                          savedAIConfig?.has_api_key &&
                          savedAIConfig.provider_id === selectedProviderId &&
                          !globalSettings.aiApiKey &&
                          savedAIConfig.api_key_masked
                            ? tr("已保存 {0}（留空沿用或粘贴替换）", savedAIConfig.api_key_masked)
                            : tr(activeAIProvider.key_placeholder || "") || tr("粘贴 API Key")
                        }
                        autoComplete="off"
                        spellCheck={false}
                      />
                      <button
                        type="button"
                        className="mini-btn"
                        onClick={() => setShowApiKey((v) => !v)}
                      >
                        {showApiKey ? tr("隐藏") : tr("显示")}
                      </button>
                      <button
                        type="button"
                        className="mini-btn primary-lite"
                        onClick={() => void handlePasteAndTestAI()}
                        disabled={aiBusy || !coreOnline}
                        title={tr("读取剪贴板中的 API Key 并立即测试连接与本地保存")}
                      >
                        {aiBusy ? tr("测试中...") : tr("粘贴并一键测试保存")}
                      </button>
                    </div>
                  )}

                  <div className="provider-model-row">
                    {selectedProviderId !== "custom" && aiModelOptions.length > 0 ? (
                      <select
                        className="apple-input compact-select provider-model-select"
                        aria-label={tr("选择 AI 模型")}
                        value={useCustomModelInput ? "__custom__" : globalSettings.aiModel}
                        onChange={(e) => {
                          const val = e.target.value;
                          if (val === "__custom__") {
                            setUseCustomModelInput(true);
                            return;
                          }
                          setUseCustomModelInput(false);
                          const matched = activeAIProvider.models.find((m) => m.id === val);
                          updateGlobalSettings({
                            aiModel: val,
                            ...(matched ? { aiSendThumbnails: matched.vision } : {}),
                          });
                        }}
                      >
                        {aiModelOptions.map((m) => (
                          <option key={m.id} value={m.id}>
                            {tr(m.label)}
                            {m.vision === true ? tr(" · 视觉") : m.vision === false ? tr(" · 元数据") : ""}
                          </option>
                        ))}
                        <option value="__custom__">{tr("手动输入其他模型名…")}</option>
                      </select>
                    ) : (
                      <input
                        className="apple-input provider-flex-input"
                        value={globalSettings.aiModel}
                        onChange={(e) => updateGlobalSettings({ aiModel: e.target.value })}
                        placeholder={tr("模型名（如 qwen-vl-max-latest / gpt-4.1-mini）")}
                      />
                    )}
                    <button
                      type="button"
                      className="mini-btn"
                      onClick={() => void handleFetchAIModels()}
                      disabled={fetchingModels || !coreOnline}
                      title={tr("实时请求当前端点的 /models 接口拉取可用模型")}
                    >
                      {fetchingModels ? tr("拉取中...") : tr("拉取可用模型")}
                    </button>
                    <button
                      className={`mini-btn ${globalSettings.aiSendThumbnails ? "active-toggle" : ""}`}
                      type="button"
                      onClick={() =>
                        updateGlobalSettings({ aiSendThumbnails: !globalSettings.aiSendThumbnails })
                      }
                      title={tr("开启后会附带本地照片小图，让视觉模型直接看图挑选更清晰/没闭眼的那张")}
                    >
                      {globalSettings.aiSendThumbnails ? tr("视觉看图：开") : tr("视觉看图：关")}
                    </button>
                    <button
                      type="button"
                      className={`mini-btn ${
                        showAdvancedAI || selectedProviderId === "custom" ? "active-toggle" : ""
                      }`}
                      onClick={() => {
                        if (selectedProviderId !== "custom") {
                          setShowAdvancedAI((v) => !v);
                        }
                      }}
                      title={tr("展开或收起 Base URL 高级端点设置（支持自定义代理/中转站）")}
                    >
                      {tr("端点设置")}
                    </button>
                  </div>

                  {useCustomModelInput && selectedProviderId !== "custom" && (
                    <div className="provider-endpoint-row">
                      <span className="provider-endpoint-label">{tr("自定义模型")}</span>
                      <input
                        className="apple-input provider-flex-input"
                        value={globalSettings.aiModel}
                        onChange={(e) => updateGlobalSettings({ aiModel: e.target.value })}
                        placeholder={tr("输入完整模型 ID（例如 qwen2.5-vl-72b-instruct）")}
                      />
                      <button
                        type="button"
                        className="mini-btn"
                        onClick={() => setUseCustomModelInput(false)}
                      >
                        {tr("返回推荐")}
                      </button>
                    </div>
                  )}

                  {(showAdvancedAI || selectedProviderId === "custom") && (
                    <div className="provider-endpoint-row">
                      <span className="provider-endpoint-label">Base URL</span>
                      <input
                        className="apple-input provider-flex-input"
                        value={globalSettings.aiBaseUrl}
                        onChange={(e) => updateGlobalSettings({ aiBaseUrl: e.target.value })}
                        placeholder={tr("OpenAI 兼容接口地址（如 https://api.openai.com/v1）")}
                      />
                      {activeAIProvider.base_url &&
                        globalSettings.aiBaseUrl.trim() !== activeAIProvider.base_url && (
                          <button
                            type="button"
                            className="mini-btn"
                            onClick={() =>
                              updateGlobalSettings({ aiBaseUrl: activeAIProvider.base_url })
                            }
                          >
                            {tr("恢复默认")}
                          </button>
                        )}
                    </div>
                  )}

                  <div className="provider-action-row">
                    <button
                      className="apple-btn secondary"
                      type="button"
                      onClick={() => void handleTestBYOK({ saveOnSuccess: true })}
                      disabled={aiBusy || !coreOnline}
                    >
                      {aiBusy ? tr("测试中...") : tr("一键测试并保存")}
                    </button>
                    <button
                      className="apple-btn primary"
                      type="button"
                      onClick={() => void handleRunBYOKAdvisor("all")}
                      disabled={aiBusy || runningAIAdviseJobs.length > 0 || !coreOnline}
                    >
                      {runningAIAdviseJobs.length > 0 ? tr("AI 后台审图中...") : aiBusy ? tr("AI 审图中...") : tr("AI 审重复与相似")}
                    </button>
                    <button
                      className="apple-btn secondary"
                      type="button"
                      onClick={() => void handleRunBYOKAdvisor("bursts")}
                      disabled={aiBusy || runningAIAdviseJobs.length > 0 || !coreOnline}
                    >
                      {runningAIAdviseJobs.length > 0 ? tr("AI 后台审图中...") : aiBusy ? tr("AI 挑图中...") : tr("AI 选连拍最佳")}
                    </button>
                  </div>

                  {savedAIConfig?.verified_at && savedAIConfig.last_test_reply && (
                    <div className="provider-verified-note" title={savedAIConfig.last_test_reply}>
                      {tr("最近连通回复（")}{savedAIConfig.model}{tr("）：")}{savedAIConfig.last_test_reply}
                    </div>
                  )}
                </div>
                )}
              </div>
            </div>
          )}
        </main>
      </div>

      {settingsSection && (
        <SettingsDialog
          section={settingsSection}
          onSection={openSettings}
          onClose={closeSettings}
          singleKeyEnabled={singleKeyShortcuts}
          onToggleSingleKey={handleToggleSingleKeyShortcuts}
          onRunSuggestedAction={handleRunSuggestedAction}
          toast={toast && <div className="apple-toast" role="status" onClick={() => setToast("")}>{toast}</div>}
        >
          {settingsSection === "updates" && (
            <div className="group-section">
              <div className="group-header-row">
                <span className="group-header">{tr("软件更新")}</span>
                <div className="header-actions">
                  <button
                    type="button"
                    className="mini-btn primary-lite"
                    disabled={updateBusyNow || !coreOnline}
                    onClick={() => void handleCheckUpdates(true, true)}
                  >
                    {updatePhase === "checking" ? tr("检查中…") : tr("检查更新…")}
                  </button>
                </div>
              </div>

              <div className="inset-list">
                <div className="list-row">
                  <div className="row-main">
                    <div className="row-title">
                      HomeRoll{" "}
                      {formatVersionDetail(
                        effectiveInstalledVersion,
                        effectiveInstalledBuild,
                        effectiveInstalledChannel
                      )}
                    </div>
                    <div className="row-sub mono">
                      {tr("通道：")}{formatChannelLabel(effectiveInstalledChannel, appInfo.prerelease)} ·{" "}
                      {appInfo.bundle_id}
                      {appInfo.platform ? ` · ${appInfo.platform}` : ""}
                      {effectiveUpdate?.last_checked_at
                        ? tr(" · 上次检查：{0}", formatCheckedAt(effectiveUpdate.last_checked_at))
                        : ""}
                    </div>
                  </div>
                  <div className="row-meta">
                    {updatePhase === "available" && (
                      <>
                        <span className="pill info">
                          {tr("新版本")} {formatVersionTag(effectiveUpdate?.target_version)}
                        </span>
                        <button
                          type="button"
                          className="mini-btn primary-lite"
                          disabled={updateActionBusy}
                          onClick={() => void handleDownloadUpdate()}
                        >
                          {tr("下载更新")}
                        </button>
                      </>
                    )}
                    {(updatePhase === "downloading" || updatePhase === "verifying") && (
                      <span className="pill info">
                        {updatePhase === "verifying"
                          ? tr("校验签名中…")
                          : tr("下载中 {0}%", Math.max(0, Math.min(100, Math.round(effectiveUpdate?.progress ?? 0))))}
                      </span>
                    )}
                    {updatePhase === "ready" && (
                      <>
                        <button
                          type="button"
                          className="mini-btn primary-lite"
                          disabled={updateActionBusy}
                          onClick={() => void handleInstallNow(false)}
                        >
                          {tr("立即重启并安装")}
                        </button>
                        {effectiveUpdate?.install_on_quit ? (
                          <button
                            type="button"
                            className="mini-btn active-toggle"
                            disabled={updateActionBusy}
                            onClick={() => void handleToggleInstallOnQuit(false)}
                          >
                            {tr("取消退出时安装")}
                          </button>
                        ) : (
                          <button
                            type="button"
                            className="mini-btn"
                            disabled={updateActionBusy}
                            onClick={() => void handleToggleInstallOnQuit(true)}
                          >
                            {tr("退出时安装")}
                          </button>
                        )}
                      </>
                    )}
                    {updatePhase === "error" && (
                      <>
                        <span className="pill warn">{tr("更新失败")}</span>
                        <button
                          type="button"
                          className="mini-btn primary-lite"
                          disabled={updateActionBusy}
                          onClick={() => void handleRetryUpdate()}
                        >
                          {tr("重试")}
                        </button>
                      </>
                    )}
                    {(updatePhase === "idle" || updatePhase === "up_to_date") && (
                      <span className="pill ok">{tr("已是最新")}</span>
                    )}
                    {updatePhase === "disabled" && (
                      <span className="pill subtle">{tr("Dev 默认关闭")}</span>
                    )}
                    {updatePhase === "checking" && (
                      <span className="pill info">{tr("检查中…")}</span>
                    )}
                  </div>
                </div>

                {(updatePhase === "downloading" || updatePhase === "verifying") && (() => {
                  const pct = Math.max(0, Math.min(100, Math.round(effectiveUpdate?.progress ?? 0)));
                  return (
                    <div className="list-row settings-update-detail-row">
                      <div className="row-main">
                        <div className="update-status-row">
                          <span className="row-title">
                            {updatePhase === "verifying"
                              ? tr("正在执行 Ed25519 签名与 SHA-256 校验…")
                              : tr("正在下载 {0}", formatVersionTag(effectiveUpdate?.target_version))}
                          </span>
                          <span className="update-progress-num">
                            {updatePhase === "verifying" ? "100%" : `${pct}%`}
                          </span>
                        </div>
                        <div className="update-progress-track" style={{ marginTop: 6 }}>
                          <div
                            className={`update-progress-fill${
                              updatePhase === "verifying" ? " verifying" : ""
                            }`}
                            style={{ width: `${updatePhase === "verifying" ? 100 : pct}%` }}
                          />
                        </div>
                        {effectiveUpdate?.total_bytes ? (
                          <div className="row-sub">
                            {formatUpdateBytes(effectiveUpdate.downloaded_bytes)} /{" "}
                            {formatUpdateBytes(effectiveUpdate.total_bytes)}
                          </div>
                        ) : null}
                      </div>
                    </div>
                  );
                })()}

                {updatePhase === "error" && (
                  <div className="list-row settings-update-detail-row">
                    <div className="row-main">
                      <div className="row-title" style={{ color: "var(--orange)" }}>
                        {effectiveUpdate?.error || tr("软件更新失败，当前运行版本未受影响")}
                      </div>
                    </div>
                  </div>
                )}

                {confirmRestartWithJobs && updatePhase === "ready" && (
                  <div className="list-row settings-update-detail-row">
                    <div className="row-main">
                      <div className="row-title" style={{ color: "var(--orange)" }}>
                        {tr("当前有")} {runningJobs.length} {tr("项后台任务正在运行，立即重启将中断这些任务。")}
                      </div>
                    </div>
                    <div className="row-meta">
                      <button
                        type="button"
                        className="mini-btn primary-lite"
                        disabled={updateActionBusy}
                        onClick={() => void handleInstallNow(true)}
                      >
                        {tr("仍然重启安装")}
                      </button>
                      <button
                        type="button"
                        className="mini-btn"
                        onClick={() => setConfirmRestartWithJobs(false)}
                      >
                        {tr("取消")}
                      </button>
                    </div>
                  </div>
                )}

                <div className="list-row">
                  <div className="row-main">
                    <div className="row-title">{tr("自动检查更新")}</div>
                    <div className="row-sub">
                      {tr("启动时静默检查并在后台每 4 小时核对一次新版本，不打扰浏览。")}
                    </div>
                  </div>
                  <div className="row-meta">
                    <button
                      type="button"
                      className={`mini-btn ${
                        (effectiveUpdate?.auto_check ?? true) ? "active-toggle" : ""
                      }`}
                      disabled={updateActionBusy || !coreOnline}
                      onClick={() =>
                        void handleUpdatePrefs({
                          auto_check: !(effectiveUpdate?.auto_check ?? true),
                        })
                      }
                    >
                      {(effectiveUpdate?.auto_check ?? true) ? tr("已开启") : tr("已关闭")}
                    </button>
                  </div>
                </div>

                <div className="list-row">
                  <div className="row-main">
                    <div className="row-title">{tr("自动下载更新")}</div>
                    <div className="row-sub">
                      {tr("发现新版本后自动在后台下载并校验签名，安装仍由你决定重启或退出时执行。")}
                    </div>
                  </div>
                  <div className="row-meta">
                    <button
                      type="button"
                      className={`mini-btn ${
                        effectiveUpdate?.auto_download ? "active-toggle" : ""
                      }`}
                      disabled={updateActionBusy || !coreOnline}
                      onClick={() =>
                        void handleUpdatePrefs({
                          auto_download: !Boolean(effectiveUpdate?.auto_download),
                        })
                      }
                    >
                      {effectiveUpdate?.auto_download ? tr("已开启") : tr("已关闭")}
                    </button>
                  </div>
                </div>

                <div className="list-row">
                  <div className="row-main">
                    <div className="row-title">{tr("更新源 Feed URL（可选 / Dev 联调用）")}</div>
                    <div className="row-sub">
                      {tr("留空使用当前通道默认发布源；在 Dev 通道填写受控测试 URL 可端到端验证升级。")}
                    </div>
                  </div>
                  <div className="row-meta">
                    <input
                      className="apple-input compact-input update-feed-input"
                      value={feedUrlInput}
                      onChange={(e) => setFeedUrlInput(e.target.value)}
                      placeholder="https://…/latest.json"
                    />
                    <button
                      type="button"
                      className="mini-btn"
                      disabled={updateActionBusy || !coreOnline}
                      onClick={() => void handleUpdatePrefs({ feed_url: feedUrlInput.trim() })}
                    >
                      {tr("保存")}
                    </button>
                  </div>
                </div>
              </div>
            </div>
          )}
          {settingsSection === "permissions" && (
            <div className="group-section">
              <div className="group-header-row">
                <span className="group-header">{tr("系统权限体检与补检查授权")}</span>
                <div className="header-actions">
                  <button
                    className="mini-btn"
                    onClick={() => { closeSettings(); setShowOnboarding(true); }}
                  >
                    {tr("首次配置向导")}
                  </button>
                  <button
                    className="mini-btn primary-lite"
                    onClick={() => void runPermissionCheck(true)}
                    disabled={checkingPerms}
                  >
                    {checkingPerms ? tr("检测中...") : tr("立即补检全部权限")}
                  </button>
                </div>
              </div>
              <div className="inset-list">
                <div className="list-row">
                  <div className="row-main">
                    <div className="row-title">{tr("Mac 苹果相册（PhotoKit 只读）")}</div>
                    <div className="row-sub">
                      {tr("用于读取系统照片图库元数据与缩略图，绝不修改或删除系统原图。授权修改后切回窗口会自动刷新。")}
                    </div>
                  </div>
                  <div className="row-meta">
                    <span className={`pill ${photosStatusMeta(permissions?.photos_status ?? appleAuthStatus).tone}`}>
                      {photosStatusMeta(permissions?.photos_status ?? appleAuthStatus).label}
                    </span>
                    {(permissions?.photos_status ?? appleAuthStatus) === "not_determined" ? (
                      <button
                        className="mini-btn primary-lite"
                        onClick={() => void handleRequestApplePhotosPermission()}
                        disabled={busy}
                      >
                        {tr("请求授权")}
                      </button>
                    ) : (permissions?.photos_status ?? appleAuthStatus) === "authorized" ||
                      (permissions?.photos_status ?? appleAuthStatus) === "limited" ? (
                      <button
                        className="mini-btn primary-lite"
                        onClick={() => void scanApplePhotosDirect()}
                        disabled={busy || !coreOnline}
                      >
                        {busy ? tr("索引中...") : tr("一键索引图库")}
                      </button>
                    ) : (
                      <button
                        className="mini-btn primary-lite"
                        onClick={() => void handleOpenPrivacyPane("Privacy_Photos")}
                      >
                        {tr("打开系统设置")}
                      </button>
                    )}
                  </div>
                </div>

                <div className="list-row">
                  <div className="row-main">
                    <div className="row-title">{tr("本地图片目录与外接硬盘读取")}</div>
                    <div className="row-sub">
                      {tr("图片目录：")}{permissions?.pictures_readable ? tr("可读") : tr("受限")} {tr("· 外接盘 (/Volumes)：")}
                      {permissions?.volumes_readable ? tr("可读") : tr("受限")} {tr("· 桌面/下载：")}
                      {permissions?.desktop_readable && permissions?.downloads_readable ? tr("可读") : tr("部分受限")}
                    </div>
                  </div>
                  <div className="row-meta">
                    <span
                      className={`pill ${
                        permissions?.pictures_readable && permissions?.volumes_readable ? "ok" : "warn"
                      }`}
                    >
                      {permissions?.pictures_readable && permissions?.volumes_readable ? tr("正常可读") : tr("需补授权")}
                    </span>
                    <button
                      className="mini-btn"
                      onClick={() => void handleOpenPrivacyPane("Privacy_FilesAndFolders")}
                    >
                      {tr("文件与文件夹")}
                    </button>
                    <button
                      className="mini-btn"
                      onClick={() => void handleOpenPrivacyPane("Privacy_AllFiles")}
                    >
                      {tr("完全磁盘访问")}
                    </button>
                  </div>
                </div>

                <div className="list-row">
                  <div className="row-main">
                    <div className="row-title">{tr("HomeRoll 本地核心引擎与 AI MCP 服务")}</div>
                    <div className="row-sub mono">
                      {tr("http://127.0.0.1:47891 · ~/.homeroll/mcp/bridge.sock（34 个 MCP 工具）")}
                    </div>
                  </div>
                  <div className="row-meta">
                    <span className={`pill ${coreOnline ? "ok" : "warn"}`}>
                      {coreOnline ? tr("运行正常") : tr("离线")}
                    </span>
                    <button
                      className="mini-btn"
                      onClick={() => void handleEnsureCoreHealthy()}
                      disabled={busy}
                    >
                      {tr("自愈检查")}
                    </button>
                  </div>
                </div>
              </div>
            </div>
          )}
          {settingsSection === "general" && (
            <div className="group-section">
              <div className="group-header">{tr("全局扫描与归档配置")}</div>
              <div className="inset-list">
                <div className="list-row">
                  <div className="row-main">
                    <div className="row-title">{tr("自动增量扫描已接入的本地目录")}</div>
                    <div className="row-sub">{tr("开启后按周期极速增量检查新照片（未变动文件自动跳过哈希）。")}</div>
                  </div>
                  <div className="row-meta">
                    <select
                      className="apple-input compact-select"
                      value={globalSettings.autoScanMinutes}
                      onChange={(e) =>
                        updateGlobalSettings({ autoScanMinutes: Number(e.target.value) || 10 })
                      }
                      disabled={!globalSettings.autoScanEnabled}
                    >
                      <option value={5}>{tr("每 5 分钟")}</option>
                      <option value={10}>{tr("每 10 分钟")}</option>
                      <option value={30}>{tr("每 30 分钟")}</option>
                    </select>
                    <button
                      className={`mini-btn ${globalSettings.autoScanEnabled ? "active-toggle" : ""}`}
                      onClick={toggleAutoScan}
                    >
                      {globalSettings.autoScanEnabled ? tr("已开启") : tr("已关闭")}
                    </button>
                  </div>
                </div>

                <div className="list-row">
                  <div className="row-main">
                    <div className="row-title">{tr("启动时自动探测本机与外接盘照片目录")}</div>
                    <div className="row-sub">{tr("打开软件时自动只读探测常用目录与新插入的移动硬盘。")}</div>
                  </div>
                  <div className="row-meta">
                    <button
                      className={`mini-btn ${globalSettings.autoDiscoverOnLaunch ? "active-toggle" : ""}`}
                      onClick={() =>
                        updateGlobalSettings({
                          autoDiscoverOnLaunch: !globalSettings.autoDiscoverOnLaunch,
                        })
                      }
                    >
                      {globalSettings.autoDiscoverOnLaunch ? tr("已开启") : tr("已关闭")}
                    </button>
                  </div>
                </div>

                <div className="list-row">
                  <div className="row-main">
                    <div className="row-title">{tr("照片墙自动折叠连拍组图")}</div>
                    <div className="row-sub">
                      {tr("开启后在「照片」页自动将连拍折叠为叠层卡片{0}。", cleanBurstStacks.length > 0 ? tr("（当前已聚合 {0} 组）", cleanBurstStacks.length) : "")}
                    </div>
                  </div>
                  <div className="row-meta">
                    <button
                      className={`mini-btn ${globalSettings.collapseBursts ? "active-toggle" : ""}`}
                      onClick={() =>
                        updateGlobalSettings({
                          collapseBursts: !globalSettings.collapseBursts,
                        })
                      }
                    >
                      {globalSettings.collapseBursts ? tr("已开启") : tr("已关闭")}
                    </button>
                  </div>
                </div>

                <div className="list-row">
                  <div className="row-main">
                    <div className="row-title">{tr("全局照片流默认隐藏已归档照片")}</div>
                    <div className="row-sub">
                      {tr("开启后在「照片」页自动隐藏已归档至外接盘的照片，仅展示待归档新照片{0}。", (summary?.archived_assets_count ?? 0) > 0
                          ? tr("（当前已归档 {0} 张）", summary?.archived_assets_count)
                          : "")}
                    </div>
                  </div>
                  <div className="row-meta">
                    <button
                      className={`mini-btn ${globalSettings.hideArchived ? "active-toggle" : ""}`}
                      onClick={() => handleToggleHideArchived()}
                    >
                      {globalSettings.hideArchived ? tr("已开启") : tr("已关闭")}
                    </button>
                  </div>
                </div>

                <div className="list-row">
                  <div className="row-main">
                    <div className="row-title">{tr("Mac 苹果相册单次索引数量上限")}</div>
                    <div className="row-sub">{tr("大型系统图库可按需调大，配合 SQLite 批量事务秒级写入。")}</div>
                  </div>
                  <div className="row-meta">
                    <select
                      className="apple-input compact-select"
                      value={globalSettings.applePhotosLimit}
                      onChange={(e) =>
                        updateGlobalSettings({ applePhotosLimit: Number(e.target.value) || 5000 })
                      }
                    >
                      <option value={2000}>{tr("2,000 项")}</option>
                      <option value={5000}>{tr("5,000 项（推荐）")}</option>
                      <option value={10000}>{tr("10,000 项")}</option>
                      <option value={50000}>{tr("50,000 项（全量）")}</option>
                    </select>
                  </div>
                </div>

                <div className="list-row">
                  <div className="row-main">
                    <div className="row-title">{tr("本机设备名称（用于多设备 / 家庭云同步）")}</div>
                    <div className="row-sub">{tr("推送云端台账时标识来自哪台电脑。")}</div>
                  </div>
                  <div className="row-meta">
                    <input
                      className="apple-input compact-input"
                      value={globalSettings.deviceName}
                      onChange={(e) => {
                        updateGlobalSettings({ deviceName: e.target.value });
                        setCloudDevice(e.target.value);
                      }}
                      placeholder={tr("如：My MacBook Pro")}
                    />
                  </div>
                </div>

                <div className="list-row">
                  <div className="row-main">
                    <div className="row-title">{tr("对齐归档后自动保留一份源")}</div>
                    <div className="row-sub">
                      {keepOneSource
                        ? tr("默认开启：归档盘保留 1 份，原地再保留 1 份主原件源，其余地方本地重复副本可安全移入废纸篓。")
                        : tr("已关闭：归档盘落盘校验通过后，所有本地源副本都可安全移入废纸篓，仅保留归档盘一份。")}
                    </div>
                  </div>
                  <div className="row-meta">
                    <button
                      type="button"
                      className={`mini-btn ${keepOneSource ? "active-toggle" : ""}`}
                      disabled={!coreOnline || savingArchiveConfig}
                      onClick={() => void handleToggleKeepOneSource(!keepOneSource)}
                    >
                      {keepOneSource ? tr("保留 1 份源") : tr("仅留归档盘")}
                    </button>
                  </div>
                </div>

                <div className="list-row">
                  <div className="row-main">
                    <div className="row-title">{tr("默认本地冷备归档目录")}</div>
                    <div className="row-sub mono">{globalSettings.defaultArchiveDir}</div>
                  </div>
                  <div className="row-meta">
                    <button
                      className="mini-btn"
                      onClick={() => {
                        void pickNativeFolders(false, true, tr("选择默认本地冷备归档目录")).then((paths) => {
                          if (paths[0]) {
                            updateGlobalSettings({ defaultArchiveDir: paths[0] });
                            setTargetLoc(paths[0]);
                            showToast(tr("已更新默认归档目录：{0}", paths[0]));
                          }
                        });
                      }}
                    >
                      {tr("选择目录…")}
                    </button>
                  </div>
                </div>
              </div>
            </div>
          )}
        </SettingsDialog>
      )}

      {/* 点击内置数据源卡片弹出的极简配置 Sheet */}
      {activeSheet && activeCardMeta && (
        <div className="sheet-backdrop" onClick={() => setActiveSheet(null)}>
          <div className="apple-sheet" onClick={(e) => e.stopPropagation()}>
            <div className="sheet-head">
              <h2>{tr("接入 ·")} {tr(activeCardMeta.title)}</h2>
              <button className="sheet-close" onClick={() => setActiveSheet(null)}>
                ✕
              </button>
            </div>

            <form className="sheet-form" onSubmit={handleSubmitSource}>
              {(activeSheet === "local" || activeSheet === "yike") && (
                <>
                  <label className="field">
                    <span>{tr("名称（可选）")}</span>
                    <input
                      className="apple-input"
                      value={scanName}
                      onChange={(e) => setScanName(e.target.value)}
                      placeholder={activeSheet === "yike" ? tr("例如：妈妈的一刻导出") : tr("例如：1TB 媒体库")}
                    />
                  </label>
                  <label className="field">
                    <span>{tr("目录路径（只读扫描，支持系统选择器")}{activeSheet === "local" ? tr("多选目录") : ""}{tr("）")}</span>
                    <div className="path-picker-row">
                      <input
                        className="apple-input grow"
                        value={scanPath}
                        onChange={(e) => {
                          setPickedPaths([]);
                          setScanPath(e.target.value);
                        }}
                        placeholder={activeSheet === "yike" ? tr("/Volumes/1TB/一刻导出") : tr("/Volumes/1TB/媒体库")}
                        required={pickedPaths.length === 0}
                      />
                      <button
                        className="apple-btn secondary"
                        type="button"
                        onClick={() => void handlePickSourceFolders()}
                      >
                        {tr("选择目录…")}
                      </button>
                    </div>
                  </label>
                  {pickedPaths.length > 1 && (
                    <div className="picked-chips">
                      <div className="picked-chips-title">{tr("已选择")} {pickedPaths.length} {tr("个目录（将自动批量扫描）：")}</div>
                      {pickedPaths.map((p) => (
                        <div className="picked-chip" key={p}>
                          <span className="mono">{p}</span>
                          <button
                            type="button"
                            className="chip-del"
                            onClick={() =>
                              setPickedPaths((prev) => {
                                const next = prev.filter((x) => x !== p);
                                setScanPath(next[0] ?? "");
                                return next;
                              })
                            }
                          >
                            ✕
                          </button>
                        </div>
                      ))}
                    </div>
                  )}
                </>
              )}

              {activeSheet === "apple" && (
                <>
                  <div className="sheet-note">
                    {tr("通过 HomeRoll 内置 macOS 原生")} <code>PhotoKit</code> {tr("只读索引你的系统图库，绝不触碰私有数据库文件。")}
                    {appleAuthStatus && (
                      <div style={{ marginTop: 8 }}>
                        {tr("当前权限状态：")}
                        <span
                          className={`pill ${
                            appleAuthStatus === "authorized" || appleAuthStatus === "limited"
                              ? "ok"
                              : appleAuthStatus === "denied" || appleAuthStatus === "restricted"
                              ? "warn"
                              : "info"
                          }`}
                          style={{ marginLeft: 6 }}
                        >
                          {appleAuthStatus === "authorized"
                            ? tr("已允许完全访问")
                            : appleAuthStatus === "limited"
                            ? tr("已允许访问所选照片")
                            : appleAuthStatus === "not_determined"
                            ? tr("待首次授权（点击下方按钮弹出系统授权窗）")
                            : appleAuthStatus === "denied"
                            ? tr("已拒绝（需在系统设置中开启）")
                            : appleAuthStatus}
                        </span>
                      </div>
                    )}
                  </div>
                  {(appleAuthStatus === "denied" || appleAuthStatus === "restricted") && isTauriRuntime() && (
                    <button
                      className="apple-btn secondary"
                      type="button"
                      onClick={() => void invoke("open_photos_privacy_settings").catch(() => {})}
                    >
                      {tr("打开「系统设置 → 隐私与安全性 → 照片」")}
                    </button>
                  )}
                </>
              )}

              {sheetProgress && <div className="sheet-note">{sheetProgress}</div>}
              {sheetError && <div className="sheet-error">{sheetError}</div>}

              {activeSheet === "s3" && (
                <>
                  <label className="field">
                    <span>Endpoint</span>
                    <input
                      className="apple-input"
                      value={s3Endpoint}
                      onChange={(e) => setS3Endpoint(e.target.value)}
                      required
                    />
                  </label>
                  <div className="field-pair">
                    <label className="field">
                      <span>Region</span>
                      <input
                        className="apple-input"
                        value={s3Region}
                        onChange={(e) => setS3Region(e.target.value)}
                      />
                    </label>
                    <label className="field">
                      <span>Bucket</span>
                      <input
                        className="apple-input"
                        value={s3Bucket}
                        onChange={(e) => setS3Bucket(e.target.value)}
                        placeholder="family-photos"
                        required
                      />
                    </label>
                  </div>
                  <label className="field">
                    <span>{tr("前缀（可选）")}</span>
                    <input
                      className="apple-input"
                      value={s3Prefix}
                      onChange={(e) => setS3Prefix(e.target.value)}
                      placeholder="photos/2025/"
                    />
                  </label>
                  <div className="field-pair">
                    <label className="field">
                      <span>AccessKey ID</span>
                      <input
                        className="apple-input"
                        value={s3AK}
                        onChange={(e) => setS3AK(e.target.value)}
                      />
                    </label>
                    <label className="field">
                      <span>SecretAccessKey</span>
                      <input
                        className="apple-input"
                        type="password"
                        value={s3SK}
                        onChange={(e) => setS3SK(e.target.value)}
                      />
                    </label>
                  </div>
                </>
              )}

              {activeSheet === "takeout" && (
                <>
                  <div className="sheet-note">
                    {tr("自动解析 Google Takeout 解压目录中的")} <code>.supplemental-metadata.json</code>{tr("，恢复精确拍摄时间并与本地照片去重对齐。")}
                  </div>
                  <label className="field">
                    <span>{tr("Takeout 解压目录")}</span>
                    <div className="path-picker-row">
                      <input
                        className="apple-input grow"
                        value={scanPath}
                        onChange={(e) => setScanPath(e.target.value)}
                        placeholder="/Volumes/1TB/Takeout/Google Photos"
                        required
                      />
                      <button
                        className="apple-btn secondary"
                        type="button"
                        onClick={() => void handlePickSourceFolders()}
                      >
                        {tr("选择目录…")}
                      </button>
                    </div>
                  </label>
                </>
              )}

              <div className="sheet-actions">
                <button
                  className="apple-btn secondary"
                  type="button"
                  onClick={() => setActiveSheet(null)}
                >
                  {tr("取消")}
                </button>
                <button className="apple-btn primary" type="submit" disabled={busy}>
                  {busy
                    ? tr("正在只读扫描...")
                    : activeSheet === "apple" && appleAuthStatus === "not_determined"
                    ? tr("请求系统授权并扫描")
                    : tr("开始只读扫描")}
                </button>
              </div>
            </form>
          </div>
        </div>
      )}

      {/* 连拍组图精选弹窗（支持 ← / → 快速挑最佳瞬间 + 保留此张其余移入废纸篓） */}
      {activeBurst && (() => {
        const cur = activeBurst.assets[Math.min(activeBurstIndex, activeBurst.assets.length - 1)] ?? activeBurst.assets[0];
        if (!cur) return null;
        const isRecommended = cur.id === activeBurst.cover_asset_id;
        const localRedundantForCur = activeBurst.assets.filter(
          (a) =>
            a.id !== cur.id &&
            a.canonical_replica_id &&
            a.canonical_uri &&
            !a.canonical_uri.includes("://")
        );
        const hasLocalTrashable = localRedundantForCur.length > 0;
        return (
          <div className="lightbox-backdrop" onClick={() => setActiveBurstId(null)}>
            <div className="lightbox-card burst-picker-card" onClick={(e) => e.stopPropagation()}>
              <div className="burst-picker-head">
                <div className="dedupe-head-left">
                  <span className="pill info">{activeBurst.reason}</span>
                  <strong>
                    {tr("第")} {activeBurstIndex + 1} / {activeBurst.count} {tr("张")}
                  </strong>
                  {isRecommended && <span className="pill ok">{tr("推荐最佳封面")}</span>}
                  {activeBurst.span_seconds > 0 && (
                    <span className="muted">{tr("跨度")} {activeBurst.span_seconds} {tr("秒")}</span>
                  )}
                  {!hasLocalTrashable && (
                    <span className="pill subtle">{tr("系统图库只读：可在「归档同步」自动仅归档最佳张")}</span>
                  )}
                </div>
                <button className="sheet-close" onClick={() => setActiveBurstId(null)}>
                  ✕
                </button>
              </div>

              <div className="lightbox-stage burst-stage">
                <MediaThumb
                  replicaId={cur.canonical_replica_id}
                  name={cur.original_name}
                  uri={cur.canonical_uri}
                  mediaType={cur.media_type}
                  highRes
                  appleAuthorized={isAppleAuthorized}
                />
              </div>

              <div className="burst-filmstrip">
                {activeBurst.assets.map((item, idx) => (
                  <button
                    key={item.id}
                    type="button"
                    className={`burst-frame-btn ${idx === activeBurstIndex ? "selected" : ""}`}
                    onClick={() => setActiveBurstIndex(idx)}
                  >
                    <MediaThumb
                      replicaId={item.canonical_replica_id}
                      name={item.original_name}
                      uri={item.canonical_uri}
                      mediaType={item.media_type}
                      appleAuthorized={isAppleAuthorized}
                    />
                    {item.id === activeBurst.cover_asset_id && <span className="burst-best-dot" title={tr("推荐最佳")} />}
                  </button>
                ))}
              </div>

              <div className="lightbox-bar">
                <div className="row-main">
                  <div className="row-title">{cur.original_name || cur.id}</div>
                  <div className="row-sub mono">
                    {cur.capture_time ? cur.capture_time.replace("T", " ").slice(0, 19) : tr("未知时间")}
                    {cur.width && cur.height ? ` · ${cur.width}×${cur.height}` : ""}
                    {cur.size_bytes ? ` · ${formatBytes(cur.size_bytes)}` : ""}
                  </div>
                </div>
                <div className="row-meta">
                  {hasLocalTrashable ? (
                    <>
                      {!isRecommended && activeBurst.cover_asset_id && (
                        <button
                          className="apple-btn secondary"
                          type="button"
                          disabled={runningCleanupJobs.length > 0}
                          onClick={() => queueBurstKeepBest(activeBurst)}
                        >
                          {tr("一键保留推荐最佳")}
                        </button>
                      )}
                      <button
                        className="apple-btn primary"
                        type="button"
                        disabled={runningCleanupJobs.length > 0}
                        onClick={() => queueBurstKeepSelectedCleanup(activeBurst, cur)}
                      >
                        {tr("保留此张，其余")} {localRedundantForCur.length} {tr("张移入废纸篓")}
                      </button>
                    </>
                  ) : (
                    <button
                      className="apple-btn primary"
                      type="button"
                      onClick={() => {
                        setActiveBurstId(null);
                        navigateTab("plan", true);
                      }}
                    >
                      {tr("前往「归档同步」仅归档最佳张")}
                    </button>
                  )}
                  <button className="apple-btn secondary" onClick={() => setActiveBurstId(null)}>
                    {tr("关闭 (Esc)")}
                  </button>
                </div>
              </div>
            </div>
          </div>
        );
      })()}

      {/* 照片/视频放大灯箱（支持 ← / → 切图、Space 播放/暂停视频、标签编辑、OCR 文字预览，Esc / ⌘W 关闭） */}
      {lightboxAsset && (() => {
        const currentTags = lightboxAsset.tags ?? [];
        const suggestedTags = PRESET_QUICK_TAGS.filter((t) => !currentTags.includes(t));
        const isLightboxVideo = isVideoAsset(
          lightboxAsset.media_type,
          lightboxAsset.original_name,
          lightboxAsset.canonical_uri
        );
        return (
          <div className="lightbox-backdrop" onClick={() => setLightboxAssetId(null)}>
            <div className="lightbox-card capture-card" onClick={(e) => e.stopPropagation()}>
              <div className={`lightbox-stage ${isLightboxVideo ? "video-stage" : ""}`}>
                {isLightboxVideo ? (
                  <LightboxVideoPlayer
                    asset={lightboxAsset}
                    appleAuthorized={isAppleAuthorized}
                    onOpenExternal={(localPath) =>
                      void handleOpenMediaExternal(lightboxAsset, localPath)
                    }
                    onResolvedPath={setLightboxVideoLocalPath}
                  />
                ) : (
                  <MediaThumb
                    replicaId={lightboxAsset.canonical_replica_id}
                    name={lightboxAsset.original_name}
                    uri={lightboxAsset.canonical_uri}
                    mediaType={lightboxAsset.media_type}
                    highRes
                    appleAuthorized={isAppleAuthorized}
                  />
                )}
              </div>

              {showLightboxInfo && <CaptureInfo asset={lightboxAsset} />}
              <div className="lightbox-tags-bar">
                <div className="lightbox-tags-row">
                  <span className="lightbox-tags-label">{tr("标签")}</span>
                  {currentTags.map((t) => (
                    <button
                      key={t}
                      type="button"
                      className="tag-chip active"
                      disabled={tagSaving}
                      title={tr("移除标签「{0}」", t)}
                      onClick={() => void handleUpdateAssetTags(lightboxAsset, { remove: [t] })}
                    >
                      <span>{t}</span>
                      <span className="tag-chip-x">✕</span>
                    </button>
                  ))}
                  {suggestedTags.map((preset) => (
                    <button
                      key={preset}
                      type="button"
                      className="tag-chip suggest"
                      disabled={tagSaving}
                      title={tr("快速添加「{0}」", tr(preset))}
                      onClick={() => void handleUpdateAssetTags(lightboxAsset, { add: [preset] })}
                    >
                      + {tr(preset)}
                    </button>
                  ))}
                  <form
                    className="tag-inline-form"
                    onSubmit={(e) => void handleAddCustomTag(e, lightboxAsset)}
                  >
                    <input
                      className="tag-inline-input"
                      value={customTagInput}
                      onChange={(e) => setCustomTagInput(e.target.value)}
                      placeholder={tr("+ 自定义标签，回车添加")}
                      disabled={tagSaving}
                    />
                  </form>
                </div>
                {lightboxAsset.ocr_snippet && (
                  <div className="lightbox-ocr-line" title={lightboxAsset.ocr_snippet}>
                    {tr("识别文字：")}{lightboxAsset.ocr_snippet}
                  </div>
                )}
              </div>

              <div className="lightbox-bar">
                <div className="row-main">
                  <div className="lightbox-title-row">
                    <div className="row-title">{lightboxAsset.original_name || lightboxAsset.id}</div>
                    {lightboxAsset.archived && <span className="pill ok">{tr("已归档")}</span>}
                  </div>
                  <div className="row-sub mono">
                    {photoDate(lightboxAsset)}
                    {lightboxAsset.width && lightboxAsset.height
                      ? ` · ${lightboxAsset.width}×${lightboxAsset.height}`
                      : ""}
                    {lightboxAsset.size_bytes ? ` · ${formatBytes(lightboxAsset.size_bytes)}` : ""}
                    {lightboxAsset.canonical_uri ? ` · ${lightboxAsset.canonical_uri}` : ""}
                  </div>
                  {lightboxAsset.archived && lightboxAsset.archived_path && (
                    <div
                      className="lightbox-archived-line mono"
                      title={lightboxAsset.archived_path}
                    >
                      {tr("已归档至：")}{lightboxAsset.archived_path}
                    </div>
                  )}
                </div>
                <div className="row-meta">
                  {isLightboxVideo && (
                    <button
                      className="apple-btn secondary"
                      type="button"
                      onClick={() =>
                        void handleOpenMediaExternal(lightboxAsset, lightboxVideoLocalPath)
                      }
                    >
                      {tr("系统播放器")}
                    </button>
                  )}
                  <button
                    className="apple-btn secondary"
                    type="button"
                    onClick={() => void handleToggleCategory(lightboxAsset)}
                  >
                    {isClutterCategory(lightboxAsset.category) ? tr("移回照片") : tr("标为杂图")}
                  </button>
                  <button
                    className="apple-btn primary"
                    type="button"
                    onClick={() => setLightboxAssetId(null)}
                  >
                    {tr("关闭 (Esc)")}
                  </button>
                </div>
              </div>
            </div>
          </div>
        );
      })()}

      {/* 安全移入废纸篓确认弹窗（绝不永久删除，随时可撤销恢复） */}
      {pendingCleanup && (
        <div className="sheet-backdrop" onClick={() => setPendingCleanup(null)}>
          <div className="apple-sheet cleanup-sheet" onClick={(e) => e.stopPropagation()}>
            <div className="sheet-head">
              <div className="cleanup-sheet-head">
                <h2>{pendingCleanup.title}</h2>
                {pendingCleanup.strategyBadge && (
                  <span className="pill info">{pendingCleanup.strategyBadge}</span>
                )}
              </div>
              <button className="sheet-close" onClick={() => setPendingCleanup(null)}>
                ✕
              </button>
            </div>
            <div className="sheet-note">
              {tr("将把")} <strong>{pendingCleanup.items.length}</strong> {tr("份冗余副本（共")}{" "}
              <strong>{formatBytes(pendingCleanup.totalBytes)}</strong>{tr("）移入 macOS 废纸篓 / 同盘可恢复隔离区。")}
              <div style={{ marginTop: 6 }}>
                {tr("• 每组选中的主原件会先校验存在且完好，")}<strong>{tr("绝不会被触碰")}</strong>{tr("。")}<br />
                {tr("• 绝不执行永久删除，清理后可随时在页面底部点击「撤销恢复」一键放回原处。")}
              </div>
              {pendingCleanup.note && (
                <div style={{ marginTop: 8, color: "var(--accent)" }}>
                  • {pendingCleanup.note}
                </div>
              )}
              {pendingCleanup.previewItems && pendingCleanup.previewItems.length > 0 && (
                <div className="cleanup-preview-list">
                  {pendingCleanup.previewItems.slice(0, 12).map((item, idx) => (
                    <div className="cleanup-preview-row" key={`${item.uri}-${idx}`}>
                      <div className="cleanup-preview-main">
                        <div className="cleanup-preview-name" title={item.name}>
                          {item.name}
                        </div>
                        <div className="cleanup-preview-path mono" title={item.uri}>
                          {item.uri}
                        </div>
                        {item.keepSummary && (
                          <div className="cleanup-preview-keep mono" title={item.keepSummary}>
                            {item.keepSummary}
                          </div>
                        )}
                      </div>
                      <span className="cleanup-preview-size">{formatBytes(item.sizeBytes)}</span>
                    </div>
                  ))}
                  {pendingCleanup.previewItems.length > 12 && (
                    <div className="cleanup-preview-more">
                      {tr("+ 另有 {0} 份", pendingCleanup.previewItems.length - 12)}
                    </div>
                  )}
                </div>
              )}
            </div>
            <div className="sheet-actions">
              <button
                className="apple-btn secondary"
                type="button"
                onClick={() => setPendingCleanup(null)}
              >
                {tr("取消")}
              </button>
              <button
                className="apple-btn primary"
                type="button"
                onClick={() => void handleConfirmCleanup()}
                disabled={busy || runningCleanupJobs.length > 0}
              >
                {busy ? tr("正在加入后台队列...") : tr("确认移入废纸篓")}
              </button>
            </div>
          </div>
        </div>
      )}

      {/* 首次启动授权提醒与全局配置向导 */}
      {showOnboarding && (
        <div className="sheet-backdrop" onClick={finishOnboarding}>
          <div className="apple-sheet onboarding-sheet" onClick={(e) => e.stopPropagation()}>
            <div className="sheet-head">
              <div className="onboarding-title-wrap">
                <span className="onboarding-badge"><BrandLogo size={32} /></span>
                <h2>{tr("欢迎使用 HomeRoll · 权限检查与全局配置")}</h2>
              </div>
              <button className="sheet-close" onClick={finishOnboarding}>
                ✕
              </button>
            </div>

            <div className="sheet-note">
              {tr("HomeRoll 严格遵循")} <strong>{tr("源目录只读、绝不私自删原图")}</strong>{tr("。首次使用建议先完成系统权限检查与基础偏好设置，后续可随时在左下角「设置与权限 (⌘,)」补检授权。")}
            </div>

            <div className="inset-list">
              <div className="list-row">
                <div className="row-main">
                  <div className="row-title">{tr("1. Mac 苹果相册权限（PhotoKit 只读）")}</div>
                  <div className="row-sub">{tr("允许后即可安全索引系统相册并与外接硬盘、云盘照片去重。")}</div>
                </div>
                <div className="row-meta">
                  <span className={`pill ${photosStatusMeta(permissions?.photos_status ?? appleAuthStatus).tone}`}>
                    {photosStatusMeta(permissions?.photos_status ?? appleAuthStatus).label}
                  </span>
                  {(permissions?.photos_status ?? appleAuthStatus) === "not_determined" ? (
                    <button
                      className="mini-btn primary-lite"
                      onClick={() => void handleRequestApplePhotosPermission()}
                      disabled={busy}
                    >
                      {tr("请求授权")}
                    </button>
                  ) : (permissions?.photos_status ?? appleAuthStatus) === "denied" ||
                    (permissions?.photos_status ?? appleAuthStatus) === "restricted" ? (
                    <button
                      className="mini-btn primary-lite"
                      onClick={() => void handleOpenPrivacyPane("Privacy_Photos")}
                    >
                      {tr("系统设置开启")}
                    </button>
                  ) : null}
                </div>
              </div>

              <div className="list-row">
                <div className="row-main">
                  <div className="row-title">{tr("2. 本机照片目录与外接硬盘读取")}</div>
                  <div className="row-sub">
                    {tr("图片目录：")}{permissions?.pictures_readable ? tr("正常") : tr("需授权")} {tr("· 外接盘：")}
                    {permissions?.volumes_readable ? tr("正常") : tr("需授权")}
                  </div>
                </div>
                <div className="row-meta">
                  <span className={`pill ${permissions?.pictures_readable && permissions?.volumes_readable ? "ok" : "warn"}`}>
                    {permissions?.pictures_readable && permissions?.volumes_readable ? tr("就绪") : tr("待检查")}
                  </span>
                  <button
                    className="mini-btn"
                    onClick={() => void handleOpenPrivacyPane("Privacy_FilesAndFolders")}
                  >
                    {tr("隐私设置")}
                  </button>
                </div>
              </div>

              <div className="list-row">
                <div className="row-main">
                  <div className="row-title">{tr("3. 自动增量扫描与设备标识")}</div>
                  <div className="row-sub">{tr("定期自动扫描本地新增照片，并标识本机用于家庭多端同步。")}</div>
                </div>
                <div className="row-meta">
                  <input
                    className="apple-input compact-input"
                    value={globalSettings.deviceName}
                    onChange={(e) => {
                      updateGlobalSettings({ deviceName: e.target.value });
                      setCloudDevice(e.target.value);
                    }}
                    placeholder={tr("本机名称")}
                  />
                  <button
                    className={`mini-btn ${globalSettings.autoScanEnabled ? "active-toggle" : ""}`}
                    onClick={toggleAutoScan}
                  >
                    {globalSettings.autoScanEnabled ? tr("自动扫描：开") : tr("自动扫描：关")}
                  </button>
                </div>
              </div>
            </div>

            <div className="sheet-actions">
              <button
                className="apple-btn secondary"
                type="button"
                onClick={() => void runPermissionCheck(true)}
                disabled={checkingPerms}
              >
                {checkingPerms ? tr("检测中...") : tr("重新检测状态")}
              </button>
              <button
                className="apple-btn primary"
                type="button"
                onClick={() => {
                  finishOnboarding();
                  navigateTab("overview", true);
                }}
              >
                {tr("完成配置并进入输入源")}
              </button>
            </div>
          </div>
        </div>
      )}

      {/* Google / Chrome 风格分组快捷键速查表 (⌘/ 或 ?) */}
      <ShortcutsDialog
        open={showShortcuts}
        onClose={() => setShowShortcuts(false)}
        singleKeyEnabled={singleKeyShortcuts}
        onToggleSingleKey={handleToggleSingleKeyShortcuts}
        onRunSuggestedAction={handleRunSuggestedAction}
        onOpenShortcutSettings={() => {
          setShowShortcuts(false);
          openSettings("shortcuts");
        }}
      />
    </div>
  );
}
