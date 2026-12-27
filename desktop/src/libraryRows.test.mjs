import assert from "node:assert/strict";
import { chunkSize, groupRows, photoLayout, photoGap, photoTileChromeHeight } from "./libraryRows.ts";

assert.equal(photoTileChromeHeight, 55);
for (const [width, expected] of [[640, 3], [784, 4], [960, 5], [130, 1]]) {
  const { columns, rowHeight } = photoLayout(width, 160);
  assert.equal(columns, expected);
  const tile = rowHeight - photoTileChromeHeight;
  assert.ok(Math.abs(tile * columns + photoGap * (columns - 1) - width) < 0.01);
}

const groups = [2, 333, 6, 1514, 1].map(length => ({
  members: Array.from({ length }, (_, index) => index),
}));
const rows = groupRows(groups, g => g.members.length);
for (const group of groups) {
  const parts = rows.filter(r => r.group === group);
  assert.equal(parts.filter(p => p.start === 0).length, 1);
  assert.equal(parts.filter(p => p.last).length, 1);
  assert.ok(parts.at(-1).last);
  assert.ok(parts.every(p => p.end - p.start <= chunkSize));
  assert.deepEqual(parts.flatMap(p => group.members.slice(p.start, p.end)), group.members);
  // Whole rows for each supported column count, with no false group boundary.
  for (const columns of [1, 2, 3]) {
    assert.ok(parts.every(p => p.last || p.end % columns === 0));
  }
}
assert.deepEqual(groupRows([], () => 0), []);
console.log("Photo layout and virtual duplicate group boundaries passed");
