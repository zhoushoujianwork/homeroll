export interface Rect {
  left: number;
  top: number;
  right: number;
  bottom: number;
  width: number;
  height: number;
}

export type SelectionMergeMode = "replace" | "add" | "toggle";

export function normalizeSelectionRect(
  startX: number,
  startY: number,
  endX: number,
  endY: number
): Rect {
  const left = Math.min(startX, endX);
  const right = Math.max(startX, endX);
  const top = Math.min(startY, endY);
  const bottom = Math.max(startY, endY);
  return {
    left,
    top,
    right,
    bottom,
    width: right - left,
    height: bottom - top,
  };
}

export function rectsIntersect(
  a: Pick<Rect, "left" | "top" | "right" | "bottom">,
  b: Pick<Rect, "left" | "top" | "right" | "bottom">
): boolean {
  return (
    a.left <= b.right &&
    a.right >= b.left &&
    a.top <= b.bottom &&
    a.bottom >= b.top
  );
}

export function hasDraggedPastThreshold(
  dx: number,
  dy: number,
  threshold = 6
): boolean {
  if (threshold <= 0) return true;
  return dx * dx + dy * dy >= threshold * threshold;
}

export function mergeSelectionIds(
  baseIds: ReadonlySet<string>,
  hitIds: Iterable<string>,
  mode: SelectionMergeMode
): Set<string> {
  if (mode === "replace") {
    return new Set(hitIds);
  }
  const next = new Set(baseIds);
  if (mode === "add") {
    for (const id of hitIds) {
      next.add(id);
    }
    return next;
  }
  const uniqueHits = new Set(hitIds);
  for (const id of uniqueHits) {
    if (next.has(id)) {
      next.delete(id);
    } else {
      next.add(id);
    }
  }
  return next;
}

export function computeRangeSelection(
  orderedIds: readonly string[],
  anchorId: string | null,
  targetId: string,
  baseIds?: ReadonlySet<string>
): Set<string> {
  const next = new Set(baseIds ?? []);
  const targetIdx = orderedIds.indexOf(targetId);
  if (targetIdx === -1) {
    if (targetId) next.add(targetId);
    return next;
  }
  const anchorIdx = anchorId ? orderedIds.indexOf(anchorId) : -1;
  if (anchorIdx === -1) {
    next.add(targetId);
    return next;
  }
  const start = Math.min(anchorIdx, targetIdx);
  const end = Math.max(anchorIdx, targetIdx);
  for (let i = start; i <= end; i++) {
    next.add(orderedIds[i]);
  }
  return next;
}
