import type { Asset } from "./api";

export interface PrintDiscovery {
  plugins: Array<{ id: string; name: string; error?: string }>;
  devices: Array<{ id: string; calibration_id?: string; plugin: string; name: string; media: string[] }>;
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
