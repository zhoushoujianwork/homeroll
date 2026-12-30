import { isVideoAsset } from "./mediaKind.ts";
import type { ArchiveCloud, Asset, CloudPreviewStatus, LibraryOriginal, MobilePreviewStatus, S3RestoreApplyResult, S3RestorePreviewResult, ScanJob } from "./api";
import { formatBudgetBytes } from "./archive.ts";
import { tr } from "./i18n.ts";
import { isColdStorageClass } from "./s3Align.ts";

export type CloudRestorePhase = "none" | "in_progress" | "restored";

export interface CloudPlaceholderInfo {
  tierLabel: string;
  stateLabel: string;
  subLabel: string;
  tone: "cold" | "restoring" | "restored" | "cloud";
  isCold: boolean;
  canRestore: boolean;
  restorePhase: CloudRestorePhase;
}

const RENDERABLE_IMAGE_EXTENSIONS = [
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
  ".insp",
];

export function isS3URI(uri?: string): boolean {
  return Boolean(uri && uri.trim().toLowerCase().startsWith("s3://"));
}

export function parseRestoreStatus(restoreStatus?: string): CloudRestorePhase {
  const raw = (restoreStatus || "").trim().toLowerCase();
  if (!raw) return "none";
  if (raw.includes('ongoing-request="true"') || raw === "in_progress" || raw === "restoring") {
    return "in_progress";
  }
  if (raw.includes('ongoing-request="false"') || raw === "restored") {
    return "restored";
  }
  return "none";
}

export function hasLocalCompanionOrigin(asset: Pick<Asset, "canonical_uri" | "origins">): boolean {
  if (asset.canonical_uri && !asset.canonical_uri.includes("://")) return true;
  if (!asset.origins?.length) return false;
  return asset.origins.some(
    (o) => o.source_kind && o.source_kind !== "s3-oss" && o.source_kind !== "google-photos"
  );
}

function hasRenderableExtension(mediaType?: string, name?: string, uri?: string): boolean {
  if (isVideoAsset(mediaType, name, uri)) return true;
  const lower = (name || uri || "").toLowerCase();
  return (
    RENDERABLE_IMAGE_EXTENSIONS.some((ext) => lower.endsWith(ext)) ||
    lower.endsWith(".ts")
  );
}

export function canAttemptMediaPreview(opts: {
  mediaType?: string;
  name?: string;
  uri?: string;
  storageClass?: string;
  restoreStatus?: string;
  previewCached?: boolean;
  cloudPreviewEnabled?: boolean;
  hasLocalCompanion?: boolean;
}): boolean {
  const uri = opts.uri || "";
  if (!uri) return false;
  if (!uri.includes("://")) {
    return hasRenderableExtension(opts.mediaType, opts.name, uri);
  }
  if (!isS3URI(uri)) return false;
  if (opts.previewCached) return true;
  if (opts.hasLocalCompanion && hasRenderableExtension(opts.mediaType, opts.name, uri)) {
    return true;
  }
  if (!hasRenderableExtension(opts.mediaType, opts.name, uri)) return false;
  const cold = isColdStorageClass(opts.storageClass || "");
  if (cold && parseRestoreStatus(opts.restoreStatus) !== "restored") {
    return false;
  }
  return Boolean(opts.cloudPreviewEnabled);
}

export function extractMediaExt(name?: string, uri?: string, mediaType?: string): string {
  const source = name || uri || "";
  const base = source.split("/").pop() || source;
  const dot = base.lastIndexOf(".");
  if (dot > 0 && dot < base.length - 1) {
    return base.slice(dot + 1).toUpperCase();
  }
  if (mediaType === "video") return "VIDEO";
  if (mediaType === "raw") return "RAW";
  return "FILE";
}

export function cloudTierShortLabel(storageClass?: string): string {
  const key = (storageClass || "").trim().toLowerCase();
  switch (key) {
    case "deepcoldarchive":
    case "deep_archive":
      return tr("深度冷归档");
    case "coldarchive":
      return tr("冷归档");
    case "archive":
    case "glacier":
    case "glacier_ir":
      return tr("归档存储");
    case "ia":
    case "standard_ia":
    case "onezone_ia":
      return tr("低频存储");
    case "standard":
    default:
      return tr("标准存储");
  }
}

