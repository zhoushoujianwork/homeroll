import React, { useEffect, useMemo, useRef, useState } from "react";
import { invoke } from "@tauri-apps/api/core";
import { getCurrentWindow } from "@tauri-apps/api/window";
import {
  api,
  ApplyResult,
  Asset,
  DedupeCluster,
  LedgerSummary,
  LocalCandidate,
  SimilarCluster,
  SyncPlan,
} from "./api";
import {
  IconCopy,
  IconDrive,
  IconPhotos,
  IconPlus,
  IconRefresh,
  IconSync,
  IconUsers,
} from "./icons";
import { CHROME_SHORTCUT_DOCS, resolveShortcut } from "./shortcuts";

type Tab = "timeline" | "dedupe" | "overview" | "plan" | "family";
type BuiltinSourceKind = "local" | "apple" | "s3" | "takeout" | "yike";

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

function isInteractiveTarget(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) return false;
  return Boolean(
    target.closest("button, input, select, textarea, a, [role='button'], .no-drag")
  );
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
      return "本地 / 外接盘";
    case "apple-photos":
      return "苹果相册";
    case "s3-oss":
      return "OSS / S3";
    case "google-photos":
      return "Google Photos";
    case "yike-import":
      return "一刻相册";
    default:
      return kind;
  }
}

