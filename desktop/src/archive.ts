import type { ArchiveAuto, ArchiveAutoRequest, ArchiveCloud, ArchiveConfig, ArchiveKeys, ArchiveMode, ArchivePreview, ArchiveRepair, ArchiveReserve, StorageVolume, SyncPlan } from "./api";
import { tr } from "./i18n.ts";

export type ArchiveDraft = Pick<ArchiveConfig, "target_location" | "volume_name" | "screenshot_mode"
  | "screenshot_quality" | "screenshot_max_edge" | "burst_mode"> & {
  target_kind: ArchiveMode;
  keep_one_source: boolean;
  cloud: ArchiveCloud;
};

export const emptyCloud: ArchiveCloud = {
  endpoint: "", region: "oss-cn-hangzhou", bucket: "", prefix: "family", path_style: false,
};

export const emptyKeys: ArchiveKeys = { access_key_id: "", secret_access_key: "" };

export function normalizedCloud(cloud: ArchiveCloud): ArchiveCloud {
  const base: ArchiveCloud = {
    endpoint: cloud.endpoint.trim().replace(/\/+$/, ""),
    bucket: cloud.bucket.trim(),
    prefix: cloud.prefix.trim().replace(/^\/+|\/+$/g, ""),
    region: cloud.region.trim() || emptyCloud.region,
    path_style: Boolean(cloud.path_style),
  };
  const defaultClass = cloud.default_storage_class?.trim() as ArchiveCloud["default_storage_class"];
  if (defaultClass) {
    base.default_storage_class = defaultClass;
  }
  if (typeof cloud.require_local_preview === "boolean") {
    base.require_local_preview = cloud.require_local_preview;
  }
  if (typeof cloud.upload_standard_thumbnail === "boolean") {
    base.upload_standard_thumbnail = cloud.upload_standard_thumbnail;
  }
  if (Array.isArray(cloud.lifecycle_rules) && cloud.lifecycle_rules.length > 0) {
    base.lifecycle_rules = cloud.lifecycle_rules.map(rule => ({
      after_days: Math.max(0, Math.round(Number(rule.after_days) || 0)),
      storage_class: rule.storage_class,
    }));
  }
  return base;
}

export function cloudKey(cloud?: ArchiveCloud) {
  if (!cloud?.bucket || !cloud.endpoint) return "";
  const n = normalizedCloud(cloud);
  return JSON.stringify({
    endpoint: n.endpoint,
    bucket: n.bucket,
    prefix: n.prefix,
    region: n.region,
    path_style: n.path_style,
  });
}

export function keysFor(cloud: ArchiveCloud | undefined, credentials: { destination: string; keys: ArchiveKeys }) {
  const key = cloudKey(cloud);
  return key && key === credentials.destination ? credentials.keys : emptyKeys;
}

export function hasKeys(keys: ArchiveKeys) {
  return !!(keys.access_key_id.trim() && keys.secret_access_key.trim());
}

export function archiveDraft(config: ArchiveConfig | null, fallback: string, volumes: StorageVolume[] = []): ArchiveDraft {
  const kind = config?.target_kind;
  const volume = !config?.configured && !config?.target_location && !config?.cloud?.bucket
    ? volumes.find(v => v.writable) : undefined;
  // Legacy cloud values (including Google album names) are not local paths.
  const legacy = kind === "google-photos" || config?.target_location.includes("://");
  return {
    target_kind: kind === "s3-oss" || kind === "both" ? kind : "local",
    target_location: legacy ? "" : (config?.target_location || volume?.suggested_path || fallback),
    volume_name: legacy ? "" : (config?.volume_name || volume?.name || ""),
    screenshot_mode: config?.screenshot_mode ?? "compress",
    screenshot_quality: config?.screenshot_quality ?? 78,
    screenshot_max_edge: config?.screenshot_max_edge ?? 1920,
    burst_mode: config?.burst_mode ?? "best_only",
    keep_one_source: config?.keep_one_source ?? true,
    cloud: config?.cloud?.bucket ? normalizedCloud(config.cloud) : emptyCloud,
  };
}