export function cloudPlaceholderState(opts: {
  uri?: string;
  name?: string;
  mediaType?: string;
  storageClass?: string;
  restoreStatus?: string;
  previewCached?: boolean;
  cloudPreviewEnabled?: boolean;
}): CloudPlaceholderInfo | null {
  if (!isS3URI(opts.uri)) return null;
  const key = (opts.storageClass || "").trim().toLowerCase();
  const ext = extractMediaExt(opts.name, opts.uri, opts.mediaType);
  const restorePhase = parseRestoreStatus(opts.restoreStatus);

  if (key === "deepcoldarchive" || key === "deep_archive") {
    if (restorePhase === "in_progress") {
      return {
        tierLabel: tr("深度冷归档"),
        stateLabel: tr("深度冷归档 · 解冻中…"),
        subLabel: tr("{0} · 仅元数据", ext),
        tone: "restoring",
        isCold: true,
        canRestore: false,
        restorePhase,
      };
    }
    if (restorePhase === "restored") {
      return {
        tierLabel: tr("深度冷归档"),
        stateLabel: tr("深度冷归档 · 已临时解冻"),
        subLabel: tr("{0} · 可按需预览", ext),
        tone: "restored",
        isCold: true,
        canRestore: false,
        restorePhase,
      };
    }
    return {
      tierLabel: tr("深度冷归档"),
      stateLabel: tr("深度冷归档 · 未解冻"),
      subLabel: tr("{0} · 仅元数据", ext),
      tone: "cold",
      isCold: true,
      canRestore: true,
      restorePhase,
    };
  }

  if (key === "coldarchive") {
    if (restorePhase === "in_progress") {
      return {
        tierLabel: tr("冷归档"),
        stateLabel: tr("冷归档 · 解冻中…"),
        subLabel: tr("{0} · 仅元数据", ext),
        tone: "restoring",
        isCold: true,
        canRestore: false,
        restorePhase,
      };
    }
    if (restorePhase === "restored") {
      return {
        tierLabel: tr("冷归档"),
        stateLabel: tr("冷归档 · 已临时解冻"),
        subLabel: tr("{0} · 可按需预览", ext),
        tone: "restored",
        isCold: true,
        canRestore: false,
        restorePhase,
      };
    }
    return {
      tierLabel: tr("冷归档"),
      stateLabel: tr("冷归档 · 未解冻"),
      subLabel: tr("{0} · 仅元数据", ext),
      tone: "cold",
      isCold: true,
      canRestore: true,
      restorePhase,
    };
  }

  if (key === "archive" || key === "glacier" || key === "glacier_ir") {
    if (restorePhase === "in_progress") {
      return {
        tierLabel: tr("归档存储"),
        stateLabel: tr("归档存储 · 解冻中…"),
        subLabel: tr("{0} · 仅元数据", ext),
        tone: "restoring",
        isCold: true,
        canRestore: false,
        restorePhase,
      };
    }
    if (restorePhase === "restored") {
      return {
        tierLabel: tr("归档存储"),
        stateLabel: tr("归档存储 · 已临时解冻"),
        subLabel: tr("{0} · 可按需预览", ext),
        tone: "restored",
        isCold: true,
        canRestore: false,
        restorePhase,
      };
    }
    return {
      tierLabel: tr("归档存储"),
      stateLabel: tr("归档存储 · 未解冻"),
      subLabel: tr("{0} · 仅元数据", ext),
      tone: "cold",
      isCold: true,
      canRestore: true,
      restorePhase,
    };
  }

  return {
    tierLabel: cloudTierShortLabel(opts.storageClass),
    stateLabel: tr("云端原片 · 按需预览"),
    subLabel: opts.cloudPreviewEnabled
      ? tr("{0} · 暂无预览或达流量上限", ext)
      : tr("{0} · 已省流暂停", ext),
    tone: "cloud",
    isCold: false,
    canRestore: false,
    restorePhase,
  };
}

export const CLOUD_PREVIEW_BUDGET_MB_OPTIONS = [20, 50, 100, 200] as const;

export function budgetBytesToMB(bytes?: number): number {
  if (!bytes || !Number.isFinite(bytes) || bytes <= 0) return 50;
  return Math.max(1, Math.round(bytes / (1024 * 1024)));
}

export function cloudPreviewBudgetPercent(status: CloudPreviewStatus | null): number {
  if (!status || !status.budget_bytes || status.budget_bytes <= 0) return 0;
  return Math.min(100, Math.max(0, Math.round((status.bytes_downloaded / status.budget_bytes) * 100)));
}

export function formatCloudPreviewSummary(status: CloudPreviewStatus | null): string {
  if (!status || !status.enabled) {
    const cacheNote =
      status && status.local_cache_count > 0
        ? ` · ${tr("本地缓存 {0} 张", status.local_cache_count)}`
        : "";
    return `${tr("云端按需预览：已关闭（0 流量）")}${cacheNote}`;
  }
  return tr(
    "已开启 · 本次流量 {0} / {1} · 本地缓存 {2} 张",
    formatBudgetBytes(status.bytes_downloaded || 0),
    formatBudgetBytes(status.budget_bytes || 50 * 1024 * 1024),
    status.local_cache_count || 0
  );
}