function canRenderImage(name?: string, uri?: string): boolean {
  if (!uri || uri.includes("://")) return false;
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

function MediaThumb({
  replicaId,
  name,
  uri,
  mediaType,
}: {
  replicaId?: string;
  name?: string;
  uri?: string;
  mediaType?: string;
}) {
  const [failed, setFailed] = useState(false);
  const [appleDataUrl, setAppleDataUrl] = useState<string>("");
  const isAppleURI = Boolean(uri && uri.startsWith("apple-photos://"));

  useEffect(() => {
    if (!isAppleURI || !uri || !isTauriRuntime()) return;
    const localId = uri.slice("apple-photos://".length);
    const cached = appleThumbCache.get(localId);
    if (cached) {
      setAppleDataUrl(cached);
      return;
    }
    let cancelled = false;
    void invoke<string>("apple_photos_thumbnail", { localIdentifier: localId })
      .then((dataUrl) => {
        if (!cancelled && dataUrl) {
          appleThumbCache.set(localId, dataUrl);
          setAppleDataUrl(dataUrl);
        }
      })
      .catch(() => {});
    return () => {
      cancelled = true;
    };
  }, [isAppleURI, uri]);

  if (appleDataUrl && !failed) {
    return (
      <img
        className="thumb-img"
        src={appleDataUrl}
        alt={name || "apple photo"}
        loading="lazy"
        onError={() => setFailed(true)}
      />
    );
  }

  const showImg = !failed && replicaId && canRenderImage(name, uri);
  if (showImg) {
    return (
      <img
        className="thumb-img"
        src={api.mediaFileURL(replicaId)}
        alt={name || "photo"}
        loading="lazy"
        onError={() => setFailed(true)}
      />
    );
  }
  const badge =
    mediaType === "video"
      ? "VIDEO"
      : mediaType === "raw"
      ? "RAW"
      : mediaType === "panorama360"
      ? "360°"
      : "MEDIA";
  return (
    <div className="thumb-placeholder">
      <span className="thumb-kind">{badge}</span>
      <span className="thumb-ext">{name ? name.split(".").pop()?.toUpperCase() : "FILE"}</span>
    </div>
  );
}

export function App() {
  const [tab, setTab] = useState<Tab>("timeline");
  const historyRef = useRef<Tab[]>(["timeline"]);
  const historyIdxRef = useRef<number>(0);

  const [coreOnline, setCoreOnline] = useState(false);
  const [summary, setSummary] = useState<LedgerSummary | null>(null);
  const [assets, setAssets] = useState<Asset[]>([]);
  const [clusters, setClusters] = useState<DedupeCluster[]>([]);
  const [similarClusters, setSimilarClusters] = useState<SimilarCluster[]>([]);
  const [plan, setPlan] = useState<SyncPlan | null>(null);
  const [applyRes, setApplyRes] = useState<ApplyResult | null>(null);
  const [toast, setToast] = useState<string>("");
  const [busy, setBusy] = useState(false);

  // Filters, search, zoom & overlays
  const [timelineFilter, setTimelineFilter] = useState<"all" | "family" | "clutter">("all");
  const [dedupeMode, setDedupeMode] = useState<"exact" | "similar">("exact");
  const [searchQuery, setSearchQuery] = useState("");
  const [tileSize, setTileSize] = useState(DEFAULT_TILE_SIZE);
  const [lightboxAssetId, setLightboxAssetId] = useState<string | null>(null);
  const [showShortcuts, setShowShortcuts] = useState(false);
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
  const [autoScanEnabled, setAutoScanEnabled] = useState<boolean>(() => {
    try {
      const saved = window.localStorage.getItem("homeroll_auto_scan");
      return saved === null ? true : saved === "1";
    } catch {
      return true;
    }
  });
  const [s3Endpoint, setS3Endpoint] = useState("https://oss-cn-hangzhou.aliyuncs.com");
  const [s3Region, setS3Region] = useState("oss-cn-hangzhou");
  const [s3Bucket, setS3Bucket] = useState("");
  const [s3Prefix, setS3Prefix] = useState("");
  const [s3AK, setS3AK] = useState("");
  const [s3SK, setS3SK] = useState("");

  // Plan & Family controls
  const [targetKind, setTargetKind] = useState("local");
  const [targetLoc, setTargetLoc] = useState("/Volumes/1TB/HomeRoll-Archive");
  const [newMemberName, setNewMemberName] = useState("");
  const [newMemberRole, setNewMemberRole] = useState("member");
  const [snapshotPath, setSnapshotPath] = useState("/tmp/homeroll-family-snapshot.json");
  const [cloudDevice, setCloudDevice] = useState("mac-studio");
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

  async function refreshAll(announce = false) {
    try {
      await api.health();
      setCoreOnline(true);
      const [sum, assetRes, dupRes, simRes] = await Promise.all([
        api.summary(),
        api.assets(300),
        api.duplicates(),
        api.similar(8),
      ]);
      setSummary(sum);
      setAssets(assetRes.assets ?? []);
      setClusters(dupRes.clusters ?? []);
      setSimilarClusters(simRes.clusters ?? []);
      if (announce) showToast("已刷新照片台账");
    } catch {
      setCoreOnline(false);
    }
  }

  function navigateTab(next: Tab, recordHistory = true) {
    setTab(next);
    if (recordHistory) {
      const curr = historyRef.current[historyIdxRef.current];
      if (curr !== next) {
        historyRef.current = [...historyRef.current.slice(0, historyIdxRef.current + 1), next];
        historyIdxRef.current = historyRef.current.length - 1;
      }
    }
    if (coreOnline) {
      void api.syncUIState({ active_tab: next }).catch(() => {});
    }
  }

  function handleWindowDragMouseDown(e: React.MouseEvent) {
    if (e.button !== 0 || e.detail > 1) return;
    if (isInteractiveTarget(e.target)) return;
    if (isTauriRuntime()) {
      void getCurrentWindow().startDragging().catch(() => {});
    }
  }

  function handleWindowDragDoubleClick(e: React.MouseEvent) {
    if (isInteractiveTarget(e.target)) return;
    if (isTauriRuntime()) {
      void getCurrentWindow().toggleMaximize().catch(() => {});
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
        showToast(list.length > 0 ? `自动发现 ${list.length} 个本机/外接盘候选源` : "未自动探测到新的照片目录，可手动选择目录");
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
      showToast("原生系统目录选择器仅在 macOS 桌面端可用，请直接输入路径");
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
        ? "选择 Google Takeout 解压目录（HomeRoll 仅只读扫描）"
        : activeSheet === "yike"
        ? "选择一刻相册导出目录（HomeRoll 仅只读扫描）"
        : "选择一个或多个照片目录 / 外接硬盘（HomeRoll 仅只读扫描）";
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

  async function handleScanSingleCandidate(c: LocalCandidate) {
    if (c.kind === "apple-photos") {
      openSourceConfig("apple");
      return;
    }
    setBusy(true);
    try {
      if (c.kind === "google-photos") {
        const res = await api.scanTakeout({ source_name: c.name, path: c.path });
        showToast(`已接入「${c.name}」：索引 ${res.media_indexed} 项`);
      } else {
        const res = await api.scanLocal({ source_name: c.name, kind: c.kind, path: c.path });
        showToast(`已接入「${c.name}」：索引 ${res.media_indexed} 项（新增 ${res.new_assets}，去重 ${res.duplicate_hits}）`);
      }
      await refreshAll();
      await runDiscoverLocal(true);
    } catch (err) {
      showToast(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  async function handleScanSelectedCandidates() {
    const chosen = candidates.filter(
      (c) => !c.already_connected && c.kind !== "apple-photos" && selectedCandidates[c.path]
    );
    if (chosen.length === 0) return;
    setBusy(true);
    let totalIndexed = 0;
    let totalNew = 0;
    let totalDup = 0;
    try {
      for (const c of chosen) {
        if (c.kind === "google-photos") {
          const res = await api.scanTakeout({ source_name: c.name, path: c.path });
          totalIndexed += res.media_indexed;
          totalNew += res.new_assets;
          totalDup += res.duplicate_hits;
        } else {
          const res = await api.scanLocal({ source_name: c.name, kind: c.kind, path: c.path });
          totalIndexed += res.media_indexed;
          totalNew += res.new_assets;
          totalDup += res.duplicate_hits;
        }
      }
      showToast(`批量接入 ${chosen.length} 个目录完成：索引 ${totalIndexed} 项（新增 ${totalNew}，去重 ${totalDup}）`);
      await refreshAll();
      await runDiscoverLocal(true);
    } catch (err) {
      showToast(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  async function handleRescanSources(sourceId = "", silent = false) {
    setBusy(true);
    try {
      const report = await api.rescanSources(sourceId);
      if (!silent) {
        showToast(
          `增量扫描完成（${report.sources_rescanned} 个源）：新增 ${report.new_assets}，去重 ${report.duplicate_hits}，极速跳过未变更 ${report.skipped_unchanged}`
        );
      } else if (report.new_assets > 0) {
        showToast(`后台自动扫描发现 ${report.new_assets} 张新照片`);
      }
      await refreshAll();
    } catch (err) {
      if (!silent) showToast(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  async function handleDeleteSource(sourceId: string, sourceName: string) {
    setBusy(true);
    try {
      const res = await api.deleteSource(sourceId);
      showToast(`已从台账移除「${sourceName}」（清理 ${res.removed_replicas} 条索引，未改动磁盘原文件）`);
      await refreshAll();
      await runDiscoverLocal(true);
    } catch (err) {
      showToast(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  function toggleAutoScan() {
    setAutoScanEnabled((prev) => {
      const next = !prev;
      try {
        window.localStorage.setItem("homeroll_auto_scan", next ? "1" : "0");
      } catch {
        // ignore
      }
      showToast(next ? "已开启自动增量扫描（每 10 分钟检查新照片）" : "已关闭自动增量扫描");
      return next;
    });
  }

  useEffect(() => {
    let active = true;
    let retryTimer: number | undefined;
    let es: EventSource | null = null;

    const connect = async () => {
      try {
        await api.health();
        if (!active) return;
        await refreshAll();
        es = new EventSource(api.eventsURL());
        es.addEventListener("app_action", (e) => {
          try {
            const ev = JSON.parse((e as MessageEvent).data) as {
              actor: string;
              payload?: { action?: string; active_tab?: Tab };
            };
            const nextTab = ev.payload?.active_tab;
            if (
              nextTab === "overview" ||
              nextTab === "timeline" ||
              nextTab === "dedupe" ||
              nextTab === "plan" ||
              nextTab === "family"
            ) {
              navigateTab(nextTab, true);
            }
            showToast(`AI 协同 · ${ev.payload?.action ?? "已更新视图"}`);
            void refreshAll();
          } catch {
            // ignore
          }
        });
        es.addEventListener("capture_window", (e) => {
          void (async () => {
            let reqId = "";
            try {
              const ev = JSON.parse((e as MessageEvent).data) as {
                payload?: { request_id?: string; tab?: Tab; width?: number; height?: number };
              };
              reqId = ev.payload?.request_id ?? "";
              if (!reqId) return;
              const nextTab = ev.payload?.tab;
              if (
                nextTab === "overview" ||
                nextTab === "timeline" ||
                nextTab === "dedupe" ||
                nextTab === "plan" ||
                nextTab === "family"
              ) {
                navigateTab(nextTab, true);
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
        for (const evName of [
          "scan_completed",
          "source_removed",
          "plan_generated",
          "plan_applied",
          "asset_categorized",
          "member_added",
          "snapshot_merged",
        ]) {
          es.addEventListener(evName, () => {
            showToast("照片台账已同步");
            void refreshAll();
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
      es?.close();
    };
  }, []);

  // Auto-discover local photo candidates once core is online
  useEffect(() => {
    if (!coreOnline) return;
    void runDiscoverLocal(true);
  }, [coreOnline]);

  // Periodic background incremental rescan when enabled and local sources exist
  useEffect(() => {
    if (!coreOnline || !autoScanEnabled) return;
    const hasLocal = (summary?.sources ?? []).some(
      (s) => s.kind === "local" || s.kind === "yike-import" || s.kind === "google-photos"
    );
    if (!hasLocal) return;
    const timer = window.setInterval(() => {
      void handleRescanSources("", true);
    }, 10 * 60 * 1000);
    return () => window.clearInterval(timer);
  }, [coreOnline, autoScanEnabled, summary?.sources_count]);

  const filteredAssets = useMemo(() => {
    const q = searchQuery.trim().toLowerCase();
    return assets.filter((a) => {
      if (timelineFilter === "clutter" && a.category !== "screenshot" && a.category !== "non_photo") {
        return false;
      }
      if (timelineFilter === "family" && (a.category === "screenshot" || a.category === "non_photo")) {
        return false;
      }
      if (!q) return true;
      const hay = `${a.original_name || ""} ${a.canonical_uri || ""} ${a.capture_time || ""} ${a.media_type}`.toLowerCase();
      return hay.includes(q);
    });
  }, [assets, timelineFilter, searchQuery]);

  const filteredSources = useMemo(() => {
    const q = searchQuery.trim().toLowerCase();
    const list = summary?.sources ?? [];
    if (!q) return list;
    return list.filter((s) => `${s.name} ${s.location} ${s.kind}`.toLowerCase().includes(q));
  }, [summary, searchQuery]);

  const lightboxIndex = useMemo(
    () => (lightboxAssetId ? filteredAssets.findIndex((a) => a.id === lightboxAssetId) : -1),
    [filteredAssets, lightboxAssetId]
  );
  const lightboxAsset = lightboxIndex >= 0 ? filteredAssets[lightboxIndex] : null;

  // Global Chrome-style keyboard shortcuts
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      const target = e.target as HTMLElement | null;
      const isTypingTarget = Boolean(
        target &&
          (target.tagName === "INPUT" ||
            target.tagName === "TEXTAREA" ||
            target.tagName === "SELECT" ||
            target.isContentEditable)
      );

      const cmd = resolveShortcut({
        key: e.key,
        metaKey: e.metaKey,
        ctrlKey: e.ctrlKey,
        altKey: e.altKey,
        shiftKey: e.shiftKey,
        isTypingTarget,
        lightboxOpen: lightboxAssetId !== null,
      });
      if (!cmd) return;

      e.preventDefault();
      switch (cmd.type) {
        case "switch_tab":
          navigateTab(cmd.tab, true);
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
          showToast("选择下方内置数据源卡片即可接入");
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
          showToast("照片网格已重置为默认尺寸");
          break;
        case "toggle_help":
          setShowShortcuts((v) => !v);
          break;
        case "escape":
          if (showShortcuts) {
            setShowShortcuts(false);
          } else if (activeSheet) {
            setActiveSheet(null);
          } else if (lightboxAssetId) {
            setLightboxAssetId(null);
          } else if (searchQuery) {
            setSearchQuery("");
          }
          break;
        case "close_or_dismiss":
          if (showShortcuts) {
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
          if (lightboxIndex > 0) {
            setLightboxAssetId(filteredAssets[lightboxIndex - 1].id);
          }
          break;
        case "lightbox_next":
          if (lightboxIndex >= 0 && lightboxIndex < filteredAssets.length - 1) {
            setLightboxAssetId(filteredAssets[lightboxIndex + 1].id);
          }
          break;
      }
    };

    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [activeSheet, filteredAssets, lightboxAssetId, lightboxIndex, searchQuery, showShortcuts, coreOnline]);

  const totalDupCount = (summary?.duplicate_groups ?? 0) + similarClusters.length;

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
        let totalIndexed = 0;
        let totalNew = 0;
        let totalDup = 0;
        for (const p of pathsToScan) {
          const fallbackName =
            activeSheet === "yike"
              ? "一刻相册导出"
              : p.split("/").filter(Boolean).pop() || "本地文件夹";
          const res = await api.scanLocal({
            source_name: pathsToScan.length === 1 && scanName.trim() ? scanName.trim() : fallbackName,
            kind,
            path: p,
          });
          totalIndexed += res.media_indexed;
          totalNew += res.new_assets;
          totalDup += res.duplicate_hits;
        }
        showToast(
          pathsToScan.length > 1
            ? `已批量接入 ${pathsToScan.length} 个目录：索引 ${totalIndexed} 项（新增 ${totalNew}，去重 ${totalDup}）`
            : `已索引 ${totalIndexed} 项（新增 ${totalNew}，去重 ${totalDup}）`
        );
        setPickedPaths([]);
        setActiveSheet(null);
        await runDiscoverLocal(true);
      } else if (activeSheet === "takeout") {
        if (!scanPath.trim()) return;
        const res = await api.scanTakeout({
          source_name: scanName.trim() || "Google Takeout",
          path: scanPath.trim(),
        });
        showToast(`Takeout 导入完成：${res.media_indexed} 项`);
        setActiveSheet(null);
        await runDiscoverLocal(true);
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
        showToast(`对象存储扫描完成：${res.media_indexed} 项`);
        setActiveSheet(null);
      } else if (activeSheet === "apple") {
        setSheetError("");
        setSheetProgress("");
        if (isTauriRuntime()) {
          let records: unknown[] = [];
          try {
            setSheetProgress("正在通过 macOS 原生 PhotoKit 读取相册元数据...");
            records = await invoke<unknown[]>("apple_photos_authorize_and_list", { limit: 5000 });
            const st = await invoke<{ authorizationStatus: string }>("apple_photos_status").catch(() => ({
              authorizationStatus: "authorized",
            }));
            setAppleAuthStatus(st.authorizationStatus);
          } catch (appleErr) {
            setSheetProgress("");
            const msg = appleErr instanceof Error ? appleErr.message : String(appleErr);
            if (msg.includes("status:denied") || msg.includes("status:restricted")) {
              setAppleAuthStatus("denied");
              setSheetError("照片访问权限已被拒绝，请点击下方「打开系统照片设置」为 HomeRoll Dev 开启权限。");
            } else {
              setSheetError(`读取 Mac 苹果相册失败：${msg}`);
            }
            return;
          }

          try {
            setSheetProgress(`已从系统相册读取 ${records.length} 项，正在写入本地台账...`);
            await invoke("ensure_core_running").catch(() => {});
            const res = await api.ingestApplePhotos({
              source_name: "Mac 苹果相册",
              records,
            });
            setSheetProgress("");
            showToast(`Mac 苹果相册索引完成：${res.media_indexed} 项（新增 ${res.new_assets}）`);
            setActiveSheet(null);
            navigateTab("timeline", true);
            await runDiscoverLocal(true);
          } catch (ingestErr) {
            setSheetProgress("");
            const msg = ingestErr instanceof Error ? ingestErr.message : String(ingestErr);
            setSheetError(
              `相册已授权并读取 ${records.length} 项，但写入本地台账时连接中断（${msg}），请直接再点一次「开始只读扫描」重试。`
            );
            return;
          }
        } else {
          const st = await api.applePhotosStatus();
          if (st.authorizationStatus !== "authorized" && st.authorizationStatus !== "limited") {
            setSheetError(`请在 HomeRoll 桌面端中发起系统照片授权（当前：${st.authorizationStatus}）`);
            return;
          }
          const res = await api.scanApplePhotos({ source_name: "Mac 苹果相册", limit: 2000 });
          showToast(`苹果相册索引完成：${res.media_indexed} 项`);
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
    const next = asset.category === "screenshot" || asset.category === "non_photo" ? "family" : "screenshot";
    try {
      await api.setCategory({ asset_id: asset.id, category: next });
      showToast(next === "family" ? "已移回家庭照片" : "已归入截图杂图");
      await refreshAll();
    } catch (err) {
      showToast(err instanceof Error ? err.message : String(err));
    }
  }

  async function handlePreviewPlan() {
    setBusy(true);
    setApplyRes(null);
    try {
      const p = await api.previewPlan({
        target_kind: targetKind,
        target_location: targetLoc,
        persist: true,
      });
      setPlan(p);
      showToast(`已生成预览计划 · 归档 ${p.copy_count} 项`);
    } catch (err) {
      showToast(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  async function handleApplyPlan() {
    if (!plan) return;
    setBusy(true);
    try {
      const res = await api.applyPlan({ plan_id: plan.id, confirm: true });
      setApplyRes(res);
      showToast(`归档完成：写入 ${res.copied_count}，跳过 ${res.skipped_existing}`);
      await refreshAll();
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
      showToast(`已添加成员「${m.name}」`);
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
      showToast(mode === "export" ? "家庭台账快照已导出" : "已合并跨设备家庭台账");
      await refreshAll();
    } catch (err) {
      showToast(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  async function handleCloudSync(action: "push" | "pull" | "both") {
    if (!cloudEndpoint.trim() || !cloudBucket.trim()) {
      showToast("请先填写云端同步桶的 Endpoint 和 Bucket");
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
        `云端同步完成 · 拉取 ${res.pulled_devices} 台设备，新增 ${res.merged_new_assets} 项，跨端去重 ${res.cross_device_duplicates}`
      );
      await refreshAll();
    } catch (err) {
      showToast(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  const pageTitle: Record<Tab, string> = {
    timeline: "照片",
    dedupe: "重复项目",
    overview: "输入源",
    plan: "归档同步",
    family: "家庭空间",
  };

  const activeCardMeta = BUILTIN_SOURCE_CARDS.find((c) => c.id === activeSheet);

  return (
    <div className="mac-app">
      <aside className="mac-sidebar">
        <div
          className="traffic-spacer"
          data-tauri-drag-region
          onMouseDown={handleWindowDragMouseDown}
          onDoubleClick={handleWindowDragDoubleClick}
        />

        <div className="sidebar-section">
          <button
            className={`nav-item ${tab === "timeline" ? "active" : ""}`}
            onClick={() => navigateTab("timeline")}
            title="照片 (⌘1)"
          >
            <span className="nav-icon"><IconPhotos /></span>
            <span className="nav-label">照片</span>
            <span className="nav-count">{summary?.assets_count ?? 0}</span>
          </button>
          <button
            className={`nav-item ${tab === "dedupe" ? "active" : ""}`}
            onClick={() => navigateTab("dedupe")}
            title="重复项目 (⌘2)"
          >
            <span className="nav-icon"><IconCopy /></span>
            <span className="nav-label">重复项目</span>
            {totalDupCount > 0 && <span className="nav-count">{totalDupCount}</span>}
          </button>
        </div>

        <div className="sidebar-section">
          <div className="sidebar-heading">数据源与同步</div>
          <button
            className={`nav-item ${tab === "overview" ? "active" : ""}`}
            onClick={() => navigateTab("overview")}
            title="输入源 (⌘3 / ⌘,)"
          >
            <span className="nav-icon"><IconDrive /></span>
            <span className="nav-label">输入源</span>
            <span className="nav-count">{summary?.sources_count ?? 0}</span>
          </button>
          <button
            className={`nav-item ${tab === "plan" ? "active" : ""}`}
            onClick={() => navigateTab("plan")}
            title="归档同步 (⌘4)"
          >
            <span className="nav-icon"><IconSync /></span>
            <span className="nav-label">归档同步</span>
          </button>
          <button
            className={`nav-item ${tab === "family" ? "active" : ""}`}
            onClick={() => navigateTab("family")}
            title="家庭空间 (⌘5)"
          >
            <span className="nav-icon"><IconUsers /></span>
            <span className="nav-label">家庭空间</span>
            <span className="nav-count">{summary?.members_count ?? 1}</span>
          </button>
        </div>

        <div className="sidebar-footer">
          <div className="footer-status">
            <span className={`status-dot ${coreOnline ? "online" : "offline"}`} />
            <span>{coreOnline ? "MCP 就绪" : "连接中..."}</span>
          </div>
          <button
            className="kbd-trigger"
            onClick={() => setShowShortcuts(true)}
            title="快捷键一览 (⌘/)"
          >
            ⌘/
          </button>
        </div>
      </aside>

      <div className="mac-main">
        <header
          className="mac-toolbar"
          data-tauri-drag-region
          onMouseDown={handleWindowDragMouseDown}
          onDoubleClick={handleWindowDragDoubleClick}
        >
          <div className="toolbar-left">
            <h1 className="page-title">{pageTitle[tab]}</h1>

            {tab === "timeline" && (
              <div className="segmented no-drag">
                <button
                  className={timelineFilter === "all" ? "active" : ""}
                  onClick={() => setTimelineFilter("all")}
                >
                  全部
                </button>
                <button
                  className={timelineFilter === "family" ? "active" : ""}
                  onClick={() => setTimelineFilter("family")}
                >
                  家庭
                </button>
                <button
                  className={timelineFilter === "clutter" ? "active" : ""}
                  onClick={() => setTimelineFilter("clutter")}
                >
                  截图杂图
                </button>
              </div>
            )}

            {tab === "dedupe" && (
              <div className="segmented no-drag">
                <button
                  className={dedupeMode === "exact" ? "active" : ""}
                  onClick={() => setDedupeMode("exact")}
                >
                  精确重复 ({clusters.length})
                </button>
                <button
                  className={dedupeMode === "similar" ? "active" : ""}
                  onClick={() => setDedupeMode("similar")}
                >
                  视觉相似 ({similarClusters.length})
                </button>
              </div>
            )}
          </div>

          <div className="toolbar-right no-drag">
            <div className="search-wrap">
              <input
                ref={searchInputRef}
                className="apple-search"
                value={searchQuery}
                onChange={(e) => setSearchQuery(e.target.value)}
                placeholder="搜索 (⌘F)"
              />
              {searchQuery && (
                <button
                  className="search-clear"
                  onClick={() => setSearchQuery("")}
                  title="清空 (Esc)"
                >
                  ✕
                </button>
              )}
            </div>
            <button
              className="icon-btn"
              title="刷新 (⌘R)"
              onClick={() => void refreshAll(true)}
            >
              <IconRefresh />
            </button>
            <button
              className="apple-btn primary"
              onClick={() => navigateTab("overview")}
              disabled={!coreOnline}
              title="新增输入源 (⌘T)"
            >
              <IconPlus />
              <span>新增源</span>
            </button>
          </div>
        </header>

        {toast && (
          <div className="apple-toast" onClick={() => setToast("")}>
            {toast}
          </div>
        )}

        <main className="mac-scroll">
          {/* 主页：聚合照片浏览 */}
          {tab === "timeline" && (
            <div className="page-stack">
              {filteredAssets.length === 0 ? (
                <div className="empty-card hero-empty">
                  <div className="empty-icon"><IconPhotos /></div>
                  <div className="empty-title">
                    {searchQuery ? "没有匹配搜索条件的照片" : "所有分散的照片，聚合在这里"}
                  </div>
                  <p className="empty-desc">
                    {searchQuery
                      ? "按 Esc 清空搜索词，或尝试按年份（如 2025）、文件名关键词搜索。"
                      : "添加 Mac 苹果相册、本地硬盘、阿里云 OSS、一刻或 Google Takeout 输入源后，这里会自动按时间聚合展示并剔除重复。"}
                  </p>
                  {!searchQuery && (
                    <button
                      className="apple-btn primary"
                      onClick={() => navigateTab("overview")}
                      disabled={!coreOnline}
                    >
                      <IconPlus />
                      <span>配置输入源</span>
                    </button>
                  )}
                </div>
              ) : (
                <div
                  className="photo-grid"
                  style={{
                    gridTemplateColumns: `repeat(auto-fill, minmax(${tileSize}px, 1fr))`,
                  }}
                >
                  {filteredAssets.map((a) => {
                    const isClutter = a.category === "screenshot" || a.category === "non_photo";
                    return (
                      <div className="photo-tile" key={a.id}>
                        <div
                          className="photo-frame clickable"
                          onClick={() => setLightboxAssetId(a.id)}
                        >
                          <MediaThumb
                            replicaId={a.canonical_replica_id}
                            name={a.original_name}
                            uri={a.canonical_uri}
                            mediaType={a.media_type}
                          />
                          <button
                            className="tile-action"
                            onClick={(e) => {
                              e.stopPropagation();
                              void handleToggleCategory(a);
                            }}
                          >
                            {isClutter ? "移回家庭" : "标为杂图"}
                          </button>
                          <span className="tile-date">
                            {a.capture_time ? a.capture_time.slice(0, 10) : "未知日期"}
                          </span>
                        </div>
                        <div className="tile-caption">
                          <span className="tile-name">{a.original_name || a.primary_sha256.slice(0, 10)}</span>
                          <span className="tile-size">
                            {a.size_bytes ? formatBytes(a.size_bytes) : a.media_type}
                          </span>
                        </div>
                      </div>
                    );
                  })}
                </div>
              )}
            </div>
          )}

          {/* 输入源配置页：已接入数量 + 内置各种数据源卡片 */}
          {tab === "overview" && (
            <div className="page-stack">
              <div className="metrics-strip">
                <div className="metric-cell">
                  <div className="metric-num">{summary?.sources_count ?? 0}</div>
                  <div className="metric-label">已接入输入源</div>
                </div>
                <div className="metric-divider" />
                <div className="metric-cell">
                  <div className="metric-num">{summary?.assets_count ?? 0}</div>
                  <div className="metric-label">聚合后唯一照片</div>
                </div>
                <div className="metric-divider" />
                <div className="metric-cell">
                  <div className="metric-num">{formatBytes(summary?.reclaimable_bytes ?? 0)}</div>
                  <div className="metric-label">可释放重复空间</div>
                </div>
              </div>

              {filteredSources.length > 0 && (
                <div className="group-section">
                  <div className="group-header-row">
                    <span className="group-header">已接入 ({filteredSources.length})</span>
                    <div className="header-actions">
                      <button
                        className={`mini-btn ${autoScanEnabled ? "active-toggle" : ""}`}
                        onClick={toggleAutoScan}
                        title="开启后每 10 分钟自动增量扫描已接入的本地目录"
                      >
                        {autoScanEnabled ? "自动增量扫描：开" : "自动增量扫描：关"}
                      </button>
                      <button
                        className="mini-btn"
                        onClick={() => void handleRescanSources("")}
                        disabled={busy || !coreOnline}
                      >
                        全部重扫
                      </button>
                    </div>
                  </div>
                  <div className="inset-list">
                    {filteredSources.map((s) => {
                      const canRescan =
                        s.kind === "local" || s.kind === "yike-import" || s.kind === "google-photos";
                      return (
                        <div className="list-row" key={s.id}>
                          <div className="row-main">
                            <div className="row-title">{s.name}</div>
                            <div className="row-sub mono">
                              {s.location}
                              {s.last_scan_at ? ` · 更新于 ${s.last_scan_at.slice(0, 16).replace("T", " ")}` : ""}
                            </div>
                          </div>
                          <div className="row-meta">
                            <span className="pill subtle">{sourceKindLabel(s.kind)}</span>
                            <span className="pill ok">只读</span>
                            {canRescan && (
                              <button
                                className="mini-btn"
                                onClick={() => void handleRescanSources(s.id)}
                                disabled={busy || !coreOnline}
                              >
                                重扫
                              </button>
                            )}
                            <button
                              className="mini-btn danger"
                              onClick={() => void handleDeleteSource(s.id, s.name)}
                              disabled={busy || !coreOnline}
                              title="仅移除台账索引，不删除磁盘原文件"
                            >
                              移除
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
                    自动发现本机照片源 {candidates.length > 0 ? `(${candidates.length})` : ""}
                  </span>
                  <div className="header-actions">
                    <button
                      className="mini-btn"
                      onClick={() => void runDiscoverLocal(false)}
                      disabled={discovering || busy || !coreOnline}
                    >
                      {discovering ? "探测中..." : "重新探测"}
                    </button>
                    {candidates.some(
                      (c) => !c.already_connected && c.kind !== "apple-photos" && selectedCandidates[c.path]
                    ) && (
                      <button
                        className="apple-btn primary compact-btn"
                        onClick={() => void handleScanSelectedCandidates()}
                        disabled={busy || !coreOnline}
                      >
                        一键接入选中 (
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
                        ? "正在只读探测图片目录、桌面、下载及外接硬盘..."
                        : "暂未自动探测到待接入目录，你可点击「重新探测」或下方「本地文件夹」用系统选择器挑选任意目录。"}
                    </span>
                  </div>
                ) : (
                  <div className="inset-list">
                    {(showAllCandidates ? candidates : candidates.slice(0, 5)).map((c) => {
                      const isApple = c.kind === "apple-photos";
                      const checked = Boolean(selectedCandidates[c.path]);
                      return (
                        <div className="list-row" key={c.path}>
                          <div className="discover-left">
                            {!isApple && !c.already_connected ? (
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
                              <span className="discover-dot" />
                            )}
                            <div className="row-main">
                              <div className="row-title">{c.name}</div>
                              <div className="row-sub mono">
                                {c.note
                                  ? c.note
                                  : `${c.path} · 约 ${c.media_count}${c.has_more ? "+" : ""} 项 (${formatBytes(
                                      c.total_bytes
                                    )})`}
                              </div>
                            </div>
                          </div>
                          <div className="row-meta">
                            <span className="pill subtle">{c.tag}</span>
                            {c.already_connected ? (
                              <span className="pill ok">已接入</span>
                            ) : (
                              <button
                                className="mini-btn primary-lite"
                                onClick={() => void handleScanSingleCandidate(c)}
                                disabled={busy || !coreOnline}
                              >
                                {isApple ? "去授权" : "一键接入"}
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
                        {showAllCandidates ? "收起候选列表" : `展开其余 ${candidates.length - 5} 个候选目录`}
                      </button>
                    )}
                  </div>
                )}
              </div>

              <div className="group-section">
                <div className="group-header">新增输入源 · 选择内置数据源</div>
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
                        <span className="pill subtle">{card.tag}</span>
                      </div>
                      <div className="source-card-title">{card.title}</div>
                      <div className="source-card-desc">{card.subtitle}</div>
                      <div className="source-card-cta">
                        <IconPlus />
                        <span>配置接入</span>
                      </div>
                    </button>
                  ))}
                </div>
              </div>
            </div>
          )}

          {/* 重复项目 */}
          {tab === "dedupe" && (
            <div className="page-stack">
              {dedupeMode === "exact" ? (
                clusters.length === 0 ? (
                  <div className="empty-card">
                    <div className="empty-icon"><IconCopy /></div>
                    <div className="empty-title">没有发现完全重复的照片</div>
                    <p className="empty-desc">接入多个输入源后，字节完全一致的跨源副本会自动聚合在此并标出主原件。</p>
                  </div>
                ) : (
                  clusters.map((c) => (
                    <div className="dedupe-card" key={c.asset_id}>
                      <div className="dedupe-card-head">
                        <span>{c.replica_count} 份完全一致副本</span>
                        <span className="muted">可节省 {formatBytes(c.reclaimable_bytes)}</span>
                      </div>
                      <div className="dedupe-grid">
                        {c.replicas.map((r) => {
                          const isMaster = r.id === c.canonical_replica_id;
                          return (
                            <div className={`dedupe-item ${isMaster ? "master" : ""}`} key={r.id}>
                              <div className="dedupe-thumb">
                                <MediaThumb replicaId={r.id} name={r.original_name} uri={r.uri} />
                              </div>
                              <div className="dedupe-info">
                                <div className="dedupe-top">
                                  <span className={`pill ${isMaster ? "ok" : "subtle"}`}>
                                    {isMaster ? "主原件" : "冗余副本"}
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
                    </div>
                  ))
                )
              ) : similarClusters.length === 0 ? (
                <div className="empty-card">
                  <div className="empty-icon"><IconCopy /></div>
                  <div className="empty-title">没有发现视觉相似照片</div>
                  <p className="empty-desc">当高清原图与一刻/微信压缩缩放图同时存在时，系统会用感知哈希自动配对并排展示。</p>
                </div>
              ) : (
                similarClusters.map((sc) => (
                  <div className="dedupe-card" key={sc.cluster_id}>
                    <div className="dedupe-card-head">
                      <span>{sc.members.length} 张视觉相似照片 · 汉明距离 ≤ {sc.max_distance}</span>
                      <span className="muted">预计可省 {formatBytes(sc.reclaimable_bytes)}</span>
                    </div>
                    <div className="dedupe-grid">
                      {sc.members.map((m) => (
                        <div
                          className={`dedupe-item ${m.is_recommended_master ? "master" : ""}`}
                          key={m.replica.id}
                        >
                          <div className="dedupe-thumb">
                            <MediaThumb
                              replicaId={m.replica.id}
                              name={m.replica.original_name}
                              uri={m.replica.uri}
                            />
                          </div>
                          <div className="dedupe-info">
                            <div className="dedupe-top">
                              <span className={`pill ${m.is_recommended_master ? "ok" : "warn"}`}>
                                {m.is_recommended_master ? "推荐保留原图" : `相似距离 ${m.hamming_distance}`}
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
                      ))}
                    </div>
                  </div>
                ))
              )}
            </div>
          )}

          {/* 归档同步 */}
          {tab === "plan" && (
            <div className="page-stack">
              <div className="group-section">
                <div className="group-header">归档目标（先预览计划，再确认执行）</div>
                <div className="inset-panel">
                  <div className="form-row">
                    <select
                      className="apple-input"
                      value={targetKind}
                      onChange={(e) => setTargetKind(e.target.value)}
                    >
                      <option value="local">外接硬盘 / 本地冷备目录</option>
                      <option value="google-photos">Google Photos（合规 appendonly 归档）</option>
                      <option value="s3-oss">阿里云 OSS / S3 归档桶</option>
                    </select>
                    <input
                      className="apple-input grow"
                      value={targetLoc}
                      onChange={(e) => setTargetLoc(e.target.value)}
                      placeholder="/Volumes/1TB/HomeRoll-Archive"
                    />
                    {targetKind === "local" && (
                      <button
                        className="apple-btn secondary"
                        type="button"
                        onClick={() => {
                          void pickNativeFolders(false, true, "选择归档写入的目标文件夹（支持新建文件夹）").then(
                            (paths) => {
                              if (paths[0]) setTargetLoc(paths[0]);
                            }
                          );
                        }}
                      >
                        选择目录…
                      </button>
                    )}
                    <button
                      className="apple-btn primary"
                      onClick={() => void handlePreviewPlan()}
                      disabled={busy || !coreOnline}
                    >
                      {busy ? "计算中..." : "预览归档计划"}
                    </button>
                  </div>
                </div>
              </div>

              {plan && (
                <>
                  <div className="metrics-strip">
                    <div className="metric-cell">
                      <div className="metric-num">{plan.copy_count}</div>
                      <div className="metric-label">归档主原件 ({formatBytes(plan.total_copy_bytes)})</div>
                    </div>
                    <div className="metric-divider" />
                    <div className="metric-cell">
                      <div className="metric-num">{plan.skip_count}</div>
                      <div className="metric-label">自动跳过重复副本</div>
                    </div>
                    <div className="metric-divider" />
                    <div className="metric-cell">
                      <div className="metric-num">{plan.quarantine_count}</div>
                      <div className="metric-label">隔离截图/杂图</div>
                    </div>
                  </div>

                  <div className="group-section">
                    <div className="group-header-row">
                      <span className="group-header">计划明细 · {plan.id}</span>
                      {(plan.target_kind === "local" || plan.target_kind === "google-photos") && (
                        <button
                          className="apple-btn success"
                          onClick={() => void handleApplyPlan()}
                          disabled={busy || !coreOnline}
                        >
                          确认执行幂等归档（不删源文件）
                        </button>
                      )}
                    </div>

                    {applyRes && (
                      <div className="result-pill">
                        已安全写入 {applyRes.copied_count} 项、隔离 {applyRes.quarantined_count} 项、幂等跳过{" "}
                        {applyRes.skipped_existing} 项（共 {formatBytes(applyRes.bytes_written)}）
                      </div>
                    )}

                    <div className="inset-list">
                      {plan.items.slice(0, 60).map((it, i) => (
                        <div className="list-row" key={`${it.replica_id}-${i}`}>
                          <div className="row-main">
                            <div className="row-title mono">{it.target_rel_path || "跳过重复项"}</div>
                            <div className="row-sub mono">{it.source_uri}</div>
                          </div>
                          <div className="row-meta">
                            <span
                              className={`pill ${
                                it.action === "archive_copy"
                                  ? "ok"
                                  : it.action === "quarantine_nonphoto"
                                  ? "warn"
                                  : "subtle"
                              }`}
                            >
                              {it.action === "archive_copy"
                                ? "归档主原件"
                                : it.action === "quarantine_nonphoto"
                                ? "隔离杂图"
                                : "跳过重复"}
                            </span>
                          </div>
                        </div>
                      ))}
                    </div>
                  </div>
                </>
              )}
            </div>
          )}

          {/* 家庭空间 */}
          {tab === "family" && (
            <div className="page-stack">
              <div className="group-section">
                <div className="group-header">家庭成员</div>
                <div className="inset-list">
                  {(summary?.members ?? []).map((m) => (
                    <div className="list-row" key={m.id}>
                      <div className="member-row-left">
                        <div className="avatar">{m.name.slice(0, 1)}</div>
                        <div className="row-main">
                          <div className="row-title">{m.name}</div>
                          <div className="row-sub">
                            {m.role === "owner" ? "家庭管理员" : m.role === "viewer" ? "只读查看" : "家庭成员"}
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
                    placeholder="添加家人姓名（如：妈妈 / 爷爷）"
                  />
                  <select
                    className="apple-input"
                    value={newMemberRole}
                    onChange={(e) => setNewMemberRole(e.target.value)}
                  >
                    <option value="member">家庭成员</option>
                    <option value="owner">管理员</option>
                    <option value="viewer">只读查看</option>
                  </select>
                  <button className="apple-btn secondary" type="submit" disabled={busy || !coreOnline}>
                    添加
                  </button>
                </form>
              </div>

              <div className="group-section">
                <div className="group-header">云端同步后端（将阿里云 OSS / 腾讯云 COS / R2 / S3 设为多端同步中枢）</div>
                <div className="inset-panel">
                  <p className="panel-hint">
                    将本机整理好的台账推送到你的云端桶，家人手机或其他 Mac / Windows 接入同一个桶即可自动合并查看，无需自建服务器。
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
                      placeholder="Bucket 名称"
                    />
                  </div>
                  <div className="form-row" style={{ marginBottom: 10 }}>
                    <input
                      className="apple-input"
                      value={cloudDevice}
                      onChange={(e) => setCloudDevice(e.target.value)}
                      placeholder="本机设备名（如 dad-mac）"
                    />
                    <input
                      className="apple-input"
                      value={cloudPrefix}
                      onChange={(e) => setCloudPrefix(e.target.value)}
                      placeholder="目录前缀（如 family）"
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
                      推送本机到云端
                    </button>
                    <button
                      className="apple-btn secondary"
                      type="button"
                      onClick={() => void handleCloudSync("pull")}
                      disabled={busy || !coreOnline}
                    >
                      从云端拉取合并
                    </button>
                    <button
                      className="apple-btn primary"
                      type="button"
                      onClick={() => void handleCloudSync("both")}
                      disabled={busy || !coreOnline}
                    >
                      双向云端同步
                    </button>
                  </div>
                </div>
              </div>

              <div className="group-section">
                <div className="group-header">离线快照文件同步（适合 U 盘 / 共享盘手动交换）</div>
                <div className="inset-panel">
                  <p className="panel-hint">
                    将本机台账导出为轻量化 JSON 快照放到共享网盘或 OSS，另一台电脑导入后会自动按哈希跨设备去重合并。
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
                      导出快照
                    </button>
                    <button
                      className="apple-btn primary"
                      type="button"
                      onClick={() => void handleSnapshot("import")}
                      disabled={busy || !coreOnline}
                    >
                      合并快照
                    </button>
                  </div>
                </div>
              </div>
            </div>
          )}
        </main>
      </div>

      {/* 点击内置数据源卡片弹出的极简配置 Sheet */}
      {activeSheet && activeCardMeta && (
        <div className="sheet-backdrop" onClick={() => setActiveSheet(null)}>
          <div className="apple-sheet" onClick={(e) => e.stopPropagation()}>
            <div className="sheet-head">
              <h2>接入 · {activeCardMeta.title}</h2>
              <button className="sheet-close" onClick={() => setActiveSheet(null)}>
                ✕
              </button>
            </div>

            <form className="sheet-form" onSubmit={handleSubmitSource}>
              {(activeSheet === "local" || activeSheet === "yike") && (
                <>
                  <label className="field">
                    <span>名称（可选）</span>
                    <input
                      className="apple-input"
                      value={scanName}
                      onChange={(e) => setScanName(e.target.value)}
                      placeholder={activeSheet === "yike" ? "例如：妈妈的一刻导出" : "例如：1TB 媒体库"}
                    />
                  </label>
                  <label className="field">
                    <span>目录路径（只读扫描，支持系统选择器{activeSheet === "local" ? "多选目录" : ""}）</span>
                    <div className="path-picker-row">
                      <input
                        className="apple-input grow"
                        value={scanPath}
                        onChange={(e) => {
                          setPickedPaths([]);
                          setScanPath(e.target.value);
                        }}
                        placeholder={activeSheet === "yike" ? "/Volumes/1TB/一刻导出" : "/Volumes/1TB/媒体库"}
                        required={pickedPaths.length === 0}
                      />
                      <button
                        className="apple-btn secondary"
                        type="button"
                        onClick={() => void handlePickSourceFolders()}
                      >
                        选择目录…
                      </button>
                    </div>
                  </label>
                  {pickedPaths.length > 1 && (
                    <div className="picked-chips">
                      <div className="picked-chips-title">已选择 {pickedPaths.length} 个目录（将自动批量扫描）：</div>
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
                    通过 HomeRoll 内置 macOS 原生 <code>PhotoKit</code> 只读索引你的系统图库，绝不触碰私有数据库文件。
                    {appleAuthStatus && (
                      <div style={{ marginTop: 8 }}>
                        当前权限状态：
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
                            ? "已允许完全访问"
                            : appleAuthStatus === "limited"
                            ? "已允许访问所选照片"
                            : appleAuthStatus === "not_determined"
                            ? "待首次授权（点击下方按钮弹出系统授权窗）"
                            : appleAuthStatus === "denied"
                            ? "已拒绝（需在系统设置中开启）"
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
                      打开「系统设置 → 隐私与安全性 → 照片」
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
                    <span>前缀（可选）</span>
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
                    自动解析 Google Takeout 解压目录中的 <code>.supplemental-metadata.json</code>，恢复精确拍摄时间并与本地照片去重对齐。
                  </div>
                  <label className="field">
                    <span>Takeout 解压目录</span>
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
                        选择目录…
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
                  取消
                </button>
                <button className="apple-btn primary" type="submit" disabled={busy}>
                  {busy
                    ? "正在只读扫描..."
                    : activeSheet === "apple" && appleAuthStatus === "not_determined"
                    ? "请求系统授权并扫描"
                    : "开始只读扫描"}
                </button>
              </div>
            </form>
          </div>
        </div>
      )}

      {/* 照片放大灯箱（支持 ← / → 切图，Esc / ⌘W 关闭） */}
      {lightboxAsset && (
        <div className="lightbox-backdrop" onClick={() => setLightboxAssetId(null)}>
          <div className="lightbox-card" onClick={(e) => e.stopPropagation()}>
            <div className="lightbox-stage">
              <MediaThumb
                replicaId={lightboxAsset.canonical_replica_id}
                name={lightboxAsset.original_name}
                uri={lightboxAsset.canonical_uri}
                mediaType={lightboxAsset.media_type}
              />
            </div>
            <div className="lightbox-bar">
              <div className="row-main">
                <div className="row-title">{lightboxAsset.original_name || lightboxAsset.id}</div>
                <div className="row-sub mono">
                  {lightboxAsset.capture_time ? lightboxAsset.capture_time.slice(0, 10) : "未知日期"}
                  {lightboxAsset.width && lightboxAsset.height
                    ? ` · ${lightboxAsset.width}×${lightboxAsset.height}`
                    : ""}
                  {lightboxAsset.size_bytes ? ` · ${formatBytes(lightboxAsset.size_bytes)}` : ""}
                  {lightboxAsset.canonical_uri ? ` · ${lightboxAsset.canonical_uri}` : ""}
                </div>
              </div>
              <div className="row-meta">
                <button
                  className="apple-btn secondary"
                  onClick={() => void handleToggleCategory(lightboxAsset)}
                >
                  {lightboxAsset.category === "screenshot" || lightboxAsset.category === "non_photo"
                    ? "移回家庭"
                    : "标为杂图"}
                </button>
                <button className="apple-btn primary" onClick={() => setLightboxAssetId(null)}>
                  关闭 (Esc)
                </button>
              </div>
            </div>
          </div>
        </div>
      )}

      {/* Chrome 风格快捷键速查表 (⌘/ 或 ?) */}
      {showShortcuts && (
        <div className="sheet-backdrop" onClick={() => setShowShortcuts(false)}>
          <div className="apple-sheet shortcuts-sheet" onClick={(e) => e.stopPropagation()}>
            <div className="sheet-head">
              <h2>快捷键一览（Chrome 风格 · Windows 自动对应 Ctrl）</h2>
              <button className="sheet-close" onClick={() => setShowShortcuts(false)}>
                ✕
              </button>
            </div>
            <div className="inset-list">
              {CHROME_SHORTCUT_DOCS.map((item) => (
                <div className="list-row" key={item.keys}>
                  <span className="row-title">{item.label}</span>
                  <kbd className="kbd-pill">{item.keys}</kbd>
                </div>
              ))}
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
