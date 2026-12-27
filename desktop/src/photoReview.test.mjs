import assert from "node:assert/strict";
import { orderReview, readPhotoReview } from "./photoReview.ts";

const start = { stage: "start", total: 1 };
const row = { stage: "item", item: { asset_id: "a", tags: ["人像"], scene_tags: null } };
const done = { stage: "done", preview_id: "review", model_calls: 0 };
const response = events => new Response(events.map(e => JSON.stringify(e)).join("\n"));
const stream = new ReadableStream({
  start(controller) {
    const bytes = new TextEncoder().encode([start, row, done].map(e => JSON.stringify(e)).join("\r\n"));
    for (const byte of bytes) controller.enqueue(Uint8Array.of(byte));
    controller.close();
  },
});
const progress = [];
assert.deepEqual(await readPhotoReview(new Response(stream), ev => progress.push(ev)), done);
assert.deepEqual(progress, [start, { ...row, item: { ...row.item, scene_tags: [] } }]);

const read = events => readPhotoReview(response(events), () => {});
for (const incomplete of [
  [start, row], [start, done], [row, done], [start, row, { ...done, preview_id: "" }],
  [{ ...start, total: 2 }, row, row, done],
]) {
  await assert.rejects(read(incomplete), /完整/);
}
await assert.rejects(read([start, { stage: "error", message: "本机助手离线" }]), /离线/);
await assert.rejects(readPhotoReview(Response.json({ error: "审阅中" }, { status: 409 }), () => {}), /审阅中/);
assert.deepEqual(await read([{ ...start, total: 0 }, done]), done);
const rows = [
  { asset_id: "old", quality: "ok", tag_conflict: true },
  { asset_id: "skip", quality: "skipped" },
  { asset_id: "face", quality: "ok" },
  { asset_id: "check", quality: "review" },
];
const ranked_ids = ["face", "missing", "skip", "face", "check"];
const result = await read([{ ...start, total: rows.length }, ...rows.map(item => ({ stage: "item", item })), { ...done, ranked_ids }]);
const ordered = orderReview(rows, result.ranked_ids);
assert.equal(ordered.ranked, 2);
assert.deepEqual(ordered.rows.map(r => r.asset_id), ["face", "check", "old", "skip"]);
assert.equal(ordered.rows[2], rows[0]);
assert.equal(ordered.rows[2].tag_conflict, true);
for (const none of [[], null, undefined, "face", ["missing"]]) {
  assert.deepEqual(orderReview(rows, none), { rows, ranked: 0 });
}
console.log("Photo review streaming, completeness, empty library and error checks passed");
