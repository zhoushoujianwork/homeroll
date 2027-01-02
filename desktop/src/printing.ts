import type { Asset } from "./api";
import type { Locale } from "./appearance";

export interface PrintLocalizedText {
  zh: string;
  en: string;
}

export interface PrintMediaSpec {
  id: string;
  name: PrintLocalizedText;
  width_mm: number;
  height_mm: number;
  dpi: number;
  default?: boolean;
}

export interface PrintPluginCapabilities {
  creative_print: boolean;
  direct_print: boolean;
  status_readback: boolean;
  color_profiles: boolean;
  borderless: boolean;
}

export interface PrintPluginLimits {
  formats: string[];
  max_bytes: number;
  max_pixels: number;
}

export interface PrintPluginSpec {
  schema_version: string;
  id: string;
  name: string;
  vendor: string;
  models: string[];
  version: string;
  status: "ready" | "experimental" | "community" | string;
  transport: "ipp-bonjour" | "usb" | "spooler" | "bluetooth" | "other" | string;
  platforms: string[];
  requirements?: string[];
  summary: PrintLocalizedText;
  setup_hint: PrintLocalizedText;
  doc_url?: string;
  capabilities: PrintPluginCapabilities;
  limits: PrintPluginLimits;
  media: PrintMediaSpec[];
}

export interface PrintPluginCatalogResponse {
  schema_version: string;
  plugins: PrintPluginSpec[];
}

export interface PrintPluginDiscovery extends Partial<PrintPluginSpec> {
  id: string;
  name: string;
  device_count?: number;
  error?: string;
}

export interface PrintDevice {
  id: string;
  calibration_id?: string;
  plugin: string;
  name: string;
  media: string[];
  transport?: string;
  address_hint?: string;
}

export interface PrintDiscovery {
  schema_version?: string;
  plugins: PrintPluginDiscovery[];
  devices: PrintDevice[];
}

export interface PrintPluginEntry extends PrintPluginSpec {
  discovered: boolean;
  device_count: number;
  error?: string;
}

export interface PrintSelection {
  device_id: string;
  asset_id: string;
  media: string;
  design?: PrintDesign;
}

export interface PrintPreview {
  token: string;
  expires_in: number;
  image?: string;
}

const defaultCapabilities: PrintPluginCapabilities = {
  creative_print: true,
  direct_print: true,
  status_readback: true,
  color_profiles: true,
  borderless: true,
};

const defaultMediaSpecs: PrintMediaSpec[] = [
  { id: "jpn_hagaki_100x148mm", name: { zh: "明信片 (100 × 148 mm)", en: "Postcard (100 × 148 mm)" }, width_mm: 100, height_mm: 148, dpi: 300, default: true },
  { id: "om_dsc-photo_89x119mm", name: { zh: "L 尺寸 (89 × 119 mm)", en: "L Size (89 × 119 mm)" }, width_mm: 89, height_mm: 119, dpi: 300 },
  { id: "om_card_54x86mm", name: { zh: "卡片 (54 × 86 mm)", en: "Card (54 × 86 mm)" }, width_mm: 54, height_mm: 86, dpi: 300 },
];

export function pluginText(text: PrintLocalizedText | undefined, locale: Locale, fallback = ""): string {
  if (!text) return fallback;
  const primary = locale === "en" ? text.en : text.zh;
  const secondary = locale === "en" ? text.zh : text.en;
  return primary?.trim() || secondary?.trim() || fallback;
}

export function mergePluginCatalog(catalog: PrintPluginSpec[], discovery?: PrintDiscovery): PrintPluginEntry[] {
  const counts = new Map<string, number>();
  for (const device of discovery?.devices ?? []) {
    counts.set(device.plugin, (counts.get(device.plugin) ?? 0) + 1);
  }
  const discById = new Map<string, PrintPluginDiscovery>();
  for (const item of discovery?.plugins ?? []) {
    if (item?.id) discById.set(item.id, item);
  }
  const merged: PrintPluginEntry[] = [];
  const seen = new Set<string>();
  for (const spec of catalog ?? []) {
    if (!spec?.id || seen.has(spec.id)) continue;
    seen.add(spec.id);
    const disc = discById.get(spec.id);
    merged.push({
      ...spec,
      models: spec.models ?? [],
      platforms: spec.platforms ?? [],
      requirements: spec.requirements ?? [],
      summary: spec.summary ?? { zh: "", en: "" },
      setup_hint: spec.setup_hint ?? { zh: "", en: "" },
      capabilities: { ...defaultCapabilities, ...(spec.capabilities ?? {}) },
      limits: spec.limits ?? { formats: [], max_bytes: 0, max_pixels: 0 },
      media: spec.media?.length ? spec.media : (disc?.media ?? []),
      discovered: !!discovery,
      device_count: disc?.device_count ?? (discovery ? counts.get(spec.id) ?? 0 : 0),
      error: disc?.error || undefined,
    });
  }
  for (const disc of discovery?.plugins ?? []) {
    if (!disc?.id || seen.has(disc.id)) continue;
    seen.add(disc.id);
    merged.push({
      schema_version: disc.schema_version || discovery?.schema_version || "photoprint/v1",
      id: disc.id,
      name: disc.name || disc.id,
      vendor: disc.vendor || "",
      models: disc.models ?? [],
      version: disc.version || "",
      status: disc.status || "ready",
      transport: disc.transport || "other",
      platforms: disc.platforms ?? [],
      requirements: disc.requirements ?? [],
      summary: disc.summary ?? { zh: "", en: "" },
      setup_hint: disc.setup_hint ?? { zh: "", en: "" },
      doc_url: disc.doc_url,
      capabilities: { ...defaultCapabilities, ...(disc.capabilities ?? {}) },
      limits: disc.limits ?? { formats: [], max_bytes: 0, max_pixels: 0 },
      media: disc.media ?? [],
      discovered: true,
      device_count: disc.device_count ?? (counts.get(disc.id) ?? 0),
      error: disc.error || undefined,
    });
  }
  return merged;
}

