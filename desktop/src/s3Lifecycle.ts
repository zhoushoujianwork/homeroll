import type {
  ArchiveCloud,
  CloudTierRule,
  LifecycleStorageClass,
  S3LifecycleInspectResult,
  S3LifecyclePreviewResult,
  S3PreviewCoverage,
} from "./api";
import { tr } from "./i18n.ts";

export const LIFECYCLE_STORAGE_CLASSES: LifecycleStorageClass[] = [
  "IA",
  "Archive",
  "ColdArchive",
  "DeepColdArchive",
];

export const LIFECYCLE_CLASS_RANK: Record<LifecycleStorageClass, number> = {
  IA: 1,
  Archive: 2,
  ColdArchive: 3,
  DeepColdArchive: 4,
};

export const LIFECYCLE_MIN_DAYS: Record<LifecycleStorageClass, number> = {
  IA: 30,
  Archive: 60,
  ColdArchive: 180,
  DeepColdArchive: 180,
};

export const LIFECYCLE_DAY_PRESETS = [30, 180, 365, 730, 1095, 1825] as const;

// Aliyun OSS China mainland LRS pay-as-you-go reference unit prices (CNY / GB / month)
export const OSS_REF_CNY_PER_GB_MONTH: Record<"Standard" | LifecycleStorageClass, number> = {
  Standard: 0.12,
  IA: 0.08,
  Archive: 0.015,
  ColdArchive: 0.008,
  DeepColdArchive: 0.0075,
};

export const COST_ESTIMATE_GB_PRESETS = [100, 300, 500, 1000, 2000] as const;

export interface LifecyclePreset {
  id: string;
  title: () => string;
  summary: () => string;
  recommended?: boolean;
  label: () => string;
  rules: CloudTierRule[];
}

export const LIFECYCLE_PRESETS: LifecyclePreset[] = [
  {
    id: "family_disaster_cold",
    title: () => tr("极简家庭冷备"),
    summary: () => tr("30 天转归档，1 年转深度冷归档 · 本地看原片，云端极低价防灾"),
    recommended: true,
    label: () => tr("极简冷备：30 天后转归档，1 年后转深度冷归档"),
    rules: [
      { after_days: 30, storage_class: "Archive" },
      { after_days: 365, storage_class: "DeepColdArchive" },
    ],
  },
  {
    id: "classic_cold",
    title: () => tr("经典平衡方案"),
    summary: () => tr("1 年转归档，3 年转深度冷归档 · 近 1 年秒开，老照片省 94%"),
    label: () => tr("经典冷备：1 年后转归档，3 年后转深度冷归档"),
    rules: [
      { after_days: 365, storage_class: "Archive" },
      { after_days: 1095, storage_class: "DeepColdArchive" },
    ],
  },
  {
    id: "ultra_low_cost",
    title: () => tr("中期免解冻省费"),
    summary: () => tr("180 天转低频，1 年转冷归档 · 1 年内免解冻直读，长期省 93%"),
    label: () => tr("极省费用：180 天后转低频，1 年后转冷归档"),
    rules: [
      { after_days: 180, storage_class: "IA" },
      { after_days: 365, storage_class: "ColdArchive" },
    ],
  },
  {
    id: "conservative",
    title: () => tr("保守长期直读"),
    summary: () => tr("2 年转低频，5 年转归档 · 5 年内高频回看无需漫长解冻"),
    label: () => tr("保守方案：2 年后转低频，5 年后转归档"),
    rules: [
      { after_days: 730, storage_class: "IA" },
      { after_days: 1825, storage_class: "Archive" },
    ],
  },
];

export function rulesMatchPreset(rules: CloudTierRule[], preset: LifecyclePreset): boolean {
  if (rules.length !== preset.rules.length) return false;
  return rules.every(
    (r, i) => r.after_days === preset.rules[i].after_days && r.storage_class === preset.rules[i].storage_class
  );
}

export interface LifecycleCostEstimate {
  sizeGB: number;
  standardMonthlyCNY: number;
  standardYearlyCNY: number;
  targetClass: "Standard" | LifecycleStorageClass;
  targetUnitCNYPerGB: number;
  steadyMonthlyCNY: number;
  steadyYearlyCNY: number;
  yearlySavingsCNY: number;
  savingsPercent: number;
  thumbMonthlyCNY: number;
}

