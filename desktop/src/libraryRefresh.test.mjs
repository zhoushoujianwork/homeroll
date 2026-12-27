import assert from "node:assert/strict";
import { burstWithPick, currentJob, reconcileJobs, removeFromBursts } from "./libraryRefresh.ts";

const assets = ["a", "b", "c"].map(id => ({ id, canonical_replica_id: "rep-" + id }));
const stack = {
  stack_id: "bst_a", count: 3, cover_asset_id: "a", cover_replica_id: "rep-a", assets,
};
const second = {
  stack_id: "bst_d", count: 2, cover_asset_id: "d", cover_replica_id: "rep-d",
  assets: [{ id: "d" }, { id: "e" }],
};

// Single and batch cleanup: the last shot remains in Photos without a stack.
assert.deepEqual(removeFromBursts([stack, second], new Set(["b", "c"])), [second]);
assert.deepEqual(removeFromBursts([stack, second], new Set(["a", "c", "d"])), []);
assert.equal(removeFromBursts([stack], new Set())[0], stack);

// When Core skipped a shot or retained another replica, keep displaying it.
const [partial] = removeFromBursts([stack], new Set(["b"]));
assert.deepEqual(partial.assets.map(a => a.id), ["a", "c"]);
assert.equal(partial.count, 2);
assert.equal(partial.cover_asset_id, "a");
const [withoutCover] = removeFromBursts([stack], new Set(["a"]));
assert.equal(withoutCover.cover_asset_id, "");
assert.equal(withoutCover.cover_replica_id, "");
assert.equal(stack.assets.length, 3);

const picks = { bst_a: "rep-b" };
const picked = burstWithPick(stack, picks);
assert.equal(picked.stack_id, "bst_a");
assert.equal(picked.cover_asset_id, "b");
assert.equal(picked.cover_replica_id, "rep-b");
assert.equal(stack.cover_asset_id, "a");
assert.equal(burstWithPick(partial, picks), partial);
assert.equal(burstWithPick(stack, { bst_a: "rep-d" }), stack);

const running = { status: "running" };
for (const status of ["completed", "failed", "cancelled"]) {
  const done = { status };
  assert.equal(currentJob(running, done), done);
  assert.equal(currentJob(done, running), done);
}
assert.equal(currentJob(undefined, running), running);
console.log("Burst cleanup, partial results, cover suggestions and out-of-order jobs passed");

const progress = { ...running, kind: "archive_align", processed_items: 5, updated_at: "2026-12-27T15:00:01Z" };
assert.equal(currentJob(progress, { ...progress, processed_items: 0 }), progress);
assert.equal(currentJob(progress, { ...progress, updated_at: "2026-12-27T15:00:00Z" }), progress);
assert.equal(currentJob(progress, { ...progress, status: "failed" }).status, "failed");


// A reconnect snapshot may lag the current phase or arrive after completion.
const advising = { ...running, kind: "ai_advise", updated_at: "2026-12-27T15:00:02Z", current_file: "model" };
const pendingAdvisor = { ...advising, updated_at: "2026-12-27T15:00:01Z", current_file: "preparing" };
const canceledAdvisor = { ...advising, status: "cancelled", updated_at: "2026-12-27T15:00:03Z" };
assert.equal(currentJob(advising, pendingAdvisor), advising);
assert.equal(currentJob(advising, canceledAdvisor), canceledAdvisor);
assert.equal(currentJob(canceledAdvisor, advising), canceledAdvisor);
const advisorResult = { ...canceledAdvisor, location: "bursts" };
assert.deepEqual(reconcileJobs([advisorResult], [], false), [advisorResult]);
assert.deepEqual(reconcileJobs([advising], [], true), [advising]);
assert.deepEqual(reconcileJobs([advising], [], false), []);
