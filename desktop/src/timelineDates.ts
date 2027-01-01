import type { Asset } from "./api";

export type TimeView = "year" | "month" | "day" | "all";
export type TimeFrame = { view: TimeView; prefix?: string };
export type TimeBucket = { key: string; cover: Asset; companions: Asset[]; count: number };
export const allPhotos: TimeFrame = { view: "all" };

function validDay(stamp?: string) {
  const day = stamp?.match(/^(\d{4}-\d\d-\d\d)(?:[ T]|$)/)?.[1];
  if (!day || day < "0002") return;
  const d = new Date(day);
  if (Number.isFinite(d.getTime()) && d.toISOString().startsWith(day)) return day;
}

export function captureDay(asset: Asset) {
  const local = validDay(asset.metadata?.local_time);
  if (local) return local;
  const stamp = asset.capture_time;
  const day = validDay(stamp);
  if (!stamp || !day) return "unknown";
  if (stamp === day || asset.date_source === "filename") return day;
  const d = new Date(stamp);
  if (!Number.isFinite(d.getTime())) return "unknown";
  return [String(d.getFullYear()).padStart(4, "0"), String(d.getMonth() + 1).padStart(2, "0"),
    String(d.getDate()).padStart(2, "0")].join("-");
}

export function groupDates(entries: { asset: Asset }[], frame: TimeFrame, prefer: (a: Asset) => boolean) {
  if (frame.view === "all") return [];
  const length = { year: 4, month: 7, day: 10 }[frame.view];
  const groups = new Map<string, TimeBucket>();
  for (const { asset } of entries) {
    const date = captureDay(asset);
    if (frame.prefix && !date.startsWith(frame.prefix)) continue;
    const key = date === "unknown" ? date : date.slice(0, length);
    const bucket = groups.get(key);
    if (!bucket) groups.set(key, { key, cover: asset, companions: [], count: 1 });
    else {
      bucket.count++;
      if (bucket.companions.length < 2 && prefer(asset)) {
        if (!prefer(bucket.cover)) bucket.cover = asset;
        else if (asset.id !== bucket.cover.id && !bucket.companions.some(a => a.id === asset.id)) {
          bucket.companions.push(asset);
        }
      }
    }
  }
  return [...groups.values()].sort((a, b) =>
    a.key === "unknown" ? 1 : b.key === "unknown" ? -1 : b.key.localeCompare(a.key));
}

export function drillInto(key: string): TimeFrame {
  return { view: key.length === 4 ? "month" : key !== "unknown" && key.length === 7 ? "day" : "all", prefix: key };
}
