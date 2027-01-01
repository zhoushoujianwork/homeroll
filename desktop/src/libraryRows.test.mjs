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

import { captureDay, drillInto, groupDates } from "./timelineDates.ts";
const previousTZ = process.env.TZ;
try {
  process.env.TZ = "Asia/Singapore";
  const asset = { capture_time: "2025-12-31T16:00:00Z" };
  assert.equal(captureDay(asset), "2026-01-01");
  assert.equal(captureDay({ ...asset, metadata: { local_time: "2025-12-31 17:00:00" } }), "2025-12-31");
  assert.equal(captureDay({ ...asset, date_source: "filename" }), "2025-12-31");
  for (const capture_time of [undefined, "0001-01-01T00:00:00Z", "2026-02-29", "invalid"]) {
    assert.equal(captureDay({ capture_time }), "unknown");
  }
  const entries = Object.freeze([{ asset: {} }, { asset: { capture_time: "2024-03-01" } },
    { asset }, { asset: { ...asset, preview_cached: true } }]);
  const group = frame => groupDates(entries, frame, a => a.preview_cached);
  const years = group({ view: "year" });
  assert.deepEqual(years.map(g => [g.key, g.count]), [["2026", 2], ["2024", 1], ["unknown", 1]]);
  assert.equal(years[0].cover, entries[3].asset);
  const collage = groupDates(["cloud", "one", "two", "three", "four"].map(id => ({asset: {...asset, id}})),
    {view: "year"}, a => a.id !== "cloud")[0];
  assert.equal(collage.cover.id, "one");
  assert.deepEqual(collage.companions.map(a => a.id), ["two", "three"]);
  assert.equal(collage.count, 5);
  assert.deepEqual(group(drillInto("2026")).map(g => g.key), ["2026-01"]);
  assert.deepEqual(group(drillInto("2026-01")).map(g => g.key), ["2026-01-01"]);
  for (const prefix of ["2026-01-01", "unknown"]) assert.deepEqual(drillInto(prefix), { view: "all", prefix });
} finally {
  if (previousTZ === undefined) delete process.env.TZ;
  else process.env.TZ = previousTZ;
}
