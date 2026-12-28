import type { Asset } from "./api";
import { tr } from "./i18n.ts";
import { distinctOrigins } from "./provenance.ts";

export const dimensionNames = {
  year: "年份", month: "月份", day: "日期", place: "地点", camera: "相机",
  lens: "镜头", media_type: "类型", orientation: "画幅", date_source: "时间来源",
} as const;

export type Dimension = keyof typeof dimensionNames;
export type Facets = Partial<Record<Dimension, string>>;
export type View = { dimension: Dimension | "photos"; facets: Facets };

export interface PhotoMetadata {
  local_time?: string;
  offset?: string;
  time_basis?: "place" | "system";
  camera?: string;
  lens?: string;
  iso?: number;
  aperture?: number;
  exposure?: string;
  focal_length?: number;
  latitude?: number;
  longitude?: number;
  altitude?: number;
  location_source?: string;
  place?: string;
  favorite?: boolean;
  handled_by?: string;
  handled_action?: string;
  handled_at?: string;
}

export interface PhotoGroup {
  key: string;
  count: number;
  cover_id: string;
  cover_replica_id?: string;
  cover_uri?: string;
  cover_name?: string;
  cover_media_type?: string;
}

export interface GroupResponse {
  dimension: Dimension;
  groups: PhotoGroup[];
  total: number;
  pending: number;
  apple_pending: number;
}

export interface ExploreCacheEntry {
  summary: GroupResponse;
  assets: Asset[];
  offset: number;
  refreshTick: number;
  revision: number;
}

export const EXPLORE_CACHE_MAX_ENTRIES = 48;

export class ExploreCache {
  private readonly maxEntries: number;
  private readonly entries = new Map<string, ExploreCacheEntry>();

  constructor(maxEntries = EXPLORE_CACHE_MAX_ENTRIES) {
    this.maxEntries = Math.max(1, maxEntries);
  }

  get size(): number {
    return this.entries.size;
  }

  get(key: string): ExploreCacheEntry | undefined {
    const entry = this.entries.get(key);
    if (!entry) return undefined;
    // Promote to most-recently-used position.
    this.entries.delete(key);
    this.entries.set(key, entry);
    return entry;
  }

  peek(key: string): ExploreCacheEntry | undefined {
    return this.entries.get(key);
  }

  set(key: string, entry: ExploreCacheEntry): void {
    if (this.entries.has(key)) {
      this.entries.delete(key);
    }
    this.entries.set(key, entry);
    while (this.entries.size > this.maxEntries) {
      const oldestKey = this.entries.keys().next().value;
      if (oldestKey === undefined) break;
      this.entries.delete(oldestKey);
    }
  }

  updateAssets(
    key: string,
    updater: Asset[] | ((prev: Asset[]) => Asset[])
  ): ExploreCacheEntry | undefined {
    const entry = this.entries.get(key);
    if (!entry) return undefined;
    const nextAssets = typeof updater === "function" ? updater(entry.assets) : updater;
    const nextEntry: ExploreCacheEntry = {
      ...entry,
      assets: nextAssets,
      offset: nextAssets.length,
    };
    this.set(key, nextEntry);
    return nextEntry;
  }

  delete(key: string): boolean {
    return this.entries.delete(key);
  }

  clear(): void {
    this.entries.clear();
  }
}

export function shouldSkipExploreFetch(
  entry: ExploreCacheEntry | undefined,
  refreshTick: number,
  revision: number,
  running: boolean
): boolean {
  if (!entry || running) return false;
  return entry.refreshTick === refreshTick && entry.revision === revision;
}

const sourceNames: Record<string, string> = {
  exif: "EXIF", quicktime: "QuickTime", photokit: "Apple 照片", takeout: "Google 相册",
  filename: "文件名推断", mtime: "文件修改时间", unknown: "来源未知",
};
const orientationNames: Record<string, string> = {
  landscape: "横向", portrait: "纵向", square: "正方形",
};
const mediaNames: Record<string, string> = {
  photo: "照片", video: "视频", raw: "RAW", panorama360: "全景",
};
const DIRECT_VIDEO_EXTENSIONS = [
  ".mp4", ".mov", ".m4v", ".webm", ".mkv", ".avi", ".3gp", ".mts", ".m2ts", ".insv",
];

export function isDirectVideoGroup(view: View, group: PhotoGroup): boolean {
  if (view.dimension === "photos" || group.count !== 1 || !group.cover_id) return false;
  const isVideo =
    group.cover_media_type === "video" ||
    DIRECT_VIDEO_EXTENSIONS.some((ext) =>
      (group.cover_name || group.cover_uri || "").toLowerCase().endsWith(ext)
    );
  if (!isVideo) return false;
  return drillInto(view, group.key).dimension === "photos";
}

export function directVideoPlaceholder(group: PhotoGroup): Asset {
  return {
    id: group.cover_id,
    media_type: group.cover_media_type || "video",
    date_source: "unknown",
    date_reliable: false,
    category: "family",
    canonical_replica_id: group.cover_replica_id,
    primary_sha256: "",
    original_name: group.cover_name,
    canonical_uri: group.cover_uri,
  };
}

export function groupLabel(dimension: Dimension, key: string) {
  if (key === "unknown") return tr("未知{0}", tr(dimensionNames[dimension]));
  if (dimension === "year") return tr("{0} 年", key);
  if (dimension === "month" || dimension === "day") {
    const [year, month, day] = key.split("-");
    return day ? tr("{0} 年 {1} 月 {2} 日", year, Number(month), Number(day)) : tr("{0} 年 {1} 月", year, Number(month));
  }
  if (dimension === "date_source") return tr(sourceNames[key] ?? key);
  if (dimension === "media_type") return tr(mediaNames[key] ?? key);
  if (dimension === "orientation") return tr(orientationNames[key] ?? key);
  return key;
}

