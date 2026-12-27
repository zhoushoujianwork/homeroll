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
}

export type ReviewProgress = { stage: "start"; total: number } | { stage: "item"; item: ReviewItem };
export type ReviewDone = { stage: "done"; preview_id: string; model_calls: number; warning?: string };
type ReviewEvent = ReviewProgress | ReviewDone | { stage: "error"; message: string };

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
