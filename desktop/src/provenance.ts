import type { Asset, AssetOrigin } from "./api";

export type SourceIconKind = "mobile" | "apple" | "cloud" | "folder";

type OriginInput = Pick<AssetOrigin, "source_name" | "device_name" | "device_model"> | string | null | undefined;
type AssetProvenanceFields = Pick<Asset, "source_id" | "source_name" | "source_kind" | "origin_dir" | "origins">;

const MOBILE_PREFIX_RE = /^手机直传\s*·\s*/;
const TRAILING_PAREN_RE = /(?:\s*\([^()]+\)|\s*（[^（）]+）)$/;
const COMPACT_SOURCE_MAX = 18;
const COMPACT_DIR_MAX = 28;

export function compactSourceLabel(originOrName: OriginInput): string {
  if (!originOrName) return "";
  if (typeof originOrName !== "string") {
    const device = originOrName.device_name?.trim();
    if (device) return device;
    originOrName = originOrName.source_name;
  }
  if (!originOrName) return "";
  let label = originOrName.trim().replace(MOBILE_PREFIX_RE, "").trim();
  if (label.length > COMPACT_SOURCE_MAX) {
    const stripped = label.replace(TRAILING_PAREN_RE, "").trim();
    if (stripped) label = stripped;
  }
  return label;
}

export function compactOriginDir(dir: string | null | undefined): string {
  if (!dir) return "";
  const normalized = dir.trim().replace(/\\/g, "/").replace(/\/+/g, "/").replace(/^\/+|\/+$/g, "");
  if (!normalized) return "";
  const segments = normalized.split("/").filter(Boolean);
  if (segments.length === 0) return "";
  if (segments.length > 2) {
    const tailTwo = `…/${segments.slice(-2).join("/")}`;
    if (tailTwo.length <= COMPACT_DIR_MAX) return tailTwo;
    return `…/${segments[segments.length - 1]}`;
  }
  if (normalized.length > COMPACT_DIR_MAX && segments.length === 2) {
    return `…/${segments[1]}`;
  }
  return normalized;
}

export function primaryOrigin(asset: AssetProvenanceFields | null | undefined): AssetOrigin | null {
  if (!asset) return null;
  if (Array.isArray(asset.origins) && asset.origins.length > 0) {
    const first =
      asset.origins.find((o) => Boolean(o.source_name || o.device_name || o.source_id || o.origin_dir)) ??
      asset.origins[0];
    if (first) {
      const sameSource = !first.source_id || !asset.source_id || first.source_id === asset.source_id;
      return {
        ...first,
        source_id: first.source_id || asset.source_id || "",
        source_name: first.source_name || asset.source_name || first.device_name || "",
        source_kind: first.source_kind || asset.source_kind || "",
        origin_dir: first.origin_dir || (sameSource ? asset.origin_dir : undefined),
      };
    }
  }
  if (asset.source_id || asset.source_name || asset.origin_dir) {
    return {
      source_id: asset.source_id || "",
      source_name: asset.source_name || "",
      source_kind: asset.source_kind || "",
      origin_dir: asset.origin_dir,
    };
  }
  return null;
}

export function distinctOrigins(asset: AssetProvenanceFields | null | undefined): AssetOrigin[] {
  if (!asset) return [];
  if (!Array.isArray(asset.origins) || asset.origins.length === 0) {
    const primary = primaryOrigin(asset);
    return primary ? [primary] : [];
  }
  const out: AssetOrigin[] = [];
  const indexByKey = new Map<string, number>();
  for (const raw of asset.origins) {
    if (!raw) continue;
    const sourceId = raw.source_id || "";
    const sourceName = raw.source_name || raw.device_name || "";
    const key = sourceId || sourceName || raw.origin_dir || "";
    if (!key) continue;
    const existingIdx = indexByKey.get(key);
    if (existingIdx !== undefined) {
      const prev = out[existingIdx];
      if (!prev.origin_dir && raw.origin_dir) {
        out[existingIdx] = { ...prev, origin_dir: raw.origin_dir };
      }
      continue;
    }
    const samePrimary = out.length === 0 && (!sourceId || !asset.source_id || sourceId === asset.source_id);
    indexByKey.set(key, out.length);
    out.push({
      ...raw,
      source_id: sourceId || (samePrimary ? asset.source_id || "" : ""),
      source_name: sourceName || (samePrimary ? asset.source_name || "" : ""),
      source_kind: raw.source_kind || (samePrimary ? asset.source_kind || "" : ""),
      origin_dir: raw.origin_dir || (samePrimary ? asset.origin_dir : undefined),
    });
  }
  if (out.length === 0) {
    const primary = primaryOrigin(asset);
    return primary ? [primary] : [];
  }
  return out;
}

export function extraOriginCount(asset: AssetProvenanceFields | null | undefined): number {
  const origins = distinctOrigins(asset);
  return Math.max(0, origins.length - 1);
}

export function sourceIconKind(kind?: string, isMobile?: boolean, sourceName?: string): SourceIconKind {
  const k = (kind || "").trim().toLowerCase();
  const n = (sourceName || "").trim().toLowerCase();
  if (isMobile || k.includes("mobile") || n.startsWith("手机直传")) {
    return "mobile";
  }
  if (k === "apple-photos" || k === "apple_photos" || k === "photokit") {
    return "apple";
  }
  if (
    k === "s3-oss" ||
    k === "s3" ||
    k === "oss" ||
    k === "google-photos" ||
    k === "yike-import" ||
    k.includes("cloud") ||
    k.includes("takeout")
  ) {
    return "cloud";
  }
  return "folder";
}

export function assetMatchesSource(
  asset: Pick<Asset, "source_id" | "origins"> | null | undefined,
  sourceId: string
): boolean {
  if (!sourceId) return true;
  if (!asset) return false;
  if (asset.source_id === sourceId) return true;
  return Boolean(asset.origins?.some((o) => o.source_id === sourceId));
}

export function formatOriginTooltip(asset: AssetProvenanceFields | null | undefined): string {
  const origins = distinctOrigins(asset);
  if (origins.length === 0) return "";
  return origins
    .map((o) => {
      const name = o.source_name || o.device_name || o.source_id;
      const dir = (o.origin_dir || "").trim();
      if (name && dir) return `${name} · ${dir}`;
      return name || dir;
    })
    .filter(Boolean)
    .join("\n");
}

// A location is a file, not a device. Prefer showing a second source when
// multiple paths in the primary folder would otherwise hide the cloud copy.
export function copySourceGroups(locations: NonNullable<Asset["copy_locations"]>) {
  const bySource = new Map<string, { location: typeof locations[number]; count: number }>();
  for (const location of locations) {
    const key = JSON.stringify([location.source_kind, location.source_name, !!location.archive, !!location.is_mobile]);
    const group = bySource.get(key);
    if (group) group.count++;
    else bySource.set(key, { location, count: 1 });
  }
  return Array.from(bySource.values());
}
