import assert from "node:assert/strict";
import { reviewBatch, matchesBatchResult, restoreRequest, burstItem, selectedCopy, exactPreview } from "./duplicateReview.ts";

const group = {
  asset_id: "asset",
  canonical_replica_id: "a",
  replicas: ["a", "b", "c"].map(id => ({
    id, original_name: id + ".png", uri: "/source/" + id + ".png", size_bytes: 250,
  })),
};
const move = {
  cluster_kind: "exact", cluster_id: "asset", replica_id: "a", keep_replica_id: "b",
  uri: group.replicas[0].uri, action: "move_to_trash", size_bytes: 250,
};
const preview = {
  cluster_kind: "exact", cluster_id: "asset", keep_replica_id: "b", keep_uri: group.replicas[1].uri,
  redundant: [move, { ...move, replica_id: "c", action: "skip_unverified" }],
};
const plan = { scope: "exact", groups: [preview] };
const picks = { asset: "b" };
assert.equal(selectedCopy(group, {}), "a");
assert.equal(selectedCopy(group, { asset: "gone" }), "a");
assert.equal(selectedCopy(group, picks), "b");
const result = exactPreview(plan, [group], picks);
assert.equal(result.items.length, 1);
assert.equal(result.items[0].keep_replica_id, "b");
assert.equal(result.items[0].replica_id, "a");
assert.equal(result.items[0].cluster_kind, "exact");
assert.equal(result.totalBytes, 250);
assert.equal(result.previewItems[0].uri, "/source/a.png");
assert.ok(result.previewItems[0].keepSummary.includes("/source/b.png"));
assert.equal(exactPreview(plan, [], picks).items.length, 0);
assert.throws(() => exactPreview(plan, [group], {})); // Green selection changed
assert.throws(() => exactPreview({ ...plan, scope: "similar" }, [group], picks));
for (const patch of [{ cluster_kind: "similar" }, { cluster_id: "other" }]) {
  assert.equal(exactPreview({ ...plan, groups: [{ ...preview, ...patch }] }, [group], picks).items.length, 0);
}
for (const patch of [{ replica_id: "b" }, { uri: "/changed" }, { size_bytes: 260 }, { keep_replica_id: "c" },
                     { cluster_kind: "similar" }, { cluster_id: "unknown" }]) {
  const changed = { ...plan, groups: [{ ...preview, redundant: [{ ...move, ...patch }] }] };
  assert.throws(() => exactPreview(changed, [group], picks));
}
assert.deepEqual(burstItem("bst_1", "a", "b", "frame"), {
  cluster_kind: "burst", cluster_id: "bst_1", replica_id: "a", keep_replica_id: "b", reason: "frame",
});
console.log("Read-only visual groups, exact preview consistency and explicit burst IDs passed");

const log = {
  id: "log-1", asset_id: "asset", replica_id: "c", status: "trashed",
  original_uri: "/source/c.png", trashed_uri: "/trash/c.png", size_bytes: 250,
};
const restore = { log, preview_id: "restore-ticket", blocked: "" };
assert.deepEqual(restoreRequest(log, restore), {
  log_id: log.id, preview_id: "restore-ticket", confirm: true,
});
for (const blocked of ["occupied", "missing", "changed", "unsafe", "archive_trashed", "restored", "unknown", undefined]) {
  assert.equal(restoreRequest(log, { ...restore, blocked }), null);
}
for (const invalid of [null, {}, log, { ...restore, preview_id: "  " }]) {
  assert.equal(restoreRequest(log, invalid), null);
}
for (const change of [{ id: "log-2" }, { asset_id: "other" }, { replica_id: "a" }, { original_uri: "/other" },
  { trashed_uri: "/other" }, { size_bytes: 251 }, { status: "restored" }, { archive_trashed: true }]) {
  assert.equal(restoreRequest(log, { ...restore, log: { ...log, ...change } }), null);
  assert.equal(restoreRequest({ ...log, ...change }, restore), null);
}

const batch = { batch_id: "b1", count: 2, bytes: 500 };
const ready = { log: { ...log, batch_id: "b1" }, blocked: "" };
const occupied = { log: { ...ready.log, id: "log-2" }, blocked: "occupied" };
const review = { batch_id: "b1", preview_id: "ticket", items: [ready, occupied] };
assert.deepEqual(reviewBatch(batch, review), {
  count: 1, body: { batch_id: "b1", preview_id: "ticket", confirm: true },
});
const none = { ...review, preview_id: "", items: [{ ...ready, blocked: "missing" }, occupied] };
assert.deepEqual(reviewBatch(batch, none), { count: 0, body: null });
for (const invalid of [null, {}, { ...review, preview_id: " " }, { ...none, preview_id: "ticket" },
  { ...review, batch_id: "other" }, { ...review, items: [ready] }, { ...review, items: [ready, ready] }]) {
  assert.equal(reviewBatch(batch, invalid), null);
}
for (const change of [{ batch_id: "other" }, { size_bytes: 251 }, { status: "restored" }, { archive_trashed: true }]) {
  assert.equal(reviewBatch(batch, { ...review, items: [{ ...ready, log: { ...ready.log, ...change } }, occupied] }), null);
}
const partial = { batch_id: "b1", restored_ids: [log.id], skipped: [{ log_id: "log-2", blocked: "occupied" }] };
assert.ok(matchesBatchResult(review, partial));
assert.ok(matchesBatchResult(review, { ...partial, restored_ids: [],
  skipped: [...partial.skipped, { log_id: log.id, blocked: "changed" }] }));
for (const patch of [{ batch_id: "other" }, { skipped: [] }, { restored_ids: [] },
  { restored_ids: [log.id, log.id] }, { restored_ids: [log.id, "log-2"], skipped: [] },
  { skipped: [{ log_id: "log-2", blocked: "" }] }]) {
  assert.equal(matchesBatchResult(review, { ...partial, ...patch }), false);
}
const items = Array.from({ length: 61 }, (_, i) => ({ ...ready, log: { ...ready.log, id: String(i) } }));
assert.equal(reviewBatch({ ...batch, count: 61, bytes: 61 * 250 }, { ...review, items }).count, 61);
