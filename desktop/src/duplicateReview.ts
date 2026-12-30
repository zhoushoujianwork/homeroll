import type { CleanupLog, RestorePreview, CleanupActionItem, CleanupPlan, DedupeCluster } from "./api";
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
