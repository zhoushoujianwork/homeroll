import { version, build, min_macos } from "../../version.json";
import { TimelineBrowser } from "./TimelineBrowser";
import { allPhotos, captureDay, type TimeFrame } from "./timelineDates";
import { dismissFixturePreview, fixturePreview, isAlbumCapture, prepareFixturePreview, type PreviewTarget, validateFixture, waitForCapture } from "./quietCapture";
import { SimilarCompare } from "./SimilarCompare";
import { SimilarPreferenceDialog, type PreferenceChoice } from "./similarPreference";
import { CommandPalette } from "./CommandPalette";
import { changeFont } from "./fontZoom";
import { clearOptions } from "./rememberedOptions";
import { isVideoAsset } from "./mediaKind.ts";
import { LivePhotoBadge, LivePhotoControls } from "./LivePhoto";
import { PhotoLocations } from "./PhotoLocations";
import { CleanupPreviewList, CopyTraceDialog, type TraceSelection } from "./CopyTraceDialog";
import { burstItem, exactPreview, selectedCopy, type PreviewRow } from "./duplicateReview";
import { ArchivePanel, FamilyCloud, type ArchivePane } from "./ArchivePanel";
import { OriginalLibrarySetting, RestoreOriginalBar } from "./RestoreOriginalBar";
import { CloudPreviewBar } from "./CloudPreviewBar";
import { YikeSheet } from "./YikeSheet";
import { GooglePhotosSheet } from "./GooglePhotosSheet";
import "./cloudPreview.css";
import { ArchivePill } from "./ArchiveActivity";
import { AdvisorActivity } from "./AdvisorActivity";
import { PhonePrompt } from "./PhonePrompt";
import { MemberPairingDialog } from "./MemberPairingDialog";
import { MobileCompanionPanel, QrCodeIcon, SmartphoneIcon } from "./MobileCompanionPanel";
import { mobileReceiverLabel, mobileReceiverTone, useMobileReceiver } from "./useMobileReceiver";
import { useArchive } from "./useArchive";
import {SourceConnection, providers} from "./SourceConnection";
import { S3CredentialsBar } from "./S3CredentialsBar";
import { hasSavedVaultForCloud } from "./s3Credentials";
import type {ArchiveCloud} from "./api";
import { archiveSources, cloudKey, normalizedCloud, sourceLocation, archiveMessage, formatBytes, formatBudgetBytes, hasCloud, hasKeys, matchingVolume } from "./archive";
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
  Asset,
  BurstStack,
  CleanupActionItem,
  CleanupLog,
  CleanupPlan,
  CloudPreviewStatus,
  DedupeCluster,
  DedupeOverviewResponse,
  getCoreBase,
  GooglePhotosStatus,
  HarnessReport,
  HarnessStatus,
  LedgerSummary,
  Member,
  LocalCandidate,
  SavedAIConfig,
  ScanJob,
  setCoreBase,
  SimilarCluster,
  StorageVolume,
  TagListResponse,
  TagSummary,
  UpdateState,
} from "./api";
import {
  assetMatchesSource,
  compactOriginDir,
  compactSourceLabel,
  distinctOrigins,
  extraOriginCount,
  formatOriginTooltip,
  primaryOrigin,
  sourceIconKind,
} from "./provenance";
import { PhotoPrinting } from "./PhotoPrinting";
import { WorkspaceAlbum } from "./WorkspaceAlbum";
import { SourceScope, scopeLabel } from "./SourceScope";
import { SourcesWorkspace, type SourcesSubView } from "./SourcesWorkspace";
import { DedupeWorkspace, type DedupeSubView } from "./DedupeWorkspace";
import { BatchSelectionBar, type BatchSelectionAction } from "./BatchSelectionBar";
import { computeRangeSelection } from "./marqueeSelect";
import { useMarqueeSelect } from "./useMarqueeSelect";
import { CleanupHistoryRow } from "./CleanupHistoryRow";
import { filterExactClustersBySource, insightPage, insightPageSize } from "./dedupePolicy";
import {
  canAttemptMediaPreview,
  cloudPlaceholderState,
  cloudTierShortLabel,
  hasLocalCompanionOrigin,
  isS3URI,
  isWarmupPreviewJob,
  parseRestoreStatus,
  restorePreferences,
  restoreTierLabel,
} from "./cloudPreview";
import { isColdStorageClass } from "./s3Align";
import { s3LifecycleErrorMessage } from "./s3Lifecycle";
import {
  BrandLogo,
  IconArchiveCheck,
  IconCopy,
  IconDrive,
  IconExternalLink,
  IconPhotos,
  IconPrinter,
  IconPlay,
  IconPlus,
  IconRefresh,
  IconSettings,
  IconShield,
  IconSparkles,
  IconStack,
  IconSync,
  SourceKindIcon,
  IconTag,
  IconTerminal,
  IconUsers,
} from "./icons";
import { OllamaPanel, useOllama } from "./OllamaPanel";
import { PhotoReviewPanel, usePhotoReview } from "./PhotoReviewPanel";
import { DiscoveryPanel, useIndexBuild } from "./DiscoveryPanel";
import { LOCAL_OLLAMA_URL } from "./ollama";
import { CaptureInfo, ExploreIcon, PhotoExplorer, useExplorer } from "./PhotoExplore";
import {
  directVideoPlaceholder, drillInto, exploreParams, photoDate, type PhotoGroup,
} from "./explore";
import { burstWithPick, currentJob, reconcileJobs, removeFromBursts } from "./libraryRefresh";
import {
  loadSingleKeyShortcutsEnabled,
  resolveShortcut,
  globalCommand,
  type ShortcutCommand,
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

type Tab = "timeline" | "printing" | "explore" | "dedupe" | "overview" | "plan" | "family" | "mobile" | "ai" | "ai_search" | "settings";
const QuickPhotoSearch = React.lazy(() => import("./QuickPhotoSearch").then(m => ({ default: m.QuickPhotoSearch })));
const showsAIBeta = (info: AppInfo) => info.channel === "dev" || info.channel === "beta";

function isAIBetaTab(tab: string | undefined) {
  return tab === "ai_search";
}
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

interface GlobalSettings extends ReturnType<typeof restorePreferences> {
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

function loadGlobalSettings(hidden: boolean): GlobalSettings {
  const defaults: GlobalSettings = {
    ...restorePreferences(),
    onboardingCompleted: false,
    autoScanEnabled: true,
    autoScanMinutes: 10,
    autoDiscoverOnLaunch: true,
    collapseBursts: true,
    hideArchived: false,
    appleAutoConnectOptOut: false,
    applePhotosLimit: 5000,
    deviceName: "mac-studio",
    defaultArchiveDir: "/Volumes/1TB/RollMori-Archive",
    aiBaseUrl: LOCAL_OLLAMA_URL,
    aiApiKey: "",
    aiModel: "qwen2.5vl:7b",
    aiSendThumbnails: false,
  };
  if (hidden) return { ...defaults, onboardingCompleted: true, autoScanEnabled: false,
    autoDiscoverOnLaunch: false, appleAutoConnectOptOut: true, defaultArchiveDir: "" };
  try {
    const raw = window.localStorage.getItem(SETTINGS_STORAGE_KEY);
    if (!raw) return defaults;
    const parsed = JSON.parse(raw) as Partial<GlobalSettings>;
    return { ...defaults, ...parsed, ...restorePreferences(parsed.restoreDays, parsed.restoreTier) };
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
    key_hint: "前往阿里云百炼网页登录并创建 API Key，回到此处粘贴即可使用（RollMori 仅在本地保存 Key，绝不经手账号密码）。",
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
    title: "Google Photos",
    subtitle: "OAuth 在线选图导入（Picker API）、相册归档上传与 Takeout 全量导入",
    tag: "双向接入",
    accent: "#34c759",
  },
];

const DEFAULT_TILE_SIZE = 160;
const MIN_TILE_SIZE = 104;
const MAX_TILE_SIZE = 280;

const PRESET_QUICK_TAGS = ["收藏", "证件", "票据账单", "重要原片", "家人", "旅行"];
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
  storageClass,
  restoreStatus,
  previewCached,
  cloudPreviewEnabled = false,
  cloudPreviewRevision = 0,
  hasLocalCompanion = false,
}: {
  replicaId?: string;
  name?: string;
  uri?: string;
  mediaType?: string;
  highRes?: boolean;
  appleAuthorized?: boolean;
  storageClass?: string;
  restoreStatus?: string;
  previewCached?: boolean;
  cloudPreviewEnabled?: boolean;
  cloudPreviewRevision?: number;
  hasLocalCompanion?: boolean;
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
  }, [replicaId, uri, previewCached, cloudPreviewEnabled, cloudPreviewRevision]);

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
        draggable={false}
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

  const showImg =
    !failed &&
    Boolean(replicaId) &&
    canAttemptMediaPreview({
      mediaType,
      name,
      uri,
      storageClass,
      restoreStatus,
      previewCached,
      cloudPreviewEnabled,
      hasLocalCompanion,
    });
  if (showImg && replicaId) {
    const baseSrc = api.mediaFileURL(replicaId);
    const imgSrc =
      isS3URI(uri) && cloudPreviewRevision > 0 ? `${baseSrc}&rev=${cloudPreviewRevision}` : baseSrc;
    const imgEl = (
      <img
        className="thumb-img"
        src={imgSrc}
        alt={name || "photo"}
        draggable={false}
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
  const cloudState = cloudPlaceholderState({
    uri,
    name,
    mediaType,
    storageClass,
    restoreStatus,
    previewCached,
    cloudPreviewEnabled,
  });
  if (cloudState) {
    return (
      <div ref={hostRef} className={`thumb-placeholder cloud-placeholder tone-${cloudState.tone}`}>
        <span className="thumb-cloud-icon" aria-hidden="true">
          {cloudState.isCold ? (
            <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round">
              <path d="M12 2v20M4.93 7l14.14 10M19.07 7L4.93 17" />
            </svg>
          ) : (
            <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round">
              <path d="M6 19a4.5 4.5 0 0 1-.9-8.9A7 7 0 0 1 19 11a4 4 0 0 1 0 8Z" />
            </svg>
          )}
        </span>
        <span className="thumb-cloud-state">{cloudState.stateLabel}</span>
        <span className="thumb-cloud-sub">{cloudState.subLabel}</span>
      </div>
    );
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
          target.tagName === "SUMMARY" ||
          target.tagName === "A" ||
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
    window.addEventListener("keydown", onKeyDown, true);
    return () => window.removeEventListener("keydown", onKeyDown, true);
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

function preferTimeCover(a: Asset) {
  return !isS3URI(a.canonical_uri) || !!a.preview_cached || hasLocalCompanionOrigin(a);
}

export function App() {
  const [native, setNative] = useState<AppInfo>();
  useEffect(() => {
    if (!isTauriRuntime()) return;
    let stopped = false;
    let timer: number | undefined;
    const connect = async () => {
      try {
        const info = await invoke<AppInfo>("app_info");
        if (stopped) return;
        validateFixture(info);
        setCoreBase(info.core_url);
        setNative(info);
      } catch (error) {
        console.error("RollMori runtime metadata unavailable", error);
        if (!stopped) timer = window.setTimeout(connect, 800);
      }
    };
    void connect();
    return () => { stopped = true; window.clearTimeout(timer); };
  }, []);
  // Resolve isolation before any hooks can probe the default Core or permissions.
  if (isTauriRuntime() && !native) return null;
  return <Desktop native={native} />;
}

function Desktop({ native }: { native?: AppInfo }) {
  const hidden = !!native?.verify_hidden;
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
    () => native ? native.channel === "dev" || !!native.prerelease : document.title.includes("Dev") || Boolean(import.meta.env.DEV)
  );
  const [appInfo] = useState<AppInfo>(() => {
    if (native) return native;
    const dev = document.title.includes("Dev") || Boolean(import.meta.env.DEV);
    return {
      name: dev ? "RollMori Dev" : "RollMori",
      version,
      build,
      channel: dev ? "dev" : "release",
      prerelease: dev,
      bundle_id: dev ? "com.homeroll.app.dev" : "com.homeroll.app",
      bundle_path: "",
      os_version: "",
      platform: "darwin-aarch64",
      min_macos,
      core_url: getCoreBase(),
      core_reachable: false,
    };
  });
  const appInfoRef = useRef<AppInfo>(appInfo);
  const aiBeta = showsAIBeta(appInfo);
  const [aiExpanded, setAIExpanded] = useState(true);
  const [indexedSearch, setIndexedSearch] = useState(false);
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
  const externalSummary = useMemo(() => {
    if (!summary) return null;
    const sources = (summary.sources ?? []).filter(s => s.id !== summary.library?.source_id);
    return { ...summary, sources, sources_count: sources.length };
  }, [summary]);
  const [assets, setAssets] = useState<Asset[]>([]);
  const [groupRevision, setGroupRevision] = useState(0);
  // The ledger counts backup resources. The sidebar counts gallery entries.
  const [galleryCount, setGalleryCount] = useState<number | null>(null);
  useEffect(() => {
    if (!coreOnline || summary?.assets_count == null) return;
    const controller = new AbortController();
    const { signal } = controller;
    void api.photoGroups("year", "", signal, { countsOnly: true }).then(({ total }) => {
      if (!signal.aborted) setGalleryCount(total);
    }).catch(() => {
      if (!signal.aborted) setGalleryCount(null);
    });
    return () => controller.abort();
  }, [coreOnline, summary?.assets_count, groupRevision]);
  const [toast, setToast] = useState<string>("");
  const [busy, setBusy] = useState(false);
  const [jobs, setJobs] = useState<ScanJob[]>([]);
  const [cleanupLogs, setCleanupLogs] = useState<CleanupLog[]>([]);
  const [keepOverrides, setKeepOverrides] = useState<Record<string, string>>({});
  const [traceSelection, setTraceSelection] = useState<TraceSelection | null>(null);
  const [pendingCleanup, setPendingCleanup] = useState<{
    title: string;
    items: CleanupActionItem[];
    totalBytes: number;
    note?: string;
    strategyBadge?: string;
    previewItems?: PreviewRow[];
  } | null>(null);
  const [dismissedAdvice, setDismissedAdvice] = useState<ReadonlySet<string>>(() => new Set());
  const [stoppingAdvice, setStoppingAdvice] = useState<ReadonlySet<string>>(() => new Set());
  const appliedBurstAdvice = useRef("");
  const [aiBusy, setAiBusy] = useState(false);
  const [aiProviders, setAiProviders] = useState<AIProviderPreset[]>(FALLBACK_AI_PROVIDERS);
  const [selectedProviderId, setSelectedProviderId] = useState<string>(() =>
    inferAIProviderId(FALLBACK_AI_PROVIDERS, { base_url: loadGlobalSettings(hidden).aiBaseUrl })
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
  const mcpToolCount = harnessReport?.mcp_tool_count ?? 35;
  const [harnessBusyId, setHarnessBusyId] = useState<string | null>(null);
  const [showManualMcpCode, setShowManualMcpCode] = useState(false);
  const [mcpFormat, setMcpFormat] = useState<"toml" | "json">("toml");
  const mcpSectionRef = useRef<HTMLDivElement | null>(null);
  const providerSectionRef = useRef<HTMLDivElement | null>(null);
  const lastLiveRefreshRef = useRef<number>(0);
  const lastAutoArchiveRefreshRef = useRef<number>(0);
  const finishedCleanupRef = useRef("");

  // Filters, search, tags, zoom & overlays
  const [timelineFilter, setTimelineFilter] = useState<"all" | "bursts" | "tags" | "clutter">("all");
  const [selectedSourceId, setSelectedSourceId] = useState<string>("");
  const [tagData, setTagData] = useState<TagListResponse | null>(null);
  const [activeTag, setActiveTag] = useState<string | null>(null);
  const [querySource, setQuerySource] = useState("");
  const [queryAssets, setQueryAssets] = useState<Asset[] | null>(null);
  const [queryLoading, setQueryLoading] = useState(false);
  const [queryRefreshTick, setQueryRefreshTick] = useState(0);
  const [customTagInput, setCustomTagInput] = useState("");
  const [tagSaving, setTagSaving] = useState(false);
  const searchReqIdRef = useRef(0);
  const prevActiveTagRef = useRef<string | null>(null);
  const prevSourceIdRef = useRef<string>("");
  const scrollMainRef = useRef<HTMLElement | null>(null);
  const [activeBurstId, setActiveBurstId] = useState<string | null>(null);
  const [activeBurstIndex, setActiveBurstIndex] = useState(0);
  const [dedupeSubView, setDedupeSubView] = useState<DedupeSubView>("exact");
  const [dedupeSourceId, changeDedupeSource] = useState<string>("");
  const [dedupeInsightCategory, changeInsightCategory] = useState<string>("");
  const [insightOffset, setInsightOffset] = useState(0);

  function setDedupeSourceId(id: string) {
    changeDedupeSource(id);
    setInsightOffset(0);
  }

  function setDedupeInsightCategory(category: string) {
    changeInsightCategory(category);
    setInsightOffset(0);
  }
  const [skippedDedupeAssets, setSkippedDedupeAssets] = useState<Set<string>>(() => new Set());
  const [selectedTimelineIds, setSelectedTimelineIds] = useState<Set<string>>(() => new Set());
  const timelineAnchorRef = useRef<string | null>(null);
  const [compareCluster, setCompareCluster] = useState<SimilarCluster | null>(null);
  const [preferenceChoice, setPreferenceChoice] = useState<PreferenceChoice | null>(null);
  function chooseSimilar(cluster: SimilarCluster, id: string) {
    setCompareCluster(null);
    setPreferenceChoice({ cluster, assetId: id === cluster.preferred_asset_id ? "" : id });
  }
  const [selectedExactGroupIds, setSelectedExactGroupIds] = useState<Set<string>>(() => new Set());
  const exactAnchorRef = useRef<string | null>(null);
  const [selectedDiscardedIds, setSelectedDiscardedIds] = useState<Set<string>>(() => new Set());
  const discardedAnchorRef = useRef<string | null>(null);
  const [discardedAssets, setDiscardedAssets] = useState<Asset[]>([]);
  const [discardedLoading, setDiscardedLoading] = useState(false);
  const [discardedReady, setDiscardedReady] = useState(false);
  const [discardedRefreshTick, setDiscardedRefreshTick] = useState(0);
  const [dedupeOverview, setDedupeOverview] = useState<DedupeOverviewResponse | null>(null);
  const [dedupeOverviewLoading, setDedupeOverviewLoading] = useState(false);
  const [dedupeOverviewError, setDedupeOverviewError] = useState("");
  const [dedupeOverviewRetry, setDedupeOverviewRetry] = useState(0);
  const [dedupeMode, setDedupeMode] = useState<"exact" | "similar">("exact");
  const [searchQuery, setSearchQuery] = useState("");
  const [tileSize, setTileSize] = useState(DEFAULT_TILE_SIZE);
  const groups = useLibraryGroups(groupRevision, tab, dedupeMode, timelineFilter);
  const { items: clusters } = groups.exact;
  const { items: similarClusters } = groups.similar;
  const { items: burstStacks } = groups.bursts;
  const [captureRestore, setCaptureRestore] = useState<"restore_settings" | "restore_preview" | null>(null);
  const [captureOSS, setCaptureOSS] = useState(false);
  const captureView = useRef<(target?: string) => boolean>(() => false);
  const compareReady = useRef<SimilarCluster | undefined>(undefined);
  const activeCapture = useRef("");
  React.useLayoutEffect(() => {
    compareReady.current = groups.similar.ready ? similarClusters[0] : undefined;
    captureView.current = target => {
      if (!coreOnline || !summary) return false;
      if (target === "printing") {
        if (tab !== "printing" || !document.querySelector('.photo-print[aria-busy="false"]')) return false;
        if (!hidden) return true;
        const first = document.querySelector<HTMLInputElement>('.print-list input:enabled');
        if (!first) return true;
        if (!document.querySelector(".print-list input:checked")) {
          first.click();
          return false;
        }
        const preview = document.querySelector<HTMLImageElement>(".print-list label:has(input:checked) img");
        return !!preview?.complete && preview.naturalWidth > 0;
      }
      if (hidden && target === "overview") {
        return tab === "overview" && sourcesView === "board" &&
          !!document.querySelector(".src-workspace[data-health-ready=true]");
      }
      if (target === "restore_settings" || target === "restore_preview") {
        if (!hidden || tab !== "overview" || captureRestore !== target) return false;
        const section = document.querySelector(target === "restore_settings" ? "#restore-days" : ".restore-summary");
        section?.scrollIntoView({ block: "center", behavior: "instant" });
        return !!section;
      }
      if (target === "yike_login" || target === "google_login") {
        const kind = target === "yike_login" ? "yike" : "takeout";
        return hidden && tab === "overview" && activeSheet === kind &&
          !!document.querySelector("dialog.source-dialog[open]");
      }
      if (target === "sources_config" || target === "discover_sources") {
        if (!hidden || tab !== "overview") return false;
        const card = document.querySelector(".src-discover-card");
        if (target === "discover_sources") return !!document.querySelector(".discover-modal-sheet .discover-check");
        card?.scrollIntoView({ block: "center", behavior: "instant" });
        return !!card && !discoverModalOpen;
      }
      if (target === "oss_wizard") {
        const section = document.querySelector(".s3-wizard-sheet .s3-mode-cards");
        section?.scrollIntoView({ block: "center", behavior: "instant" });
        return !!section;
      }
      if (isAlbumCapture(target)) {
        return hidden && tab === "timeline" && !!document.querySelector("[data-workspace-open]");
      }
      if (target === "dedupe_batch") return hidden && tab === "dedupe" && dedupeSubView === "history";
      if (target === "dedupe_compare" || target === "dedupe_similar") {
        if (tab !== "dedupe" || dedupeSubView !== "similar") return false;
      } else if (target === "dedupe_cloud") {
        if (tab !== "dedupe" || dedupeSubView !== "insights" || dedupeInsightCategory !== "cloud_intra_dup") return false;
      } else if (target === "settings") {
        return !!settingsSection;
      } else if (target && target !== "ai_models") {
        const expected = target === "explore_places" ? "explore"
          : target === "timeline_bursts" || target === "timeline_tags" ? "timeline" : target;
        if (tab !== expected) return false;
      }
      if (target === "plan") return !!document.querySelector(".archive-tiers[data-ready=true] fieldset:not(:disabled)");
      if (tab !== "dedupe") return true;
      if (dedupeSubView === "similar") return groups.similar.ready &&
        (!similarClusters.length || !!document.querySelector(".dd-similar-item"));
      if (dedupeSubView === "insights") return !dedupeOverviewLoading && !dedupeOverviewError &&
        dedupeOverview?.category === dedupeInsightCategory && dedupeOverview?.source_id === dedupeSourceId;
      return dedupeSubView !== "exact" || groups.exact.ready;
    };
  });
  const [previewRequest, setPreviewRequest] = useState<AbortController | null>(null);
  useEffect(() => () => previewRequest?.abort(), [previewRequest, tab, dedupeMode, groupRevision]);

  function handleDedupeSubViewChange(next: DedupeSubView) {
    setDedupeSubView(next);
    setDedupeMode(next === "similar" ? "similar" : "exact");
  }

  function handleToggleSkipDedupeAsset(assetId: string) {
    setSkippedDedupeAssets((prev) => {
      const next = new Set(prev);
      if (next.has(assetId)) next.delete(assetId);
      else next.add(assetId);
      return next;
    });
  }

  useEffect(() => {
    if (!coreOnline || tab !== "dedupe") return;
    let cancelled = false;
    setDedupeOverviewLoading(true);
    setDedupeOverviewError("");
    void api
      .dedupeOverview({
        source_id: dedupeSourceId || undefined,
        category: dedupeInsightCategory || undefined,
        limit: insightPageSize,
        offset: insightOffset,
      })
      .then((res) => {
        if (cancelled) return;
        const page = insightPage(res, dedupeInsightCategory);
        if (res.source_id !== dedupeSourceId ||
            (page.supported && (res.category !== dedupeInsightCategory || page.offset !== insightOffset))) {
          throw new Error(tr("返回的明细与当前筛选或页码不符，请重试。"));
        }
        // A rescan can remove an entire page. A previous Core version always returns page one.
        if (insightOffset > page.last) {
          setInsightOffset(page.last);
          return;
        }
        if (!page.count && page.total) throw new Error(tr("索引已变化，请重试。"));
        setDedupeOverview(page.supported ? res : { ...res, category: dedupeInsightCategory, offset: undefined });
        setDedupeOverviewLoading(false);
      })
      .catch((err) => {
        if (!cancelled) {
          setDedupeOverviewError(err instanceof Error ? err.message : String(err));
          setDedupeOverviewLoading(false);
        }
      });
    return () => {
      cancelled = true;
    };
  }, [
    coreOnline,
    tab,
    groupRevision,
    dedupeSourceId,
    dedupeInsightCategory,
    insightOffset,
    dedupeOverviewRetry,
  ]);

  useEffect(() => {
    if (!dedupeSourceId || !summary?.sources) return;
    if (!summary.sources.some((s) => s.id === dedupeSourceId)) {
      setDedupeSourceId("");
    }
  }, [dedupeSourceId, summary?.sources]);

  useEffect(() => {
    setSkippedDedupeAssets((prev) => {
      if (prev.size === 0) return prev;
      const validIds = new Set(clusters.map((c) => c.asset_id));
      let changed = false;
      const next = new Set<string>();
      for (const id of prev) {
        if (validIds.has(id)) next.add(id);
        else changed = true;
      }
      return changed ? next : prev;
    });
    setSelectedExactGroupIds((prev) => {
      if (prev.size === 0) return prev;
      const validIds = new Set(clusters.map((c) => c.asset_id));
      let changed = false;
      const next = new Set<string>();
      for (const id of prev) {
        if (validIds.has(id)) next.add(id);
        else changed = true;
      }
      return changed ? next : prev;
    });
  }, [clusters]);

  useEffect(() => {
    if (!coreOnline || (tab !== "dedupe" && discardedRefreshTick === 0)) return;
    const controller = new AbortController();
    setDiscardedLoading(true);
    void api
      .assets(
        {
          limit: 300,
          tag: "待清理",
          source_id: dedupeSourceId || undefined,
        },
        controller.signal
      )
      .then((res) => {
        if (controller.signal.aborted) return;
        const list = res.assets ?? [];
        setDiscardedAssets(list);
        setDiscardedReady(true);
        setSelectedDiscardedIds((prev) => {
          if (prev.size === 0) return prev;
          const valid = new Set(list.map((a) => a.id));
          let changed = false;
          const next = new Set<string>();
          for (const id of prev) {
            if (valid.has(id)) next.add(id);
            else changed = true;
          }
          return changed ? next : prev;
        });
      })
      .catch(() => {})
      .finally(() => {
        if (!controller.signal.aborted) setDiscardedLoading(false);
      });
    return () => controller.abort();
  }, [coreOnline, tab, dedupeSubView, dedupeSourceId, groupRevision, discardedRefreshTick]);

  useEffect(() => {
    setSelectedTimelineIds(new Set());
    timelineAnchorRef.current = null;
  }, [tab, timelineFilter, activeTag, selectedSourceId]);

  useEffect(() => {
    setSelectedExactGroupIds(new Set());
    exactAnchorRef.current = null;
  }, [tab, dedupeSubView, dedupeSourceId]);

  useEffect(() => {
    setSelectedDiscardedIds(new Set());
    discardedAnchorRef.current = null;
  }, [tab, dedupeSubView, dedupeSourceId]);
  const [lightboxAssetId, setLightboxAssetId] = useState<string | null>(null);
  const [directLightboxAsset, setDirectLightboxAsset] = useState<Asset | null>(null);
  const directExploreAssetCtrlRef = useRef<AbortController | null>(null);
  const [lightboxVideoLocalPath, setLightboxVideoLocalPath] = useState<string | undefined>(undefined);
  const [paletteOpen, setPaletteOpen] = useState(false);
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
  const [discoverModalOpen, setDiscoverModalOpen] = useState(false);
  const [selectedCandidates, setSelectedCandidates] = useState<Record<string, boolean>>({});
  const [globalSettings, setGlobalSettings] = useState<GlobalSettings>(() => loadGlobalSettings(hidden));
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
  const [timePath, setTimePath] = useState<TimeFrame[]>([]);
  const timeFocus = useRef<string | null>(null);
  const browseTime = tab === "timeline" && timelineFilter === "all";
  const frame = browseTime ? timePath.at(-1) ?? allPhotos : allPhotos;
  const dayFilter = frame.view === "all" ? frame.prefix : undefined;
  function changeTime(path: TimeFrame[], drillKey?: string) {
    setSelectedTimelineIds(new Set());
    timelineAnchorRef.current = null;
    timeFocus.current = drillKey ? "[data-time-back]" : null;
    setTimePath(drillKey ? [...timePath, ...path] : path);
  }
  function backTime() {
    changeTime(timePath.slice(0, -1));
    timeFocus.current = frame.prefix ? `[data-time-bucket="${frame.prefix}"]` : '[data-time-view="all"]';
  }
  React.useLayoutEffect(() => {
    setTimePath([]);
    timeFocus.current = null;
  }, [searchQuery, activeTag, selectedSourceId, globalSettings.hideArchived]);
  const pageKey =
    tab === "timeline"
      ? `${tab}:${timelineFilter}:${selectedSourceId}:${frame.view}:${frame.prefix ?? ""}`
      : tab === "dedupe"
      ? `${tab}:${dedupeSubView}:${dedupeSourceId}:${dedupeInsightCategory}`
      : tab;
  const initialOffset = scrollPositions.current.get(pageKey) ?? 0;
  React.useLayoutEffect(() => {
    const main = scrollMainRef.current;
    if (!main) return;
    main.scrollTop = initialOffset;
    if (timeFocus.current) {
      main.querySelector<HTMLElement>(timeFocus.current)?.focus({ preventScroll: true });
      timeFocus.current = null;
    }
    const save = () => scrollPositions.current.set(pageKey, main.scrollTop);
    main.addEventListener("scroll", save, { passive: true });
    return () => main.removeEventListener("scroll", save);
  }, [pageKey]);
  React.useLayoutEffect(() => {
    scrollPositions.current.clear();
    scrollMainRef.current?.scrollTo({ top: 0 });
  }, [searchQuery, activeTag, selectedSourceId, globalSettings.hideArchived]);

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

  const [connection,setConnection] = useState<ArchiveCloud>({...providers[0],bucket:"",prefix:"",path_style:false});
  const [rememberKeys,setRememberKeys] = useState(true);
  const [s3AK,setS3AK] = useState("");
  const [s3SK,setS3SK] = useState("");
  const editing = activeSheet === "s3" ? cloudKey(connection) : "";
  useEffect(()=>{ if(activeSheet!=="s3"){setS3AK("");setS3SK("");} },[activeSheet]);
  function changeConnection(c:ArchiveCloud) {
    setConnection(c); setS3AK(""); setS3SK(""); setSheetError("");
  }

  const [googleStatusVersion, setGoogleStatusVersion] = useState(0);
  const [googlePhotosStatus, setGooglePhotosStatus] = useState<GooglePhotosStatus | null>(null);
  const [cloudPreviewStatus, setCloudPreviewStatus] = useState<CloudPreviewStatus | null>(null);
  const [cloudPreviewRevision, setCloudPreviewRevision] = useState(0);
  const [archivePane, setArchivePane] = useState<ArchivePane>("overview");
  const [openLifecyclePanel, setOpenLifecyclePanel] = useState(false);
  const { restoreTier, restoreDays } = globalSettings;
  const [sourcesView, setSourcesView] = useState<SourcesSubView>("board");

  const refreshCloudPreviewStatus = async () => {
    if (!coreOnline) return;
    try {
      const st = await api.getCloudPreviewStatus();
      setCloudPreviewStatus(st);
    } catch {
      // ignore when older core or offline
    }
  };

  useEffect(() => {
    if (!coreOnline) return;
    let active = true;
    void api.getCloudPreviewStatus().then((st) => {
      if (active) setCloudPreviewStatus(st);
    }).catch(() => {});
    return () => { active = false; };
  }, [coreOnline, tab, selectedSourceId]);

  useEffect(() => {
    if (!coreOnline || !cloudPreviewStatus?.enabled) return;
    const timer = window.setInterval(() => {
      void api.getCloudPreviewStatus().then(setCloudPreviewStatus).catch(() => {});
    }, 4500);
    return () => window.clearInterval(timer);
  }, [coreOnline, cloudPreviewStatus?.enabled]);

  useEffect(() => {
    if (!coreOnline) return;
    let active = true;
    if (hidden) return;
    void api.getGooglePhotosStatus().then((st) => {
      if (active) setGooglePhotosStatus(st);
    }).catch(() => {});
    return () => { active = false; };
  }, [coreOnline, googleStatusVersion]);

  // Plan, Aligned Storage & Family controls
  const [storageVolumes, setStorageVolumes] = useState<StorageVolume[]>([]);
  const [loadingVolumes, setLoadingVolumes] = useState(false);
  const archive = useArchive({
    jobs, editing,
    defaultFolder: globalSettings.defaultArchiveDir,
    onFolder: path => updateGlobalSettings({ defaultArchiveDir: path }),
    onSaved: scheduleRefresh,
    onJob: upsertJobState,
    notify: showToast,
  });
  const archiveConfig = archive.saved;
  const fixtureArchiveTarget = useRef("");
  React.useLayoutEffect(() => { fixtureArchiveTarget.current = hidden ? archiveConfig?.target_location ?? "" : ""; }, [hidden, archiveConfig]);
  const cloudSources = useMemo(()=>archiveSources(summary?.sources ?? [],archiveConfig?.cloud),[summary?.sources,archiveConfig?.cloud]);
  const storedKeys = archive.vault.cache.get(editing);
  const editingVaultMatches = hasSavedVaultForCloud(archive.s3Vault, connection);
  useEffect(() => {
    if (activeSheet === "s3" && coreOnline) {
      void archive.refreshS3Vault();
    }
  }, [activeSheet, coreOnline, archive.refreshS3Vault]);
  const { target_location: targetLoc, keep_one_source: keepOneSource } = archive.draft;
  const [postAlignCleanup, setPostAlignCleanup] = useState<CleanupPlan | null>(null);
  const [postAlignPreviewBusy, setPostAlignPreviewBusy] = useState<boolean>(false);
  const keepOneSourceRef = useRef(keepOneSource);
  keepOneSourceRef.current = keepOneSource;
  const targetLocRef = useRef(targetLoc);
  targetLocRef.current = targetLoc;
  const postAlignReqIdRef = useRef(0);
  const postAlignAutoLoadedKeyRef = useRef("");
  const [alignNudgeDismissed, setAlignNudgeDismissed] = useState(false);
  const [inviteMember, setInviteMember] = useState<Member | null>(null);
  const [newMemberName, setNewMemberName] = useState("");
  const [newMemberRole, setNewMemberRole] = useState("member");
  const [snapshotPath, setSnapshotPath] = useState("/tmp/rollmori-family-snapshot.json");
  const [cloudDevice, setCloudDevice] = useState(() => loadGlobalSettings(hidden).deviceName);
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

  const mobileReceiver = useMobileReceiver(coreOnline);
  const photoReview = usePhotoReview(coreOnline);
  const indexBuild = useIndexBuild(coreOnline);
  const ollama = useOllama(
    selectedProviderId === "ollama",
    coreOnline && !hidden,
    savedAIConfig,
    config => hydrateAIConfig(config, aiProvidersRef.current, true)
  );

  function reloadArchive() {
    void archive.reload().then(volumes => {
      if (volumes) setStorageVolumes(volumes);
    });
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
  const jobEvent = useRef(0);
  const jobsRead = useRef(0);
  const summaryRead = useRef(0);
  const refreshTimer = useRef<number | undefined>(undefined);
  const refreshTimerDue = useRef<number>(0);
  const mobileRefreshTimer = useRef<number | undefined>(undefined);
  const mobileRefreshDue = useRef<number>(0);
  const [initialPhotos, setInitialPhotos] = useState(true);
  const [initialClutter, setInitialClutter] = useState(true);
  const [photoError, setPhotoError] = useState("");

  function refreshJobs() {
    const id = ++jobsRead.current;
    const before = jobEvent.current;
    void api.listJobs().then(res => {
      if (jobsRead.current !== id) return;
      const arrived = jobEvent.current !== before;
      setJobs(prev => reconcileJobs(prev, res.jobs ?? [], arrived));
    }).catch(() => {});
  }

  function refreshExtras() {
    const id = ++extrasRead.current;
    refreshJobs();
    void api.cleanupLogs().then(res => {
      if (extrasRead.current === id) setCleanupLogs(res.logs ?? []);
    }).catch(() => {});
    if (hidden) {
      void archive.reload("fixture");
      return;
    }
    void api.harnesses(false).then(report => {
      if (extrasRead.current === id && report) setHarnessReport(report);
    }).catch(() => {});
    reloadArchive();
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
      refreshTimerDue.current = 0;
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
  // Coalesce high-frequency bursts while allowing snappier user-initiated events to preempt.
  function scheduleRefresh(delayMs = 90) {
    const due = Date.now() + delayMs;
    if (refreshTimer.current !== undefined) {
      if (due >= refreshTimerDue.current) return;
      window.clearTimeout(refreshTimer.current);
    }
    refreshTimerDue.current = due;
    refreshTimer.current = window.setTimeout(() => {
      refreshTimer.current = undefined;
      refreshTimerDue.current = 0;
      void refreshAll();
    }, delayMs);
  }

  function scheduleMobileRefresh(delayMs = 600) {
    const due = Date.now() + delayMs;
    if (mobileRefreshTimer.current !== undefined) {
      if (due >= mobileRefreshDue.current) return;
      window.clearTimeout(mobileRefreshTimer.current);
    }
    mobileRefreshDue.current = due;
    mobileRefreshTimer.current = window.setTimeout(() => {
      mobileRefreshTimer.current = undefined;
      mobileRefreshDue.current = 0;
      void mobileReceiver.refresh();
    }, delayMs);
  }

  function syncAppUIState(overrides?: { active_tab?: Tab; update_popover_open?: boolean }) {
    const info = appInfoRef.current;
    const nextTab = overrides?.active_tab ?? (settingsRef.current ? "settings" : tabRef.current);
    const nextPopover = overrides?.update_popover_open ?? updatePopoverOpenRef.current;
    return api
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
    if (hidden && !/^http:\/\/127\.0\.0\.1:\d+\//.test(updateStateRef.current?.feed_url ?? "")) return;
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
        showToast(tr("已预约退出 RollMori 时自动安装更新"));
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

  function viewLibrary() {
    setSearchQuery("");
    setActiveTag(null);
    setTimelineFilter("all");
    setSelectedSourceId("@library");
    navigateTab("timeline");
  }

  function navigateTab(next: Tab, recordHistory = true) {
    // SSE listeners are long-lived. Use the native build channel, never the updater preview.
    const betaTab = isAIBetaTab(next);
    if (betaTab && !showsAIBeta(appInfoRef.current)) return;
    if (betaTab || next === "ai") setAIExpanded(true);
    setTraceSelection(null);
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

  function openSourceConfig(kind: BuiltinSourceKind, selected?: ArchiveCloud) {
    setScanName("");
    setScanPath("");
    setPickedPaths([]);
    setSheetError("");
    setSheetProgress("");
    if (kind === "s3") {
      changeConnection(selected ?? cloudSources[0] ?? {...providers[0],bucket:"",prefix:"",path_style:false});
      setRememberKeys(true);
    }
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
    if (hidden) return;
    setDiscovering(true);
    try {
      const res = await api.discoverLocal();
      const list = (res.candidates ?? []).filter(c => !c.already_connected);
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
    const paths = await pickNativeFolders(true, false, tr("选择一个或多个照片目录 / 外接硬盘（RollMori 仅只读扫描）"));
    if (paths.length === 0) return;
    if (paths.length > 1) {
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
    active: tab === "explore", sourceId: selectedSourceId, online: coreOnline, search: searchQuery,
    hideArchived: globalSettings.hideArchived, refreshTick: queryRefreshTick,
    busy: hidden || busy || !!activeSheet || discoverModalOpen || !!pendingCleanup || !!settingsSection || showOnboarding,
    previewOpen: !!lightboxAssetId, job: jobs.find(j => j.kind === "photo_metadata"),
    onJob: upsertJobState,
    onApple: isTauriRuntime() && isAppleAuthorized && !globalSettings.appleAutoConnectOptOut &&
      summary?.sources?.some(source => source.kind === "apple-photos")
      ? () => scanApplePhotosDirect({ navigateToTimeline: false, auto: true }) : undefined,
    scrollTop: () => scrollMainRef.current?.scrollTo({ top: 0 }),
  });

  async function scanApplePhotosDirect(options?: { navigateToTimeline?: boolean; auto?: boolean }) {
    if (hidden) return;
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
      showToast(tr("Mac 苹果相册已自动接入：索引 {0} 项（新增 {1}，匹配已有内容 {2}）· 未删除文件", res.media_indexed, res.new_assets, res.duplicate_hits));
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
    ++jobEvent.current;
    setJobs((prev) => {
      const idx = prev.findIndex((j) => j.id === job.id);
      if (idx >= 0) {
        const next = [...prev];
        next[idx] = currentJob(prev[idx], job);
        return next;
      }
      const next = [job, ...prev];
      const current = next.filter(j => j.status === "running");
      const finished = next.filter(j => j.status !== "running");
      return reconcileJobs(finished, [...current, ...finished.slice(0, 12)], false);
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
      setSelectedTimelineIds(new Set());
      setSelectedExactGroupIds(new Set());
      setSelectedDiscardedIds(new Set());
      setDiscardedRefreshTick((n) => n + 1);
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

  function handleRestoreCleanup(updated: CleanupLog) {
    setCleanupLogs(previous => previous.map(log => log.id === updated.id ? updated : log));
    archive.closePreview();
    showToast(tr("已将「{0}」恢复回原目录并重新加入台账", updated.original_name));
    void refreshAll();
  }

  function handleCleanupMarked(updated: CleanupLog) {
    setCleanupLogs(previous => previous.map(log => log.id === updated.id ? updated : log));
    archive.closePreview();
    refreshExtras();
    const wasTrashed = cleanupLogs.find(log => log.id === updated.id)?.archive_trashed;
    showToast(updated.archive_trashed ? tr("本地归档已移入废纸篓，可在清理历史中恢复。")
      : wasTrashed ? tr("本地归档已恢复，删除标记仍保留。")
      : tr("已更新删除标记，归档文件保持不变。"));
  }

  function renderCleanupHistory() {
    if (!cleanupLogs.length) return null;
    return (
      <div className="group-section">
        <div className="group-header">
          {tr("清理历史 ({0})", cleanupLogs.length)}
        </div>
        <div className="inset-list">
          {cleanupLogs.slice(0, 12).map((log) => (
            <CleanupHistoryRow key={log.id} log={log} size={formatBytes(log.size_bytes)}
              disabled={busy || !coreOnline} onRestore={handleRestoreCleanup} onMarked={handleCleanupMarked} />
          ))}
        </div>
      </div>
    );
  }

  async function previewExact(
    group?: DedupeCluster,
    filteredList?: DedupeCluster[],
    skippedIds?: ReadonlySet<string>,
    selectedIds?: ReadonlySet<string>
  ) {
    if (!groups.exact.ready || busy) return;
    const activeSkipped = skippedIds ?? skippedDedupeAssets;
    const baseList = filteredList ?? filterExactClustersBySource(clusters, dedupeSourceId);
    const candidateGroups = group
      ? [group]
      : selectedIds && selectedIds.size > 0
      ? baseList.filter((c) => selectedIds.has(c.asset_id))
      : baseList.filter((c) => !activeSkipped.has(c.asset_id));
    if (!candidateGroups.length) {
      showToast(tr("当前没有待清理的重复组，请取消跳过或切换筛选来源。"));
      return;
    }
    const controller = new AbortController();
    setPreviewRequest(controller);
    setBusy(true);
    try {
      const plan = await api.previewCleanup({
        scope: "exact",
        asset_id: group?.asset_id,
        asset_ids:
          !group && selectedIds && selectedIds.size > 0
            ? candidateGroups.map((c) => c.asset_id)
            : undefined,
        keep_overrides: keepOverrides,
      }, controller.signal);
      if (controller.signal.aborted) return;
      const preview = exactPreview(plan, candidateGroups, keepOverrides);
      if (!preview.items.length) {
        showToast(tr("没有可清理的本地副本。请核对保留位置、文件状态和访问权限。"));
        return;
      }
      const skipped = plan.skipped_remote_count + (plan.skipped_offline_count ?? 0);
      setPendingCleanup({
        ...preview,
        title: tr("精确重复 · 待清理 {0} 份", preview.items.length),
        note: skipped ? tr("已跳过 {0} 份只读或无法核验的文件。", skipped) : undefined,
      });
    } catch (err) {
      if (!controller.signal.aborted) showToast(err instanceof Error ? err.message : String(err));
    } finally {
      setPreviewRequest(null);
      setBusy(false);
    }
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
      upsertJobState(job);
      showToast(tr("AI 审图已提交，可切换页面查看其他内容"));
    } catch (err) {
      showToast(tr("AI 审图失败：{0}", err instanceof Error ? err.message : String(err)));
    } finally {
      setAiBusy(false);
    }
  }

  function dismissAdvisor(id: string) {
    setDismissedAdvice(previous => new Set([...previous, id]));
  }

  async function cancelAdvisor(id: string) {
    setStoppingAdvice(previous => new Set([...previous, id]));
    const canceled = await handleCancelJob(id);
    if (!canceled) {
      setStoppingAdvice(previous => new Set([...previous].filter(jobId => jobId !== id)));
    }
    refreshJobs();
    return canceled;
  }

  function openAdvisorResult(job: ScanJob) {
    if (job.location === "bursts") {
      setTimelineFilter("bursts");
      navigateTab("timeline");
    } else {
      if (job.location === "exact" || job.location === "similar") {
        handleDedupeSubViewChange(job.location);
      }
      navigateTab("dedupe");
    }
    if (job.status === "running") {
      requestAnimationFrame(() => scrollMainRef.current?.querySelector(".advisor-activity")?.scrollIntoView({ block: "start" }));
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
            ? tr("已为 {0} 个本机 Harness 安装 RollMori 插件（{1} / {2} 运行正常）", count, res.report.healthy_count, res.report.detected_count)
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
      if (harnessId === "shell") {
        showToast(tr("已在 {0}打开 RollMori 工作终端", res.terminal || tr("macOS 终端")));
      } else {
        showToast(
          tr("已在 macOS 终端启动 {0}（RollMori {1} 个 MCP 工具已就绪）", name || harnessId, mcpToolCount)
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
      if (target?.archive_auto) {
        void archive.refreshAuto();
      } else if (target?.kind === "archive_align") {
        showToast(tr("正在停止归档，已写入的文件会保留。"));
      } else if (target?.kind === "cleanup_trash") {
        showToast(tr("正在停止清理。已移动的文件可在「回收站」中核验。"));
      } else if (target?.kind === "ai_advise") {
        showToast(tr("正在停止 AI 后台审图任务"));
      } else {
        showToast(tr("正在停止该后台扫描任务（已索引的照片会保留）"));
      }
      return true;
    } catch (err) {
      showToast(err instanceof Error ? err.message : String(err));
      return false;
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
    if (hidden) return null;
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
      showToast(tr("请在 RollMori macOS 桌面端中发起系统照片授权"));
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
      showToast(tr("已打开 macOS 系统隐私设置，授权后切回 RollMori 会自动刷新状态"));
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
        const resolvedInfo = appInfoRef.current;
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
              !hidden && !launchUpdateCheckDoneRef.current &&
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
        es.addEventListener("error", () => {
          if (!disconnected) void mobileReceiver.refresh();
          disconnected = true;
        });
        es.addEventListener("open", () => {
          // Take a fresh snapshot after subscribing to catch changes between
          // the startup read and the first live event.
          refreshJobs();
          void mobileReceiver.refresh();
          if (disconnected) scheduleRefresh();
          disconnected = false;
        });
        es.addEventListener("mobile_device_paired", (event) => {
          try {
            const { payload } = JSON.parse((event as MessageEvent).data) as {
              payload?: { session_id?: string; device_name?: string };
            };
            if (payload?.session_id) {
              mobileReceiver.completePairing(payload.session_id, payload.device_name ?? "");
            }
          } catch {
            // The status endpoint also resolves completed sessions.
          }
          void mobileReceiver.refresh();
        });
        for (const name of [
          "mobile_listener_changed",
          "mobile_presence_changed",
          "mobile_discovery_requested",
          "mobile_device_revoked",
          "mobile_device_removed",
          "mobile_ingest_completed",
          "family_library_changed",
          "mobile_inbox_released",
          "archive_applied",
        ]) {
          es.addEventListener(name, () => {
            // Share the same timers when a single ingest emits both notifications.
            if (name === "mobile_ingest_completed" || name === "family_library_changed" || name === "archive_applied") {
              scheduleMobileRefresh(600);
              scheduleRefresh(1200);
            } else {
              window.clearTimeout(mobileRefreshTimer.current);
              mobileRefreshTimer.current = undefined;
              mobileRefreshDue.current = 0;
              void mobileReceiver.refresh();
              if (name === "mobile_inbox_released") {
                scheduleRefresh();
              }
            }
          });
        }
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
                asset_id?: string;
                preview?: Record<string, unknown> | null;
                open_popover?: boolean;
                [key: string]: unknown;
              };
            };
            const action = ev.payload?.action;
            const nextTab = ev.payload?.active_tab;
            if (isAIBetaTab(nextTab) && !showsAIBeta(appInfoRef.current)) return;
            const actionAssetId =
              typeof ev.payload?.asset_id === "string" && ev.payload.asset_id.trim()
                ? ev.payload.asset_id.trim()
                : "";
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
              nextTab === "printing" ||
              nextTab === "overview" ||
              nextTab === "timeline" ||
              nextTab === "explore" ||
              nextTab === "dedupe" ||
              nextTab === "plan" ||
              nextTab === "family" ||
              nextTab === "mobile" ||
              nextTab === "ai" ||
              nextTab === "ai_search" ||
              nextTab === "settings"
            ) {
              navigateTab(nextTab, true);
              if (actionAssetId) {
                setLightboxAssetId(actionAssetId);
              }
            }
            if (
              action !== "set_update_preview" &&
              action !== "open_update_popover" &&
              action !== "close_update_popover"
            ) {
              if (!hidden) showToast(tr("AI 协同 · {0}", action ?? tr("已更新视图")));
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
                  tab?: Tab | PreviewTarget | "yike_login" | "google_login" | "sources_config" | "discover_sources" | "plan_release" | "plan_results" | "plan_quicklook" | "plan_disks" | "plan_history" | "restore_settings" | "restore_preview" | "oss_wizard" | "dedupe_compare" | "dedupe_similar" | "dedupe_cloud" | "timeline_year" | "timeline_month" | "timeline_day" | "timeline_bursts" | "timeline_tags" | "ai_models" | "explore_places";
                  filter?: "all" | "bursts" | "tags" | "clutter";
                  width?: number;
                  height?: number;
                };
              };
              reqId = ev.payload?.request_id ?? "";
              if (!reqId) return;
              const nextTab = ev.payload?.tab;
              const previewTarget = fixturePreview(nextTab, hidden);
              if (hidden) dismissFixturePreview();
              const timeView = nextTab === "timeline_year" ? "year" : nextTab === "timeline_month" ? "month" :
                nextTab === "timeline_day" ? "day" : null;
              if (timeView && !hidden) throw new Error("Time view capture requires a hidden fixture");
              const resultView = nextTab === "plan_results" || nextTab === "plan_quicklook" ? "gallery" : nextTab === "plan_disks" ? "disks" :
                nextTab === "plan_history" ? "history" : null;
              const workspaceCapture = previewTarget === "plan_workspace" || previewTarget === "plan_stage" || previewTarget === "plan_finish";
              const archiveCapture = workspaceCapture || nextTab === "plan_release" || !!resultView ||
                previewTarget === "plan_coverage" || previewTarget === "plan_repair" || previewTarget === "plan_existing";
              if (hidden && (archiveCapture || nextTab === "plan")) {
                setArchivePane(workspaceCapture || nextTab === "plan_release" ? "tiers" : "overview");
              }
              if (archiveCapture) {
                if (!hidden) throw new Error("Archive capture requires a hidden fixture");
                navigateTab("plan", true);
              }
              if (nextTab === "dedupe_compare" && !hidden) throw new Error("Comparison capture requires a hidden fixture");
              if (nextTab === "oss_wizard" && !hidden) throw new Error("Wizard capture requires a hidden fixture");
              const loginSheet = nextTab === "yike_login" ? "yike" : nextTab === "google_login" ? "takeout" : null;
              const sourceConfig = !!loginSheet || nextTab === "sources_config" || nextTab === "discover_sources";
              if (sourceConfig && !hidden) throw new Error("Source capture requires a hidden fixture");
              const restoreTarget = nextTab === "restore_settings" || nextTab === "restore_preview" ? nextTab : null;
              if (restoreTarget && !hidden) throw new Error("Restore capture requires a hidden fixture");
              if (hidden) {
                setActiveSheet(loginSheet);
                setCaptureOSS(nextTab === "oss_wizard");
                setCaptureRestore(restoreTarget);
                setSourcesView(sourceConfig ? "config" : "board");
                setDiscoverModalOpen(nextTab === "discover_sources");
                setCandidates(sourceConfig ? ["Pictures", "Camera"].map((name, i) => ({
                  name, path: i ? "/Volumes/Travel/DCIM/Camera" : "/Users/demo/Pictures",
                  kind: "local", tag: i ? "外接硬盘" : "本机", media_count: 125 + i * 50,
                  total_bytes: 840000000 * (i + 1), already_connected: false, has_more: false,
                })) : []);
                if (sourceConfig || restoreTarget) navigateTab("overview", false);
              }
              activeCapture.current = reqId;
              if (hidden) {
                setCompareCluster(null);
                setToast("");
              }
              if (isAIBetaTab(nextTab) && !showsAIBeta(appInfoRef.current)) {
                await api.submitCaptureResult({ request_id: reqId, error: "This view is available only in Dev and Beta builds" });
                return;
              }
              if (nextTab === "explore" || nextTab === "explore_places") {
                explorer.reset(nextTab === "explore_places" ? "place" : "year");
                navigateTab("explore", true);
              } else if (previewTarget === "dedupe_batch") {
                handleDedupeSubViewChange("history");
                navigateTab("dedupe", true);
              } else if (nextTab === "dedupe_similar" || nextTab === "dedupe_cloud" || nextTab === "dedupe_compare") {
                setDedupeSourceId("");
                setDedupeInsightCategory(nextTab === "dedupe_cloud" ? "cloud_intra_dup" : "");
                handleDedupeSubViewChange(nextTab === "dedupe_cloud" ? "insights" : "similar");
                navigateTab("dedupe", true);
              } else if (isAlbumCapture(previewTarget)) {
                setTimelineFilter("all");
                navigateTab("timeline", true);
              } else if (timeView) {
                navigateTab("timeline", true);
                setTimelineFilter("all");
              } else if (nextTab === "timeline_bursts") {
                navigateTab("timeline", true);
                setTimelineFilter("bursts");
              } else if (nextTab === "timeline_tags") {
                navigateTab("timeline", true);
                setTimelineFilter("tags");
              } else if (nextTab === "ai_models") {
                openAIModels();
              } else if (
                nextTab === "printing" ||
                nextTab === "overview" ||
                nextTab === "timeline" ||
                nextTab === "dedupe" ||
                nextTab === "plan" ||
                nextTab === "family" ||
                nextTab === "mobile" ||
                nextTab === "ai" ||
                nextTab === "ai_search" ||
                nextTab === "settings"
              ) {
                navigateTab(nextTab, true);
                if (nextTab === "timeline") {
                  if (hidden) setTimePath([]);
                  setTimelineFilter(ev.payload?.filter ?? "all");
                }
              }
              if (isTauriRuntime() && ev.payload?.width && ev.payload?.height) {
                await invoke("resize_window", {
                  width: ev.payload.width,
                  height: ev.payload.height,
                });
              }
              const visual = nextTab === "dedupe_similar" || nextTab === "dedupe_compare";
              if (hidden || visual || nextTab === "dedupe_cloud") {
                const deadline = performance.now() + 8500;
                const ready = () => {
                  if (!active || activeCapture.current !== reqId) throw new Error("Capture superseded");
                  return captureView.current(timeView ? "timeline" : archiveCapture ? "plan" : nextTab);
                };
                await waitForCapture(ready, deadline, ev.payload?.width, ev.payload?.height);
                // Capture events can retain the initial offline state. Publish the
                // rendered tab before returning the image to the MCP client.
                if (hidden) await syncAppUIState();
                if (previewTarget) {
                  await prepareFixturePreview(previewTarget, ready, deadline, ev.payload?.width, ev.payload?.height, fixtureArchiveTarget.current);
                }
                if (timeView) {
                  const selector = '[data-time-view="' + timeView + '"]';
                  await waitForCapture(() => ready() && !!document.querySelector(selector),
                    deadline, ev.payload?.width, ev.payload?.height);
                  document.querySelector<HTMLButtonElement>(selector)?.click();
                  await waitForCapture(() => {
                    const bucket = document.querySelector("[data-time-bucket]");
                    if (!ready() || !bucket || document.querySelector(selector)?.getAttribute("aria-pressed") !== "true") return false;
                    const image = bucket.querySelector("img");
                    return !image || image.complete;
                  }, deadline, ev.payload?.width, ev.payload?.height);
                }
                if (hidden && (nextTab === "plan" || resultView)) {
                  // A first-time archive has recommendations but no gallery or thumbnails yet.
                  const firstBackup = () => nextTab === "plan" && !!document.querySelector(".archive-results.results-empty")
                    && !!document.querySelector("[data-backup-advice]");
                  await waitForCapture(() => ready() && (firstBackup() || !!document.querySelector(".archive-results[data-ready=true] [data-results-gallery]")),
                    deadline, ev.payload?.width, ev.payload?.height);
                  if (resultView && !document.querySelector(".results-" + resultView)) {
                    document.querySelector<HTMLButtonElement>("[data-results-" + resultView + "]")?.click();
                  }
                  await waitForCapture(() => {
                    if (firstBackup()) return ready();
                    const view = document.querySelector(".results-" + (resultView ?? "strip"));
                    if (!ready() || !view) return false;
                    if (resultView === "history" || resultView === "disks") return true;
                    const images = [...view.querySelectorAll("img")];
                    return images.length > 0 && images.every(img => img.complete && img.naturalWidth > 0);
                  }, deadline, ev.payload?.width, ev.payload?.height);
                }
                if (nextTab === "plan_quicklook") {
                  document.querySelector<HTMLButtonElement>(".results-gallery button")?.click();
                  await waitForCapture(() => ready() && !!document.querySelector("[data-results-preview]"),
                    deadline, ev.payload?.width, ev.payload?.height);
                  document.querySelector<HTMLButtonElement>("[data-results-preview]")?.click();
                  await waitForCapture(() => {
                    const image = document.querySelector<HTMLImageElement>(".archive-quicklook[open] img");
                    return ready() && !!image && image.complete && image.naturalWidth > 0;
                  }, deadline, ev.payload?.width, ev.payload?.height);
                }
                if (nextTab === "plan_release") {
                  document.querySelector<HTMLButtonElement>('[data-tier-preview="release"]')?.click();
                  await waitForCapture(() => ready() && !!document.querySelector(".tier-cloud-counts"),
                    deadline, ev.payload?.width, ev.payload?.height);
                }
                if (nextTab === "dedupe_compare") {
                  if (!compareReady.current) throw new Error("Fixture has no similar groups");
                  setCompareCluster(compareReady.current);
                  await waitForCapture(() => ready() && !!document.querySelector(".similar-compare[open]"),
                    deadline, ev.payload?.width, ev.payload?.height);
                }
              } else {
                await new Promise(resolve => window.setTimeout(resolve, 220));
              }
              if (!isTauriRuntime()) {
                await api.submitCaptureResult({
                  request_id: reqId,
                  error: "capture_window requires running inside RollMori Tauri desktop app",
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
              if (previewTarget && activeCapture.current === reqId) dismissFixturePreview();
              if (hidden && nextTab === "plan_quicklook") {
                document.querySelector<HTMLButtonElement>(".archive-quicklook [data-quick-close]")?.click();
              }
              await api.submitCaptureResult({
                request_id: reqId,
                ...cap,
              });
            } catch (err) {
              if (reqId) {
                if (hidden && activeCapture.current === reqId) dismissFixturePreview();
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
            if (job.archive_auto) {
              const now = Date.now();
              if (now - lastAutoArchiveRefreshRef.current > 5000) {
                lastAutoArchiveRefreshRef.current = now;
                void archive.reload(true);
              }
              return;
            }
            if (job.kind === "photo_metadata" || job.kind === "cleanup_trash" || job.kind === "ai_advise") return;
            if (isWarmupPreviewJob(job)) {
              const now = Date.now();
              if (now - lastLiveRefreshRef.current > 2400) {
                lastLiveRefreshRef.current = now;
                void api.getCloudPreviewStatus().then(setCloudPreviewStatus).catch(() => {});
              }
              return;
            }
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
            // Automatic archive runs continuously in the background. Refresh
            // counts, but don't trigger source discovery, a cleanup preview, or a toast.
            if (job.archive_auto) {
              void archive.reload(true);
              void mobileReceiver.refresh();
              if (hideArchivedRef.current) {
                void refreshAll(false, "progress");
              } else {
                const id = ++summaryRead.current;
                void api.summary().then(sum => {
                  if (summaryRead.current === id) setSummary(sum);
                }).catch(() => {});
              }
              return;
            }
            if (job.kind === "archive_align" || job.kind === "google_photos_archive") {
              void mobileReceiver.refresh();
              if (job.kind === "google_photos_archive") {
                setGoogleStatusVersion((v) => v + 1);
                if (job.status === "completed") {
                  showToast(
                    tr("Google Photos 归档完成 · 已上传 {0} 项 · {1}", (job.copied_count ?? 0) + (job.compressed_count ?? 0), formatBytes(job.bytes_written ?? 0))
                  );
                } else if (job.status === "cancelled") {
                  showToast(
                    tr("已停止后台对齐（已处理 {0} / {1} 项）", job.processed_items ?? 0, job.total_items ?? 0)
                  );
                } else if (job.status === "failed") {
                  showToast(tr("Google Photos 归档失败：{0}", job.error || tr("未知错误")));
                }
              } else if (job.status === "completed") {
                showToast(
                  job.archive_trial
                    ? tr("试归档完成 · 写入 {0} 份 · {1}", (job.copied_count ?? 0) + (job.compressed_count ?? 0), formatBytes(job.bytes_written ?? 0))
                    : tr("归档完成 · 共写入 {0} 份 · {1}", (job.copied_count ?? 0) + (job.compressed_count ?? 0), formatBytes(job.bytes_written ?? 0))
                );
                if (!job.archive_trial && !job.archive_repair_source_id) void loadPostAlignCleanupPreview({ silent: true });
              } else if (job.status === "cancelled") {
                showToast(
                  tr("已停止后台对齐（已处理 {0} / {1} 项）", job.processed_items ?? 0, job.total_items ?? 0)
                );
              } else if (job.status === "failed") {
                showToast(tr("后台对齐失败：{0}", archiveMessage(job.error || tr("未知错误"))));
              }
            } else if (job.kind === "cleanup_trash") {
              finishedCleanupRef.current = job.id;
              if (job.status === "completed") {
                if ((job.skipped_count ?? 0) > 0) {
                  showToast(tr("已移入废纸篓 {0} 份，另有 {1} 份跳过。请检查文件状态。", job.trashed_count ?? 0, job.skipped_count));
                } else if ((job.trashed_count ?? 0) > 0) {
                  showToast(
                    tr("已移入废纸篓 {0} 份，共 {1}。磁盘空间可能不会立即释放。", job.trashed_count ?? 0, formatBytes(job.reclaimed_bytes ?? 0))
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
                showToast(res
                  ? tr("AI 后台审图完成（{0}）：已为 {1} 组给出保留建议", res.model, res.advices?.length ?? 0)
                  : tr("AI 后台审图已完成"));
              } else if (job.status === "cancelled") {
                showToast(tr("已停止 AI 后台审图任务"));
              } else if (job.status === "failed") {
                showToast(tr("AI 后台审图失败：{0}", job.error || tr("未知错误")));
              }
              return;
            } else if (job.kind === "photo_metadata") {
              if (job.status === "failed") showToast(tr("拍摄信息读取失败 · {0}", job.error || tr("未知错误")));
              if (job.status === "cancelled") showToast(tr("已停止补全拍摄信息"));
              if (job.status === "completed") showToast(tr("拍摄信息已更新"));
              return; // scan_completed refreshes the ledger after a successful pass.
            } else if (isWarmupPreviewJob(job)) {
              void api.getCloudPreviewStatus().then(setCloudPreviewStatus).catch(() => {});
              setCloudPreviewRevision((v) => v + 1);
              if (job.status === "completed") {
                showToast(
                  tr("低清预览预热完成：已处理 {0} 项", job.processed_items ?? 0)
                );
              } else if (job.status === "cancelled") {
                showToast(
                  tr("已停止预览预热（已处理 {0} / {1} 项）", job.processed_items ?? 0, job.total_items ?? 0)
                );
              } else if (job.status === "failed") {
                showToast(tr("预览预热失败：{0}", s3LifecycleErrorMessage(job.error || tr("未知错误"))));
              }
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
              if (job.kind === "google_photos_import") {
                setGoogleStatusVersion((v) => v + 1);
              }
              showToast(
                tr("后台扫描完成「{0}」：索引 {1} 项（新增 {2}，匹配已有内容 {3}）· 未删除文件", job.source_name, job.media_indexed, job.new_assets, job.duplicate_hits)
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
          scheduleRefresh();
          void mobileReceiver.refresh();
        });
        es.addEventListener("harnesses_updated", () => {
          if (hidden) return;
          void api
            .harnesses(false)
            .then((rep) => setHarnessReport(rep))
            .catch(() => {});
        });
        es.addEventListener("ai_config_updated", () => {
          if (hidden) return;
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
              setDirectLightboxAsset(prev => prev && removed.has(prev.id) ? null : prev);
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
          "mobile_photo_triaged",
          "mobile_ingested",
          "tags_indexed",
          "member_added",
          "snapshot_merged",
        ]) {
          es.addEventListener(evName, () => {
            scheduleRefresh();
            if (evName === "plan_applied" || evName === "cleanup_restored") {
              void mobileReceiver.refresh();
            }
          });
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
      refreshTimerDue.current = 0;
      window.clearTimeout(mobileRefreshTimer.current);
      mobileRefreshTimer.current = undefined;
      mobileRefreshDue.current = 0;
      libraryRead.current?.abort();
      ++extrasRead.current;
      ++jobsRead.current;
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
    if (hidden || !coreOnline || !updateState?.auto_check) return;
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
    if (hidden) return;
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
    if (hidden || !coreOnline || !globalSettings.autoDiscoverOnLaunch) return;
    void runDiscoverLocal(true);
  }, [coreOnline, globalSettings.autoDiscoverOnLaunch]);

  // Run a live harness verification pass + refresh AI providers & config whenever opening the AI Hub tab
  useEffect(() => {
    if (hidden || tab !== "ai" || !coreOnline) return;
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
    if (hidden || !coreOnline || !globalSettings.autoScanEnabled) return;
    const hasLocal = (externalSummary?.sources ?? []).some(
      (s) => s.kind === "local" || s.kind === "yike-import" || s.kind === "google-photos"
    );
    if (!hasLocal) return;
    const intervalMs = Math.max(1, globalSettings.autoScanMinutes) * 60 * 1000;
    const timer = window.setInterval(() => {
      void handleRescanSources("", true);
    }, intervalMs);
    return () => window.clearInterval(timer);
  }, [coreOnline, globalSettings.autoScanEnabled, globalSettings.autoScanMinutes, externalSummary?.sources_count]);

  useEffect(() => {
    if (selectedSourceId && !selectedSourceId.startsWith("@") && summary?.sources && !summary.sources.some((s) => s.id === selectedSourceId)) {
      setSelectedSourceId("");
    }
  }, [selectedSourceId, summary?.sources]);

  // Debounced full-library SQLite search, tag & source query (searches filename, device, origin dir, tags, and OCR text)
  useEffect(() => {
    const trimmedQ = searchQuery.trim();
    const reqId = ++searchReqIdRef.current;
    if (
      !coreOnline ||
      tab !== "timeline" ||
      timelineFilter === "bursts" ||
      (!trimmedQ && !activeTag && !selectedSourceId)
    ) {
      prevActiveTagRef.current = activeTag;
      prevSourceIdRef.current = selectedSourceId;
      setQueryAssets(null);
      setQueryLoading(false);
      return;
    }

    const tagChanged = prevActiveTagRef.current !== activeTag;
    const sourceChanged = prevSourceIdRef.current !== selectedSourceId;
    if (sourceChanged) {
      setQueryAssets(null);
      setQueryLoading(true);
    }
    prevActiveTagRef.current = activeTag;
    prevSourceIdRef.current = selectedSourceId;
    const delayMs = tagChanged || sourceChanged ? 0 : 220;

    const controller = new AbortController();
    const timer = window.setTimeout(() => {
      if (reqId !== searchReqIdRef.current) return;
      setQueryLoading(true);
      const excludeArchived = globalSettings.hideArchived || undefined;
      const sourceParam = selectedSourceId || undefined;
      const queryPromise =
        timelineFilter === "clutter" && !trimmedQ && !activeTag
          ? Promise.all([
              api.assets(
                { limit: 200, category: "screenshot", source_id: sourceParam, exclude_archived: excludeArchived },
                controller.signal
              ),
              api.assets(
                { limit: 100, category: "non_photo", source_id: sourceParam, exclude_archived: excludeArchived },
                controller.signal
              ),
            ]).then(([shots, other]) => ({
              assets: mergeAssetsById(shots.assets ?? [], other.assets ?? []),
            }))
          : api.assets(
              {
                limit: 300,
                q: trimmedQ || undefined,
                tag: activeTag || undefined,
                source_id: sourceParam,
                exclude_clutter: timelineFilter === "all" && !activeTag,
                exclude_archived: excludeArchived,
              },
              controller.signal
            );
      void queryPromise
        .then((res) => {
          if (searchReqIdRef.current === reqId) {
            setQuerySource(selectedSourceId);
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
    selectedSourceId,
    timelineFilter,
    globalSettings.hideArchived,
    queryRefreshTick,
  ]);

  useEffect(() => {
    setCustomTagInput("");
    setLightboxVideoLocalPath(undefined);
    if (!lightboxAssetId) {
      directExploreAssetCtrlRef.current?.abort();
      directExploreAssetCtrlRef.current = null;
      setDirectLightboxAsset(null);
    }
  }, [lightboxAssetId]);

  function handleOpenDirectExploreVideo(group: PhotoGroup) {
    directExploreAssetCtrlRef.current?.abort();
    const controller = new AbortController();
    directExploreAssetCtrlRef.current = controller;
    setDirectLightboxAsset(directVideoPlaceholder(group));
    setLightboxAssetId(group.cover_id);
    const nextView = drillInto(explorer.view, group.key);
    const filters = exploreParams(nextView, searchQuery, globalSettings.hideArchived, selectedSourceId);
    void api
      .exploreAssets(filters, 0, 1, controller.signal)
      .then((res) => {
        if (controller.signal.aborted) return;
        const full = res.assets?.find((item) => item.id === group.cover_id) ?? res.assets?.[0];
        if (full) {
          setDirectLightboxAsset((prev) => (prev && prev.id === group.cover_id ? full : prev));
        }
      })
      .catch(() => {});
  }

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
    if (queryAssets !== null && querySource === selectedSourceId) {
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
        if (
          selectedSourceId && !selectedSourceId.startsWith("@") &&
          (a.source_id || (a.origins && a.origins.length > 0)) &&
          !assetMatchesSource(a, selectedSourceId)
        ) {
          return false;
        }
        return true;
      });
    }
    if (selectedSourceId.startsWith("@")) return [];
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
      if (selectedSourceId && !assetMatchesSource(a, selectedSourceId)) {
        return false;
      }
      if (!q) return true;
      const originsText = (a.origins ?? [])
        .map((o) => `${o.source_name || ""} ${o.device_name || ""} ${o.origin_dir || ""}`)
        .join(" ");
      const hay = `${a.original_name || ""} ${a.canonical_uri || ""} ${a.capture_time || ""} ${a.media_type} ${a.source_name || ""} ${a.origin_dir || ""} ${originsText} ${(a.tags ?? []).join(" ")} ${a.ocr_snippet || ""}`.toLowerCase();
      return hay.includes(q);
    });
  }, [assets, queryAssets, querySource, timelineFilter, activeTag, selectedSourceId, searchQuery, globalSettings.hideArchived]);

  const filteredSources = useMemo(() => {
    const q = searchQuery.trim().toLowerCase();
    const list = externalSummary?.sources ?? [];
    if (!q) return list;
    return list.filter((s) => `${s.name} ${s.location} ${s.kind}`.toLowerCase().includes(q));
  }, [externalSummary, searchQuery]);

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

  useEffect(() => {
    if (tab === "timeline" && timelineFilter === "bursts" && selectedSourceId.startsWith("@")) {
      setSelectedSourceId("");
    }
  }, [tab, timelineFilter, selectedSourceId]);

  const sourceFilteredBurstStacks = useMemo(() => {
    if (!selectedSourceId) return cleanBurstStacks;
    return cleanBurstStacks.filter((st) =>
      st.assets.some((a) => assetMatchesSource(a, selectedSourceId))
    );
  }, [cleanBurstStacks, selectedSourceId]);

  const filteredBurstStacks = useMemo(() => {
    if (tab !== "timeline" || timelineFilter !== "bursts") return [];
    const q = searchQuery.trim().toLowerCase();
    if (!q) return sourceFilteredBurstStacks;
    return sourceFilteredBurstStacks.filter((st) =>
      st.assets.some((a) => {
        const originsText = (a.origins ?? [])
          .map((o) => `${o.source_name || ""} ${o.device_name || ""} ${o.origin_dir || ""}`)
          .join(" ");
        return `${a.original_name || ""} ${a.canonical_uri || ""} ${a.capture_time || ""} ${a.source_name || ""} ${a.origin_dir || ""} ${originsText} ${st.reason} ${(a.tags ?? []).join(" ")}`
          .toLowerCase()
          .includes(q);
      })
    );
  }, [sourceFilteredBurstStacks, searchQuery, tab, timelineFilter]);

  const displayTimelineEntries = useMemo(() => {
    if (timelineFilter === "bursts") {
      return filteredBurstStacks.map((st) => {
        const defaultCover = st.assets.find((a) => a.id === st.cover_asset_id) ?? st.assets[0];
        const cover =
          selectedSourceId && !assetMatchesSource(defaultCover, selectedSourceId)
            ? st.assets.find((a) => assetMatchesSource(a, selectedSourceId)) ?? defaultCover
            : defaultCover;
        return { asset: cover, burst: st };
      });
    }
    if (selectedSourceId.startsWith("@") || !collapseBursts || timelineFilter === "clutter" || timelineFilter === "tags" || Boolean(activeTag)) {
      return filteredAssets.map((a) => ({ asset: a, burst: undefined as BurstStack | undefined }));
    }
    const emittedStackIds = new Set<string>();
    const out: Array<{ asset: Asset; burst?: BurstStack }> = [];
    for (const a of filteredAssets) {
      const st = burstByAssetId.get(a.id);
      if (st && (!selectedSourceId || st.assets.some((m) => assetMatchesSource(m, selectedSourceId)))) {
        if (emittedStackIds.has(st.stack_id)) {
          continue;
        }
        emittedStackIds.add(st.stack_id);
        const defaultCover = st.assets.find((m) => m.id === st.cover_asset_id) ?? a;
        const cover =
          selectedSourceId && !assetMatchesSource(defaultCover, selectedSourceId)
            ? a
            : defaultCover;
        out.push({ asset: cover, burst: st });
      } else {
        out.push({ asset: a });
      }
    }
    return out;
  }, [filteredAssets, filteredBurstStacks, timelineFilter, activeTag, selectedSourceId, collapseBursts, burstByAssetId]);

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
      items: localOthers.map(a => burstItem(
        stack.stack_id, a.canonical_replica_id!, keepRepId, `连拍精选保留 ${keepAsset.original_name || keepAsset.id}`
      )),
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
      items: localOthers.map(a => burstItem(
        stack.stack_id, a.canonical_replica_id!, keepRepId, `连拍一键保留最佳 ${best.original_name || best.id}`
      )),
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
          if (g.cluster_kind === "burst" && cand.action === "move_to_trash" && cand.keep_replica_id) {
            items.push(burstItem(g.cluster_id, cand.replica_id, cand.keep_replica_id, cand.reason || "连拍一键保留全部最佳"));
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

  const filteredExactClusters = useMemo(
    () => filterExactClustersBySource(clusters, dedupeSourceId),
    [clusters, dedupeSourceId]
  );

  const visibleEntries = useMemo(() => dayFilter
    ? displayTimelineEntries.filter(e => captureDay(e.asset) === dayFilter)
    : displayTimelineEntries, [dayFilter, displayTimelineEntries]);
  const dayAssets = useMemo(() => dayFilter ? visibleEntries.map(e => e.asset) : filteredAssets,
    [dayFilter, visibleEntries, filteredAssets]);
  const selectableTimelineAssets = useMemo(
    () => visibleEntries.filter((e) => !e.burst).map((e) => e.asset),
    [visibleEntries]
  );
  const selectableTimelineIds = useMemo(
    () => selectableTimelineAssets.map((a) => a.id),
    [selectableTimelineAssets]
  );
  const timelineAssetSizeById = useMemo(() => {
    const map = new Map<string, number>();
    for (const a of selectableTimelineAssets) map.set(a.id, a.size_bytes ?? 0);
    return map;
  }, [selectableTimelineAssets]);

  const orderedExactIds = useMemo(
    () => filteredExactClusters.map((c) => c.asset_id),
    [filteredExactClusters]
  );

  const orderedDiscardedIds = useMemo(
    () => discardedAssets.map((a) => a.id),
    [discardedAssets]
  );

  const hasSelectionBlockingModal = Boolean(
    settingsSection ||
      showShortcuts ||
      pendingCleanup ||
      activeSheet ||
      discoverModalOpen ||
      showOnboarding ||
      lightboxAssetId ||
      activeBurstId ||
      traceSelection
  );

  const activeSelectionScope: "timeline" | "exact" | "discarded" | null =
    hasSelectionBlockingModal
      ? null
      : tab === "timeline" &&
        frame.view === "all" && timelineFilter !== "bursts" &&
        (timelineFilter !== "tags" || activeTag !== null || Boolean(searchQuery.trim()))
      ? "timeline"
      : tab === "dedupe" && dedupeSubView === "exact" && filteredExactClusters.length > 0
      ? "exact"
      : tab === "dedupe" && dedupeSubView === "discarded" && discardedAssets.length > 0
      ? "discarded"
      : null;

  const activeSelectedIds: ReadonlySet<string> =
    activeSelectionScope === "timeline"
      ? selectedTimelineIds
      : activeSelectionScope === "exact"
      ? selectedExactGroupIds
      : activeSelectionScope === "discarded"
      ? selectedDiscardedIds
      : new Set<string>();

  const handleMarqueeSelectionChange = (next: Set<string>) => {
    if (activeSelectionScope === "timeline") {
      setSelectedTimelineIds(next);
    } else if (activeSelectionScope === "exact") {
      setSelectedExactGroupIds(next);
    } else if (activeSelectionScope === "discarded") {
      setSelectedDiscardedIds(next);
    }
  };

  const { marqueeRect } = useMarqueeSelect({
    enabled: activeSelectionScope !== null,
    containerRef: scrollMainRef,
    selectedIds: activeSelectedIds,
    onChange: handleMarqueeSelectionChange,
  });

  function toggleSelectionItem(
    id: string,
    orderedIds: readonly string[],
    anchorRef: React.MutableRefObject<string | null>,
    setSelected: React.Dispatch<React.SetStateAction<Set<string>>>,
    shiftKey: boolean
  ) {
    setSelected((prev) => {
      if (shiftKey) {
        const next = computeRangeSelection(orderedIds, anchorRef.current, id, prev);
        if (!anchorRef.current) anchorRef.current = id;
        return next;
      }
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      anchorRef.current = id;
      return next;
    });
  }

  function clearActiveSelection(): boolean {
    if (tab === "timeline" && selectedTimelineIds.size > 0) {
      setSelectedTimelineIds(new Set());
      timelineAnchorRef.current = null;
      return true;
    }
    if (tab === "dedupe" && dedupeSubView === "exact" && selectedExactGroupIds.size > 0) {
      setSelectedExactGroupIds(new Set());
      exactAnchorRef.current = null;
      return true;
    }
    if (tab === "dedupe" && dedupeSubView === "discarded" && selectedDiscardedIds.size > 0) {
      setSelectedDiscardedIds(new Set());
      discardedAnchorRef.current = null;
      return true;
    }
    return false;
  }

  const previewAssets =
    tab === "explore"
      ? explorer.view.dimension === "photos"
        ? explorer.assets
        : directLightboxAsset
          ? [directLightboxAsset]
          : []
      : tab === "dedupe" && dedupeSubView === "discarded"
      ? discardedAssets
      : dayAssets;
  const lightboxIndex = useMemo(
    () => (lightboxAssetId ? previewAssets.findIndex((a) => a.id === lightboxAssetId) : -1),
    [previewAssets, lightboxAssetId]
  );
  const captureVideo = hidden && captureRestore === "restore_preview";
  const lightboxAsset: Asset | null = captureVideo ? {
    id: "fixture-video", original_name: "family-trip.mp4", media_type: "video", category: "video",
    canonical_uri: "s3://example-family/family-trip.mp4", storage_class: "DeepColdArchive",
    date_source: "unknown", date_reliable: false, primary_sha256: "", size_bytes: 128 * 1024 * 1024,
  } : lightboxIndex >= 0 ? previewAssets[lightboxIndex] : null;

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
        if (tab !== "timeline" && tab !== "explore" && tab !== "printing") {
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
        setSourcesView("config");
        navigateTab("overview", true);
        break;
      case "open_settings":
        openSettings("appearance");
        break;
    }
  }

  function runCommand(cmd: ShortcutCommand) {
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
        setSourcesView("config");
        navigateTab("overview", true);
        break;
      case "focus_search":
        searchInputRef.current?.focus();
        searchInputRef.current?.select();
        break;
      case "command_palette":
        setPaletteOpen(open => !open);
        break;
      case "zoom_in":
      case "zoom_out":
      case "zoom_reset":
        changeFont(cmd.type);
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
        } else if (discoverModalOpen) {
          setDiscoverModalOpen(false);
        } else if (lightboxAssetId) {
          setLightboxAssetId(null);
        } else if (clearActiveSelection()) {
          // Cleared active drag/batch selection first
        } else if (browseTime && timePath.length) {
          backTime();
        } else if (searchQuery) {
          setSearchQuery("");
        } else if (tab === "explore" && explorer.canBack) {
          if (document.activeElement === searchInputRef.current) {
            searchInputRef.current?.blur();
          }
          explorer.back();
        } else if (activeTag) {
          setActiveTag(null);
        } else if (selectedSourceId) {
          setSelectedSourceId("");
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
        } else if (discoverModalOpen) {
          setDiscoverModalOpen(false);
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
  }

  // Native menu accelerators consume their event. Capture remaining variants
  // before modal dialogs and text fields handle their own local shortcuts.
  useEffect(() => {
    function dispatch(type: NonNullable<ReturnType<typeof globalCommand>>) {
      if (type === "command_palette") setPaletteOpen(open => !open);
      else changeFont(type);
    }
    function capture(event: KeyboardEvent) {
      if (event.defaultPrevented || event.isComposing || document.querySelector(".phone-prompt[open], .similar-compare[open], .similar-preference[open], .archive-quicklook[open], .archive-repair[open], .existing-backup[open], .cleanup-restore[open], .source-dialog[open], [data-workspace-album][open]")) return;
      const type = globalCommand(event);
      if (!type) return;
      event.preventDefault();
      event.stopImmediatePropagation();
      if (!event.repeat || type !== "command_palette") dispatch(type);
    }
    window.addEventListener("keydown", capture, true);
    const subscription = isTauriRuntime() && listen<string>("homeroll-command", ({ payload }) => {
      if (document.querySelector(".phone-prompt[open], .similar-compare[open], .similar-preference[open], .archive-quicklook[open], .archive-repair[open], .existing-backup[open], .cleanup-restore[open], .source-dialog[open], [data-workspace-album][open]")) return;
      if (payload === "zoom_in" || payload === "zoom_out" || payload === "zoom_reset" || payload === "command_palette") dispatch(payload);
    });
    return () => {
      window.removeEventListener("keydown", capture, true);
      if (subscription) void subscription.then(unlisten => unlisten());
    };
  }, []);

  // Global Chrome + Google Photos style keyboard shortcuts
  useEffect(() => {
    const clearPendingChord = () => {
      if (pendingChordRef.current) {
        window.clearTimeout(pendingChordRef.current.timer);
        pendingChordRef.current = null;
      }
    };

    const onKeyDown = (e: KeyboardEvent) => {
      if (e.defaultPrevented || paletteOpen || e.isComposing || document.querySelector(".phone-prompt[open], .similar-compare[open], .similar-preference[open], .archive-quicklook[open], .archive-repair[open], .existing-backup[open], .cleanup-restore[open], .source-dialog[open], [data-workspace-album][open]")) return;
      if (traceSelection) {
        if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "w") {
          e.preventDefault();
          setTraceSelection(null);
        }
        return; // Native dialog owns Escape and Tab while the underlying view is inert.
      }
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
          discoverModalOpen ||
          showOnboarding ||
          lightboxOpen ||
          updatePopoverOpen
      );

      // ⌘A / Ctrl+A selects all visible items in the active grid view
      if (
        mod &&
        !e.altKey &&
        !e.shiftKey &&
        !isTypingTarget &&
        !hasFrontModal &&
        e.key.toLowerCase() === "a"
      ) {
        if (tab === "dedupe" && dedupeSubView === "similar") {
          e.preventDefault();
          return;
        }
        if (activeSelectionScope === "timeline" && selectableTimelineIds.length > 0) {
          e.preventDefault();
          setSelectedTimelineIds(new Set(selectableTimelineIds));
          return;
        }
        if (activeSelectionScope === "exact" && orderedExactIds.length > 0) {
          e.preventDefault();
          setSelectedExactGroupIds(new Set(orderedExactIds));
          return;
        }
        if (activeSelectionScope === "discarded" && orderedDiscardedIds.length > 0) {
          e.preventDefault();
          setSelectedDiscardedIds(new Set(orderedDiscardedIds));
          return;
        }
      }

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
      if (!cmd || (cmd.type === "switch_tab" && isAIBetaTab(cmd.tab) && !showsAIBeta(appInfoRef.current))) return;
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
      runCommand(cmd);
    };

    window.addEventListener("keydown", onKeyDown);
    return () => {
      clearPendingChord();
      window.removeEventListener("keydown", onKeyDown);
    };
  }, [browseTime, timePath, paletteOpen, traceSelection, activeSheet, discoverModalOpen, activeTag, selectedSourceId, previewAssets, lightboxAssetId, lightboxIndex, activeBurst, activeBurstId, activeBurstIndex, pendingCleanup, searchQuery, showShortcuts, showOnboarding, updatePopoverOpen, coreOnline, singleKeyShortcuts, tab, dedupeSubView, explorer.canBack, explorer.back, activeSelectionScope, selectableTimelineIds, orderedExactIds, orderedDiscardedIds, selectedTimelineIds, selectedExactGroupIds, selectedDiscardedIds]);

  const exactCount =
    summary?.dedupe_breakdown?.reclaimable_groups ??
    (groups.exact.ready ? clusters.length : summary?.local_duplicate_groups ?? summary?.duplicate_groups);
  const reclaimableGroupsCount =
    summary?.dedupe_breakdown?.reclaimable_groups ??
    (groups.exact.ready ? clusters.length : summary?.local_duplicate_groups ?? 0);
  const totalDupCount = (exactCount ?? 0) + similarClusters.length;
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
    tr("请用 RollMori MCP 只读检查家庭照片库。用 homeroll_get_summary 看统计，调用 homeroll_review_photos 预审最近 12 张本地照片，说明人物、截图、画质和旧标签冲突。用 homeroll_preview_cleanup 预览精确重复，列出建议保留和移走的路径。用 homeroll_list_similar 和 homeroll_list_bursts 查看相似照片与连拍，全部保留。用 homeroll_search_assets 核对证件和票据，用 homeroll_list_storage_volumes 和 homeroll_preview_plan（persist=false）估算归档空间。只给建议，等我确认后再更改标签、清理或归档。");

  async function handleSubmitSource(e: React.FormEvent) {
    e.preventDefault();
    if (!activeSheet) return;
    setBusy(true);
    try {
      if (activeSheet === "local") {
        const pathsToScan =
          pickedPaths.length > 0
            ? pickedPaths
            : scanPath.trim()
            ? [scanPath.trim()]
            : [];
        if (pathsToScan.length === 0) return;
        for (const p of pathsToScan) {
          const fallbackName =
            p.split("/").filter(Boolean).pop() || "本地文件夹";
          const job = await api.startLocalScanJob({
            source_name: pathsToScan.length === 1 && scanName.trim() ? scanName.trim() : fallbackName,
            kind: "local",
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
      } else if (activeSheet === "s3") {
        const cloud=normalizedCloud(connection);
        if(!editing) return setSheetError(tr("请填写服务地址和存储桶名称"));
        const entered={access_key_id:s3AK.trim(),secret_access_key:s3SK.trim()};
        if(!!entered.access_key_id !== !!entered.secret_access_key) return setSheetError(tr("请同时输入 AK 和 SK"));
        const keys=hasKeys(entered) ? entered : (storedKeys ?? (editingVaultMatches ? { access_key_id: "", secret_access_key: "" } : undefined));
        const job = await api.startS3ScanJob({
          source_name: scanName.trim() || `OSS · ${cloud.bucket}`,
          endpoint:cloud.endpoint, region:cloud.region, bucket:cloud.bucket, prefix:cloud.prefix,
          path_style:cloud.path_style, ...(keys ?? entered)
        });
        if(job.reused && hasKeys(entered)) return setSheetError(tr("此桶正在扫描，请稍后再更新密钥。"));
        if(hasKeys(entered)) archive.vault.afterScan(job.id,editing,entered,rememberKeys && archive.vault.native);
        upsertJobState(job);
        showToast(tr("已将对象存储「{0}」加入后台只读扫描", job.source_name || cloud.bucket));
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
              setSheetError(tr("照片访问权限已被拒绝，请点击下方「打开系统照片设置」为 {0} 开启权限。", appInfo.name));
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
            setSheetError(tr("请在 RollMori 桌面端中发起系统照片授权（当前：{0}）", st.authorizationStatus));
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
    const next = isCurrentlyClutter ? "family" : "non_photo";
    const nextTags = isCurrentlyClutter
      ? (asset.tags ?? []).filter((t) => t !== "待清理" && t !== "discard")
      : Array.from(new Set([...(asset.tags ?? []).filter((t) => t !== "收藏" && t !== "favorite"), "待清理"]));
    // Optimistic UI update so marking clutter removes it from 「全部」 instantaneously and aligns 1:1 with Mobile
    const applyCat = (list: Asset[]) =>
      list.map((item) => (item.id === asset.id ? { ...item, category: next, tags: nextTags } : item));
    setAssets(applyCat);
    if (tab === "explore") explorer.setAssets(applyCat);
    setDirectLightboxAsset((prev) => (prev && prev.id === asset.id ? { ...prev, category: next, tags: nextTags } : prev));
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
      await api.setAssetTags(
        next === "family"
          ? { asset_id: asset.id, remove: ["待清理", "discard"], source: "user" }
          : { asset_id: asset.id, add: ["待清理"], remove: ["收藏", "favorite"], source: "user" }
      );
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

  async function handlePreviewDiscardedCleanup(assetIds?: string[]) {
    setBusy(true);
    try {
      const scoped = assetIds && assetIds.length > 0 ? assetIds : undefined;
      const res = await api.previewCleanup({
        scope: "discarded",
        asset_ids: scoped,
      });
      const items: CleanupActionItem[] = [];
      const previewItems: PreviewRow[] = [];
      for (const g of res.groups ?? []) {
        for (const cand of g.redundant ?? []) {
          if (cand.action === "move_to_trash") {
            items.push({
              cluster_kind: "discarded",
              cluster_id: g.cluster_id,
              replica_id: cand.replica_id,
              reason: cand.reason || "手机/桌面标记「待清理」",
            });
            previewItems.push({
              name: cand.original_name,
              uri: cand.uri,
              sizeBytes: cand.size_bytes,
            });
          }
        }
      }
      if (items.length === 0 || res.trashable_count === 0) {
        showToast(
          res.skipped_remote_count > 0
            ? scoped
              ? tr("所选 {0} 张位于只读苹果相册或云端，已标为「待清理」并排除出归档，不会修改原图库", res.skipped_remote_count)
              : tr("已标记待清理的 {0} 项位于只读系统相册/云端，已自动排除出归档且不修改原图库", res.skipped_remote_count)
            : tr("当前暂无可移入废纸篓的本地「待清理」文件")
        );
        return;
      }
      setPendingCleanup({
        title: tr("将 {0} 份「待清理」本地照片移入废纸篓", items.length),
        items,
        previewItems,
        totalBytes: res.reclaimable_bytes,
        note:
          res.skipped_remote_count > 0
            ? tr("已跳过 {0} 份只读相册或云端文件。", res.skipped_remote_count)
            : tr("只移动所选本地文件。"),
      });
    } catch (err) {
      showToast(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  async function handleBatchMarkDiscarded(assetIds: string[], onDone?: () => void) {
    if (assetIds.length === 0 || busy) return;
    setBusy(true);
    try {
      const res = await api.batchAssetTags({
        asset_ids: assetIds,
        add: ["待清理"],
        remove: ["收藏", "favorite"],
        source: "user",
      });
      const idSet = new Set(assetIds);
      const applyTags = (list: Asset[]) =>
        list.map((item) =>
          idSet.has(item.id)
            ? {
                ...item,
                tags: Array.from(
                  new Set([
                    ...(item.tags ?? []).filter((t) => t !== "收藏" && t !== "favorite"),
                    "待清理",
                  ])
                ),
              }
            : item
        );
      setAssets(applyTags);
      setQueryAssets((prev) => (prev ? applyTags(prev) : prev));
      setDiscardedRefreshTick((n) => n + 1);
      void refreshTags();
      onDone?.();
      showToast(tr("已将 {0} 张照片标为「待清理」", res.updated || assetIds.length));
    } catch (err) {
      showToast(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  async function handleBatchRemoveDiscarded(assetIds: string[], onDone?: () => void) {
    if (assetIds.length === 0 || busy) return;
    setBusy(true);
    try {
      const res = await api.batchAssetTags({
        asset_ids: assetIds,
        remove: ["待清理", "discard"],
        source: "user",
      });
      const idSet = new Set(assetIds);
      const stripTags = (list: Asset[]) =>
        list.map((item) =>
          idSet.has(item.id)
            ? {
                ...item,
                tags: (item.tags ?? []).filter((t) => t !== "待清理" && t !== "discard"),
              }
            : item
        );
      setAssets(stripTags);
      setQueryAssets((prev) => (prev ? stripTags(prev) : prev));
      setDiscardedAssets((prev) => prev.filter((item) => !idSet.has(item.id)));
      setDiscardedRefreshTick((n) => n + 1);
      void refreshTags();
      onDone?.();
      showToast(tr("已取消 {0} 张照片的「待清理」标记", res.updated || assetIds.length));
    } catch (err) {
      showToast(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  async function handleBatchSetCategory(
    assetIds: string[],
    category: "family" | "non_photo",
    onDone?: () => void
  ) {
    if (assetIds.length === 0 || busy) return;
    setBusy(true);
    try {
      const res = await api.batchAssetCategory({ asset_ids: assetIds, category });
      const idSet = new Set(assetIds);
      const applyCat = (list: Asset[]) =>
        list.map((item) => (idSet.has(item.id) ? { ...item, category } : item));
      setAssets(applyCat);
      setQueryAssets((prev) => (prev ? applyCat(prev) : prev));
      onDone?.();
      showToast(
        category === "family"
          ? tr("已将 {0} 张照片移回「全部」", res.updated || assetIds.length)
          : tr("已将 {0} 张照片标为杂图", res.updated || assetIds.length)
      );
      void refreshAll();
    } catch (err) {
      showToast(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  async function handleBatchTrashAssets(
    assetIds: string[],
    opts?: { tagFirst?: boolean }
  ) {
    if (assetIds.length === 0 || busy) return;
    if (opts?.tagFirst !== false) {
      setBusy(true);
      try {
        await api.batchAssetTags({
          asset_ids: assetIds,
          add: ["待清理"],
          remove: ["收藏", "favorite"],
          source: "user",
        });
        const idSet = new Set(assetIds);
        const applyTags = (list: Asset[]) =>
          list.map((item) =>
            idSet.has(item.id)
              ? {
                  ...item,
                  tags: Array.from(
                    new Set([
                      ...(item.tags ?? []).filter((t) => t !== "收藏" && t !== "favorite"),
                      "待清理",
                    ])
                  ),
                }
              : item
          );
        setAssets(applyTags);
        setQueryAssets((prev) => (prev ? applyTags(prev) : prev));
        setDiscardedRefreshTick((n) => n + 1);
        void refreshTags();
      } catch (err) {
        setBusy(false);
        showToast(err instanceof Error ? err.message : String(err));
        return;
      }
      setBusy(false);
    }
    await handlePreviewDiscardedCleanup(assetIds);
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
      setDirectLightboxAsset((prev) => (prev && prev.id === asset.id ? { ...prev, tags: res.tags } : prev));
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
    openModalIfFound?: boolean;
    silent?: boolean;
  }) {
    const target = targetLocRef.current.trim();
    if (!archive.localCleanupRef.current || !target) return null;
    const reqId = ++postAlignReqIdRef.current;
    const keepOne = keepOneSourceRef.current;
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
              "清理预览 · 可移入废纸篓 {0} 份本地副本，共 {1}",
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
    const previewItems: PreviewRow[] = [];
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
          "保留 {0} 份本地主原件，仅移动多余的本地副本。",
          cp.kept_source_count ?? 0
        )
      );
    } else {
      noteParts.push(
        tr("仅移动在归档盘上已通过核验的本地副本。")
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

  async function handleAddMember(e: React.FormEvent) {
    e.preventDefault();
    if (busy || !coreOnline || !newMemberName.trim()) return;
    setBusy(true);
    try {
      const m = await api.addMember({ name: newMemberName.trim(), role: newMemberRole });
      setNewMemberName("");
      setInviteMember(m);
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
      await api.syncSnapshot({ mode, file_path: snapshotPath.trim(), device_name: cloudDevice.trim() });
      showToast(mode === "export" ? tr("家庭台账快照已导出") : tr("已合并跨设备家庭台账"));
      await refreshAll();
    } catch (err) {
      showToast(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  async function handleCloudSync(action: "push" | "pull" | "both") {
    if (!archiveConfig?.cloud || (!hasKeys(archive.familyKeys) && !archive.vaultMatchesSaved) || !cloudDevice.trim()) return;
    setBusy(true);
    try {
      const res = await api.cloudSync({
        action,
        use_archive_cloud: true,
        ...archiveConfig.cloud,
        ...(hasKeys(archive.familyKeys)
          ? archive.familyKeys
          : { access_key_id: "", secret_access_key: "" }),
        device_name: cloudDevice.trim(),
      });
      showToast(
        tr("云端同步完成 · 拉取 {0} 台设备，新增 {1} 项，跨端去重 {2}", res.pulled_devices, res.merged_new_assets, res.cross_device_duplicates)
      );
      await refreshAll();
    } catch (err) {
      showToast(archiveMessage(err));
    } finally {
      setBusy(false);
    }
  }

  const pageTitle: Record<Exclude<Tab, "settings">, string> = {
    timeline: tr("照片"),
    explore: tr("探索"),
    printing: tr("照片打印"),
    dedupe: tr("去重清理"),
    overview: tr("输入源"),
    plan: tr("归档同步"),
    family: tr("家庭空间"),
    mobile: tr("连接手机"),
    ai: tr("AI 助手"),
    ai_search: tr("AI 搜图"),
  };

  const searchHint = tab === "explore" ? tr("搜索地点、相机、日期")
    : tab === "overview" ? tr("搜索输入源") : tr("搜索照片、设备、原目录 (⌘F)");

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
    () => runningJobs.filter((j) => j.kind === "archive_align" || j.kind === "google_photos_archive"),
    [runningJobs]
  );
  const runningTagJobs = useMemo(
    () => runningJobs.filter((j) => j.kind === "tag_index"),
    [runningJobs]
  );
  const runningWarmupJobs = useMemo(
    () => runningJobs.filter(isWarmupPreviewJob),
    [runningJobs]
  );
  const selectedSourceObj = useMemo(
    () => (selectedSourceId ? summary?.sources?.find((s) => s.id === selectedSourceId) ?? null : null),
    [selectedSourceId, summary?.sources]
  );

  async function handleUpdateCloudPreviewSettings(payload: {
    enabled: boolean;
    budget_mb?: number;
    access_key_id?: string;
    secret_access_key?: string;
  }): Promise<CloudPreviewStatus | null> {
    if (cloudKey(archiveConfig?.cloud) !== cloudKey(archive.draft.cloud)) throw new Error(tr("请先保存归档目标"));
    const reqPayload = {
      ...payload,
      ...(payload.access_key_id || !hasKeys(archive.familyKeys)
        ? {}
        : {
            access_key_id: archive.familyKeys.access_key_id.trim(),
            secret_access_key: archive.familyKeys.secret_access_key.trim(),
          }),
    };
    const st = await api.setCloudPreviewSettings(reqPayload);
    setCloudPreviewStatus(st);
    setCloudPreviewRevision((v) => v + 1);
    showToast(
      st.enabled
        ? tr("已开启云端按需缩略预览（本次上限 {0}）", formatBudgetBytes(st.budget_bytes))
        : tr("已关闭云端按需预览（恢复 0 流量模式）")
    );
    return st;
  }

  async function handleStartWarmupPreviews(payload: {
    mode: "local_only" | "standard_cloud";
    budget_mb?: number;
  }) {
    const job = await api.startWarmupPreviewsJob({
      mode: payload.mode,
      budget_mb: payload.budget_mb,
      ...(payload.mode === "standard_cloud" && hasKeys(archive.familyKeys)
        ? {
            access_key_id: archive.familyKeys.access_key_id.trim(),
            secret_access_key: archive.familyKeys.secret_access_key.trim(),
          }
        : {}),
    });
    upsertJobState(job);
    showToast(
      payload.mode === "local_only"
        ? tr("已开始本地低清预览预热（0 云端流量）")
        : tr("已开始标准层低清预览补齐任务")
    );
  }

  const runningCleanupJobs = useMemo(
    () => runningJobs.filter((j) => j.kind === "cleanup_trash"),
    [runningJobs]
  );
  const runningAIAdviseJobs = useMemo(
    () => runningJobs.filter((j) => j.kind === "ai_advise"),
    [runningJobs]
  );
  const finishedAdvisorJobs = useMemo(() => jobs
    .filter(job => job.kind === "ai_advise" && job.status !== "running")
    .sort((a, b) => Date.parse(b.updated_at) - Date.parse(a.updated_at)), [jobs]);
  const latestDuplicateAdvice = finishedAdvisorJobs.find(job => job.location !== "bursts");
  const aiAdvice = latestDuplicateAdvice && !dismissedAdvice.has(latestDuplicateAdvice.id)
    ? latestDuplicateAdvice.advice_result : undefined;
  const latestBurstAdvice = finishedAdvisorJobs.find(job => job.location === "bursts" && job.advice_result);
  useEffect(() => {
    if (!latestBurstAdvice?.advice_result || appliedBurstAdvice.current === latestBurstAdvice.id) return;
    appliedBurstAdvice.current = latestBurstAdvice.id;
    const picks = Object.fromEntries(latestBurstAdvice.advice_result.advices
      .filter(advice => advice.cluster_id.startsWith("bst_") && advice.recommended_keep_replica_id)
      .map(advice => [advice.cluster_id, advice.recommended_keep_replica_id]));
    if (Object.keys(picks).length) setKeepOverrides(previous => ({ ...previous, ...picks }));
  }, [latestBurstAdvice]);
  useEffect(() => {
    if (!coreOnline || !runningAIAdviseJobs.length) return;
    const timer = window.setInterval(refreshJobs, 2500);
    return () => window.clearInterval(timer);
  }, [coreOnline, runningAIAdviseJobs.length]);
  const advisorJobsFor = (area: "bursts" | "duplicates" | "all") => {
    const matches = (job: ScanJob) => area === "all" || (area === "bursts") === (job.location === "bursts");
    const running = runningAIAdviseJobs.filter(matches);
    const last = finishedAdvisorJobs.find(matches);
    return running.length ? running : last && !dismissedAdvice.has(last.id) ? [last] : [];
  };

  const runningScanJobs = useMemo(
    () =>
      runningJobs.filter(
        (j) =>
          j.kind !== "archive_align" &&
          j.kind !== "google_photos_archive" &&
          j.kind !== "tag_index" &&
          j.kind !== "cleanup_trash" &&
          j.kind !== "ai_advise"
      ),
    [runningJobs]
  );

  const archivedAssetsCount = archiveConfig?.local_archived_count ?? 0;
  useEffect(() => {
    ++postAlignReqIdRef.current;
    postAlignAutoLoadedKeyRef.current = "";
    setPostAlignCleanup(null);
    setPostAlignPreviewBusy(false);
    setPendingCleanup(previous => previous?.strategyBadge ? null : previous);
  }, [archive.localCleanup, targetLoc, keepOneSource]);

  useEffect(() => {
    if (tab !== "plan" || archivePane !== "regular") {
      postAlignAutoLoadedKeyRef.current = "";
      return;
    }
    if (!coreOnline || archive.auto?.enabled || !archive.localCleanup || archivedAssetsCount <= 0 || runningAlignJobs.length) {
      return;
    }
    if (postAlignCleanup || postAlignPreviewBusy) {
      return;
    }
    const effectiveTarget = targetLoc.trim();
    const key = `${effectiveTarget}|${archivedAssetsCount}|${keepOneSource ? "1" : "0"}`;
    if (postAlignAutoLoadedKeyRef.current === key) {
      return;
    }
    postAlignAutoLoadedKeyRef.current = key;
    void loadPostAlignCleanupPreview({ silent: true });
  }, [
    tab,
    archivePane,
    coreOnline,
    archive.auto?.enabled,
    archive.localCleanup,
    runningAlignJobs.length,
    archivedAssetsCount,
    targetLoc,
    keepOneSource,
    postAlignCleanup,
    postAlignPreviewBusy,
  ]);
  const latestFinishedAlignJob = useMemo(
    () =>
      jobs.find(
        (j) =>
          (j.kind === "archive_align" || j.kind === "google_photos_archive") &&
          j.status !== "running"
      ) ?? null,
    [jobs]
  );
  const runningLocations = useMemo(() => new Set(runningJobs.map((j) => j.location)), [runningJobs]);

  const needsAlignConfig = Boolean(
    (externalSummary?.sources_count ?? 0) > 0 && archiveConfig && !archiveConfig.configured
  );
  const totalBurstFrames = useMemo(
    () => sourceFilteredBurstStacks.reduce((acc, s) => acc + s.count, 0),
    [sourceFilteredBurstStacks]
  );
  const hasReadOnlyBursts = useMemo(
    () =>
      sourceFilteredBurstStacks.some((st) =>
        st.assets.some((a) => !a.canonical_uri || a.canonical_uri.includes("://"))
      ),
    [sourceFilteredBurstStacks]
  );
  const activeCardMeta = BUILTIN_SOURCE_CARDS.find((c) => c.id === activeSheet);

  const tagDiscardedCount = tagData?.tags?.find((t) => t.tag === "待清理")?.count ?? 0;
  const dedupeDiscardedCount = discardedReady ? discardedAssets.length : tagDiscardedCount;

  const renderCheckGlyph = (size = 12) => (
    <svg width={size} height={size} viewBox="0 0 12 12" fill="none" aria-hidden="true">
      <path
        d="M2.4 6.3L4.9 8.8L9.6 3.5"
        stroke="currentColor"
        strokeWidth="1.9"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
    </svg>
  );

  const batchBarConfig: {
    count: number;
    totalBytes?: number;
    itemUnit?: string;
    onSelectAll?: () => void;
    canSelectAll?: boolean;
    onClear: () => void;
    actions: BatchSelectionAction[];
  } | null = (() => {
    const disabledAll = busy || !coreOnline || runningCleanupJobs.length > 0;
    if (tab === "timeline" && selectedTimelineIds.size > 0) {
      const ids = Array.from(selectedTimelineIds);
      let bytes = 0;
      for (const id of ids) bytes += timelineAssetSizeById.get(id) ?? 0;
      const inClutter = timelineFilter === "clutter";
      return {
        count: ids.length,
        totalBytes: bytes,
        itemUnit: tr("张"),
        canSelectAll: ids.length < selectableTimelineIds.length,
        onSelectAll: () => setSelectedTimelineIds(new Set(selectableTimelineIds)),
        onClear: () => {
          setSelectedTimelineIds(new Set());
          timelineAnchorRef.current = null;
        },
        actions: [
          {
            id: "mark-discard",
            label: tr("标为待清理"),
            disabled: disabledAll,
            onClick: () =>
              void handleBatchMarkDiscarded(ids, () => {
                setSelectedTimelineIds(new Set());
                timelineAnchorRef.current = null;
              }),
          },
          {
            id: "toggle-clutter",
            label: inClutter ? tr("移回照片") : tr("标为杂图"),
            disabled: disabledAll,
            onClick: () =>
              void handleBatchSetCategory(ids, inClutter ? "family" : "non_photo", () => {
                setSelectedTimelineIds(new Set());
                timelineAnchorRef.current = null;
              }),
          },
          {
            id: "trash-selected",
            label: tr("移入废纸篓…"),
            tone: "danger",
            disabled: disabledAll,
            onClick: () => void handleBatchTrashAssets(ids, { tagFirst: true }),
          },
        ],
      };
    }

    if (tab === "dedupe" && dedupeSubView === "exact" && selectedExactGroupIds.size > 0) {
      const ids = Array.from(selectedExactGroupIds);
      const selectedClusterMap = new Map(filteredExactClusters.map((c) => [c.asset_id, c]));
      let bytes = 0;
      let anySkipped = false;
      let anyUnskipped = false;
      for (const id of ids) {
        const c = selectedClusterMap.get(id);
        if (c) bytes += c.reclaimable_bytes || 0;
        if (skippedDedupeAssets.has(id)) anySkipped = true;
        else anyUnskipped = true;
      }
      const actions: BatchSelectionAction[] = [];
      if (anyUnskipped) {
        actions.push({
          id: "exact-skip",
          label: tr("跳过已选"),
          disabled: disabledAll,
          onClick: () => {
            setSkippedDedupeAssets((prev) => {
              const next = new Set(prev);
              for (const id of ids) next.add(id);
              return next;
            });
            setSelectedExactGroupIds(new Set());
            exactAnchorRef.current = null;
            showToast(tr("已跳过 {0} 组重复照片", ids.length));
          },
        });
      }
      if (anySkipped) {
        actions.push({
          id: "exact-unskip",
          label: tr("取消跳过"),
          disabled: disabledAll,
          onClick: () => {
            setSkippedDedupeAssets((prev) => {
              const next = new Set(prev);
              for (const id of ids) next.delete(id);
              return next;
            });
            setSelectedExactGroupIds(new Set());
            exactAnchorRef.current = null;
            showToast(tr("已恢复 {0} 组重复照片参与清理", ids.length));
          },
        });
      }
      actions.push({
        id: "exact-clean",
        label: tr("清理已选 {0} 组…", ids.length),
        tone: "danger",
        disabled: disabledAll || Boolean(previewRequest) || !groups.exact.ready,
        onClick: () =>
          void previewExact(
            undefined,
            filteredExactClusters,
            skippedDedupeAssets,
            selectedExactGroupIds
          ),
      });
      return {
        count: ids.length,
        totalBytes: bytes,
        itemUnit: tr("组"),
        canSelectAll: ids.length < orderedExactIds.length,
        onSelectAll: () => setSelectedExactGroupIds(new Set(orderedExactIds)),
        onClear: () => {
          setSelectedExactGroupIds(new Set());
          exactAnchorRef.current = null;
        },
        actions,
      };
    }

    if (tab === "dedupe" && dedupeSubView === "discarded" && selectedDiscardedIds.size > 0) {
      const ids = Array.from(selectedDiscardedIds);
      const sizeMap = new Map(discardedAssets.map((a) => [a.id, a.size_bytes ?? 0]));
      let bytes = 0;
      for (const id of ids) bytes += sizeMap.get(id) ?? 0;
      return {
        count: ids.length,
        totalBytes: bytes,
        itemUnit: tr("张"),
        canSelectAll: ids.length < orderedDiscardedIds.length,
        onSelectAll: () => setSelectedDiscardedIds(new Set(orderedDiscardedIds)),
        onClear: () => {
          setSelectedDiscardedIds(new Set());
          discardedAnchorRef.current = null;
        },
        actions: [
          {
            id: "discarded-unmark",
            label: tr("取消待清理"),
            disabled: disabledAll,
            onClick: () =>
              void handleBatchRemoveDiscarded(ids, () => {
                setSelectedDiscardedIds(new Set());
                discardedAnchorRef.current = null;
              }),
          },
          {
            id: "discarded-trash",
            label: tr("移入废纸篓…"),
            tone: "danger",
            disabled: disabledAll,
            onClick: () => void handlePreviewDiscardedCleanup(ids),
          },
        ],
      };
    }

    return null;
  })();

  const hasBatchBar = Boolean(batchBarConfig);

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
              <span className="sidebar-brand-name">RollMori</span>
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
                          <span className="update-pop-appname">RollMori</span>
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
            aria-current={tab === "timeline" ? "page" : undefined}
            onClick={() => navigateTab("timeline")}
            title={tr("照片 (⌘1)")}
          >
            <span className="nav-icon"><IconPhotos /></span>
            <span className="nav-label">{tr("照片")}</span>
            <span className="nav-count">{(galleryCount ?? summary?.assets_count ?? 0).toLocaleString()}</span>
          </button>
          <button
            className={`nav-item ${tab === "explore" ? "active" : ""}`}
            aria-current={tab === "explore" ? "page" : undefined}
            onClick={() => navigateTab("explore")}
            title={tr("按时间、地点和相机浏览")}
          >
            <span className="nav-icon"><ExploreIcon /></span>
            <span className="nav-label">{tr("探索")}</span>
          </button>
          <button
            className={`nav-item ${tab === "printing" ? "active" : ""}`}
            aria-current={tab === "printing" ? "page" : undefined}
            onClick={() => navigateTab("printing")}
          >
            <span className="nav-icon"><IconPrinter /></span>
            <span className="nav-label">{tr("照片打印")}</span>
          </button>
        </div>

        <div className="sidebar-section">
          <div className="sidebar-heading">{tr("数据源与同步")}</div>
          <button
            className={`nav-item ${tab === "overview" ? "active" : ""}`}
            aria-current={tab === "overview" ? "page" : undefined}
            onClick={() => navigateTab("overview")}
            title={tr("输入源 (⌘3)")}
          >
            <span className="nav-icon"><IconDrive /></span>
            <span className="nav-label">{tr("输入源")}</span>
            <span className="nav-count">{externalSummary?.sources_count ?? 0}</span>
          </button>
          <button
            type="button"
            className={`nav-item ${tab === "dedupe" ? "active" : ""}`}
            aria-current={tab === "dedupe" ? "page" : undefined}
            onClick={() => navigateTab("dedupe")}
            title={tr("去重清理 (⌘2)")}
          >
            <span className="nav-icon"><IconCopy /></span>
            <span className="nav-label">{tr("去重清理")}</span>
            {reclaimableGroupsCount > 0 && (
              <span className="nav-count">{reclaimableGroupsCount}</span>
            )}
          </button>
          <button
            className={`nav-item ${tab === "plan" ? "active" : ""}`}
            aria-current={tab === "plan" ? "page" : undefined}
            onClick={() => navigateTab("plan")}
            title={tr("归档同步 (⌘4)")}
          >
            <span className="nav-icon" data-archiving={coreOnline && runningAlignJobs.some(job => !job.queued)}>
              <IconSync />
            </span>
            <span className="nav-label">{tr("归档同步")}</span>
            {needsAlignConfig && <span className="pill warn nav-pill">{tr("待配置")}</span>}
          </button>
          <button
            className={`nav-item ${tab === "family" ? "active" : ""}`}
            aria-current={tab === "family" ? "page" : undefined}
            onClick={() => navigateTab("family")}
            title={tr("家庭空间 (⌘5)")}
          >
            <span className="nav-icon"><IconUsers /></span>
            <span className="nav-label">{tr("家庭空间")}</span>
            <span className="nav-count">{summary?.members_count ?? 1}</span>
          </button>
          <button type="button" className={`nav-item ${tab === "mobile" ? "active" : ""}`}
            onClick={() => navigateTab("mobile")} aria-current={tab === "mobile" ? "page" : undefined}>
            <span className="nav-icon"><SmartphoneIcon /></span>
            <span className="nav-label">{tr("连接手机")}</span>
            <span role="status" className={`pill nav-pill ${mobileReceiverTone(coreOnline, mobileReceiver.status)}`}>
              {mobileReceiverLabel(coreOnline, mobileReceiver.status)}
            </span>
          </button>
        </div>

        <div className="sidebar-section">
          <div className="sidebar-heading">{tr("AI 与系统")}</div>
          <div className="ai-nav-group">
            <button type="button"
              className={`nav-item ${tab === "ai" || (!aiExpanded && isAIBetaTab(tab)) ? "active" : ""}`}
              aria-current={tab === "ai" ? "page" : undefined}
              onClick={() => navigateTab("ai")}
              title={tr("AI 助手 (⌘6)")}
            >
              <span className="nav-icon"><IconSparkles /></span>
              <span className="nav-label">{tr("AI 助手")}</span>
              {aiAdvice && <span className="pill info nav-pill">{tr("已审")}</span>}
            </button>
            {aiBeta && <button type="button" className="ai-disclosure" aria-expanded={aiExpanded}
              aria-controls="ai-submenu" aria-label={tr("AI 助手子菜单")} onClick={() => setAIExpanded(open => !open)}>
              <svg width="12" height="12" viewBox="0 0 12 12" fill="none" aria-hidden>
                <path d="M4.25 2.5 7.75 6l-3.5 3.5" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round" />
              </svg>
            </button>}
          </div>
          {aiBeta && <div id="ai-submenu" hidden={!aiExpanded}>
            <button type="button" className={`nav-item ai-feature-link ${tab === "ai_search" ? "active" : ""}`}
              aria-current={tab === "ai_search" ? "page" : undefined} onClick={() => navigateTab("ai_search")}>
              <span className="nav-icon" aria-hidden>
                <svg width="15" height="15" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5">
                  <circle cx="6.8" cy="6.8" r="4.9"/><path d="m10.5 10.5 3.8 3.8" strokeLinecap="round"/>
                </svg>
              </span>
              <span className="nav-label">{tr("AI 搜图")}</span>
              <span className="ai-beta-badge">Beta</span>
            </button>
          </div>}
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
          <div className="sidebar-activities">
            {runningAlignJobs.length > 0 && (
              <ArchivePill job={runningAlignJobs[0]} online={coreOnline} open={() => { setArchivePane("regular"); navigateTab("plan"); }} />
            )}
            {runningCleanupJobs.length > 0 && (
              <button className="footer-job-pill" type="button" onClick={() => navigateTab(tab === "plan" ? "plan" : "dedupe")}
                title={tr("点击查看后台清理进度")}>
                <span className="status-dot scanning" />
                <span>{tr("后台清理 (")}{runningCleanupJobs.length})</span>
              </button>
            )}
            {runningAIAdviseJobs.length > 0 && (
              <button className="footer-job-pill" type="button" onClick={() => openAdvisorResult(runningAIAdviseJobs[0])}
                title={tr("点击查看 AI 后台审图进度")}>
                <span className="status-dot scanning" />
                <span>{tr("AI 审图 (")}{runningAIAdviseJobs.length})</span>
              </button>
            )}
            {(photoReview.phase === "running" || photoReview.phase === "saving" || indexBuild.running || ollama.busy) && (
              <button className="footer-job-pill" type="button"
                onClick={() => ollama.busy && !indexBuild.running && photoReview.phase !== "running" ? openAIModels() : navigateTab("ai")}>
                <span className="status-dot scanning" />
                <span>{tr("AI 助手")}</span>
              </button>
            )}
            {runningTagJobs.length > 0 && (
              <button className="footer-job-pill" type="button"
                onClick={() => { setTimelineFilter("tags"); navigateTab("timeline"); }}
                title={tr("点击查看智能标签识别进度")}>
                <span className="status-dot scanning" />
                <span>{tr("标签识别 (")}{runningTagJobs.length})</span>
              </button>
            )}
            {runningScanJobs.length > 0 && (
              <button className="footer-job-pill" type="button" onClick={() => navigateTab("overview")}
                title={tr("点击查看后台扫描进度")}>
                <span className="status-dot scanning" />
                <span>{tr("后台扫描 (")}{runningScanJobs.length})</span>
              </button>
            )}
            {runningJobs.length === 0 && photoReview.phase !== "running" && photoReview.phase !== "saving" && !indexBuild.running && !ollama.busy && (
              <div className="footer-status">
                <span className={`status-dot ${coreOnline ? "online" : "offline"}`} />
                <span>{coreOnline ? tr("MCP 就绪") : tr("连接中...")}</span>
              </div>
            )}
          </div>
          <button
            className="kbd-trigger"
            onClick={() => setShowShortcuts(true)}
            title={tr("快捷键一览 (⌘/)")}
          >
            ⌘/
          </button>
        </div>
      </aside>

      <div className={`mac-main${hasBatchBar ? " has-batch-bar" : ""}`}>
        <header
          className="mac-toolbar"
          {...windowDragProps}
        >
          <div className="toolbar-left">
            <h1 className="page-title">{pageTitle[tab]}</h1>
            {aiBeta && isAIBetaTab(tab) && <span className="ai-beta-badge">Beta</span>}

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
                  className={timelineFilter === "tags" && activeTag === "收藏" ? "active" : ""}
                  onClick={() => openTagAlbum("收藏")}
                >
                  {tr("收藏")}
                  {(() => {
                    const favCount = tagData?.tags?.find((t) => t.tag === "收藏")?.count ?? 0;
                    return favCount > 0 ? ` (${favCount})` : "";
                  })()}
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
                  className={timelineFilter === "tags" && activeTag !== "收藏" ? "active" : ""}
                  onClick={() => {
                    setActiveTag(null);
                    setTimelineFilter("tags");
                  }}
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
                    : tr("隐藏已归档的照片，仅展示待归档照片")
                }
              >
                <IconArchiveCheck />
                <span className="toggle-label-full">{tr("隐藏已归档")}</span>
                <span className="toggle-label-compact">{tr("隐归档")}</span>
              </button>
            )}
          </div>

          <div className="toolbar-right">
            <div className="search-wrap" {...windowNoDragProps} title={searchHint}>
              <svg aria-hidden="true" width="14" height="14" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round">
                <circle cx="6.7" cy="6.7" r="4.9" /><path d="m10.5 10.5 4 4" />
              </svg>
              <input
                ref={searchInputRef}
                className="apple-search"
                value={searchQuery}
                onChange={(e) => setSearchQuery(e.target.value)}
                aria-label={searchHint}
                aria-keyshortcuts="Meta+f"
                placeholder={tr("搜索")}
                onKeyDown={(event) => {
                  if (event.key !== "Enter" || event.nativeEvent.isComposing || !searchQuery.trim()) return;
                  if (tab !== "explore" && tab !== "overview" && tab !== "timeline" && tab !== "printing") {
                    setTimelineFilter("all");
                    setActiveTag(null);
                    setSelectedSourceId("");
                    navigateTab("timeline");
                  }
                }}
              />
              {!searchQuery && <kbd aria-hidden="true">⌘F</kbd>}
              {searchQuery && (
                <button
                  className="search-clear"
                  aria-label={tr("清除搜索")}
                  onClick={() => { setSearchQuery(""); searchInputRef.current?.focus(); }}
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
              onClick={() => {
                setSourcesView("config");
                navigateTab("overview", true);
              }}
              disabled={!coreOnline}
              title={tr("新增输入源 (⌘T)")}
            >
              <IconPlus />
              <span>{tr("新增源")}</span>
            </button>
          </div>
        </header>

        {toast && !settingsSection && (
          <div className="apple-toast" role="status" onClick={() => setToast("")}>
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

        <main className={`mac-scroll${hasBatchBar ? " has-batch-bar" : ""}`} ref={scrollMainRef}>
          <PhotoPrinting active={tab === "printing"} query={searchQuery}
            thumb={a => <MediaThumb replicaId={a.canonical_replica_id} name={a.original_name}
              uri={a.canonical_uri} mediaType={a.media_type} appleAuthorized={isAppleAuthorized}
              storageClass={a.storage_class} restoreStatus={a.restore_status} previewCached={a.preview_cached} />}
          />
          {tab === "explore" && (
            <SourceScope sources={externalSummary?.sources ?? []} value={selectedSourceId}
              onChange={id => { setSelectedSourceId(id); explorer.reset(); }} />
          )}
          {tab === "explore" && (
            <PhotoExplorer state={explorer} onOpen={setLightboxAssetId}
              onOpenDirectVideo={handleOpenDirectExploreVideo} tileSize={tileSize}
              onCancel={handleCancelJob}
              thumb={a => <MediaThumb replicaId={a.canonical_replica_id} name={a.original_name}
                uri={a.canonical_uri} mediaType={a.media_type} appleAuthorized={isAppleAuthorized}
                storageClass={a.storage_class} restoreStatus={a.restore_status}
                previewCached={a.preview_cached}
                cloudPreviewEnabled={Boolean(cloudPreviewStatus?.enabled)}
                cloudPreviewRevision={cloudPreviewRevision}
                hasLocalCompanion={hasLocalCompanionOrigin(a)} />}
            />
          )}
          {/* 主页：聚合照片浏览（含连拍组图、App 级智能标签聚合墙、杂图隔离与全库搜索） */}
          {tab === "timeline" && (() => {
            const renderPhotoGrid = (entries: Array<{ asset: Asset; burst?: BurstStack }>) => (
              <PhotoGrid
                key={pageKey}
                initialOffset={initialOffset}
                scroll={scrollMainRef}
                items={entries}
                size={tileSize}
                className={selectedTimelineIds.size > 0 ? "selection-active" : undefined}
              >
                {({ asset: a, burst }) => {
                  const isClutter = isClutterCategory(a.category);
                  const isSelected = !burst && selectedTimelineIds.has(a.id);
                  const displayTags = burst ? [] : pickCardDisplayTags(a.tags);
                  const frameEl = (
                    <div
                      className={`photo-frame clickable ${burst ? "burst-stacked" : ""}`}
                      draggable={false}
                      onClick={(e) => {
                        if (!burst && (e.metaKey || e.ctrlKey || e.shiftKey)) {
                          e.preventDefault();
                          e.stopPropagation();
                          toggleSelectionItem(
                            a.id,
                            selectableTimelineIds,
                            timelineAnchorRef,
                            setSelectedTimelineIds,
                            e.shiftKey
                          );
                          return;
                        }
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
                        storageClass={a.storage_class}
                        restoreStatus={a.restore_status}
                        previewCached={a.preview_cached}
                        cloudPreviewEnabled={Boolean(cloudPreviewStatus?.enabled)}
                        cloudPreviewRevision={cloudPreviewRevision}
                        hasLocalCompanion={hasLocalCompanionOrigin(a)}
                      />
                      {!burst && (
                        <button
                          type="button"
                          className={`tile-select-check${isSelected ? " is-selected" : ""}`}
                          aria-label={tr("选择照片")}
                          aria-pressed={isSelected}
                          onClick={(e) => {
                            e.stopPropagation();
                            toggleSelectionItem(
                              a.id,
                              selectableTimelineIds,
                              timelineAnchorRef,
                              setSelectedTimelineIds,
                              e.shiftKey
                            );
                          }}
                        >
                          {isSelected && renderCheckGlyph(12)}
                        </button>
                      )}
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
                      {!burst && a.live_video_id && <LivePhotoBadge />}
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
                    <div
                      className={`photo-tile${isSelected ? " is-selected" : ""}`}
                      data-select-id={burst ? undefined : a.id}
                      key={burst ? burst.stack_id : a.id}
                    >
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
                      {(() => {
                        const origin = primaryOrigin(a);
                        const sourceLabel = origin ? compactSourceLabel(origin) : "";
                        if (a.copy_locations && a.copy_locations.length > 1) {
                          return <PhotoLocations
                            locations={a.copy_locations}
                            cover={Boolean(burst)}
                            name={a.original_name || a.id}
                            primary={origin}
                            selectedSourceId={selectedSourceId}
                            onSource={setSelectedSourceId}
                            onInspect={() => setTraceSelection({
                              assetId: a.id, name: a.original_name || a.id,
                              replicaId: a.canonical_replica_id, uri: a.canonical_uri,
                            })}
                          />;
                        }
                        const rawDir = origin?.origin_dir || a.origin_dir || "";
                        const dirLabel = compactOriginDir(rawDir);
                        const tooltip =
                          formatOriginTooltip(a) ||
                          [origin?.source_name, rawDir].filter(Boolean).join(" · ");
                        const iconKind = origin
                          ? sourceIconKind(origin.source_kind, origin.is_mobile, origin.source_name)
                          : "folder";
                        const isSelectedSource = Boolean(
                          selectedSourceId && origin?.source_id === selectedSourceId
                        );
                        if (!sourceLabel && !dirLabel) {
                          return (
                            <div className="tile-origin-row">
                              <span className="tile-origin-empty" aria-hidden="true">—</span>
                            </div>
                          );
                        }
                        return (
                          <div className="tile-origin-row">
                            {sourceLabel &&
                              (origin?.source_id ? (
                                <button
                                  type="button"
                                  className={`tile-source-chip ${dirLabel ? "has-dir" : ""} ${
                                    isSelectedSource ? "active" : ""
                                  }`}
                                  title={tooltip || origin.source_name}
                                  onClick={(e) => {
                                    e.stopPropagation();
                                    setSelectedSourceId(origin.source_id);
                                  }}
                                >
                                  <SourceKindIcon kind={iconKind} size={11} />
                                  <span className="tile-source-label">{sourceLabel}</span>
                                </button>
                              ) : (
                                <span
                                  className={`tile-source-chip readonly ${dirLabel ? "has-dir" : ""}`}
                                  title={tooltip || sourceLabel}
                                >
                                  <SourceKindIcon kind={iconKind} size={11} />
                                  <span className="tile-source-label">{sourceLabel}</span>
                                </span>
                              ))}
                            {dirLabel && (
                              <span className="tile-origin-dir mono" title={rawDir}>
                                {dirLabel}
                              </span>
                            )}
                          </div>
                        );
                      })()}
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
                            {selectedSourceId && (() => {
                              const activeSrc = summary?.sources?.find((s) => s.id === selectedSourceId);
                              const srcName = activeSrc ? compactSourceLabel(activeSrc.name) || activeSrc.name : scopeLabel(selectedSourceId);
                              return (
                                <button
                                  type="button"
                                  className="tag-chip active"
                                  title={activeSrc?.name || srcName}
                                  onClick={() => setSelectedSourceId("")}
                                >
                                  <span>{tr("来源")}：{srcName}</span>
                                  <span className="tag-chip-x">✕</span>
                                </button>
                              );
                            })()}
                          </div>
                          <button
                            className="mini-btn"
                            type="button"
                            onClick={() => {
                              setActiveTag(null);
                              setSearchQuery("");
                              setSelectedSourceId("");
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
                                ? tr("当前已开启「隐藏已归档」，该标签下的照片可能均已归档。")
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
                    <SourceScope sources={externalSummary?.sources ?? []} value={selectedSourceId}
                      bursts={timelineFilter === "bursts"} onChange={setSelectedSourceId}>
                      <WorkspaceAlbum busy={busy || runningCleanupJobs.length > 0}
                        onSetup={() => { setArchivePane("tiers"); navigateTab("plan", true); }}
                        onArchived={() => void refreshAll()} />
                    </SourceScope>

                    {selectedSourceObj?.kind === "s3-oss" && (
                      <CloudPreviewBar
                        status={cloudPreviewStatus}
                        hasSessionKeys={hasKeys(archive.familyKeys)}
                        online={coreOnline}
                        warmupJob={runningWarmupJobs[0] ?? null}
                        onTogglePreview={async (enabled, budgetMb) => {
                          try {
                            await handleUpdateCloudPreviewSettings({ enabled, budget_mb: budgetMb });
                          } catch (err) {
                            showToast(s3LifecycleErrorMessage(err));
                          }
                        }}
                        onWarmupLocal={async () => {
                          try {
                            await handleStartWarmupPreviews({ mode: "local_only" });
                          } catch (err) {
                            showToast(s3LifecycleErrorMessage(err));
                          }
                        }}
                        onOpenSettings={() => {
                          archive.setShowCloud(true);
                          setOpenLifecyclePanel(true);
                          setArchivePane("regular");
                          navigateTab("plan", true);
                        }}
                      />
                    )}

                    {timelineFilter === "bursts" && (
                      <AdvisorActivity jobs={advisorJobsFor("bursts")} online={coreOnline}
                        stopping={stoppingAdvice} cancel={cancelAdvisor} dismiss={dismissAdvisor} />
                    )}

                    {timelineFilter === "bursts" && sourceFilteredBurstStacks.length > 0 && (
                      <div className="burst-action-bar">
                        <span className="burst-action-summary">
                          {tr("共")} {sourceFilteredBurstStacks.length} {tr("组连拍（")}{totalBurstFrames} {tr("张）· 支持逐组精选或一键保留每组推荐最佳")}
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

                    {timelineFilter === "clutter" && (() => {
                      const discardedCount = filteredAssets.filter((a) =>
                        (a.tags ?? []).some((t) => t === "待清理" || t === "discard")
                      ).length;
                      if (discardedCount === 0) return null;
                      return (
                        <div className="burst-action-bar">
                          <span className="burst-action-summary">
                            {tr("已标记 {0} 项「待清理」（手机/桌面同步，已排除出常规归档）", discardedCount)}
                          </span>
                          <div className="header-actions">
                            <button
                              className="apple-btn primary compact-btn"
                              type="button"
                              onClick={() => void handlePreviewDiscardedCleanup()}
                              disabled={busy || !coreOnline || runningCleanupJobs.length > 0}
                            >
                              {tr("预览移入废纸篓")}
                            </button>
                          </div>
                        </div>
                      );
                    })()}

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
                    {displayTimelineEntries.length === 0 && (timelinePending || queryLoading || timelineError) ? (
                      (timelinePending || queryLoading) && <LoadingGrid />
                    ) : displayTimelineEntries.length === 0 ? (() => {
                      const allHiddenByArchive =
                        globalSettings.hideArchived &&
                        !searchQuery &&
                        !selectedSourceId &&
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
                              : selectedSourceId && !searchQuery
                              ? selectedSourceId === "@library" ? tr("本机原片库暂无匹配项目") : tr("该来源下暂无照片")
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
                              ? tr("当前已开启「隐藏已归档」，新拍摄或新接入的待归档照片会自动出现在此处。")
                              : selectedSourceId && !searchQuery
                              ? selectedSourceId === "@library" ? tr("取回的原片会保存在这里。") : tr("可切换其他来源或清除来源筛选查看全部照片。")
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
                          ) : selectedSourceId ? (
                            <button
                              className="apple-btn secondary"
                              type="button"
                              onClick={() => setSelectedSourceId("")}
                            >
                              {tr("查看全部来源")}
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
                      browseTime ? (
                        <>
                          <TimelineBrowser frame={frame} entries={displayTimelineEntries} english={locale === "en"}
                            change={changeTime} back={backTime} prefer={preferTimeCover}
                            thumb={a => <MediaThumb replicaId={a.canonical_replica_id} name={a.original_name}
                              uri={a.canonical_uri} mediaType={a.media_type} appleAuthorized={isAppleAuthorized}
                              storageClass={a.storage_class} restoreStatus={a.restore_status}
                              previewCached={a.preview_cached} hasLocalCompanion={hasLocalCompanionOrigin(a)} />} />
                          {frame.view === "all" && renderPhotoGrid(visibleEntries)}
                        </>
                      ) : renderPhotoGrid(displayTimelineEntries)
                    )}
                  </>
                )}
              </div>
            );
          })()}

          {/* 输入源工作台：数据看板 + 接入配置 */}
          {tab === "overview" && (
            <SourcesWorkspace
              library={summary?.library}
              onViewLibrary={viewLibrary}
              onManageLibrary={() => openSettings("general")}
              summary={externalSummary}
              filteredSources={filteredSources}
              searchQuery={searchQuery}
              view={sourcesView}
              onViewChange={setSourcesView}
              needsAlignConfig={needsAlignConfig}
              alignNudgeDismissed={alignNudgeDismissed}
              onDismissAlignNudge={() => setAlignNudgeDismissed(true)}
              onNavigatePlan={(openCloud, location) => {
                if (location) {
                  const matches = cloudSources.filter(c=>sourceLocation(c)===location.replace(/\/+$/, ""));
                  if(matches.length!==1) {openSourceConfig("s3");return;}
                  archive.edit({cloud:matches[0]});
                }
                if (openCloud) { setArchivePane("regular"); setOpenLifecyclePanel(false); archive.setShowCloud(true); }
                navigateTab("plan", true);
              }}
              scanning={runningScanJobs.some(job => job.kind !== "photo_metadata" && !isWarmupPreviewJob(job))}
              onNavigateDedupe={(sourceId, view) => {
                setDedupeSourceId(sourceId || "");
                setDedupeInsightCategory("");
                handleDedupeSubViewChange(view ?? (reclaimableGroupsCount > 0 ? "exact" : "insights"));
                navigateTab("dedupe", true);
              }}
              onViewSourcePhotos={(sourceId) => {
                setSelectedSourceId(sourceId);
                navigateTab("timeline", true);
              }}
              jobs={jobs}
              onMobile={() => navigateTab("mobile")}
              runningScanJobs={runningScanJobs}
              onCancelJob={(jobId) => void handleCancelJob(jobId)}
              candidates={candidates}
              discovering={discovering}
              onOpenDiscoverModal={() => {
                setDiscoverModalOpen(true);
                if (candidates.length === 0 && !discovering) {
                  void runDiscoverLocal(true);
                }
              }}
              autoScanEnabled={autoScanEnabled}
              onToggleAutoScan={toggleAutoScan}
              onRescanSources={(sourceId) => void handleRescanSources(sourceId)}
              onRescanApplePhotos={() =>
                void scanApplePhotosDirect({ navigateToTimeline: false })
              }
              onDeleteSource={(sourceId, name, kind) =>
                void handleDeleteSource(sourceId, name, kind)
              }
              onOpenSourceConfig={(kind) => openSourceConfig(kind)}
              googlePhotosStatus={googlePhotosStatus}
              savedCloudBucket={archive.saved?.cloud?.bucket?.trim() || ""}
              busy={busy}
              coreOnline={coreOnline}
              formatBytes={formatBytes}
              sourceKindLabel={sourceKindLabel}
            />
          )}

          {/* 全局可控去重清理工作台 */}
          {tab === "dedupe" && (
            <DedupeWorkspace
              subView={dedupeSubView}
              onSubViewChange={handleDedupeSubViewChange}
              sourceId={dedupeSourceId}
              onSourceIdChange={setDedupeSourceId}
              insightCategory={dedupeInsightCategory}
              onInsightCategoryChange={setDedupeInsightCategory}
              sources={summary?.sources ?? []}
              summary={summary}
              onInsightPageChange={(offset) => {
                setInsightOffset(offset);
                scrollMainRef.current?.scrollTo({ top: 0 });
              }}
              overview={dedupeOverview}
              overviewLoading={dedupeOverviewLoading || (!!dedupeOverview &&
                (dedupeOverview.category !== dedupeInsightCategory ||
                 (dedupeOverview.offset ?? 0) !== insightOffset))}
              overviewError={dedupeOverviewError}
              onRetryOverview={() => setDedupeOverviewRetry((n) => n + 1)}
              exactClusters={clusters}
              exactReady={groups.exact.ready}
              exactPending={groups.exact.pending}
              exactError={groups.exact.error}
              onRetryExact={groups.exact.retry}
              similarClusters={similarClusters}
              similarReady={groups.similar.ready}
              similarPending={groups.similar.pending}
              similarError={groups.similar.error}
              onRetrySimilar={groups.similar.retry}
              discardedCount={dedupeDiscardedCount}
              discardedLoading={discardedLoading}
              onPreviewAllDiscarded={() => void handlePreviewDiscardedCleanup()}
              keepOverrides={keepOverrides}
              onApplyKeepOverrides={setKeepOverrides}
              skippedAssetIds={skippedDedupeAssets}
              onToggleSkipAsset={handleToggleSkipDedupeAsset}
              onResetSkippedAssets={() => setSkippedDedupeAssets(new Set())}
              cleanupLogs={cleanupLogs}
              onCleanupMarked={handleCleanupMarked}
              onRestoreCleanup={handleRestoreCleanup}
              onBatchRestore={ids => {
                const done = new Set(ids);
                setCleanupLogs(previous => previous.filter(log => !done.has(log.id)));
                archive.closePreview();
                void refreshAll();
              }}
              runningCleanupJobs={runningCleanupJobs}
              onCancelJob={(jobId) => void handleCancelJob(jobId)}
              advisorJobs={advisorJobsFor("duplicates")}
              stoppingAdvice={stoppingAdvice}
              onCancelAdvisor={cancelAdvisor}
              onDismissAdvisor={dismissAdvisor}
              aiBusy={aiBusy}
              runningAIAdviseCount={runningAIAdviseJobs.length}
              ollamaBusy={ollama.busy}
              onRunAdvisor={() => void handleRunBYOKAdvisor()}
              onPreviewExact={(filteredList, skippedIds) =>
                void previewExact(undefined, filteredList, skippedIds)
              }
              previewBusy={Boolean(previewRequest)}
              busy={busy}
              coreOnline={coreOnline}
              onNavigatePlan={() => navigateTab("plan", true)}
              onInspectInsight={(item) => {
                const rep =
                  item.replicas.find((r) => r.id === item.canonical_replica_id) ??
                  item.replicas[0];
                setTraceSelection({
                  assetId: item.asset_id,
                  name: item.original_name,
                  keepId: item.canonical_replica_id || rep?.id,
                  replicaId: rep?.id,
                  uri: rep?.uri,
                  details: item.reason || undefined,
                });
              }}
              formatBytes={formatBytes}
              renderExactGrid={(filteredList, skippedIds, onToggleSkip) => (
                <ClusterGrid
                  key={`clusters:${dedupeSourceId}`}
                  initialOffset={initialOffset}
                  scroll={scrollMainRef}
                  items={filteredList}
                  count={replicaCount}
                  className={selectedExactGroupIds.size > 0 ? "selection-active" : undefined}
                  getCardSelectId={(c) => c.asset_id}
                  isCardSelected={(c) => selectedExactGroupIds.has(c.asset_id)}
                >
                  {(c, start, end) => {
                    const keepId = selectedCopy(c, keepOverrides);
                    const keep = c.replicas.find((r) => r.id === keepId);
                    const adv = aiAdvice?.advices?.find((a) => a.cluster_id === c.asset_id);
                    const isSkipped = skippedIds.has(c.asset_id);
                    const isGroupSelected = selectedExactGroupIds.has(c.asset_id);
                    return (
                      <div className={isSkipped ? "dedupe-card-skipped" : undefined}>
                        {start === 0 && (
                          <div className="dedupe-card-head">
                            <div className="dedupe-head-left">
                              <button
                                type="button"
                                className={`dedupe-group-check${isGroupSelected ? " is-selected" : ""}`}
                                aria-label={tr("选择重复组")}
                                aria-pressed={isGroupSelected}
                                onClick={(e) => {
                                  e.stopPropagation();
                                  toggleSelectionItem(
                                    c.asset_id,
                                    orderedExactIds,
                                    exactAnchorRef,
                                    setSelectedExactGroupIds,
                                    e.shiftKey
                                  );
                                }}
                              >
                                {isGroupSelected && renderCheckGlyph(10)}
                              </button>
                              <span>{tr("{0} 份文件 · 扫描时 SHA-256 一致", c.replica_count)}</span>
                              {isSkipped && <span className="pill subtle">{tr("已跳过")}</span>}
                              {adv && <span className="pill info">{tr("AI：")}{adv.reason}</span>}
                            </div>
                            <div className="header-actions">
                              <button
                                type="button"
                                className="mini-btn"
                                disabled={busy || runningCleanupJobs.length > 0}
                                onClick={() => onToggleSkip(c.asset_id)}
                              >
                                {isSkipped ? tr("恢复清理") : tr("跳过本组")}
                              </button>
                              <button
                                type="button"
                                className="mini-btn"
                                disabled={busy}
                                onClick={() =>
                                  setTraceSelection({
                                    assetId: c.asset_id,
                                    keepId,
                                    name: keep?.original_name || c.replicas[0].original_name,
                                    replicaId: keepId,
                                    uri: keep?.uri,
                                  })
                                }
                              >
                                {tr("位置与归档")}
                              </button>
                              <button
                                type="button"
                                className="mini-btn"
                                onClick={() => void previewExact(c)}
                                disabled={
                                  busy ||
                                  isSkipped ||
                                  !groups.exact.ready ||
                                  !coreOnline ||
                                  runningCleanupJobs.length > 0
                                }
                              >
                                {tr("预览本组清理")}
                              </button>
                            </div>
                          </div>
                        )}
                        <div className="dedupe-grid">
                          {c.replicas.slice(start, end).map((r) => {
                            const isMaster = r.id === keepId;
                            return (
                              <button
                                type="button"
                                aria-pressed={isMaster}
                                className={`dedupe-item clickable-card ${isMaster ? "master" : ""}`}
                                key={r.id}
                                draggable={false}
                                disabled={
                                  busy ||
                                  isSkipped ||
                                  !groups.exact.ready ||
                                  runningCleanupJobs.length > 0
                                }
                                onClick={(e) => {
                                  if (e.metaKey || e.ctrlKey || e.shiftKey) {
                                    e.preventDefault();
                                    e.stopPropagation();
                                    toggleSelectionItem(
                                      c.asset_id,
                                      orderedExactIds,
                                      exactAnchorRef,
                                      setSelectedExactGroupIds,
                                      e.shiftKey
                                    );
                                    return;
                                  }
                                  setKeepOverrides((prev) => ({ ...prev, [c.asset_id]: r.id }));
                                }}
                                title={r.uri}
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
                                      {isMaster ? tr("将保留") : tr("改为保留此处")}
                                    </span>
                                    <span className="muted">{formatBytes(r.size_bytes)}</span>
                                  </div>
                                  <div className="row-title">{r.original_name}</div>
                                  <div className="row-sub mono">{r.uri}</div>
                                </div>
                              </button>
                            );
                          })}
                        </div>
                      </div>
                    );
                  }}
                </ClusterGrid>
              )}
              renderSimilarGrid={() =>
                similarClusters.length === 0 ? (
                  <div className="empty-card dd-empty-card">
                    <div className="empty-icon"><IconCopy /></div>
                    <div className="empty-title">{tr("没有发现视觉相似照片")}</div>
                    <p className="empty-desc">
                      {tr("有相似照片时可在这里对比画面、查看文件位置和归档记录。")}
                    </p>
                  </div>
                ) : (
                  <ClusterGrid
                    key="similarClusters"
                    initialOffset={initialOffset}
                    scroll={scrollMainRef}
                    items={similarClusters}
                    count={memberCount}
                  >
                    {(sc, start, end) => {
                      const adv = aiAdvice?.advices?.find((a) => a.cluster_id === sc.cluster_id);
                      return (
                        <>
                          {start === 0 && (
                            <div className="dedupe-card-head">
                              <div className="dedupe-head-left">
                                <span>{tr("{0} 张相似照片", sc.members.length)}</span>
                                {sc.preferred_asset_id && <span className="pill ok">{tr("已优选")}</span>}
                                {adv && <span className="pill info">{tr("AI：")}{adv.reason}</span>}
                              </div>
                              <button type="button" className="mini-btn dd-compare-btn"
                                onClick={() => setCompareCluster(sc)}>{tr("并排比较")}</button>
                            </div>
                          )}
                          <div className="dedupe-grid">
                            {sc.members.slice(start, end).map((m) => {
                              const r = m.replica;
                              const reference = r.id === sc.canonical_replica_id;
                              const compressed = m.relation === "possible_compressed";
                              const picked = m.asset_id === sc.preferred_asset_id;
                              const details = reference
                                ? tr("参考图仅用于比较画面，无法据此认定原图。")
                                : compressed
                                ? tr("拍摄时间相同，画面接近，尺寸和文件大小均小于参考图。仍需人工核对。")
                                : tr("画面与参考图相近，文件内容可能不同。");
                              const size =
                                (r.width && r.height ? `${r.width}×${r.height} · ` : "") +
                                formatBytes(r.size_bytes);
                              const openTrace = () =>
                                setTraceSelection({
                                  assetId: m.asset_id,
                                  replicaId: r.id,
                                  uri: r.uri,
                                  name: r.original_name,
                                  details,
                                  captureTime: m.date_reliable ? m.capture_time : undefined,
                                });
                              return (
                                <div
                                  className={`dedupe-item dd-similar-item${picked ? " dd-picked" : ""}`}
                                  key={r.id}
                                >
                                  <button type="button" className="dd-open-trace" onClick={openTrace}
                                    title={details} aria-label={tr("位置与归档") + " · " + r.original_name}>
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
                                        <span className={`pill ${reference ? "info" : "subtle"}`}>
                                          {reference ? tr("参考图") : tr("距离 {0}", m.hamming_distance)}
                                        </span>
                                        {compressed && (
                                          <span className="pill warn">{tr("疑似压缩")}</span>
                                        )}
                                        <span className="muted" title={size}>
                                          {size}
                                        </span>
                                      </div>
                                      <div className="row-title">{r.original_name}</div>
                                      <div className="row-sub trace-link">
                                        {tr("{0} 个位置 · {1} 条归档记录", m.copy_count, m.archive_count)} ›
                                      </div>
                                    </div>
                                  </button>
                                  <button type="button" className={`mini-btn${picked ? " active-toggle" : ""}`}
                                    disabled={busy || !coreOnline || !groups.similar.ready}
                                    aria-pressed={picked} title={r.original_name}
                                    onClick={() => chooseSimilar(sc, m.asset_id)}>
                                    {picked ? tr("取消优选") : sc.preferred_asset_id ? tr("改选") : tr("优选")}
                                  </button>
                                </div>
                              );
                            })}
                          </div>
                        </>
                      );
                    }}
                  </ClusterGrid>
                )
              }
              renderDiscardedGrid={() => (
                <PhotoGrid
                  key={`discarded:${dedupeSourceId}`}
                  initialOffset={initialOffset}
                  scroll={scrollMainRef}
                  items={discardedAssets}
                  size={tileSize}
                  className={selectedDiscardedIds.size > 0 ? "selection-active" : undefined}
                >
                  {(a) => {
                    const isSelected = selectedDiscardedIds.has(a.id);
                    return (
                      <div
                        className={`photo-tile${isSelected ? " is-selected" : ""}`}
                        data-select-id={a.id}
                        key={a.id}
                      >
                        <div className="single-frame-shell">
                          <div
                            className="photo-frame clickable"
                            draggable={false}
                            onClick={(e) => {
                              if (e.metaKey || e.ctrlKey || e.shiftKey) {
                                e.preventDefault();
                                e.stopPropagation();
                                toggleSelectionItem(
                                  a.id,
                                  orderedDiscardedIds,
                                  discardedAnchorRef,
                                  setSelectedDiscardedIds,
                                  e.shiftKey
                                );
                                return;
                              }
                              setLightboxAssetId(a.id);
                            }}
                          >
                            <MediaThumb
                              replicaId={a.canonical_replica_id}
                              name={a.original_name}
                              uri={a.canonical_uri}
                              mediaType={a.media_type}
                              appleAuthorized={isAppleAuthorized}
                              storageClass={a.storage_class}
                              restoreStatus={a.restore_status}
                              previewCached={a.preview_cached}
                              cloudPreviewEnabled={Boolean(cloudPreviewStatus?.enabled)}
                              cloudPreviewRevision={cloudPreviewRevision}
                              hasLocalCompanion={hasLocalCompanionOrigin(a)}
                            />
                            <button
                              type="button"
                              className={`tile-select-check${isSelected ? " is-selected" : ""}`}
                              aria-label={tr("选择照片")}
                              aria-pressed={isSelected}
                              onClick={(e) => {
                                e.stopPropagation();
                                toggleSelectionItem(
                                  a.id,
                                  orderedDiscardedIds,
                                  discardedAnchorRef,
                                  setSelectedDiscardedIds,
                                  e.shiftKey
                                );
                              }}
                            >
                              {isSelected && renderCheckGlyph(12)}
                            </button>
                            <button
                              className="tile-action"
                              type="button"
                              onClick={(e) => {
                                e.stopPropagation();
                                void handleBatchRemoveDiscarded([a.id]);
                              }}
                            >
                              {tr("取消待清理")}
                            </button>
                            {a.live_video_id && <LivePhotoBadge />}
                            <span className="tile-date">{photoDate(a)}</span>
                          </div>
                        </div>
                        <div className="tile-caption">
                          <span className="tile-name">
                            {a.original_name || a.primary_sha256.slice(0, 10)}
                          </span>
                          <span className="tile-size">
                            {a.size_bytes ? formatBytes(a.size_bytes) : a.media_type}
                          </span>
                        </div>
                      </div>
                    );
                  }}
                </PhotoGrid>
              )}
            />
          )}

          {tab === "plan" && (
            <div className="page-stack archive-page">
              <ArchivePanel
                pane={archivePane} onPane={setArchivePane}
                library={summary?.library}
                onViewLibrary={viewLibrary}
                onManageLibrary={() => openSettings("general")}
                receiver={mobileReceiver.status}
                cloudSources={cloudSources}
                onManageCloud={cloud=>openSourceConfig("s3",cloud)}
                state={archive}
                online={coreOnline}
                busy={busy || runningCleanupJobs.length > 0}
                volumes={storageVolumes}
                detecting={loadingVolumes}
                refresh={() => void refreshStorageVolumes(true)}
                chooseExisting={() => pickNativeFolders(false, false, tr("选择已有备份目录"))}
                choose={() => pickNativeFolders(false, true, tr("选择对齐归档写入的目标文件夹（支持新建文件夹）"))}
                running={runningAlignJobs}
                last={latestFinishedAlignJob}
                cancel={handleCancelJob}
                onAligned={scheduleRefresh}
                onOpenTrash={() => {
                  setDedupeSourceId("");
                  setDedupeInsightCategory("");
                  handleDedupeSubViewChange("history");
                  navigateTab("dedupe", true);
                }}
                onOpenGooglePhotos={() => openSourceConfig("takeout")}
                onJob={upsertJobState}
                onGoogleStatusChanged={() => setGoogleStatusVersion((v) => v + 1)}
                googleStatusVersion={googleStatusVersion}
                cloudPreviewStatus={cloudPreviewStatus}
                warmupJob={runningWarmupJobs[0] ?? null}
                openLifecycle={openLifecyclePanel}
                onRefreshPreviewStatus={refreshCloudPreviewStatus}
                onUpdatePreviewSettings={handleUpdateCloudPreviewSettings}
                onStartWarmup={handleStartWarmupPreviews}
                notify={showToast}
              />

              {archivePane === "regular" && archive.localCleanup && archivedAssetsCount > 0 && !runningAlignJobs.length && (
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
                                  "可清理 {0} 份本地副本 · 共 {1}",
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
                            "已处理 {0} / {1} · 已移入废纸篓 {2} 份（共 {3}）",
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

              {archivePane === "regular" && !aiBeta && renderCleanupHistory()}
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
                      <button className="apple-btn secondary" type="button" disabled={busy || !coreOnline}
                        onClick={() => setInviteMember(m)}>
                        <QrCodeIcon />{tr("配对手机")}
                      </button>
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

              <FamilyCloud
                state={archive}
                device={cloudDevice}
                setDevice={name => {
                  setCloudDevice(name);
                  updateGlobalSettings({ deviceName: name });
                }}
                configure={() => {
                  archive.setShowCloud(true);
                  setArchivePane("regular");
                  navigateTab("plan", true);
                }}
                sync={action => void handleCloudSync(action)}
                disabled={busy || !coreOnline || archive.phase !== "idle"}
              />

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

          {tab === "mobile" && (
            <div className="page-stack">
              <MobileCompanionPanel receiver={mobileReceiver} online={coreOnline} busy={busy} notify={showToast} />
            </div>
          )}

          {tab === "ai_search" && aiBeta && (
            <div className="page-stack ai-search-page">
              <div role="group" aria-label={tr("搜图范围")} className="segmented">
                <button type="button" className={!indexedSearch ? "active" : ""}
                  aria-pressed={!indexedSearch} onClick={() => setIndexedSearch(false)}>{tr("快速搜图")}</button>
                <button type="button" className={indexedSearch ? "active" : ""}
                  aria-pressed={indexedSearch} onClick={() => setIndexedSearch(true)}>{tr("已索引照片")}</button>
              </div>
              {indexedSearch ? <DiscoveryPanel key="indexed" task={indexBuild} online={coreOnline} searchOnly />
                : <React.Suspense fallback={<LoadingGrid />}><QuickPhotoSearch online={coreOnline} /></React.Suspense>}
            </div>
          )}

          {/* AI 助手：状态概览 + 审图结果 + 模式 A (本机 AI Harness 插件中心) + 模式 B (内置 BYOK) */}
          {tab === "ai" && (
            <div className="page-stack">
              <AdvisorActivity jobs={advisorJobsFor("all")} online={coreOnline}
                stopping={stoppingAdvice} cancel={cancelAdvisor} dismiss={dismissAdvisor}
                showResult={openAdvisorResult} showDuplicateResult={true} />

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
                  <div className="metric-num">{mcpToolCount}</div>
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
                  <>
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
                  </>
              </div>

              <PhotoReviewPanel state={photoReview} online={coreOnline} configure={openAIModels}
                model={selectedProviderId === "ollama" && ollama.ready && ollama.sendThumbnails
                  ? ollama.id : ""} />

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
                                  title={tr("重新同步 RollMori MCP 配置与 Skill")}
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
                      title={tr("在 macOS 终端中打开带 RollMori 环境的工作目录")}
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
                        {tr("支持手动写入配置文件，已暴露")} {mcpToolCount} {tr("个原生 MCP 工具")}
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
                    showDuplicateAdvisor={true}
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
        {batchBarConfig && (
          <BatchSelectionBar {...batchBarConfig} formatBytes={formatBytes} />
        )}
        {marqueeRect && marqueeRect.width > 0 && marqueeRect.height > 0 && (
          <div
            className="marquee-selection-box"
            style={{
              left: marqueeRect.left,
              top: marqueeRect.top,
              width: marqueeRect.width,
              height: marqueeRect.height,
            }}
            aria-hidden="true"
          />
        )}
      </div>

      {paletteOpen && (
        <CommandPalette showAI={aiBeta} english={locale === "en"} onClose={() => setPaletteOpen(false)}
          onRun={cmd => {
            if (cmd.type === "focus_search") return handleRunSuggestedAction("focus_search");
            if (cmd.type === "switch_tab" || cmd.type === "new_source" || cmd.type === "toggle_help") {
              if (settingsRef.current) closeSettings();
              setShowShortcuts(false);
            }
            runCommand(cmd);
          }} />
      )}

      {(settingsSection || captureRestore === "restore_settings") && (
        <SettingsDialog
          gridControl={<div className="language-choice">
            <span>{locale === "en" ? "Photo grid" : "照片网格"} · {tileSize} px</span>
            <input type="range" aria-label={locale === "en" ? "Photo grid" : "照片网格"} min={MIN_TILE_SIZE} max={MAX_TILE_SIZE} step={4}
              value={tileSize} onChange={event => setTileSize(event.currentTarget.valueAsNumber)} />
            <button type="button" className="mini-btn" onClick={() => setTileSize(DEFAULT_TILE_SIZE)}>
              {locale === "en" ? "Reset" : "重置"}
            </button>
          </div>}
          section={settingsSection ?? "general"}
          onSection={openSettings}
          onClose={closeSettings}
          singleKeyEnabled={singleKeyShortcuts}
          onToggleSingleKey={handleToggleSingleKeyShortcuts}
          showBetaShortcuts={aiBeta}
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
                      RollMori{" "}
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
                    <div className="row-title">{tr("RollMori 本地核心引擎与 AI MCP 服务")}</div>
                    <div className="row-sub mono">
                      {tr("http://127.0.0.1:47891 · ~/.homeroll/mcp/bridge.sock（{0} 个 MCP 工具）", mcpToolCount)}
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
          {(settingsSection === "general" || captureRestore === "restore_settings") && (
            <div className="group-section">
              <div className="group-header">{tr("全局扫描与归档配置")}</div>
              <div className="inset-list">
                <OriginalLibrarySetting library={summary?.library} onViewLibrary={viewLibrary} online={coreOnline} capture={hidden} />
                <div className="list-row">
                  <div className="row-main">
                    <label className="row-title" htmlFor="restore-days">{tr("解冻后保留天数")}</label>
                    <div className="row-sub">{tr("临时副本到期后自动失效，归档原件不变。")}</div>
                  </div>
                  <select id="restore-days" className="apple-input compact-select" value={restoreDays}
                    onChange={e => updateGlobalSettings(restorePreferences(Number(e.target.value), restoreTier))}>
                    <option value={1}>{tr("1 天")}</option>
                    <option value={3}>{tr("3 天")}</option>
                    <option value={7}>{tr("7 天")}</option>
                  </select>
                </div>
                <div className="list-row">
                  <div className="row-main">
                    <label className="row-title" htmlFor="restore-tier">{tr("解冻优先级")}</label>
                    <div className="row-sub">{tr("加急解冻可能产生更高费用。")}</div>
                  </div>
                  <select id="restore-tier" className="apple-input compact-select" value={restoreTier}
                    onChange={e => updateGlobalSettings(restorePreferences(restoreDays, e.target.value))}>
                    {(["Standard", "Bulk", "Expedited"] as const).map(tier =>
                      <option key={tier} value={tier}>{restoreTierLabel(tier)}</option>)}
                  </select>
                </div>
                <div className="list-row">
                  <div className="row-main">
                    <div className="row-title">{tr("已记住的选项")}</div>
                    <div className="row-sub">{tr("仅清除本机保存的索引范围、云端对齐选项和估算容量。")}</div>
                  </div>
                  <button type="button" className="mini-btn" onClick={() =>
                    showToast(clearOptions() ? tr("已清除记住的选项") : tr("无法清除记住的选项"))}>
                    {tr("清除选项")}
                  </button>
                </div>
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
                      {tr("开启后在「照片」页自动隐藏已归档的照片，仅展示待归档新照片{0}。", (summary?.archived_assets_count ?? 0) > 0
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

                {archive.localCleanup && (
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
                        disabled={!coreOnline || archive.phase !== "idle" || !!runningAlignJobs.length || !!runningCleanupJobs.length}
                        onClick={() => void archive.save(false, { ...archive.draft, keep_one_source: !keepOneSource })}
                      >
                        {keepOneSource ? tr("保留 1 份源") : tr("仅留归档盘")}
                      </button>
                    </div>
                  </div>
                )}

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
                            archive.edit({
                              target_location: paths[0],
                              volume_name: matchingVolume(paths[0], storageVolumes)?.name ?? "",
                            });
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

      {/* 本地自动发现照片源独立确认弹窗 */}
      {discoverModalOpen && (() => {
        const selectedCandidateCount = candidates.filter(
          (c) => !c.already_connected && c.kind !== "apple-photos" && selectedCandidates[c.path]
        ).length;
        return (
          <div className="sheet-backdrop" onClick={() => setDiscoverModalOpen(false)}>
            <div className="apple-sheet discover-modal-sheet" onClick={(e) => e.stopPropagation()}>
              <div className="sheet-head">
                <div>
                  <h2>{tr("自动发现本机照片源")}</h2>
                  <div className="discover-modal-sub">
                    {tr("仅显示未接入的目录，跳过原片库和归档目录。")}
                  </div>
                </div>
                <div className="header-actions">
                  <button
                    className="mini-btn"
                    type="button"
                    onClick={() => void runDiscoverLocal(false)}
                    disabled={discovering || busy || !coreOnline}
                  >
                    {discovering ? tr("探测中...") : tr("重新探测")}
                  </button>
                  <button
                    className="sheet-close"
                    type="button"
                    onClick={() => setDiscoverModalOpen(false)}
                  >
                    ✕
                  </button>
                </div>
              </div>

              <div className="discover-modal-body">
                {candidates.length === 0 ? (
                  <div className="inset-panel discover-empty">
                    <span className="muted">
                      {discovering
                        ? tr("正在只读探测图片目录、桌面、下载及外接硬盘...")
                        : tr("暂未自动探测到待接入目录，你可点击「重新探测」或关闭后使用「本地文件夹」手动挑选目录。")}
                    </span>
                  </div>
                ) : (
                  <div className="inset-list">
                    {candidates.map((c) => {
                      const isApple = c.kind === "apple-photos";
                      const isRunningThis = runningLocations.has(c.path);
                      const checked = Boolean(selectedCandidates[c.path]);
                      return (
                        <div className="list-row" key={c.path}>
                          <div className="discover-left">
                            {!isApple && !c.already_connected && !isRunningThis ? (
                              <input
                                type="checkbox"
                                className="discover-check" aria-label={c.path}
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
                              <div className="row-title"><SourceKindIcon kind={isApple ? "apple" : "folder"} size={16} />
                                {candidateLabel(c.name)}</div>
                              {!isApple && <div className="row-sub mono" title={c.path}>{c.path}</div>}
                              <div className="row-sub mono">
                                {isApple && isAppleAuthorized
                                  ? tr("已获得系统照片权限，无需重新探测，点右侧直接只读索引系统图库")
                                  : c.note
                                  ? tr(c.note)
                                  : tr("约 {0}{1} 项 · {2}", c.media_count, c.has_more ? "+" : "", formatBytes(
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
                                type="button"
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
                  </div>
                )}
              </div>

              <div className="discover-modal-footer">
                <span className="muted">
                  {tr("共探测到 {0} 个目录 · 已选 {1} 个", candidates.length, selectedCandidateCount)}
                </span>
                <div className="header-actions">
                  <button
                    className="apple-btn secondary"
                    type="button"
                    onClick={() => setDiscoverModalOpen(false)}
                  >
                    {tr("关闭")}
                  </button>
                  {selectedCandidateCount > 0 && (
                    <button
                      className="apple-btn primary"
                      type="button"
                      onClick={() => {
                        setDiscoverModalOpen(false);
                        void handleScanSelectedCandidates();
                      }}
                      disabled={busy || !coreOnline}
                    >
                      {tr("确认接入选中 ({0})", selectedCandidateCount)}
                    </button>
                  )}
                </div>
              </div>
            </div>
          </div>
        );
      })()}

      {hidden && captureOSS && (
        <div hidden>
          <S3CredentialsBar
            previewWizardForCapture
            cloud={{ endpoint: "https://oss-cn-shanghai.aliyuncs.com", region: "oss-cn-shanghai",
              bucket: "example-family", prefix: "", path_style: false }}
            keys={{ access_key_id: "", secret_access_key: "" }}
            s3Vault={null}
            vaultMatches={false}
            onRefreshVault={async () => null}
          />
        </div>
      )}

      {/* Google Photos 统一接入弹窗（OAuth + Picker 在线选图导入 / Takeout 离线全量导入） */}
      {activeSheet === "takeout" && (
        <GooglePhotosSheet
          online={coreOnline}
          onClose={() => setActiveSheet(null)}
          onJob={upsertJobState}
          onPickFolder={(allowCreate, message) => pickNativeFolders(false, allowCreate, message)}
          onStatusChanged={() => setGoogleStatusVersion((v) => v + 1)}
          notify={showToast}
        />
      )}

      {/* 点击内置数据源卡片弹出的极简配置 Sheet */}
      {activeSheet === "yike" && (
        <YikeSheet
          nativePicker={isTauriRuntime() && (permissions?.platform === "macos" || /Mac/.test(navigator.platform))}
          online={coreOnline}
          onClose={() => setActiveSheet(current => current === "yike" ? null : current)}
          onJob={job => {
            upsertJobState(job);
            showToast(tr("已加入后台独立扫描，可继续浏览照片或接入其他源"));
          }}
          onPickFolder={() => pickNativeFolders(false, false, tr("选择一刻相册导出目录（RollMori 仅只读扫描）"))}
        />
      )}
      {activeSheet && activeSheet !== "takeout" && activeSheet !== "yike" && activeCardMeta && (
        <div className="sheet-backdrop" onClick={() => setActiveSheet(null)}>
          <div className="apple-sheet" onClick={(e) => e.stopPropagation()}>
            <div className="sheet-head">
              <h2>{tr("接入 ·")} {tr(activeCardMeta.title)}</h2>
              <button className="sheet-close" onClick={() => setActiveSheet(null)}>
                ✕
              </button>
            </div>

            <form className="sheet-form" onSubmit={handleSubmitSource}>
              {activeSheet === "local" && (
                <>
                  <label className="field">
                    <span>{tr("名称（可选）")}</span>
                    <input
                      className="apple-input"
                      value={scanName}
                      onChange={(e) => setScanName(e.target.value)}
                      placeholder={tr("例如：1TB 媒体库")}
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
                        placeholder={tr("/Volumes/1TB/媒体库")}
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
                    {tr("通过 RollMori 内置 macOS 原生")} <code>PhotoKit</code> {tr("只读索引你的系统图库，绝不触碰私有数据库文件。")}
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
                <SourceConnection cloud={connection} sources={cloudSources} change={changeConnection}
                  ready={!!storedKeys || editingVaultMatches} native={archive.vault.native} remember={rememberKeys} setRemember={setRememberKeys}
                  ak={s3AK} sk={s3SK} setAK={setS3AK} setSK={setS3SK}
                  forget={async()=>{
                    try {
                      if (storedKeys) await archive.vault.forget(editing);
                      if (editingVaultMatches) {
                        await api.clearS3Credentials();
                        await archive.refreshS3Vault();
                      }
                      changeConnection(connection);
                    }
                    catch {setSheetError(tr("未能移除钥匙串凭据"));}
                  }}
                  vaultBar={
                    <S3CredentialsBar
                      cloud={connection}
                      keys={
                        hasKeys({ access_key_id: s3AK.trim(), secret_access_key: s3SK.trim() })
                          ? { access_key_id: s3AK.trim(), secret_access_key: s3SK.trim() }
                          : (storedKeys ?? { access_key_id: "", secret_access_key: "" })
                      }
                      s3Vault={archive.s3Vault}
                      vaultMatches={editingVaultMatches}
                      disabled={busy}
                      online={coreOnline}
                      defaultDeviceLabel={cloudDevice}
                      onRefreshVault={archive.refreshS3Vault}
                      onAppliedCloud={async (nextCloud) => {
                        await archive.reload();
                        const st = await archive.refreshS3Vault();
                        if (nextCloud && hasCloud(nextCloud)) {
                          changeConnection(nextCloud);
                        } else if (st?.endpoint && st?.bucket) {
                          changeConnection({
                            ...connection,
                            endpoint: st.endpoint,
                            region: st.region || connection.region,
                            bucket: st.bucket,
                            prefix: st.prefix ?? "",
                            path_style: Boolean(st.path_style),
                          });
                        }
                      }}
                      notify={showToast}
                    />
                  }/>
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
        const coldCloud = isS3URI(lightboxAsset.canonical_uri) &&
          isColdStorageClass(lightboxAsset.storage_class || "") && !hasLocalCompanionOrigin(lightboxAsset);
        const status = parseRestoreStatus(lightboxAsset.restore_status);
        const canPlayOriginal = !coldCloud || status === "restored";
        const currentTags = lightboxAsset.tags ?? [];
        const suggestedTags = PRESET_QUICK_TAGS.filter((t) => !currentTags.includes(t));
        const isLightboxVideo = isVideoAsset(
          lightboxAsset.media_type,
          lightboxAsset.original_name,
          lightboxAsset.canonical_uri
        );
        return (
          <div className="lightbox-backdrop" inert={captureVideo} onClick={() => setLightboxAssetId(null)}>
            <div className="lightbox-card capture-card" onClick={(e) => e.stopPropagation()}>
              <div className={`lightbox-stage ${isLightboxVideo ? "video-stage" : lightboxAsset.live_video_id ? "live-photo-stage" : ""}`}>
                {isLightboxVideo && canPlayOriginal ? (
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
                    storageClass={lightboxAsset.storage_class}
                    restoreStatus={lightboxAsset.restore_status}
                    previewCached={lightboxAsset.preview_cached}
                    cloudPreviewEnabled={Boolean(cloudPreviewStatus?.enabled)}
                    cloudPreviewRevision={cloudPreviewRevision}
                    hasLocalCompanion={hasLocalCompanionOrigin(lightboxAsset)}
                  />
                )}
                {!isLightboxVideo && lightboxAsset.live_video_id && (
                  <LivePhotoControls key={lightboxAsset.id + ":" + lightboxAsset.live_video_id}
                    companionID={lightboxAsset.live_video_id} />
                )}
              </div>

              {coldCloud && (
                <RestoreOriginalBar
                  key={JSON.stringify([lightboxAsset.id, lightboxAsset.canonical_uri, lightboxAsset.storage_class,
                    lightboxAsset.restore_status, restoreDays, restoreTier, captureVideo, coreOnline])}
                  asset={lightboxAsset} isVideo={isLightboxVideo} online={coreOnline} capture={captureVideo}
                  tier={restoreTier} days={restoreDays} keys={archive.familyKeys} vaultReady={archive.vaultMatchesSaved}
                  openSource={() => { setLightboxAssetId(null); openSourceConfig("s3", archiveConfig?.cloud); }}
                  openArchive={() => { setLightboxAssetId(null); navigateTab("plan", true); }}
                  notify={showToast} refresh={scheduleRefresh} />
              )}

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
                {(() => {
                  const lbPrimary = primaryOrigin(lightboxAsset);
                  const lbOrigins = distinctOrigins(lightboxAsset);
                  const lbExtra = extraOriginCount(lightboxAsset);
                  const lbOriginParts = lbOrigins
                    .map((o) => {
                      const name = (o.source_name || o.device_name || "").trim();
                      const dir = (o.origin_dir || "").trim();
                      if (name && dir) return `${name} · ${tr("原设备目录：{0}", dir)}`;
                      if (dir) return tr("原设备目录：{0}", dir);
                      return name;
                    })
                    .filter(Boolean);
                  const showLbOriginLine =
                    lbOriginParts.length > 0 &&
                    (lbOrigins.some((o) => Boolean(o.origin_dir?.trim())) ||
                      lbOrigins.length > 1 ||
                      Boolean(lightboxAsset.origin_dir?.trim()));
                  const lbOriginLine = showLbOriginLine
                    ? tr("来源设备：{0}", lbOriginParts.join(tr("；")))
                    : "";
                  return (
                    <div className="row-main">
                      <div className="lightbox-title-row">
                        <div className="row-title">{lightboxAsset.original_name || lightboxAsset.id}</div>
                        {lbPrimary && lbPrimary.source_name && (
                          <span
                            className="pill subtle lightbox-source-pill"
                            title={formatOriginTooltip(lightboxAsset) || lbPrimary.source_name}
                          >
                            <SourceKindIcon
                              kind={sourceIconKind(
                                lbPrimary.source_kind,
                                lbPrimary.is_mobile,
                                lbPrimary.source_name
                              )}
                              size={11}
                            />
                            <span className="lightbox-source-name">{lbPrimary.source_name}</span>
                            {lbExtra > 0 && <span className="lightbox-source-extra">+{lbExtra}</span>}
                          </span>
                        )}
                        {lightboxAsset.archived && <span className="pill ok">{tr("已归档")}</span>}
                        {isS3URI(lightboxAsset.canonical_uri) && lightboxAsset.storage_class && (
                          <span
                            className={`pill ${
                              isColdStorageClass(lightboxAsset.storage_class) ? "warn" : "subtle"
                            }`}
                          >
                            {cloudTierShortLabel(lightboxAsset.storage_class)}
                          </span>
                        )}
                        {lightboxAsset.metadata?.handled_by && (
                          <span className="pill info" title={lightboxAsset.metadata.handled_at || undefined}>
                            {lightboxAsset.metadata.handled_action
                              ? `${lightboxAsset.metadata.handled_action} · ${lightboxAsset.metadata.handled_by}`
                              : lightboxAsset.metadata.handled_by}
                          </span>
                        )}
                      </div>
                      <div className="row-sub mono">
                        {photoDate(lightboxAsset)}
                        {lightboxAsset.width && lightboxAsset.height
                          ? ` · ${lightboxAsset.width}×${lightboxAsset.height}`
                          : ""}
                        {lightboxAsset.size_bytes ? ` · ${formatBytes(lightboxAsset.size_bytes)}` : ""}
                        {lightboxAsset.canonical_uri ? ` · ${lightboxAsset.canonical_uri}` : ""}
                      </div>
                      {lbOriginLine && (
                        <div className="lightbox-origin-line" title={lbOriginLine}>
                          {lbOriginLine}
                        </div>
                      )}
                      {lightboxAsset.archived && lightboxAsset.archived_path && (
                        <div
                          className="lightbox-archived-line mono"
                          title={lightboxAsset.archived_path}
                        >
                          {tr("已归档至：")}{lightboxAsset.archived_path}
                        </div>
                      )}
                    </div>
                  );
                })()}
                <div className="row-meta">
                  <button type="button" className="apple-btn secondary" onClick={() => setTraceSelection({
                    assetId: lightboxAsset.id, name: lightboxAsset.original_name || lightboxAsset.id,
                    replicaId: lightboxAsset.canonical_replica_id, uri: lightboxAsset.canonical_uri,
                  })}>{tr("位置与归档")}</button>
                  {isLightboxVideo && canPlayOriginal && (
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
                    disabled={tagSaving}
                    onClick={() => {
                      const isFav = currentTags.some((t) => t === "收藏" || t === "favorite");
                      void handleUpdateAssetTags(
                        lightboxAsset,
                        isFav
                          ? { remove: ["收藏", "favorite"] }
                          : { add: ["收藏"], remove: ["待清理", "discard"] }
                      );
                    }}
                  >
                    {currentTags.some((t) => t === "收藏" || t === "favorite") ? tr("已收藏") : tr("收藏")}
                  </button>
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

      {compareCluster && (
        <SimilarCompare cluster={compareCluster} preferredId={compareCluster.preferred_asset_id ?? ""}
          onClose={() => setCompareCluster(null)} onPick={id => chooseSimilar(compareCluster, id)}
          busy={busy || !coreOnline || !groups.similar.ready}
          renderPreview={r => <MediaThumb replicaId={r.id} name={r.original_name} uri={r.uri}
            highRes appleAuthorized={isAppleAuthorized} />} formatBytes={formatBytes} />
      )}

      {preferenceChoice && (() => {
        const { cluster, assetId } = preferenceChoice;
        const chosen = cluster.members.find(m => m.asset_id === (assetId || cluster.preferred_asset_id))?.replica;
        return (
          <SimilarPreferenceDialog choice={preferenceChoice} onClose={() => setPreferenceChoice(null)}
            onSaved={() => {
              setPreferenceChoice(null);
              groups.similar.retry();
              showToast(assetId ? tr("已保存优选") : tr("已取消优选"));
            }}>
            {chosen && <MediaThumb replicaId={chosen.id} name={chosen.original_name} uri={chosen.uri}
              appleAuthorized={isAppleAuthorized} />}
          </SimilarPreferenceDialog>
        );
      })()}

      {traceSelection && (() => {
        const matchingExactCluster = groups.exact.ready && !(tab === "dedupe" && dedupeSubView === "similar")
          ? clusters.find((c) => c.asset_id === traceSelection.assetId)
          : undefined;
        return (
          <CopyTraceDialog
            selection={traceSelection}
            formatBytes={formatBytes}
            onClose={() => setTraceSelection(null)}
            onCleanupExact={
              matchingExactCluster && coreOnline && !busy && runningCleanupJobs.length === 0
                ? () => {
                    setTraceSelection(null);
                    void previewExact(matchingExactCluster);
                  }
                : undefined
            }
          >
            <div className="dedupe-thumb">
              <MediaThumb replicaId={traceSelection.replicaId} uri={traceSelection.uri} name={traceSelection.name}
                appleAuthorized={isAppleAuthorized} />
            </div>
          </CopyTraceDialog>
        );
      })()}

      {/* 安全移入废纸篓确认弹窗 */}
      {pendingCleanup && (
        <div className="sheet-backdrop" onClick={() => setPendingCleanup(null)}>
          <div className="apple-sheet cleanup-sheet" onClick={(e) => e.stopPropagation()}>
            <div className="sheet-head" {...windowDragProps}>
              <div className="cleanup-sheet-head">
                <h2>{pendingCleanup.title}</h2>
                {pendingCleanup.strategyBadge && (
                  <span className="pill info">{pendingCleanup.strategyBadge}</span>
                )}
              </div>
              <button className="sheet-close" {...windowNoDragProps} onClick={() => setPendingCleanup(null)}>
                ✕
              </button>
            </div>
            <div className="sheet-note">
              {tr("计划移入废纸篓或同盘可恢复隔离区，共 {0} 份文件（{1}）。",
                pendingCleanup.items.length, formatBytes(pendingCleanup.totalBytes))}
              <div style={{ marginTop: 6 }}>
                {pendingCleanup.items[0]?.cluster_kind === "exact" && (
                  <strong>{tr("移走前会复核两份文件的 SHA-256，不匹配就跳过。请确认其他项目不再使用待移走的路径。")}</strong>
                )}
                <div>{tr("移入废纸篓可能不会立即释放空间。清空前可在「去重清理 → 回收站」核验后放回原处。")}</div>
              </div>
              {pendingCleanup.note && (
                <div style={{ marginTop: 8, color: "var(--accent)" }}>
                  • {pendingCleanup.note}
                </div>
              )}
              {!!pendingCleanup.previewItems?.length && (
                <CleanupPreviewList rows={pendingCleanup.previewItems} formatBytes={formatBytes} />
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
                <h2>{tr("欢迎使用 RollMori · 权限检查与全局配置")}</h2>
              </div>
              <button className="sheet-close" onClick={finishOnboarding}>
                ✕
              </button>
            </div>

            <div className="sheet-note">
              {tr("RollMori 严格遵循")} <strong>{tr("源目录只读、绝不私自删原图")}</strong>{tr("。首次使用建议先完成系统权限检查与基础偏好设置，后续可随时在左下角「设置与权限 (⌘,)」补检授权。")}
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
      {inviteMember && (
        <MemberPairingDialog key={inviteMember.id} member={inviteMember}
          refresh={mobileReceiver.refresh} onClose={() => setInviteMember(null)} />
      )}
      <PhonePrompt receiver={mobileReceiver} online={coreOnline} busy={busy} notify={showToast} />
      <ShortcutsDialog
        open={showShortcuts}
        onClose={() => setShowShortcuts(false)}
        singleKeyEnabled={singleKeyShortcuts}
        onToggleSingleKey={handleToggleSingleKeyShortcuts}
        showBetaShortcuts={aiBeta}
        onRunSuggestedAction={handleRunSuggestedAction}
        onOpenShortcutSettings={() => {
          setShowShortcuts(false);
          openSettings("shortcuts");
        }}
      />
    </div>
  );
}
