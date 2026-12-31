import type { LedgerSummary, ScanJob, Source, SourceHealth, SourceStats } from "./api";

const MOBILE_PREFIX_RE = /^手机直传\s*·\s*/;
const OSS_ARCHIVE_PREFIX_RE = /^阿里云\s*OSS\s*归档桶\s*·\s*/;
const TRAILING_PAREN_RE = /(?:\s*\([^()]+\)|\s*（[^（）]+）)$/;

function compactBoardLabel(name: string): string {
  const trimmed = name.trim();
  if (!trimmed) return "";
  if (OSS_ARCHIVE_PREFIX_RE.test(trimmed)) {
    return "阿里云 OSS";
  }
  let label = trimmed.replace(MOBILE_PREFIX_RE, "").trim();
  if (label.length > 16) {
    const stripped = label.replace(TRAILING_PAREN_RE, "").trim();
    if (stripped) label = stripped;
  }
  return label;
}

export type SourceStatsTranslator = (text: string, ...args: Array<string | number>) => string;

export type SourceSortKey = "default" | "total" | "contributed" | "duplicates";
export type SourceKindFilter = "all" | "local" | "apple-photos" | "cloud";
export type BuiltinConnectorId = "apple" | "local" | "s3" | "takeout" | "yike";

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
  duplicatePercent: number;
}

export interface SourceBoardRow {
  source: Source;
  stats: SourceStatsView;
  shortName: string;
  sharePercent: number;
  color: string;
  group: "local" | "apple-photos" | "cloud";
}

export interface CompositionSegment {
  id: string;
  label: string;
  contributed: number;
  percent: number;
  color: string;
  isOther?: boolean;
  sourceIds: string[];
}

export interface ConnectorAggregate {
  count: number;
  totalItems: number;
  contributedAssets: number;
  duplicateItems: number;
  totalBytes: number;
}

export interface SourcesBoardSummary {
  sourcesCount: number;
  totalItems: number;
  uniqueAssets: number;
  deduplicatedItems: number;
  dedupeRatePercent: number;
  contributionRatePercent: number;
  totalBytes: number;
  reclaimableBytes: number;
  kindCounts: {
    local: number;
    apple: number;
    cloud: number;
  };
  connectors: Record<BuiltinConnectorId, ConnectorAggregate>;
  segments: CompositionSegment[];
  rows: SourceBoardRow[];
}

const LOCAL_PALETTE = [
  "#0a84ff",
  "#5e5ce6",
  "#32ade6",
  "#64d2ff",
  "#30b0c7",
  "#007aff",
];

const KIND_COLOR: Record<string, string> = {
  "apple-photos": "#ff375f",
  "s3-oss": "#ff9f0a",
  "google-photos": "#30d158",
  "yike-import": "#bf5af2",
};

const OTHER_SEGMENT_COLOR = "#8e8e93";

function cleanNonNegInt(value: unknown): number {
  if (typeof value !== "number" || !Number.isFinite(value) || value <= 0) {
    return 0;
  }
  return Math.round(value);
}

function round1(value: number): number {
  if (!Number.isFinite(value) || value <= 0) return 0;
  return Math.round(value * 10) / 10;
}

export function formatPercent1(value: number): string {
  const clamped = Math.min(100, Math.max(0, round1(value)));
  if (clamped === 0) return "0%";
  if (clamped === 100) return "100%";
  return Number.isInteger(clamped) ? `${clamped}%` : `${clamped.toFixed(1)}%`;
}

export function sourceKindGroup(kind: string): "local" | "apple-photos" | "cloud" {
  if (kind === "apple-photos") return "apple-photos";
  if (kind === "local") return "local";
  return "cloud";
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
      duplicatePercent: 0,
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
  const duplicatePercent =
    totalItems <= 0 || duplicateItems <= 0
      ? 0
      : Math.min(100, Math.max(0, 100 - contributionPercent));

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
    duplicatePercent,
  };
}

function emptyConnectorAgg(): ConnectorAggregate {
  return { count: 0, totalItems: 0, contributedAssets: 0, duplicateItems: 0, totalBytes: 0 };
}

