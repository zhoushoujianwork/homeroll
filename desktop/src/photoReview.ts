import { tr } from "./i18n.ts";
import { readJSONLines } from "./jsonLines.ts";

export interface ReviewItem {
  asset_id: string;
  replica_id: string;
  name: string;
  tags: string[];
  face_count: number;
  human_count: number;
  quality: "ok" | "review" | "protected" | "skipped";
  reason: string;
  scene_tags: string[];
  model_used: boolean;
  tag_conflict?: boolean;
}

export type ReviewBatch = { limit: number; offset: number; check_chat?: boolean; sample_dates?: boolean };
export type ReviewStart = { stage: "start"; total: number } & Partial<ReviewBatch>;
export type ReviewProgress = ReviewStart | { stage: "item"; item: ReviewItem };
type SearchState = "matched" | "no_match" | "unavailable";
export type ReviewDone = {
  stage: "done";
  preview_id: string;
  model_calls: number;
  warning?: string;
  ranked_ids?: string[];
  matched_ids?: string[];
  search_state?: SearchState;
  has_more?: boolean;
};
export type ReviewEvent = ReviewProgress | ReviewDone | { stage: "error"; message: string };

export function reviewBatch(range: string, page: number): ReviewBatch {
  const limit = range === "chat" ? 24 : range === "dates" ? 60 : Number(range);
  const scope = range === "dates" ? { sample_dates: true } : { check_chat: range === "chat" };
  return { limit, offset: page * limit, ...scope };
}

export function readReviewSnapshot(events: ReviewEvent[]) {
  let start: ReviewStart | undefined;
  const items = new Map<string, ReviewItem>();
  let done: ReviewDone | undefined;
  let error = "";
  for (const event of events) {
    if (event.stage === "start" && !start && Number.isInteger(event.total) && event.total >= 0) {
      start = event;
    } else if (event.stage === "item" && start && items.size < start.total && event.item?.asset_id && !items.has(event.item.asset_id)) {
      const item = event.item;
      items.set(item.asset_id, { ...item, tags: item.tags ?? [], scene_tags: item.scene_tags ?? [] });
    } else if (event.stage === "done" && start && items.size === start.total && (start.total === 0 || event.preview_id)) {
      done = event;
      break;
    } else if (event.stage === "error") {
      error = event.message || tr("照片审阅失败");
      break;
    } else {
      break;
    }
  }
  return { start, items: [...items.values()], done, error };
}

// Only the explicit matches from a completed batch are safe to display.
// Neither raw rankings nor skipped rows may become fallback results.
export function searchMatches(items: ReviewItem[], done: ReviewDone) {
  const eligible = new Map(items.filter(row => row.quality !== "skipped").map(row => [row.asset_id, row]));
  const ranked = Array.isArray(done.ranked_ids) ? done.ranked_ids : [];
  const scores = new Set(ranked.filter(id => eligible.has(id)));
  const ids = done.matched_ids;
  const rows: ReviewItem[] = [];
  let state: SearchState = "unavailable";
  if (Array.isArray(ids)) {
    if (done.search_state === "no_match" && !ids.length) state = "no_match";
    if (done.search_state === "matched" && ids.length && ids.every(id => scores.has(id))) {
      state = "matched";
      for (const id of new Set(ids)) rows.push(eligible.get(id)!);
    }
  }
  return { rows, scored: scores.size, state };
}

export function selectable(item: ReviewItem) {
  return item.quality !== "skipped" && item.tags.length > 0;
}

export function visibleSelection(rows: ReviewItem[], ids: string[]) {
  return rows.filter(row => selectable(row) && ids.includes(row.asset_id)).map(row => row.asset_id);
}

// A partial or canceled stream must never produce an applicable preview.
export async function readPhotoReview(response: Response, onProgress: (event: ReviewProgress) => void) {
  let total = -1;
  const seen = new Set<string>();
  for await (const event of readJSONLines<ReviewEvent>(response)) {
    if (event.stage === "error") throw new Error(event.message || tr("照片审阅失败"));
    if (event.stage === "start" && total < 0 && Number.isInteger(event.total) && event.total >= 0) {
      total = event.total;
      onProgress(event);
    } else if (event.stage === "item" && seen.size < total && event.item?.asset_id && !seen.has(event.item.asset_id)) {
      const item = event.item;
      seen.add(item.asset_id);
      onProgress({ stage: "item", item: { ...item, tags: item.tags ?? [], scene_tags: item.scene_tags ?? [] } });
    } else if (event.stage === "done" && seen.size === total && (total === 0 || event.preview_id)) {
      return event;
    } else {
      break;
    }
  }
  throw new Error(tr("未收到完整的照片预览，请重新审阅"));
}
