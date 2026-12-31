import assert from "node:assert/strict";
import { accepts, editStage, moveTier, tierConfirmation, tierDownloadBytes } from "./tierLayout.ts";

const input = { id: "mac", kind: "local", can_target: true, can_release: true };
const drive = { ...input, id: "drive", can_release: false };
const cloud = { ...drive, id: "oss", kind: "s3-oss" };
const photos = { ...drive, id: "library", kind: "apple-photos", can_target: false };
const initial = { levels: [["mac", "library"], ["drive", "oss"]], release: { mac: "90" } };
const draft = editStage(initial, 1, false);
assert.equal(accepts(cloud, 1, 3), false);
assert.equal(accepts(cloud, 2, 3), true);
assert.equal(moveTier(draft, cloud, 1), draft);
assert.equal(moveTier(draft, photos, 2), draft);
assert.equal(moveTier(draft, input, -1), draft);
assert.equal(moveTier(draft, input, 0), draft);
assert.deepEqual(editStage(draft, 1, true), initial);
assert.equal(editStage(draft, 0, true), draft);
assert.equal(editStage(draft, 2, true), draft);
const staged = moveTier(draft, input, 1);
assert.deepEqual(staged.levels, [["library"], ["mac"], ["drive", "oss"]]);
assert.equal(staged.release.mac, "90");
assert.equal(editStage(staged, 1, true), staged);
const peer = moveTier(staged, input, 2);
assert.deepEqual(peer.levels[2], ["drive", "oss", "mac"]);
assert.equal(peer.release.mac, undefined);
assert.equal(moveTier(peer, input, 0).release.mac, undefined);
assert.equal(initial.release.mac, "90");
assert.deepEqual(initial.levels, [["mac", "library"], ["drive", "oss"]]);

const original = { source: "/input/photo.jpg", targets: ["/archive/photo.jpg"], bytes: 256 };
const localPlan = { preview_id: "local", items: [original] };
const mixedPlan = { preview_id: "mixed", items: [original, { ...original, cloud_uri: "s3://bucket/photo.jpg" }] };
const empty = { preview_id: "", items: [], next_offset: 20 };
assert.equal(tierConfirmation("release", empty, true), undefined);
assert.equal(tierDownloadBytes("release", localPlan), undefined);
assert.equal(tierDownloadBytes("release", mixedPlan), 256);
assert.equal(tierDownloadBytes("release", { ...mixedPlan, cloud: { download_bytes: 512 } }), 512);
assert.equal(tierDownloadBytes("copy", mixedPlan), undefined);
assert.equal(tierConfirmation("release", mixedPlan, false), undefined);
assert.deepEqual(tierConfirmation("release", mixedPlan, true),
  { preview_id: "mixed", confirm: true, confirm_downloads: true });
assert.deepEqual(tierConfirmation("release", localPlan, true), { preview_id: "local", confirm: true });
assert.deepEqual(tierConfirmation("copy", mixedPlan, true), { preview_id: "mixed", confirm: true });

// Safety counts cannot create an approval, authorize a download or change the request.
const safety = {
  verified: { count: 1, bytes: 256 }, pending_cloud: { count: 1, bytes: 256 },
  missing: { count: 2, bytes: 512 }, unverified: { count: 0, bytes: 0 },
  examples: [{ source: "/fixture/retained.jpg", reason: "missing" }],
};
assert.equal(tierConfirmation("release", { ...empty, safety, preview_id: "none" }, true), undefined);
assert.equal(tierConfirmation("release", { ...mixedPlan, safety }, false), undefined);
assert.deepEqual(tierConfirmation("release", { ...mixedPlan, safety }, true),
  { preview_id: "mixed", confirm: true, confirm_downloads: true });
