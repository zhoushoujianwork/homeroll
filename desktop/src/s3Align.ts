import type { ArchiveCloud, ArchiveKeys, S3AlignReport, S3AlignSample } from "./api";
import { hasCloud, hasKeys } from "./archive.ts";
import { tr } from "./i18n.ts";

export interface StorageClassBadge {
  storageClass: string;
  count: number;
  label: string;
  tone: "ok" | "info" | "warn" | "subtle";
  isCold: boolean;
}

const COLD_STORAGE_CLASSES = new Set([
  "archive",
  "coldarchive",
  "deepcoldarchive",
  "glacier",
  "deep_archive",
  "glacier_ir",
]);

export function isColdStorageClass(storageClass: string): boolean {
  return COLD_STORAGE_CLASSES.has(storageClass.trim().toLowerCase());
}

export function storageClassMeta(storageClass: string): Omit<StorageClassBadge, "storageClass" | "count"> {
  const raw = storageClass.trim();
  const key = raw.toLowerCase();
  switch (key) {
    case "standard":
      return { label: tr("标准 Standard"), tone: "subtle", isCold: false };
    case "ia":
    case "standard_ia":
    case "onezone_ia":
      return { label: tr("低频 IA"), tone: "info", isCold: false };
    case "archive":
      return { label: tr("归档 Archive"), tone: "warn", isCold: true };
    case "coldarchive":
      return { label: tr("冷归档 ColdArchive"), tone: "warn", isCold: true };
    case "deepcoldarchive":
      return { label: tr("深度冷归档 DeepColdArchive"), tone: "warn", isCold: true };
    case "glacier":
    case "glacier_ir":
      return { label: tr("归档 Glacier"), tone: "warn", isCold: true };
    case "deep_archive":
      return { label: tr("深度归档 Deep Archive"), tone: "warn", isCold: true };
    default: {
      const cold = isColdStorageClass(raw);
      return { label: raw || tr("标准 Standard"), tone: cold ? "warn" : "subtle", isCold: cold };
    }
  }
}

export function sortedStorageClasses(counts: Record<string, number> | undefined): StorageClassBadge[] {
  if (!counts) return [];
  return Object.entries(counts)
    .filter(([, count]) => Number.isFinite(count) && count > 0)
    .sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]))
    .map(([storageClass, count]) => ({
      storageClass,
      count,
      ...storageClassMeta(storageClass),
    }));
}

export function exactMatchedCount(
  report: Pick<S3AlignReport, "matched_exact_md5" | "matched_homeroll_key">
): number {
  return (report.matched_exact_md5 || 0) + (report.matched_homeroll_key || 0);
}

export function canPreviewS3Align(cloud: ArchiveCloud, keys: ArchiveKeys, vaultReady = false): boolean {
  return hasCloud(cloud) && (hasKeys(keys) || vaultReady);
}

export function s3MatchMethodLabel(
  method: S3AlignSample["match_method"]
): { label: string; tone: "ok" | "info" | "warn" | "subtle" } {
  switch (method) {
    case "exact_md5":
      return { label: tr("精确 MD5/ETag"), tone: "ok" };
    case "homeroll_sha16":
      return { label: tr("RollMori 归档键"), tone: "ok" };
    case "multipart_name_size":
      return { label: tr("分片同名同大小"), tone: "info" };
    case "cloud_only":
    default:
      return { label: tr("仅在云端"), tone: "subtle" };
  }
}

export function s3AlignApplyCount(
  report: Pick<
    S3AlignReport,
    "matched_exact_md5" | "matched_homeroll_key" | "matched_multipart_name_size" | "cloud_only_count"
  >,
  options: { includeMultipart: boolean; indexCloudOnly: boolean }
): { archiveMatches: number; cloudOnly: number; totalWrites: number } {
  const archiveMatches =
    exactMatchedCount(report) + (options.includeMultipart ? report.matched_multipart_name_size || 0 : 0);
  const cloudOnly = options.indexCloudOnly ? report.cloud_only_count || 0 : 0;
  return {
    archiveMatches,
    cloudOnly,
    totalWrites: archiveMatches + cloudOnly,
  };
}

export function s3AlignErrorMessage(error: unknown): string {
  const text = error instanceof Error ? error.message : String(error);
  const lower = text.toLowerCase();
  if (lower.includes("preview") && (lower.includes("expired") || lower.includes("not found"))) {
    return tr("对齐预览已过期，请重新扫描存储桶。");
  }
  if (lower.includes("credentials are required")) {
    return tr("请先填写本次会话的云端密钥");
  }
  if (lower.includes("http 403") || lower.includes("http 401") || lower.includes("accessdenied")) {
    const code = /40[13]/.exec(text)?.[0] ?? "403";
    return tr("云端拒绝访问，请检查密钥和存储桶权限（HTTP {0}）。", code);
  }
  return text;
}
