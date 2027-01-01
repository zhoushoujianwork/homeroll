import assert from "node:assert/strict";
import { accepts, editStage, moveTier, setWorkspace, workspaceSelection, tierConfirmation, tierDownloadBytes } from "./tierLayout.ts";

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

const workspace = setWorkspace(initial, input);
assert.deepEqual(workspace, {
  workspace: "mac", levels: [["library"], ["mac"], ["drive", "oss"]], release: { mac: "keep" },
});
assert.equal(initial.release.mac, "90");
assert.deepEqual(setWorkspace(staged, input), workspace);
assert.deepEqual(setWorkspace(draft, input), workspace);
assert.equal(setWorkspace(initial, drive), initial);
assert.equal(setWorkspace(initial, cloud), initial);
assert.equal(setWorkspace(initial, { ...input, id: "unknown" }), initial);
assert.equal(editStage(workspace, 1, false), workspace);
assert.equal(moveTier(workspace, cloud, 1), workspace);
assert.equal(moveTier(workspace, drive, 0).workspace, "mac");
assert.deepEqual(moveTier(workspace, input, 0), setWorkspace(workspace));
assert.deepEqual(setWorkspace(workspace), { levels: [["library", "mac"], ["drive", "oss"]], release: { mac: "keep" } });
assert.deepEqual(moveTier(workspace, input, 2), editStage(peer, 1, true));
const ssd = { ...input, id: "ssd" };
const extra = { ...workspace, levels: [["library", "ssd"], ["mac"], ["drive", "oss"]] };
const automatic = { layout: extra, workspace_auto: true };
assert.equal(workspaceSelection(automatic, extra), "auto");
assert.equal(workspaceSelection(automatic, moveTier(extra, ssd, 2)), "auto");
assert.equal(workspaceSelection(automatic, setWorkspace(extra, ssd)), "manual");
assert.equal(workspaceSelection(automatic, setWorkspace(extra)), "off");
assert.equal(workspaceSelection({ layout: extra }, extra), "manual");
assert.equal(workspaceSelection({ ...automatic, workspace_auto: false }, extra), "manual");
assert.equal(workspaceSelection({ layout: initial }, initial), "unmatched");
assert.equal(workspaceSelection({ layout: initial, workspace_disabled: true }, initial), "off");
assert.equal(workspaceSelection({ layout: initial, workspace_disabled: true }, workspace), "manual");
assert.deepEqual(moveTier(extra, ssd, 1), {
  workspace: "ssd", levels: [["library", "mac"], ["ssd"], ["drive", "oss"]], release: { mac: "keep", ssd: "keep" },
});
const complex = { ...initial, levels: [["library"], ["mac", "ssd"], ["drive", "oss"]] };
assert.equal(setWorkspace(complex, input), complex);
assert.equal(setWorkspace(editStage(draft, 1, false), input).workspace, undefined);

for (const action of ["stage", "finish", "ready", "workspace_release"]) {
  const batch = { preview_id: "page1", items: [original, original, original], next_offset: 20 };
  for (const invalid of [undefined, [], [-1], [3], [1, 1], [0.5], [NaN], ["0"]]) {
    assert.equal(tierConfirmation(action, batch, false, invalid), undefined);
  }
  const selected = [2, 0];
  assert.deepEqual(tierConfirmation(action, batch, false, selected), {
    preview_id: "page1", confirm: true, selected_indices: [0, 2],
  });
  assert.deepEqual(selected, [2, 0]);
  assert.equal(tierConfirmation(action, { ...batch, preview_id: "page2" }, false), undefined);
}
for (const action of ["copy", "release"]) {
  assert.deepEqual(tierConfirmation(action, localPlan, false, [0]), { preview_id: "local", confirm: true });
}

assert.equal(tierConfirmation("workspace_release", mixedPlan, true), undefined);
assert.equal(tierConfirmation("workspace_release", mixedPlan, false, [1]), undefined);
assert.equal(tierDownloadBytes("workspace_release", mixedPlan), 256);
assert.deepEqual(tierConfirmation("workspace_release", mixedPlan, true, [1]), {
  preview_id: "mixed", selected_indices: [1], confirm: true, confirm_downloads: true,
});