export function isWarmupPreviewJob(job: Pick<ScanJob, "kind">): boolean {
  return job.kind === "s3_preview_warmup" || job.kind === "s3_warmup_previews" || job.kind === "warmup_previews";
}

export function restorePreferences(days?: unknown, tier?: unknown) {
  return {
    restoreDays: days === 3 || days === 7 ? days : 1,
    restoreTier: tier === "Expedited" || tier === "Bulk" ? tier : "Standard",
  } as const;
}

export function originalStatusLabel(status: LibraryOriginal["status"]) {
  switch (status) {
    case "waiting": return tr("等待解冻后存到原片库");
    case "downloading": return tr("正在取回原片…");
    case "saved": return tr("已存到本机原片库");
    case "failed": return tr("取回失败");
    case "cancelled": return tr("已取消取回");
    default: return "";
  }
}

export function originalPending(status?: LibraryOriginal["status"]) {
  return status === "waiting" || status === "downloading";
}

export function restoreChoice(preview: S3RestorePreviewResult, phase: CloudRestorePhase, selected: boolean) {
  const available = Boolean(preview.library_path?.trim());
  const libraryOnly = Boolean(preview.library_only);
  const save = available && (libraryOnly || selected);
  // A library-only action must never fall back to a new billable thaw.
  const canConfirm = Boolean(preview.preview_id) && (libraryOnly ? available : phase === "none" && preview.count === 1);
  return { available, libraryOnly, save, canConfirm };
}

export function restoreSummary(preview: S3RestorePreviewResult, fallbackBytes = 0, save = false) {
  const parts = [
    preview.count > 1 ? tr("{0} 项", preview.count) : "",
    preview.library_only ? tr("仅取回原片") : tr("解冻后保留 {0}", preview.days === 1 ? tr("1 天") : tr("{0} 天", preview.days)),
    !preview.library_only && preview.estimated_hours ? tr("预计等待 {0}", preview.estimated_hours) : "",
    formatBudgetBytes(preview.total_bytes || fallbackBytes),
    save ? (preview.library_only ? tr("取回和流量可能收费") : tr("解冻、取回和流量可能收费")) : tr("可能收费"),
  ];
  return parts.filter(Boolean).join(" · ");
}

export function restoreWarnings(warnings: string[] = []) {
  // The compact summary already discloses the generic fee. Keep all provider-specific warnings.
  return (warnings ?? []).filter(w => w !== "解冻冷归档原图将产生取回费用及临时可读副本存储费用，请在确认后提交。")
    .map(w => tr(w));
}

export function restoreTierLabel(tier: string): string {
  switch (tier) {
    case "Expedited":
      return tr("加急解冻 (Expedited)");
    case "Bulk":
      return tr("批量经济解冻 (Bulk)");
    case "Standard":
    default:
      return tr("标准解冻 (Standard)");
  }
}

export function restoreResultMessage(result: S3RestoreApplyResult) {
  const { requested_count: sent, already_restored_count: restored, errors } = result;
  if (result.library_queued === false && errors?.length) {
    return { failed: true, message: sent > 0 ? tr("已提交解冻，取回排队失败。{0}", errors[0]) : errors[0] };
  }
  if (errors?.length) {
    return { failed: true, message: tr("解冻失败 {0} 项 · 已提交 {1} 项 · 已解冻 {2} 项", errors.length, sent, restored) + " · " + errors[0] };
  }
  if (result.library_queued) return { failed: false, message: tr("已加入原片库取回队列") };
  if (sent > 0) return { failed: false, message: tr("已提交 {0} 项冷归档解冻申请，解冻完成后可按需查看", sent) };
  if (restored > 0) return { failed: false, message: tr("已有 {0} 项解冻完成", restored) };
  return { failed: true, message: tr("未提交解冻申请，请重新预览。") };
}

export function publishablePlan(status: MobilePreviewStatus | null, target: string) {
  return status?.state === "ready" && status.generated > 0 && status.bytes > 0 &&
    target && status.target === target && status.plan_id?.trim() ? status.plan_id : null;
}

export function mobilePreviewTarget(cloud: Pick<ArchiveCloud, "bucket" | "prefix">) {
  const bucket = cloud.bucket.trim();
  const prefix = cloud.prefix?.trim().replace(/^\/+|\/+$/g, "");
  return bucket && prefix ? bucket + "/" + prefix : bucket;
}

export function mobilePreviewSyncRequest(target: string, saved: boolean, vaultReady: boolean) {
  return saved && vaultReady && target ? { publish_when_ready: true as const, target } : null;
}