export function selectedFacets(facets: Facets): Dimension[] {
  return (Object.keys(facets) as Dimension[]).filter(
    (d): d is Dimension => d in dimensionNames && Boolean(facets[d])
  );
}

// Regrouping replaces the selected dimension and its finer time units.
// E.g. "月份" inside a day opens the months for that year, retaining place.
export function regroup(facets: Facets, dimension: Dimension): View {
  const next = { ...facets };
  delete next[dimension];
  if (dimension === "year") delete next.month;
  if (dimension === "year" || dimension === "month") delete next.day;
  return { dimension, facets: next };
}

export function drillInto(view: View, key: string): View {
  const { dimension, facets } = view;
  if (dimension === "photos") return view;
  const next = key !== "unknown" && dimension === "year" ? "month" :
    key !== "unknown" && dimension === "month" ? "day" : "photos";
  const nextFacets = { ...facets };
  delete nextFacets[dimension];
  nextFacets[dimension] = key;
  return { dimension: next, facets: nextFacets };
}

export function removeFacet(view: View, dimension: Dimension): View {
  return { dimension: view.dimension, facets: regroup(view.facets, dimension).facets };
}

export function canStepBack(view: View): boolean {
  return selectedFacets(view.facets).length > 0 || view.dimension === "photos";
}

export function stepBack(view: View, fallback: Dimension = "year"): View {
  const selected = selectedFacets(view.facets);
  if (selected.length > 0) {
    return regroup(view.facets, selected[selected.length - 1]);
  }
  if (view.dimension === "photos") {
    return { dimension: fallback, facets: {} };
  }
  return view;
}

export function exploreParams(view: View, query: string, hideArchived: boolean) {
  const params = new URLSearchParams(view.facets);
  if (query.trim()) params.set("q", query.trim());
  if (hideArchived) params.set("exclude_archived", "1");
  return params.toString();
}

// Do not run local_time through JS Date. It represents the original wall
// clock and can differ by a calendar day from the UTC timestamp.
export function photoDate(asset: Asset) {
  return (asset.metadata?.local_time || asset.capture_time)?.slice(0, 10) || tr("未知日期");
}

export function photoTime(asset: Asset) {
  const m = asset.metadata;
  const stamp = m?.local_time || asset.capture_time;
  if (!stamp) return tr("未知时间");
  const value = stamp.replace("T", " ").slice(0, 19);
  if (asset.date_source === "filename" && value.endsWith(" 00:00:00")) return value.slice(0, 10);
  if (!m?.local_time) return value + (stamp.endsWith("Z") ? " UTC" : "");
  const offset = m.offset ? " UTC" + m.offset : "";
  const basis = m.time_basis === "place" ? " · " + tr("按地点估算时区") : m.time_basis === "system" ? " · " + tr("本机时区") : "";
  return value + offset + basis;
}

export function metadataRows(asset: Asset) {
  const m = asset.metadata;
  const rows: [string, string][] = [];
  if (m?.local_time || asset.capture_time) {
    rows.push([tr("时间"), photoTime(asset) + " · " + groupLabel("date_source", asset.date_source || "unknown")]);
  }
  if (m?.place) rows.push([tr("地点"), tr("{0} 附近", m.place)]);
  if (m?.latitude != null && m.longitude != null) {
    const source = m.location_source ? tr(sourceNames[m.location_source] ?? m.location_source) : "";
    rows.push(["GPS", m.latitude.toFixed(5) + ", " + m.longitude.toFixed(5) +
      (m.altitude != null ? " · " + tr("海拔 {0} m", Math.round(m.altitude)) : "") +
      (source ? " · " + source : "")]);
  }
  if (m?.camera) rows.push([tr("相机"), m.camera]);
  if (m?.lens) rows.push([tr("镜头"), m.lens]);
  const settings = [
    m?.focal_length && m.focal_length + " mm", m?.aperture && "ƒ/" + m.aperture,
    m?.exposure && m.exposure + " s", m?.iso && "ISO " + m.iso,
  ].filter(Boolean);
  if (settings.length) rows.push([tr("参数"), settings.join(" · ")]);
  if (m?.favorite) rows.push([tr("收藏"), tr("已在 Apple 照片中收藏")]);
  if (m?.handled_by) {
    rows.push([
      tr("处理设备"),
      m.handled_action ? `${m.handled_action} · ${m.handled_by}` : m.handled_by,
    ]);
  }
  const origins = distinctOrigins(asset);
  const originNames = origins
    .map((o) => (o.source_name || o.device_name || "").trim())
    .filter(Boolean);
  if (originNames.length > 0) {
    rows.push([tr("来源设备"), originNames.join(" · ")]);
  }
  const originDirs = origins
    .map((o) => ({
      name: (o.source_name || o.device_name || "").trim(),
      dir: (o.origin_dir || "").trim(),
    }))
    .filter((entry) => Boolean(entry.dir));
  if (originDirs.length === 1) {
    rows.push([tr("原始目录"), originDirs[0].dir]);
  } else if (originDirs.length > 1) {
    rows.push([
      tr("原始目录"),
      originDirs.map((d) => (d.name ? `${d.name}: ${d.dir}` : d.dir)).join(" · "),
    ]);
  }
  return rows;
}