export function settings(draft: ArchiveDraft) {
  return {
    target_kind: draft.target_kind,
    volume_name: draft.volume_name,
    screenshot_mode: draft.screenshot_mode,
    screenshot_quality: draft.screenshot_quality,
    screenshot_max_edge: draft.screenshot_max_edge,
    burst_mode: draft.burst_mode,
    keep_one_source: draft.keep_one_source,
    target_location: draft.target_location.trim(),
    cloud: normalizedCloud(draft.cloud),
  };
}

export function settingsKey(draft: ArchiveDraft) {
  const data = settings(draft);
  return JSON.stringify({ ...data, cloud: data.cloud.bucket || data.cloud.endpoint ? data.cloud : null });
}

export function configKey(config: ArchiveConfig | null) {
  return config ? settingsKey(archiveDraft(config, "")) : "";
}

export function hasCloud(cloud: ArchiveCloud) {
  return !!(cloud.bucket.trim() && cloud.endpoint.trim());
}

export function archiveError(draft: ArchiveDraft, preview: boolean) {
  const cloud = normalizedCloud(draft.cloud);
  if (draft.target_kind !== "local" || cloud.endpoint || cloud.bucket) {
    if (!hasCloud(cloud)) return tr("请填写服务地址和存储桶名称");
  }
  if ((draft.target_kind === "both" || (preview && draft.target_kind === "local")) && !draft.target_location.trim()) {
    return tr("请先选择本地归档目录");
  }
  return "";
}

// Download permission belongs only to the reviewed snapshot. Missing permission
// still allows the original local writes and uploads, never a pull-only job.
export function archiveSelection(preview: (ArchivePreview & { downloadConfirmed?: boolean }) | null, mode: ArchiveMode) {
  const pull = mode === "both" && !preview?.trial ? preview?.pull : undefined;
  const hasDownloads = (pull?.count ?? 0) > 0;
  const hasWrites = !!preview?.plans.some(plan => previewWrites(plan) > 0);
  const includeDownloads = hasDownloads && preview?.downloadConfirmed === true;
  return {
    pull, hasDownloads, hasWrites, includeDownloads,
    writable: !!preview?.preview_id && (hasWrites || hasDownloads),
    canSubmit: !!preview?.preview_id && (hasWrites || includeDownloads),
  };
}

// A legacy Core can accept unknown JSON keys and preview the whole library.
// Require the exact requested scope and a single local-only plan before review.
export function matchesRepair(preview: ArchivePreview, scope: ArchiveRepair, destination: string) {
  return !!scope.repair_source_id && preview.repair_source_id === scope.repair_source_id &&
    preview.repair_group === scope.repair_group && !preview.trial && !preview.pull && !preview.auto_preview_id &&
    preview.plans.length === 1 && preview.plans[0].target_kind === "local" &&
    !!destination && preview.plans[0].target_location === destination;
}

export function repairRequest(preview: ArchivePreview, scope: ArchiveRepair, destination: string) {
  if (!matchesRepair(preview, scope, destination) || !archiveSelection(preview, "local").canSubmit) return null;
  return { preview_id: preview.preview_id, confirm: true as const };
}

export function archiveRequest(
  previewId: string,
  mode: ArchiveMode,
  keys: ArchiveKeys,
  trial = false,
  savedVaultReady = false
) {
  const request = { preview_id: previewId, confirm: true as const };
  if (trial) return mode === "local" ? { ...request, trial: true } : null;
  if (mode === "local") return request;
  if (hasKeys(keys)) {
    return { ...request, access_key_id: keys.access_key_id.trim(), secret_access_key: keys.secret_access_key.trim() };
  }
  if (savedVaultReady) {
    return { ...request, use_saved_credentials: true as const };
  }
  return null;
}

// Ongoing permission is bound to a separate token, including for empty previews.
export function archiveAutoRequest(preview: ArchivePreview | null, mode: ArchiveMode, reserve: ArchiveReserve): ArchiveAutoRequest | null {
  if (mode !== "local" || !preview?.auto_preview_id?.trim() || preview.trial ||
      preview.plans.some(plan => plan.target_kind !== "local")) return null;
  return { enabled: true, preview_id: preview.auto_preview_id, confirm: true, reserve_bytes: reserve };
}

