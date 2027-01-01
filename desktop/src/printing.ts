import type { Asset } from "./api";

export interface PrintDiscovery {
  plugins: Array<{ id: string; name: string; error?: string }>;
  devices: Array<{ id: string; plugin: string; name: string; media: string[] }>;
}

export interface PrintSelection {
  device_id: string;
  asset_id: string;
  media: string;
}

export interface PrintPreview {
  token: string;
  expires_in: number;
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
  const expires = now + preview.expires_in * 1000;
  let used = false;
  return {
    expires,
    consume(current: PrintSelection, time = Date.now()) {
      if (used || !preview.token || !(time < expires) || asset_id !== current.asset_id ||
          device_id !== current.device_id || media !== current.media) return;
      used = true;
      return { token: preview.token, confirm: true as const };
    },
  };
}