export function filterPlugins(plugins: PrintPluginEntry[], query: string, vendor: string): PrintPluginEntry[] {
  const vendorNorm = vendor.trim().toLowerCase();
  const terms = query.trim().toLowerCase().split(/\s+/).filter(Boolean);
  return plugins.filter(plugin => {
    if (vendorNorm && (plugin.vendor || "").trim().toLowerCase() !== vendorNorm) return false;
    if (!terms.length) return true;
    const haystack = [
      plugin.name,
      plugin.vendor,
      plugin.id,
      plugin.transport,
      ...plugin.models,
      plugin.summary?.zh ?? "",
      plugin.summary?.en ?? "",
    ].join(" ").toLowerCase();
    return terms.every(term => haystack.includes(term));
  });
}

function dedupeMedia(items: PrintMediaSpec[]): PrintMediaSpec[] {
  const seen = new Set<string>();
  const out: PrintMediaSpec[] = [];
  for (const item of items) {
    if (!item?.id || seen.has(item.id)) continue;
    seen.add(item.id);
    out.push(item);
  }
  return out;
}

export function offlineMediaOptions(plugins: PrintPluginEntry[], activePluginId?: string): PrintMediaSpec[] {
  if (activePluginId) {
    const active = plugins.find(p => p.id === activePluginId);
    if (active?.media?.length) return dedupeMedia(active.media);
  }
  const union = dedupeMedia(plugins.flatMap(p => p.media ?? []));
  return union.length ? union : defaultMediaSpecs.map(m => ({ ...m, name: { ...m.name } }));
}

export function mediaLabel(mediaId: string, plugins: PrintPluginEntry[], locale: Locale, pluginId?: string): string {
  if (!mediaId) return "";
  if (pluginId) {
    const own = plugins.find(p => p.id === pluginId)?.media?.find(m => m.id === mediaId);
    const label = pluginText(own?.name, locale);
    if (label) return label;
  }
  for (const plugin of plugins) {
    const match = plugin.media?.find(m => m.id === mediaId);
    const label = pluginText(match?.name, locale);
    if (label) return label;
  }
  return paperSize(mediaId);
}

export function pluginCapabilities(plugins: PrintPluginEntry[], pluginId?: string): PrintPluginCapabilities {
  if (!pluginId) return { ...defaultCapabilities };
  const caps = plugins.find(p => p.id === pluginId)?.capabilities;
  if (!caps) return { ...defaultCapabilities };
  return {
    creative_print: caps.creative_print ?? true,
    direct_print: caps.direct_print ?? true,
    status_readback: caps.status_readback ?? true,
    color_profiles: caps.color_profiles ?? true,
    borderless: caps.borderless ?? true,
  };
}

export function transportLabel(transport: string | undefined): string {
  switch ((transport || "").trim().toLowerCase()) {
    case "ipp-bonjour":
    case "ipps":
    case "ipp":
      return "局域网 IPP";
    case "usb":
      return "USB";
    case "spooler":
      return "系统队列";
    case "bluetooth":
      return "蓝牙";
    default:
      return "其他连接";
  }
}

