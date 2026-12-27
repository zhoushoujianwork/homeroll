import { tr } from "./i18n.ts";
import { readJSONLines } from "./jsonLines.ts";

type FaceBox = [number, number, number, number];
export interface DiscoveryPhoto {
  asset_id: string;
  replica_id: string;
  name: string;
  face_id?: string;
  box?: FaceBox;
}
export interface Person extends DiscoveryPhoto {
  id: string;
  count: number;
  box: FaceBox;
}
export interface DiscoveryStatus {
  ready: boolean;
  stored: number;
  indexed: number;
  people: Person[];
}
export type IndexPreview = { preview_id: string; total: number; samples: DiscoveryPhoto[] };
export type IndexEdit = { action: "clear" } | { action: "rename"; person_id: string; name: string }
  | { action: "merge"; person_id: string; target_id: string }
  | { action: "split"; person_id: string; face_id: string };
export type Search = { person_id: string; query: string; offset: number };
export type Results = { total: number; items: DiscoveryPhoto[] };
export type IndexProgress = { stage: "start" | "progress" | "done"; total: number; indexed: number; skipped: number };

export type IndexEvent = IndexProgress | { stage: "error"; message: string };

export function confirmedIndex(preview: { preview_id: string }) {
  if (!preview.preview_id?.trim()) throw new Error(tr("请重新预览本次操作"));
  return { preview_id: preview.preview_id, confirm: true };
}

export async function readIndexBuild(response: Response, expected: number, update: (p: IndexProgress) => void) {
  let last: IndexProgress | undefined;
  for await (const event of readJSONLines<IndexEvent>(response)) {
    if (event.stage === "error") throw new Error(event.message || tr("建立索引失败"));
    const { stage, total, indexed, skipped } = event;
    if (total !== expected || !Number.isInteger(indexed) || !Number.isInteger(skipped)
      || indexed < (last?.indexed ?? 0) || skipped < (last?.skipped ?? 0) || indexed + skipped > total) break;
    if (stage === "done" && last && indexed + skipped === total) return event;
    if (!last ? stage !== "start" || indexed + skipped !== 0 : stage !== "progress") break;
    last = event;
    update(event);
  }
  throw new Error(tr("索引进度中断，请检查已完成的数量"));
}

// The image is positioned inside a square mask. Scale its two axes using
// oriented pixel dimensions so a face in a group photo stays undistorted.
export function portraitStyle([x, y, w, h]: FaceBox, width: number, height: number) {
  const side = 1.42 * Math.max(w * width, h * height);
  if (!(side > 0)) return;
  const wide = 100 * width / side;
  const tall = 100 * height / side;
  return {
    width: wide + "%", height: tall + "%",
    left: 50 - (x + w / 2) * wide + "%", top: 50 - (y + h / 2) * tall + "%",
  };
}