export function estimateLifecycleCost(
  sizeGB: number,
  rules: CloudTierRule[],
  defaultClass?: ArchiveCloud["default_storage_class"],
  uploadStandardThumb = true
): LifecycleCostEstimate {
  const safeGB = Number.isFinite(sizeGB) && sizeGB > 0 ? sizeGB : 0;
  const standardMonthlyCNY = safeGB * OSS_REF_CNY_PER_GB_MONTH.Standard;

  let targetClass: "Standard" | LifecycleStorageClass = "Standard";
  if (rules.length > 0) {
    let coldest: LifecycleStorageClass = rules[0].storage_class;
    for (const r of rules) {
      if ((LIFECYCLE_CLASS_RANK[r.storage_class] ?? 0) > (LIFECYCLE_CLASS_RANK[coldest] ?? 0)) {
        coldest = r.storage_class;
      }
    }
    targetClass = coldest;
  } else if (
    defaultClass === "IA" ||
    defaultClass === "Archive" ||
    defaultClass === "ColdArchive" ||
    defaultClass === "DeepColdArchive"
  ) {
    targetClass = defaultClass;
  }

  const targetUnitCNYPerGB = OSS_REF_CNY_PER_GB_MONTH[targetClass];
  const steadyMonthlyCNY = safeGB * targetUnitCNYPerGB;
  const standardYearlyCNY = standardMonthlyCNY * 12;
  const steadyYearlyCNY = steadyMonthlyCNY * 12;
  const yearlySavingsCNY = Math.max(0, standardYearlyCNY - steadyYearlyCNY);
  const savingsPercent =
    standardMonthlyCNY > 0
      ? Math.max(0, Math.min(99, Math.round((1 - steadyMonthlyCNY / standardMonthlyCNY) * 100)))
      : 0;

  // Estimate ~35 KB thumbnail per 5 MB average photo (~0.7% of photo library) stored in Standard tier.
  const thumbGB = uploadStandardThumb ? safeGB * 0.007 : 0;
  const thumbMonthlyCNY = thumbGB * OSS_REF_CNY_PER_GB_MONTH.Standard;

  return {
    sizeGB: safeGB,
    standardMonthlyCNY,
    standardYearlyCNY,
    targetClass,
    targetUnitCNYPerGB,
    steadyMonthlyCNY,
    steadyYearlyCNY,
    yearlySavingsCNY,
    savingsPercent,
    thumbMonthlyCNY,
  };
}

export function formatCNY(amount: number): string {
  if (!Number.isFinite(amount) || amount <= 0) return "¥0.00";
  if (amount < 0.1) return `¥${amount.toFixed(2)}`;
  if (amount < 100) return `¥${amount.toFixed(1)}`;
  return `¥${Math.round(amount)}`;
}

export function defaultStorageClassLabel(value?: ArchiveCloud["default_storage_class"]): string {
  switch (value) {
    case "auto_by_age":
      return tr("按拍摄年份自动分层 (auto_by_age)");
    case "IA":
      return tr("低频访问 (IA)");
    case "Archive":
      return tr("归档存储 (Archive)");
    case "ColdArchive":
      return tr("冷归档 (ColdArchive)");
    case "DeepColdArchive":
      return tr("深度冷归档 (DeepColdArchive)");
    case "Standard":
    case "":
    default:
      return tr("标准存储 (Standard)");
  }
}

export function defaultStorageClassShortLabel(value?: ArchiveCloud["default_storage_class"]): string {
  switch (value) {
    case "auto_by_age":
      return tr("按年份分层");
    case "IA":
      return tr("低频 IA");
    case "Archive":
      return tr("归档 Archive");
    case "ColdArchive":
      return tr("冷归档 ColdArchive");
    case "DeepColdArchive":
      return tr("深度冷归档 DeepColdArchive");
    case "Standard":
    case "":
    default:
      return tr("标准 Standard");
  }
}

export function lifecycleStorageClassOptionLabel(cls: LifecycleStorageClass): string {
  switch (cls) {
    case "IA":
      return tr("低频访问 IA（最低 30 天）");
    case "Archive":
      return tr("归档存储 Archive（最低 60 天）");
    case "ColdArchive":
      return tr("冷归档 ColdArchive（最低 180 天）");
    case "DeepColdArchive":
      return tr("深度冷归档 DeepColdArchive（最低 180 天）");
  }
}

export function lifecycleDayPresetLabel(days: number): string {
  switch (days) {
    case 30:
      return tr("30 天");
    case 180:
      return tr("0.5 年（180 天）");
    case 365:
      return tr("1 年（365 天）");
    case 730:
      return tr("2 年（730 天）");
    case 1095:
      return tr("3 年（1095 天）");
    case 1825:
      return tr("5 年（1825 天）");
    default:
      return tr("{0} 天", days);
  }
}

export function isPresetDays(days: number): boolean {
  return (LIFECYCLE_DAY_PRESETS as readonly number[]).includes(days);
}

export interface LifecycleValidationResult {
  valid: boolean;
  errors: string[];
  warnings: string[];
}