export function archiveAutoLabel(state: ArchiveAuto["state"]) {
  switch (state) {
    case "off": return tr("未开启");
    case "waiting": return tr("等待中");
    case "checking": return tr("检查中…");
    case "running": return tr("归档中");
    case "idle": return tr("等待新照片");
    case "offline": return tr("等待磁盘连接");
    case "low_space": return tr("等待可用空间");
    case "retry": return tr("等待重试");
    case "changed": return tr("设置已变更，需重新确认");
    case "paused": return tr("已暂停，需重新确认");
  }
}

export function archivePacingReasonLabel(reason?: string): string {
  switch (reason) {
    case "probing": return tr("探测磁盘中");
    case "scaling_up": return tr("自动提速中");
    case "optimal": return "";
    case "high_load": return tr("高负载降速");
    case "battery_saver": return tr("电池节能");
    case "io_contention": return tr("磁盘拥塞降速");
    case "io_error": return tr("遇错降速");
    case "co_running": return tr("多任务错峰");
    default: return "";
  }
}

export function archivePacingLabel(concurrency?: number, maxConcurrency?: number, reason?: string): string {
  const cur = concurrency && concurrency > 0 ? concurrency : 0;
  const max = maxConcurrency && maxConcurrency > 0 ? Math.max(cur, maxConcurrency) : cur;
  if (cur <= 0 && max <= 0) return "";
  const base = cur > 0 && max > 1
    ? tr("动态并发 {0}/{1} 路", cur, max)
    : cur > 0
      ? tr("动态并发 {0} 路", cur)
      : tr("动态并发上限 {0} 路", max);
  const reasonLabel = archivePacingReasonLabel(reason);
  return reasonLabel ? `${base} · ${reasonLabel}` : base;
}

export function cloudPath(cloud: ArchiveCloud, ledger = false) {
  return [cloud.bucket, cloud.prefix, ledger ? "homeroll-sync/devices" : "homeroll-archive"].filter(Boolean).join("/") + "/";
}

export function previewWrites(plan: SyncPlan) {
  return plan.copy_count + (plan.compress_count ?? 0) + plan.quarantine_count;
}

export function matchingVolume(location: string, volumes: StorageVolume[]) {
  return volumes.find(v => location === v.mount_path || location === v.suggested_path ||
    (v.mount_path && location.startsWith(v.mount_path + "/")));
}

// Match the decimal capacity shown by Finder for archive disks and their contents.
export function formatDiskBytes(bytes: number): string {
  return scaledBytes(bytes, 1000, 2);
}

// Keep Finder units across source listings, previews, progress and recovery.
export const formatBytes = formatDiskBytes;

// The existing cloud transfer limit is configured in 1024-based units.
export function formatBudgetBytes(bytes: number): string {
  return scaledBytes(bytes, 1024, 1);
}

function scaledBytes(bytes: number, base: number, precision: number): string {
  if (!bytes) return "0 B";
  const units = ["B", "KB", "MB", "GB", "TB"];
  let idx = 0;
  let val = bytes;
  while (val >= base && idx < units.length - 1) {
    val /= base;
    idx++;
  }
  return `${val.toFixed(idx === 0 ? 0 : precision)} ${units[idx]}`;
}

// Job snapshots retain their own destination even after settings change.
export function displayDestination(value: string) {
  const parts = /^s3\+(https?:\/\/[^/]+)\/(?:path|virtual)\/(.+)$/.exec(value);
  if (!parts) return value;
  try {
    return parts[1] + " · " + decodeURIComponent(parts[2]) + "/";
  } catch {
    return value;
  }
}