export function formatPluginLimits(limits?: PrintPluginLimits): string {
  if (!limits) return "";
  const parts: string[] = [];
  if (limits.formats?.length) {
    const formats = [...new Set(limits.formats.map(f =>
      f.replace(/^image\//i, "").trim().toUpperCase()
    ))].filter(Boolean);
    if (formats.length) parts.push(formats.join(" / "));
  }
  if (limits.max_bytes > 0) {
    const mib = limits.max_bytes / (1024 * 1024);
    parts.push(`≤ ${Number.isInteger(mib) ? mib : mib.toFixed(1)} MiB`);
  }
  return parts.join(" · ");
}

export function jpegCandidate(asset: Pick<Asset, "media_type" | "original_name" | "canonical_uri">): boolean {
  return asset.media_type !== "video" && /\.jpe?g$/i.test(asset.original_name || asset.canonical_uri || "");
}

// Keep the original IPP keyword for requests, format standard PWG sizes for people.
export function paperSize(media: string) {
  const size = /_(\d+(?:\.\d+)?)x(\d+(?:\.\d+)?)(mm|in)$/.exec(media);
  return size ? `${size[1]} × ${size[2]} ${size[3]}` : media;
}

// Only a verified selection can be submitted, once, even across repeated clicks.
export function verifiedPrint(selection: PrintSelection, preview: PrintPreview, now = Date.now()) {
  const { asset_id, device_id, media } = selection;
  const design = JSON.stringify(selection.design);
  const expires = now + preview.expires_in * 1000;
  let used = false;
  return {
    expires,
    image: preview.image,
    consume(current: PrintSelection, time = Date.now()) {
      if (used || !preview.token || !(time < expires) || asset_id !== current.asset_id ||
          device_id !== current.device_id || media !== current.media || design !== JSON.stringify(current.design)) return;
      used = true;
      return { token: preview.token, confirm: true as const };
    },
  };
}

export interface PrintProfile { id: string; name: string }
export const toneKeys = ["temperature", "red", "brightness", "contrast", "saturation"] as const;
type PrintColor = Record<typeof toneKeys[number], number> & { profile: string };
export interface PrintDesign extends PrintColor {
  fit: "fit" | "fill";
  template: "plain" | "poster" | "birthday";
  title: string;
  subtitle: string;
  footer: string;
  credit: string;
  date: string;
  border: number;
}

export const neutral: PrintColor = { temperature: 0, red: 0, brightness: 0, contrast: 0, saturation: 0, profile: "" };
export const coolTrial: PrintColor = { ...neutral, temperature: -8, red: -6 };
export const paperOptions = ["jpn_hagaki_100x148mm", "om_dsc-photo_89x119mm", "om_card_54x86mm"];

export function lettering(template: PrintDesign["template"]) {
  const plain = { template, title: "", subtitle: "", footer: "", credit: "", date: "" };
  if (template === "poster") return {
    ...plain, title: "TOUCH", subtitle: "NES SHOWS\nHAVE A GOOD DAY", footer: "LOOKING", credit: "newshows",
  };
  if (template === "birthday") return { ...plain, title: "Happy Birthday" };
  return plain;
}

export const blankDesign: PrintDesign = { ...neutral, ...lettering("plain"), fit: "fit", border: 0 };

export function calibrationKey(device: PrintDiscovery["devices"][number] | undefined, media: string) {
  return device && media ? "rollmori.print.color.v1." + JSON.stringify([device.calibration_id || device.id, media]) : "";
}

// Only store color adjustments. A template, text or date may be private to one photo.
export function colorSettings({ temperature, red, brightness, contrast, saturation, profile }: PrintColor): PrintColor {
  return { temperature, red, brightness, contrast, saturation, profile };
}

export function restoreColor(raw: string | null, profiles: PrintProfile[]): PrintColor | undefined {
  if (!raw) return;
  try {
    const value = JSON.parse(raw);
    if (toneKeys.every(key => Number.isInteger(value[key]) && Math.abs(value[key]) <= 100)
        && (value.profile === "" || profiles.some(p => p.id === value.profile))) return colorSettings(value);
  } catch { /* Older or invalid local preference. */ }
}

export function photoDetails(asset: Pick<Asset, "size_bytes" | "width" | "height">) {
  return [asset.width && asset.height ? `${asset.width} × ${asset.height}` : "",
    asset.size_bytes ? (asset.size_bytes / 1_000_000).toFixed(2) + " MB" : ""].filter(Boolean).join(" · ");
}

export interface PrintStatus {
  device_id: string;
  printer_state: string;
  reasons: string[];
  accepting: boolean;
  media_ready: string[];
  queued?: number;
  job_id?: string;
  job_state?: string;
  job_reasons?: string[];
  impressions?: number;
  updated_at: string;
}

// A printer may report one impression even for a canceled job. Only IPP job-state is authoritative.
export function printOutcome(status: PrintStatus) {
  switch (status.job_state) {
    case "pending":
    case "pending-held":
    case "processing":
    case "processing-stopped":
      return "active";
    case "canceled":
    case "aborted":
    case "completed":
      return status.job_state;
    default:
      return "unknown";
  }
}