export function validateLifecycleRules(
  rules: CloudTierRule[],
  opts: { requireAtLeastOne?: boolean } = {}
): LifecycleValidationResult {
  const errors: string[] = [];
  const warnings: string[] = [];

  if (rules.length === 0) {
    if (opts.requireAtLeastOne) {
      errors.push(tr("请至少添加一条生命周期沉降阶段。"));
    }
    return { valid: errors.length === 0, errors, warnings };
  }

  const seenClasses = new Set<LifecycleStorageClass>();
  for (let i = 0; i < rules.length; i++) {
    const rule = rules[i];
    const stage = i + 1;
    const days = Number(rule.after_days);
    if (!Number.isInteger(days) || days < 1) {
      errors.push(tr("第 {0} 阶段天数必须为大于等于 1 的整数。", stage));
    }
    if (seenClasses.has(rule.storage_class)) {
      errors.push(tr("存储类型 {0} 重复出现，请保留唯一阶段。", rule.storage_class));
    }
    seenClasses.add(rule.storage_class);

    if (i > 0) {
      const prev = rules[i - 1];
      if (days <= Number(prev.after_days)) {
        errors.push(tr("第 {0} 阶段天数必须严格大于前一阶段。", stage));
      }
      if (LIFECYCLE_CLASS_RANK[rule.storage_class] <= LIFECYCLE_CLASS_RANK[prev.storage_class]) {
        errors.push(tr("第 {0} 阶段必须沉降到更冷的存储类型（低频 → 归档 → 冷归档 → 深度冷归档）。", stage));
      }
    }

    const minDays = LIFECYCLE_MIN_DAYS[rule.storage_class];
    if (Number.isInteger(days) && days > 0 && days < minDays) {
      warnings.push(
        tr("第 {0} 阶段目标 {1} 最低计量时长为 {2} 天，提前删除或再次转存可能产生不足期费用。", stage, rule.storage_class, minDays)
      );
    }
  }

  return { valid: errors.length === 0, errors, warnings };
}

export function nextSuggestedRule(existing: CloudTierRule[]): CloudTierRule | null {
  if (existing.length === 0) {
    return { after_days: 365, storage_class: "Archive" };
  }
  const last = existing[existing.length - 1];
  const lastRank = LIFECYCLE_CLASS_RANK[last.storage_class];
  const nextClass = LIFECYCLE_STORAGE_CLASSES.find((c) => LIFECYCLE_CLASS_RANK[c] > lastRank);
  if (!nextClass) return null;
  const nextDays = last.after_days < 365 ? 365 : last.after_days < 1095 ? 1095 : last.after_days + 365;
  return { after_days: nextDays, storage_class: nextClass };
}

export function archivePrefixForCloud(cloud: Pick<ArchiveCloud, "prefix">): string {
  const cleaned = cloud.prefix.trim().replace(/^\/+|\/+$/g, "");
  return cleaned ? `${cleaned}/homeroll-archive` : "homeroll-archive";
}

export function thumbsPrefixForCloud(cloud: Pick<ArchiveCloud, "prefix">): string {
  const cleaned = cloud.prefix.trim().replace(/^\/+|\/+$/g, "");
  return cleaned ? `${cleaned}/homeroll-thumbs` : "homeroll-thumbs";
}

export function extractLifecycleCoverage(
  source: S3LifecycleInspectResult | S3LifecyclePreviewResult | null
): (S3PreviewCoverage & { coveragePercent: number }) | null {
  if (!source) return null;
  const raw = source as unknown as Record<string, unknown>;
  const cov = source.coverage;
  const pickNum = (...vals: unknown[]): number => {
    for (const v of vals) {
      if (typeof v === "number" && Number.isFinite(v)) return v;
    }
    return 0;
  };
  const total = pickNum(cov?.total_cloud_assets, raw.total_cloud_assets);
  const withLocal = pickNum(
    cov?.with_local_preview,
    raw.preview_ready_count,
    raw.local_or_cached_preview_count,
    raw.with_local_preview
  );
  const missingStd = pickNum(
    cov?.missing_preview_standard,
    raw.missing_preview_standard_count,
    raw.missing_preview_standard,
    raw.missing_standard_preview_count
  );
  const missingCold = pickNum(
    cov?.missing_preview_cold,
    raw.missing_preview_cold_count,
    raw.missing_preview_cold,
    raw.missing_cold_preview_count
  );
  const coldCount = pickNum(cov?.cold_archive_count, raw.cold_archive_count, missingCold);
  if (total === 0 && withLocal === 0 && missingStd === 0 && missingCold === 0 && coldCount === 0) {
    return {
      total_cloud_assets: 0,
      with_local_preview: 0,
      missing_preview_standard: 0,
      missing_preview_cold: 0,
      cold_archive_count: 0,
      coveragePercent: 100,
    };
  }
  const coveragePercent =
    total > 0 ? Math.min(100, Math.max(0, Math.round((withLocal / total) * 100))) : 100;
  return {
    total_cloud_assets: total,
    with_local_preview: withLocal,
    missing_preview_standard: missingStd,
    missing_preview_cold: missingCold,
    cold_archive_count: coldCount,
    coveragePercent,
  };
}

export function s3LifecycleErrorMessage(error: unknown): string {
  const text = error instanceof Error ? error.message : String(error);
  const lower = text.toLowerCase();
  if (lower.includes("preview") && (lower.includes("expired") || lower.includes("not found"))) {
    return tr("生命周期预览已过期，请重新预览变更。");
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
