import assert from "node:assert/strict";
import { readPhotoReview } from "./photoReview.ts";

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
console.log("Photo review streaming, completeness, empty library and error checks passed");