function connectorIdForKind(kind: string): BuiltinConnectorId {
  switch (kind) {
    case "apple-photos":
      return "apple";
    case "s3-oss":
      return "s3";
    case "google-photos":
      return "takeout";
    case "yike-import":
      return "yike";
    default:
      return "local";
  }
}

export function buildSourcesBoardSummary(
  summary: Pick<
    LedgerSummary,
    "sources" | "sources_count" | "assets_count" | "replicas_count" | "reclaimable_bytes"
  > | null | undefined,
  tr: SourceStatsTranslator,
  maxNamedSegments = 5
): SourcesBoardSummary {
  const sources = summary?.sources ?? [];
  const connectors: Record<BuiltinConnectorId, ConnectorAggregate> = {
    apple: emptyConnectorAgg(),
    local: emptyConnectorAgg(),
    s3: emptyConnectorAgg(),
    takeout: emptyConnectorAgg(),
    yike: emptyConnectorAgg(),
  };

  let sumItems = 0;
  let sumContributed = 0;
  let totalBytes = 0;
  const kindCounts = { local: 0, apple: 0, cloud: 0 };

  const preliminary = sources.map((source) => {
    const stats = summarizeSourceStats(source.stats);
    const group = sourceKindGroup(source.kind);
    if (group === "apple-photos") kindCounts.apple++;
    else if (group === "local") kindCounts.local++;
    else kindCounts.cloud++;

    const cid = connectorIdForKind(source.kind);
    connectors[cid].count++;
    connectors[cid].totalItems += stats.totalItems;
    connectors[cid].contributedAssets += stats.contributedAssets;
    connectors[cid].duplicateItems += stats.duplicateItems;
    connectors[cid].totalBytes += stats.totalBytes;

    sumItems += stats.totalItems;
    sumContributed += stats.contributedAssets;
    totalBytes += stats.totalBytes;

    return {
      source,
      stats,
      group,
      shortName: compactBoardLabel(source.name) || source.name,
    };
  });

  // Assign stable distinct colors: rank local sources by contribution descending
  // so the largest local contributors always get the primary distinct blues/indigos.
  const localColorById = new Map<string, string>();
  const localSorted = preliminary
    .filter((p) => p.group === "local")
    .sort((a, b) => b.stats.contributedAssets - a.stats.contributedAssets || b.stats.totalItems - a.stats.totalItems);
  localSorted.forEach((p, idx) => {
    localColorById.set(p.source.id, LOCAL_PALETTE[idx % LOCAL_PALETTE.length]);
  });

  const uniqueAssets = Math.max(0, cleanNonNegInt(summary?.assets_count ?? sumContributed));
  const totalItems = Math.max(
    uniqueAssets,
    cleanNonNegInt(summary?.replicas_count ?? sumItems),
    sumItems
  );
  const deduplicatedItems = Math.max(0, totalItems - uniqueAssets);
  const dedupeRatePercent =
    totalItems > 0 ? round1((deduplicatedItems / totalItems) * 100) : 0;
  const contributionRatePercent =
    totalItems > 0 ? round1((uniqueAssets / totalItems) * 100) : 0;

  const denom = sumContributed > 0 ? sumContributed : uniqueAssets;
  const rows: SourceBoardRow[] = preliminary.map((p) => {
    const color =
      p.group === "local"
        ? localColorById.get(p.source.id) ?? LOCAL_PALETTE[0]
        : KIND_COLOR[p.source.kind] ?? LOCAL_PALETTE[0];
    const sharePercent =
      denom > 0 && p.stats.contributedAssets > 0
        ? round1((p.stats.contributedAssets / denom) * 100)
        : 0;
    return {
      source: p.source,
      stats: p.stats,
      shortName: p.shortName,
      sharePercent,
      color,
      group: p.group,
    };
  });

  // Build stacked contribution segments sorted by contribution descending.
  const contributors = rows
    .filter((r) => r.stats.contributedAssets > 0)
    .sort((a, b) => b.stats.contributedAssets - a.stats.contributedAssets);

  const segments: CompositionSegment[] = [];
  if (denom > 0 && contributors.length > 0) {
    const topLimit = Math.max(1, maxNamedSegments);
    const top = contributors.slice(0, topLimit);
    const rest = contributors.slice(topLimit);
    for (const r of top) {
      segments.push({
        id: r.source.id,
        label: r.shortName,
        contributed: r.stats.contributedAssets,
        percent: round1((r.stats.contributedAssets / denom) * 100),
        color: r.color,
        sourceIds: [r.source.id],
      });
    }
    if (rest.length > 0) {
      const restSum = rest.reduce((acc, r) => acc + r.stats.contributedAssets, 0);
      segments.push({
        id: "__other__",
        label: tr("其他 {0} 个源", rest.length),
        contributed: restSum,
        percent: round1((restSum / denom) * 100),
        color: OTHER_SEGMENT_COLOR,
        isOther: true,
        sourceIds: rest.map((r) => r.source.id),
      });
    }
  }

  return {
    sourcesCount: summary?.sources_count ?? sources.length,
    totalItems,
    uniqueAssets,
    deduplicatedItems,
    dedupeRatePercent,
    contributionRatePercent,
    totalBytes,
    reclaimableBytes: cleanNonNegInt(summary?.reclaimable_bytes ?? 0),
    kindCounts,
    connectors,
    segments,
    rows,
  };
}

