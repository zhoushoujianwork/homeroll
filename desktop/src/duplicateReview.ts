import type { CleanupBatch, BatchReview, BatchResult, CleanupLog, RestorePreview, CleanupActionItem, CleanupPlan, DedupeCluster } from "./api";
import { tr } from "./i18n.ts";

export interface PreviewRow {
  name: string;
  uri: string;
  sizeBytes: number;
  keepSummary?: string;
}

export function selectedCopy(group: DedupeCluster, picks: Record<string, string>) {
  const pick = picks[group.asset_id];
  return pick && group.replicas.some(r => r.id === pick) ? pick : group.canonical_replica_id;
}

// Let Core decide eligibility. Only display and submit exact matches between
// the returned preview and the user's visible selection and locations.
export function exactPreview(plan: CleanupPlan, groups: DedupeCluster[], picks: Record<string, string>) {
  const selected = new Map(groups.map(group => [group.asset_id, group]));
  const items: CleanupActionItem[] = [];
  const previewItems: PreviewRow[] = [];
  let totalBytes = 0;
  if (plan.scope !== "exact") throw new Error(tr("预览内容已变化，请刷新后重试。"));
  for (const group of plan.groups ?? []) {
    const visible = selected.get(group.cluster_id);
    if (!visible || group.cluster_kind !== "exact") continue;
    const keepId = selectedCopy(visible, picks);
    const locations = new Map(visible.replicas.map(r => [r.id, r]));
    const keep = locations.get(keepId);
    for (const cand of group.redundant ?? []) {
      if (cand.action !== "move_to_trash") continue;
      const move = locations.get(cand.replica_id);
      if (!keep || !move || move.id === keep.id || group.keep_replica_id !== keep.id ||
          cand.cluster_kind !== "exact" || cand.cluster_id !== group.cluster_id ||
          cand.keep_replica_id !== keep.id || keep.uri !== group.keep_uri ||
          move.uri !== cand.uri || move.size_bytes !== cand.size_bytes) {
        throw new Error(tr("预览内容已变化，请刷新后重试。"));
      }
      items.push({
        cluster_kind: "exact", cluster_id: group.cluster_id,
        replica_id: move.id, keep_replica_id: keep.id, reason: tr("精确重复一键清理"),
      });
      previewItems.push({
        name: move.original_name, uri: move.uri, sizeBytes: move.size_bytes,
        keepSummary: tr("将保留 · {0}", keep.uri),
      });
      totalBytes += move.size_bytes;
    }
  }
  return { items, previewItems, totalBytes };
}

export function burstItem(groupId: string, id: string, keep: string, reason: string): CleanupActionItem {
  return { cluster_kind: "burst", cluster_id: groupId, replica_id: id, keep_replica_id: keep, reason };
}

// Never send a bare log ID to an older Core that restores immediately.
export function restoreRequest(log: CleanupLog, preview: RestorePreview | null) {
  const item = preview?.log;
  if (!item || !preview || preview.blocked !== "" || typeof preview.preview_id !== "string" ||
      !preview.preview_id.trim() || !log.id || log.id !== item.id ||
      log.status !== "trashed" || item.status !== "trashed" || item.archive_trashed || log.archive_trashed ||
      item.replica_id !== log.replica_id || item.asset_id !== log.asset_id ||
      item.original_uri !== log.original_uri || item.trashed_uri !== log.trashed_uri ||
      item.size_bytes !== log.size_bytes) return null;
  return { log_id: log.id, preview_id: preview.preview_id, confirm: true as const };
}

// Reject a stale summary, mixed batch, duplicated log, or incomplete response.
// Core alone decides which paths can actually be moved.
export function reviewBatch(batch: CleanupBatch, review: BatchReview) {
  if (!batch.batch_id || !review || review.batch_id !== batch.batch_id ||
      !Array.isArray(review.items) || !review.items.length || review.items.length !== batch.count ||
      typeof review.preview_id !== "string") return null;
  const ids = new Set<string>();
  let total = 0;
  let count = 0;
  for (const item of review.items) {
    const log = item?.log;
    if (!log || !log.id || ids.has(log.id) || log.batch_id !== batch.batch_id ||
        typeof log.original_uri !== "string" || !log.original_uri ||
        !Number.isSafeInteger(log.size_bytes) || log.size_bytes < 0 || typeof item.blocked !== "string") return null;
    ids.add(log.id);
    total += log.size_bytes;
    if (!item.blocked) {
      if (log.status !== "trashed" || log.archive_trashed) return null;
      count++;
    }
  }
  if (total !== batch.bytes || !!count !== !!review.preview_id.trim()) return null;
  const body = count ? { batch_id: batch.batch_id, preview_id: review.preview_id, confirm: true as const } : null;
  return { count, body };
}

export function matchesBatchResult(review: BatchReview, result: BatchResult) {
  if (!result || result.batch_id !== review.batch_id || !Array.isArray(result.restored_ids) ||
      !Array.isArray(result.skipped)) return false;
  const pending = new Map(review.items.map(item => [item.log.id, item]));
  for (const id of result.restored_ids) {
    if (pending.get(id)?.blocked !== "") return false;
    pending.delete(id);
  }
  for (const skip of result.skipped) {
    if (typeof skip?.blocked !== "string" || !skip.blocked || !pending.delete(skip.log_id)) return false;
  }
  return pending.size === 0;
}
