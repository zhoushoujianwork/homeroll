import type { BurstStack, ScanJob } from "./api";

// Only Core knows which assets lost their last live replica. A cleanup request
// can be skipped, partially completed or leave another source for the same shot.
export function removeFromBursts(stacks: BurstStack[], removed: ReadonlySet<string>): BurstStack[] {
  const result: BurstStack[] = [];
  for (const stack of stacks) {
    if (!stack.assets.some(asset => removed.has(asset.id))) {
      result.push(stack);
      continue;
    }
    const assets = stack.assets.filter(asset => !removed.has(asset.id));
    if (assets.length < 2) continue;
    // In a partial cleanup, leave ranking to the next Core snapshot.
    const lostCover = removed.has(stack.cover_asset_id);
    result.push({
      ...stack, assets, count: assets.length,
      cover_asset_id: lostCover ? "" : stack.cover_asset_id,
      cover_replica_id: lostCover ? "" : stack.cover_replica_id,
    });
  }
  return result;
}

// Suggestions are session-local. Keep the Core stack ID stable across cover
// changes so the picker, the grid and cleanup previews refer to the same group.
export function burstWithPick(stack: BurstStack, picks: Record<string, string>): BurstStack {
  const id = picks[stack.stack_id];
  if (!id || id === stack.cover_replica_id) return stack;
  const cover = stack.assets.find(asset => asset.canonical_replica_id === id);
  return cover ? { ...stack, cover_asset_id: cover.id, cover_replica_id: id } : stack;
}

// A small cleanup can finish over SSE before the POST returns its running snapshot.
export function currentJob(previous: ScanJob | undefined, incoming: ScanJob): ScanJob {
  if (!previous || incoming.status !== "running") return incoming;
  if (previous.status !== "running") return previous;
  // A job list or the initial POST can arrive late, after real-time progress.
  if (Date.parse(previous.updated_at) > Date.parse(incoming.updated_at)) return previous;
  if (incoming.kind === "archive_align" &&
      (previous.processed_items ?? 0) > (incoming.processed_items ?? 0)) return previous;
  return incoming;
}