export function sortAndFilterBoardRows(
  rows: SourceBoardRow[],
  kindFilter: SourceKindFilter,
  sortKey: SourceSortKey
): SourceBoardRow[] {
  const filtered =
    kindFilter === "all" ? rows.slice() : rows.filter((r) => r.group === kindFilter);

  if (sortKey === "default") return filtered;

  return filtered.sort((a, b) => {
    if (sortKey === "total") {
      return (
        b.stats.totalItems - a.stats.totalItems ||
        b.stats.contributedAssets - a.stats.contributedAssets
      );
    }
    if (sortKey === "contributed") {
      return (
        b.stats.contributedAssets - a.stats.contributedAssets ||
        b.stats.totalItems - a.stats.totalItems
      );
    }
    return (
      b.stats.duplicateItems - a.stats.duplicateItems ||
      b.stats.totalItems - a.stats.totalItems
    );
  });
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

// Replica counts include backups and protected files. Only Core can nominate copies.
export function exactReviewState(summary: LedgerSummary | null, scanning: boolean) {
  if (scanning) return { kind: "scanning" } as const;
  if (!summary?.sources_count) return { kind: "connect" } as const;
  const result = summary.dedupe_breakdown;
  if (!result) return { kind: "unknown" } as const;
  if (!result.reclaimable_copies) return { kind: "clear", groups: result.total_multi_assets } as const;
  return {
    kind: "review", groups: result.reclaimable_groups,
    copies: result.reclaimable_copies, bytes: result.reclaimable_bytes,
  } as const;
}

// A bulk failure does not identify a specific disconnected drive. Only attach
// errors to a row when the job addressed its ID or exact kind and path.
export function sourceActivity(source: Source, health: SourceHealth | undefined, jobs: ScanJob[]) {
  const folder = ["local", "yike-import", "google-photos"].includes(source.kind)
    && !!source.location && !source.location.includes("://") && health?.state !== "managed";
  const inbox = source.name.trim().startsWith("手机直传")
    || /\/(?:HomeRoll|RollMori) Mobile Inbox\//.test(source.location.replaceAll("\\", "/"));
  const latest = jobs.filter(job => job.kind === "rescan"
    ? job.location === source.id || (folder && job.location === "all-local" && job.status !== "failed")
    : job.kind === source.kind && job.location === source.location)
    .sort((a, b) => Number(b.status === "running") - Number(a.status === "running")
      || Date.parse(b.updated_at) - Date.parse(a.updated_at))[0];
  const connection = health?.state ?? "unknown";
  const blocked = connection === "offline" || connection === "denied";
  const state = latest?.status === "running" ? "running" : blocked ? connection
    : latest?.status === "failed" ? "failed" : connection;
  return { folder, inbox, latest, blocked, state };
}
