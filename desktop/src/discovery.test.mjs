import assert from "node:assert/strict";
import { confirmedIndex, portraitStyle, readIndexBuild } from "./discovery.ts";

const start = { stage: "start", total: 2, indexed: 0, skipped: 0 };
const step = { ...start, stage: "progress", indexed: 1 };
const done = { ...step, stage: "done", skipped: 1 };
const events = [];
function read(records) {
  const body = records.map(r => JSON.stringify(r)).join("\r\n");
  return readIndexBuild(new Response(body), 2, row => events.push(row));
}

assert.deepEqual(await read([start, step, done]), done);
assert.deepEqual(events, [start, step]);
for (const incomplete of [
  [start, step], [step, done], [start, { ...done, skipped: 0 }],
  [start, step, { ...step, indexed: 0 }, done], [start, { ...step, indexed: 0.5 }, done],
  [start, { ...step, total: 3 }, done], [start, { ...done, skipped: -1, indexed: 3 }],
]) await assert.rejects(read(incomplete), /进度中断/);
await assert.rejects(read([start, { stage: "error", message: "写入失败" }]), /写入失败/);
await assert.rejects(readIndexBuild(Response.json({ error: "索引忙" }, { status: 409 }), 2, () => {}), /索引忙/);
assert.throws(() => confirmedIndex({ preview_id: "" }), /预览/);
assert.deepEqual(confirmedIndex({ preview_id: "preview", samples: ["private"], name: "private" }),
  { preview_id: "preview", confirm: true });

// Two faces in the same landscape photo must be centered on different crops.
for (const x of [0.1, 0.8]) {
  const crop = portraitStyle([x, 0.35, 0.1, 0.2], 1200, 600);
  const approx = (a, b) => assert(Math.abs(a - b) < 1e-8);
  approx(parseFloat(crop.width) / parseFloat(crop.height), 2);
  approx(parseFloat(crop.left) + (x + 0.05) * parseFloat(crop.width), 50);
  approx(parseFloat(crop.top) + 0.45 * parseFloat(crop.height), 50);
}
console.log("People & Search confirmation, streaming and face crop checks passed");
