import type { Source, SourceStats } from "./api";

export type SourceStatsTranslator = (text: string, ...args: Array<string | number>) => string;

export interface SourceStatsView {
  hasStats: boolean;
  totalItems: number;
  uniqueAssets: number;
  contributedAssets: number;
  duplicateItems: number;
  exclusiveAssets: number;
  crossSourceOverlap: number;
  intraSourceDuplicates: number;
  totalBytes: number;
  contributionPercent: number;
}

function cleanNonNegInt(value: unknown): number {
  if (typeof value !== "number" || !Number.isFinite(value) || value <= 0) {
    return 0;
  }
  return Math.round(value);
}

export function summarizeSourceStats(stats?: SourceStats | null): SourceStatsView {
  if (stats == null) {
    return {
      hasStats: false,
      totalItems: 0,
      uniqueAssets: 0,
      contributedAssets: 0,
      duplicateItems: 0,
      exclusiveAssets: 0,
      crossSourceOverlap: 0,
      intraSourceDuplicates: 0,
      totalBytes: 0,
      contributionPercent: 0,
    };
  }

  const totalItems = cleanNonNegInt(stats.total_items);
  const uniqueAssets = Math.min(totalItems, cleanNonNegInt(stats.unique_assets));
  const contributedAssets = Math.min(totalItems, cleanNonNegInt(stats.contributed_assets));
  const duplicateItems = cleanNonNegInt(stats.duplicate_items);
  const exclusiveAssets = Math.min(totalItems, cleanNonNegInt(stats.exclusive_assets));
  const totalBytes = cleanNonNegInt(stats.total_bytes);

  const crossSourceOverlap = Math.max(0, uniqueAssets - contributedAssets);
  const intraSourceDuplicates = Math.max(0, totalItems - uniqueAssets);
  const contributionPercent =
    totalItems <= 0
      ? 0
      : Math.min(100, Math.max(0, Math.round((contributedAssets / totalItems) * 100)));

  return {
    hasStats: true,
    totalItems,
    uniqueAssets,
    contributedAssets,
    duplicateItems,
    exclusiveAssets,
    crossSourceOverlap,
    intraSourceDuplicates,
    totalBytes,
    contributionPercent,
  };
}

export function formatSourceStatsTooltip(
  stats: SourceStatsView,
  tr: SourceStatsTranslator
): string {
  if (!stats.hasStats) return "";

  const clauses: string[] = [
    tr("所有数据 {0} 项", stats.totalItems.toLocaleString()),
  ];

  if (stats.intraSourceDuplicates > 0) {
    clauses.push(tr("源内去重后 {0} 张", stats.uniqueAssets.toLocaleString()));
  }

  if (stats.totalItems > 0) {
    clauses.push(
      tr(
        "新增贡献 {0} 张（{1}%）",
        stats.contributedAssets.toLocaleString(),
        stats.contributionPercent
      )
    );
  } else {
    clauses.push(tr("新增贡献 {0} 张", stats.contributedAssets.toLocaleString()));
  }

  if (stats.crossSourceOverlap > 0) {
    clauses.push(tr("跨源重复 {0} 张", stats.crossSourceOverlap.toLocaleString()));
  }

  if (stats.intraSourceDuplicates > 0) {
    clauses.push(tr("源内重复 {0} 项", stats.intraSourceDuplicates.toLocaleString()));
  }

  if (stats.exclusiveAssets > 0) {
    clauses.push(tr("仅此源独有 {0} 张", stats.exclusiveAssets.toLocaleString()));
  }

  return clauses.join(" · ");
}

export function formatSourceChipTooltip(
  source: Pick<Source, "name" | "location" | "stats">,
  tr: SourceStatsTranslator
): string {
  const lines: string[] = [];
  if (source.name) lines.push(source.name);
  if (source.location) lines.push(source.location);
  const view = summarizeSourceStats(source.stats);
  if (view.hasStats) {
    const summary = formatSourceStatsTooltip(view, tr);
    if (summary) lines.push(summary);
  }
  return lines.join("\n");
}
