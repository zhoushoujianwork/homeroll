import assert from "node:assert/strict";
import { readPhotoReview, readReviewSnapshot, reviewBatch, searchMatches, visibleSelection } from "./photoReview.ts";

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
  { asset_id: "old", quality: "ok", tag_conflict: true, tags: ["截图"] },
  { asset_id: "skip", quality: "skipped", tags: ["人像"] },
  { asset_id: "face", quality: "ok", tags: ["人像"] },
  { asset_id: "check", quality: "review", tags: [] },
];
assert.deepEqual(reviewBatch("dates", 1), { sample_dates: true, limit: 60, offset: 60 });
assert.deepEqual(reviewBatch("chat", 2), { check_chat: true, limit: 24, offset: 48 });
assert.deepEqual(reviewBatch("12", 2), { check_chat: false, limit: 12, offset: 24 });
const ranked_ids = ["face", "missing", "skip", "face", "check", "old"];
const result = await read([{ ...start, total: rows.length }, ...rows.map(item => ({ stage: "item", item })),
  { ...done, ranked_ids, search_state: "matched", matched_ids: ["check", "face"] }]);
const hits = searchMatches(rows, result);
assert.equal(hits.state, "matched");
assert.equal(hits.scored, 3);
assert.deepEqual(hits.rows, [rows[3], rows[2]]);
assert.deepEqual(searchMatches(rows, { ...result, matched_ids: ["face", "face"] }).rows, [rows[2]]);
const selected = visibleSelection(rows, rows.map(r => r.asset_id));
assert.deepEqual(selected, ["old", "face"]);
assert.deepEqual(visibleSelection(hits.rows, selected), ["face"]);
const empty = searchMatches(rows, { ...result, search_state: "no_match", matched_ids: [] });
assert.equal(empty.state, "no_match");
assert.equal(empty.scored, 3);
assert.deepEqual(empty.rows, []);
for (const bad of [
  done, { ...done, ranked_ids }, { ...result, search_state: "unavailable" },
  { ...result, search_state: "no_match" }, { ...result, matched_ids: undefined },
  { ...result, ranked_ids: undefined }, { ...result, matched_ids: ["skip"] },
  { ...result, matched_ids: ["missing"] }, { ...result, matched_ids: [] },
]) {
  const failed = searchMatches(rows, bad);
  assert.equal(failed.state, "unavailable");
  assert.deepEqual(failed.rows, []);
}
const recoveredStart = { ...start, limit: 24, offset: 48, check_chat: true };
const running = readReviewSnapshot([recoveredStart, row]);
assert.equal(running.done, undefined);
assert.deepEqual(running.start, recoveredStart);
assert.deepEqual(running.items[0].scene_tags, []);
assert.deepEqual(readReviewSnapshot([recoveredStart, row, done]).done, done);
assert.equal(readReviewSnapshot([recoveredStart, done]).done, undefined);
assert.equal(readReviewSnapshot([recoveredStart, row, { stage: "error", message: "本机助手离线" }]).error, "本机助手离线");
console.log("Photo review streaming, restart snapshots, sampling, match visibility and selection checks passed");
