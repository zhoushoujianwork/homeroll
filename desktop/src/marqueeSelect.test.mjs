import assert from "node:assert/strict";
import {
  computeRangeSelection,
  hasDraggedPastThreshold,
  mergeSelectionIds,
  normalizeSelectionRect,
  rectsIntersect,
} from "./marqueeSelect.ts";

// 1. normalizeSelectionRect: all 4 drag directions + zero-area point
{
  // Top-left -> Bottom-right
  assert.deepEqual(normalizeSelectionRect(10, 20, 110, 70), {
    left: 10,
    top: 20,
    right: 110,
    bottom: 70,
    width: 100,
    height: 50,
  });
  // Bottom-right -> Top-left
  assert.deepEqual(normalizeSelectionRect(110, 70, 10, 20), {
    left: 10,
    top: 20,
    right: 110,
    bottom: 70,
    width: 100,
    height: 50,
  });
  // Top-right -> Bottom-left
  assert.deepEqual(normalizeSelectionRect(110, 20, 10, 70), {
    left: 10,
    top: 20,
    right: 110,
    bottom: 70,
    width: 100,
    height: 50,
  });
  // Bottom-left -> Top-right
  assert.deepEqual(normalizeSelectionRect(10, 70, 110, 20), {
    left: 10,
    top: 20,
    right: 110,
    bottom: 70,
    width: 100,
    height: 50,
  });
  // Negative coordinates & zero-size rect
  assert.deepEqual(normalizeSelectionRect(-20, -10, -20, -10), {
    left: -20,
    top: -10,
    right: -20,
    bottom: -10,
    width: 0,
    height: 0,
  });
}

// 2. rectsIntersect: overlapping, contained, edge-touching, and disjoint
{
  const box = { left: 100, top: 100, right: 200, bottom: 200 };
  // Partial overlap
  assert.equal(rectsIntersect(box, { left: 150, top: 150, right: 250, bottom: 250 }), true);
  // Fully contained
  assert.equal(rectsIntersect(box, { left: 120, top: 120, right: 180, bottom: 180 }), true);
  // Edge-touching (right == left, bottom == top, corner-touching)
  assert.equal(rectsIntersect(box, { left: 200, top: 100, right: 260, bottom: 200 }), true);
  assert.equal(rectsIntersect(box, { left: 100, top: 200, right: 200, bottom: 260 }), true);
  assert.equal(rectsIntersect(box, { left: 200, top: 200, right: 240, bottom: 240 }), true);
  // Disjoint on each side (separated by 1px)
  assert.equal(rectsIntersect(box, { left: 201, top: 100, right: 260, bottom: 200 }), false);
  assert.equal(rectsIntersect(box, { left: 20, top: 100, right: 99, bottom: 200 }), false);
  assert.equal(rectsIntersect(box, { left: 100, top: 201, right: 200, bottom: 260 }), false);
  assert.equal(rectsIntersect(box, { left: 100, top: 20, right: 200, bottom: 99 }), false);
}

// 3. hasDraggedPastThreshold: default 6px, diagonal, negative deltas, custom threshold
{
  assert.equal(hasDraggedPastThreshold(0, 0), false);
  assert.equal(hasDraggedPastThreshold(5, 0), false);
  assert.equal(hasDraggedPastThreshold(6, 0), true);
  assert.equal(hasDraggedPastThreshold(0, -6), true);
  assert.equal(hasDraggedPastThreshold(4, 4), false); // hypot ~5.65 < 6
  assert.equal(hasDraggedPastThreshold(5, 4), true); // hypot ~6.40 >= 6
  assert.equal(hasDraggedPastThreshold(-5, -4), true);
  assert.equal(hasDraggedPastThreshold(3, 4, 5), true);
  assert.equal(hasDraggedPastThreshold(3, 3, 5), false);
}

// 4. mergeSelectionIds: replace / add / toggle
{
  const base = new Set(["a", "b"]);
  assert.deepEqual([...mergeSelectionIds(base, ["b", "c"], "replace")], ["b", "c"]);
  assert.deepEqual([...mergeSelectionIds(base, [], "replace")], []);
  assert.deepEqual([...mergeSelectionIds(base, ["b", "c"], "add")], ["a", "b", "c"]);
  assert.deepEqual([...mergeSelectionIds(base, ["b", "c"], "toggle")], ["a", "c"]);
  // Duplicate IDs in hitIds should only toggle once
  assert.deepEqual([...mergeSelectionIds(base, ["b", "b", "c", "c"], "toggle")], ["a", "c"]);
  // Original base set is never mutated
  assert.deepEqual([...base], ["a", "b"]);
}

// 5. computeRangeSelection: forward, reverse, same-item, missing anchor, preserving baseIds
{
  const ordered = ["p1", "p2", "p3", "p4", "p5"];
  // Forward range
  assert.deepEqual(
    [...computeRangeSelection(ordered, "p2", "p4")],
    ["p2", "p3", "p4"]
  );
  // Reverse range
  assert.deepEqual(
    [...computeRangeSelection(ordered, "p4", "p2")],
    ["p2", "p3", "p4"]
  );
  // Preserves existing base selection
  assert.deepEqual(
    [...computeRangeSelection(ordered, "p3", "p5", new Set(["p1"]))],
    ["p1", "p3", "p4", "p5"]
  );
  // Null anchor falls back to target only
  assert.deepEqual(
    [...computeRangeSelection(ordered, null, "p3", new Set(["p1"]))],
    ["p1", "p3"]
  );
  // Unknown anchor falls back to target only
  assert.deepEqual(
    [...computeRangeSelection(ordered, "missing", "p3")],
    ["p3"]
  );
  // Same anchor and target
  assert.deepEqual(
    [...computeRangeSelection(ordered, "p2", "p2")],
    ["p2"]
  );
}

console.log("Marquee selection geometry & range tests passed");
