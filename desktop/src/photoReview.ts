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

export type ReviewProgress = { stage: "start"; total: number } | { stage: "item"; item: ReviewItem };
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
type ReviewEvent = ReviewProgress | ReviewDone | { stage: "error"; message: string };

export function reviewBatch(range: string, page: number) {
  const limit = range === "chat" ? 24 : range === "dates" ? 60 : Number(range);
  const scope = range === "dates" ? { sample_dates: true } : { check_chat: range === "chat" };
  return { limit, offset: page * limit, ...scope };
}

// Scores alone are not evidence of a match. A missing or older search
// response may still be reviewed explicitly, but cannot populate results.
export function reviewResults(items: ReviewItem[], done: ReviewDone | null, searching: boolean, expanded: boolean) {
  const matches = new Map<string, ReviewItem>();
  if (!searching || !done) {
    return { rows: searching ? [] : items, matches, scored: 0, state: null };
  }
  const eligible = new Map(items.filter(row => row.quality !== "skipped").map(row => [row.asset_id, row]));
  const ranked = Array.isArray(done.ranked_ids) ? done.ranked_ids : [];
  const scores = new Set(ranked.filter(id => eligible.has(id)));
  const ids = done.matched_ids;
  let state: SearchState = "unavailable";
  if (Array.isArray(ids)) {
    if (done.search_state === "no_match" && !ids.length) state = "no_match";
    if (done.search_state === "matched" && ids.length && ids.every(id => scores.has(id))) {
      state = "matched";
      for (const id of ids) matches.set(id, eligible.get(id)!);
    }
  }
  return { rows: expanded ? items : [...matches.values()], matches, scored: scores.size, state };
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