// Translate stable Core validation errors. Keep unfamiliar diagnostics intact.
export function archiveMessage(error: unknown) {
  const text = error instanceof Error ? error.message : String(error);
  const failed = /^(?:s3-oss: )?S3 archive item (\d+): S3 (?:upload|object check|readback) failed \(HTTP (\d+)\)$/.exec(text);
  if (failed) {
    if (failed[2] === "403" || failed[2] === "401") {
      return tr("云端拒绝访问，请检查密钥和存储桶权限（HTTP {0}）。", failed[2]);
    }
    return tr("云端第 {0} 项归档失败（HTTP {1}），可重新预览补传。", failed[1], failed[2]);
  }
  if (/^(?:s3-oss: )?S3 archive item \d+: S3 (?:verification|upload) request failed$/.test(text)) {
    return tr("无法连接云端，请检查服务地址和网络。");
  }
  switch (text) {
    case "automatic archive settings changed; preview again":
    case "automatic archive preview expired or settings changed; preview again":
      return tr("自动归档预览已过期或范围有变，请重新预览并确认。");
    case "automatic archive is already enabled": return tr("自动归档已开启");
    case "could not save automatic archive authorization": return tr("未能保存自动归档授权，请重试。");
    case "insufficient space for automatic archive": return tr("归档盘可用空间不足，释放空间后自动继续。");
    case "automatic archive failed; retrying": return tr("部分文件写入未完成，将自动重试。");
    case "local: local archive volume is offline": return tr("请检查目录或磁盘连接");
    case "invalid S3 endpoint: use the service origin without credentials or path":
      return tr("请填写服务地址，不含密钥、路径或参数。");
    case "S3 requires HTTPS except for path-style loopback testing":
      return tr("请使用 HTTPS 服务地址。本机测试可使用路径式寻址。");
    case "an S3 IP endpoint requires path-style addressing":
      return tr("使用 IP 地址时请开启路径式寻址。");
    case "invalid S3 bucket name": return tr("请检查存储桶名称。");
    case "invalid S3 region": return tr("请检查云端区域名称。");
    case "invalid S3 prefix: use a relative folder path": return tr("目录前缀需使用相对路径。");
    case "S3 credentials are required": return tr("请先填写本次会话的云端密钥");
    case "local archive volume is offline": return tr("请检查目录或磁盘连接");
    case "choose an absolute local archive directory": return tr("请选择本地目录或填写完整路径。");
    case "repair scope changed; preview again":
    case "invalid repair scope":
    case "archive preview expired or settings changed; preview again":
    case "archive preview already used; preview again":
    case "save the current archive settings before previewing":
      return tr("预览已失效，请重新预览并确认。");
    case "cloud destination changed; reload archive settings":
      return tr("云端设置已更改，请刷新后重试。");
    case "an archive job is already running": return tr("已有归档任务在运行。");
    default: return text;
  }
}

// Core reports items processed, including skips. Only a completed job may
// show 100%, even if the last item is still being verified or has failed.
export function archivePercent(processed: number, total: number, status: string): number | null {
  if (status === "completed") return 100;
  if (total <= 0) return null;
  return Math.min(99, Math.max(0, Math.floor(100 * processed / total)));
}

export function archiveElapsed(start: string, end: number) {
  const seconds = Math.floor(Math.max(0, end - Date.parse(start)) / 1000);
  const pad = (value: number) => String(value).padStart(2, "0");
  const hours = Math.floor(seconds / 3600);
  return [ ...(hours ? [hours] : []), pad(Math.floor(seconds / 60) % 60), pad(seconds % 60)].join(":");
}

// Persist only the public source connection in Core. Never spread arbitrary
// imported source metadata into archive or scan requests.
export function archiveSources(sources: {kind: string; location: string; config_json?: string}[], saved?: ArchiveCloud) {
  const result = new Map<string, ArchiveCloud>();
  if (saved && cloudKey(saved)) result.set(cloudKey(saved), normalizedCloud(saved));
  for (const source of sources) {
    if (source.kind !== "s3-oss" || !source.config_json) continue;
    try {
      const c = JSON.parse(source.config_json).s3_cloud;
      if (!c || typeof c.path_style !== "boolean") continue;
      const cloud = normalizedCloud({endpoint:c.endpoint, region:c.region, bucket:c.bucket, prefix:c.prefix, path_style:c.path_style});
      const key = cloudKey(cloud);
      if (!key || result.has(key) || source.location.replace(/\/+$/, "") !== sourceLocation(cloud)) continue;
      result.set(key, cloud);
    } catch { /* Legacy inputs without a complete endpoint need setup. */ }
  }
  return [...result.values()];
}

export function sourceLocation(cloud: ArchiveCloud) {
  return ("s3://" + cloud.bucket + "/" + cloud.prefix).replace(/\/+$/, "");
}
