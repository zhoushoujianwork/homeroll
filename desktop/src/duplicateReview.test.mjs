import assert from "node:assert/strict";
import { burstItem, selectedCopy, exactPreview } from "./duplicateReview.ts";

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
