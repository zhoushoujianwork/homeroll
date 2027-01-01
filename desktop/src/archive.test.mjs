import assert from "node:assert/strict";
import {
  matchesRepair, repairRequest, formatBytes, formatDiskBytes, archiveAutoLabel, archiveAutoRequest, archiveSelection,
  archiveDraft, archiveElapsed, archiveError, archiveMessage, archivePacingLabel, archivePacingReasonLabel, archivePercent, archiveRequest, displayDestination, cloudKey, cloudPath, configKey, emptyCloud,
  emptyKeys, keysFor, matchingVolume, normalizedCloud, previewWrites, settings, settingsKey,
} from "./archive.ts";

assert.equal(formatBytes(29310), "29.31 KB");
assert.equal(formatBytes(999), "999 B");
assert.equal(formatBytes(1000), "1.00 KB");
assert.equal(formatDiskBytes(13067014642), "13.07 GB");
assert.equal(formatDiskBytes(1000000000000), "1.00 TB");
const drive = { name: "Backup", mount_path: "/Volumes/Backup", suggested_path: "/Volumes/Backup/HR", writable: true };
const readOnly = { name: "Protected", suggested_path: "/Volumes/Protected/HR", writable: false };
const drives = [readOnly, drive];
const local = archiveDraft(null, "/RollMori", drives);
assert.equal(local.target_location, drive.suggested_path);
assert.equal(local.target_kind, "local");
assert.equal(local.keep_one_source, true);
assert.equal(matchingVolume("/Volumes/Backup/Archive", drives), drive);
assert.equal(matchingVolume("/Volumes/Backup2/Archive", drives), undefined);
assert.equal(archiveError(local, true), "");
assert.ok(archiveError({ ...local, target_kind: "s3-oss" }, true));
assert.ok(archiveError({ ...local, target_kind: "both" }, true));

const keys = { access_key_id: "test-id", secret_access_key: "test-secret" };
const cloud = { ...emptyCloud, endpoint: " https://s3.example.test/", bucket: " test-bucket ", prefix: "/family/" };
const config = { ...local, target_location: "", volume_name: "", cloud: normalizedCloud(cloud), configured: false };
const family = archiveDraft(config, "", drives);
assert.equal(family.target_location, "", "A saved family-only setup should not auto-select a local drive");
assert.equal(archiveError(family, false), "");
assert.ok(archiveError(family, true));
assert.ok(archiveError({ ...family, target_kind: "both" }, false));
assert.equal(archiveError({ ...family, target_kind: "s3-oss" }, true), "");
assert.equal(archiveError({ ...local, target_kind: "both", cloud }, true), "");
assert.equal(cloudPath(family.cloud), "test-bucket/family/homeroll-archive/");
assert.equal(cloudPath(family.cloud, true), "test-bucket/family/homeroll-sync/devices/");
assert.equal(cloudPath({ ...family.cloud, prefix: "" }), "test-bucket/homeroll-archive/");
assert.equal(archiveDraft({ ...config, target_kind: "google-photos", target_location: "album" }, "").target_location, "");

const credentials = { destination: cloudKey(cloud), keys };
assert.deepEqual(keysFor(family.cloud, credentials), keys);
for (const changed of [{ bucket: "other" }, { path_style: true }, { endpoint: "https://example.test" }, { region: "auto" }, { prefix: "" }]) {
  assert.deepEqual(keysFor({ ...cloud, ...changed }, credentials), emptyKeys);
}
assert.deepEqual(settings({ ...family, ...keys, cloud: { ...cloud, ...keys } }), settings(family));
assert.deepEqual(archiveRequest("preview", "local", keys), { preview_id: "preview", confirm: true });
const emptyPreview = { preview_id: "manual", auto_preview_id: "auto", plans: [] };
for (const reserve of [10_000_000_000, 50_000_000_000]) {
  assert.deepEqual(archiveAutoRequest({ ...emptyPreview, ...keys }, "local", reserve),
    { enabled: true, preview_id: "auto", confirm: true, reserve_bytes: reserve });
}
for (const invalid of [null, { ...emptyPreview, trial: true }, { ...emptyPreview, auto_preview_id: " " },
  { preview_id: "manual", plans: [] }, { ...emptyPreview, plans: [{ target_kind: "s3-oss" }] }]) {
  assert.equal(archiveAutoRequest(invalid, "local", 10_000_000_000), null);
}
assert.match(archiveAutoLabel("changed"), /重新确认/);
assert.match(archiveAutoLabel("paused"), /重新确认/);
assert.match(archiveAutoLabel("low_space"), /空间/);
assert.match(archiveMessage("automatic archive preview expired or settings changed; preview again"), /重新预览/);
assert.match(archiveMessage("automatic archive failed; retrying"), /部分文件/);
assert.doesNotMatch(archiveMessage("automatic archive failed; retrying"), /本批/);
for (const mode of ["both", "s3-oss"]) {
  assert.equal(archiveAutoRequest(emptyPreview, mode, 10_000_000_000), null);
  assert.equal(archiveRequest("preview", mode, emptyKeys), null);
  assert.deepEqual(archiveRequest("preview", mode, keys), { preview_id: "preview", confirm: true, ...keys });
}

const dual = { ...local, cloud: family.cloud, target_kind: "both" };
assert.equal(configKey({ ...dual, local_archived_count: 3, volume_online: true }), settingsKey(dual));
for (const edit of [{ target_kind: "local" }, { target_location: "/new" }, { burst_mode: "all" },
  { screenshot_mode: "skip" }, { keep_one_source: false }, { cloud: { ...cloud, bucket: "new" } }]) {
  assert.notEqual(settingsKey({ ...dual, ...edit }), settingsKey(dual));
}
// Download permission must not carry over to a fresh preview or a different mode.
const pullOnly = { preview_id: "pull", pull: { count: 2 }, plans: [] };
const consented = { ...pullOnly, downloadConfirmed: true };
assert.equal(archiveSelection(pullOnly, "both").writable, true);
assert.equal(archiveSelection(pullOnly, "both").canSubmit, false);
assert.equal(archiveSelection(consented, "both").includeDownloads, true);
assert.equal(archiveSelection(consented, "both").canSubmit, true);
assert.equal(archiveSelection(consented, "local").includeDownloads, false);
assert.equal(archiveSelection(consented, "s3-oss").includeDownloads, false);
assert.equal(archiveSelection({ ...consented, trial: true }, "both").includeDownloads, false);
assert.equal(archiveSelection({ ...consented, preview_id: "" }, "both").canSubmit, false);
assert.equal(archiveSelection({ ...consented, pull: { count: 0 } }, "both").canSubmit, false);
const mixed = { ...pullOnly, plans: [{ copy_count: 1, quarantine_count: 0 }] };
assert.equal(archiveSelection(mixed, "both").canSubmit, true);
assert.equal(archiveSelection(mixed, "both").includeDownloads, false);
assert.equal(archiveSelection({ ...mixed, downloadConfirmed: true }, "both").includeDownloads, true);
assert.equal(previewWrites({ copy_count: 2, compress_count: 3, quarantine_count: 1, non_local_count: 42, skip_count: 77 }), 6);
assert.equal(displayDestination("s3+https://example.org/path/photos/%E6%97%85%E8%A1%8C/homeroll-archive"),
  "https://example.org · photos/旅行/homeroll-archive/");
assert.equal(displayDestination("/Volumes/Backup"), "/Volumes/Backup");
assert.match(archiveMessage("s3-oss: S3 archive item 2: S3 upload failed (HTTP 503)"), /HTTP 503/);
console.log("Archive destinations, previews and session credential isolation passed");

assert.deepEqual(archiveRequest("trial", "local", keys, true), {preview_id: "trial", confirm: true, trial: true});
assert.equal(archiveRequest("trial", "s3-oss", keys, true), null);
assert.equal(archiveRequest("trial", "both", keys, true), null);
assert.equal(archivePercent(0, 0, "running"), null);
assert.equal(archivePercent(0, 10, "pending"), 0);
assert.equal(archivePercent(7, 10, "running"), 70);
assert.equal(archivePercent(999, 1000, "running"), 99);
assert.equal(archivePercent(10, 10, "running"), 99);
assert.equal(archivePercent(10, 10, "completed"), 100);
assert.equal(archivePercent(6, 10, "cancelled"), 60);
assert.equal(archivePercent(10, 10, "failed"), 99);
const start = "2026-12-27T11:11:11Z";
assert.equal(archiveElapsed(start, Date.parse(start) - 1), "00:00");
assert.equal(archiveElapsed(start, Date.parse(start) + 75000), "01:15");
assert.equal(archiveElapsed(start, Date.parse(start) + 3661000), "1:01:01");

assert.equal(archivePacingReasonLabel("probing"), "探测磁盘中");
assert.equal(archivePacingReasonLabel("scaling_up"), "自动提速中");
assert.equal(archivePacingReasonLabel("optimal"), "");
assert.equal(archivePacingReasonLabel("high_load"), "高负载降速");
assert.equal(archivePacingReasonLabel("battery_saver"), "电池节能");
assert.equal(archivePacingReasonLabel("io_contention"), "磁盘拥塞降速");
assert.equal(archivePacingReasonLabel("io_error"), "遇错降速");
assert.equal(archivePacingReasonLabel("co_running"), "多任务错峰");
assert.equal(archivePacingReasonLabel(""), "");
assert.equal(archivePacingReasonLabel("unknown"), "");

assert.equal(archivePacingLabel(3, 4, "optimal"), "动态并发 3/4 路");
assert.equal(archivePacingLabel(1, 4, "high_load"), "动态并发 1/4 路 · 高负载降速");
assert.equal(archivePacingLabel(2, 2, "battery_saver"), "动态并发 2/2 路 · 电池节能");
assert.equal(archivePacingLabel(1, 2, "io_contention"), "动态并发 1/2 路 · 磁盘拥塞降速");
assert.equal(archivePacingLabel(2, 4, "probing"), "动态并发 2/4 路 · 探测磁盘中");
assert.equal(archivePacingLabel(3, 4, "scaling_up"), "动态并发 3/4 路 · 自动提速中");
assert.equal(archivePacingLabel(1, 4, "io_error"), "动态并发 1/4 路 · 遇错降速");
assert.equal(archivePacingLabel(2, 4, "co_running"), "动态并发 2/4 路 · 多任务错峰");
assert.equal(archivePacingLabel(1, 1, ""), "动态并发 1 路");
assert.equal(archivePacingLabel(0, 4, "probing"), "动态并发上限 4 路 · 探测磁盘中");
assert.equal(archivePacingLabel(0, 0, ""), "");

import { archiveSources } from "./archive.ts";
{
  const saved = {endpoint:"https://example.org", bucket:"family", prefix:"", region:"cn", path_style:false, default_storage_class:"IA"};
  const row = (prefix) => ({kind:"s3-oss", location:"s3://family/"+prefix, config_json:JSON.stringify({s3_cloud:{...saved,prefix,secret_access_key:"never"}})});
  const list = archiveSources([row(""), row("photos"), {...row("other"),location:"s3://bad"}, {...row("junk"),config_json:"{"}],saved);
  assert.equal(list.length,2);
  assert.equal(list[0].default_storage_class,"IA");
  assert.equal(list[1].prefix,"photos");
  assert.ok(!JSON.stringify(list).includes("never"));
}

import { activeRoute, flowPaths, walkthrough } from "./flowRoutes.ts";
assert.deepEqual(flowPaths("local"), ["lan","local"]);
assert.deepEqual(flowPaths("s3-oss"), ["lan","public","upload"]);
assert.deepEqual(flowPaths("both"), ["lan","local","public","upload","download"]);
assert.equal(walkthrough.at(-1), "mark");
const running = { status: "running", archive_targets: [{status:"completed",direction:"upload"},{status:"running",direction:"download"}] };
assert.equal(activeRoute(running), "download");
assert.equal(activeRoute({...running,queued:true}), undefined);
assert.equal(activeRoute({...running,status:"cancelled"}), undefined);
assert.equal(activeRoute({status:"running"}), undefined);

{
  assert.equal(archiveMessage(new Error("repair scope changed; preview again")), archiveMessage(new Error("archive preview already used; preview again")));
  const scope = { repair_source_id: "photos", repair_group: "cloud_only" };
  const destination = "/Volumes/Fixture/Archive";
  const plan = { target_kind: "local", target_location: destination, copy_count: 3, quarantine_count: 0 };
  const preview = { ...scope, preview_id: "local-only", plans: [plan] };
  assert.deepEqual(repairRequest(preview, scope, destination), { preview_id: "local-only", confirm: true });
  for (const repair_group of ["advice_mobile", "advice_panorama", "advice_other"]) {
    const selected = { ...scope, repair_group };
    const result = { ...preview, ...selected };
    assert.deepEqual(repairRequest(result, selected, destination), { preview_id: "local-only", confirm: true });
    assert.equal(repairRequest({ ...result, repair_group: "missing" }, selected, destination), null);
    assert.equal(repairRequest({ ...result, repair_source_id: "other" }, selected, destination), null);
    assert.equal(repairRequest({ ...result, pull: { count: 1 } }, selected, destination), null);
  }
  const gaps = { ...scope, repair_group: "unregistered" };
  assert.equal(repairRequest(preview, gaps, destination), null);
  assert.equal(repairRequest({ ...preview, repair_group: "missing" }, gaps, destination), null);
  assert.deepEqual(repairRequest({ ...preview, ...gaps }, gaps, destination), { preview_id: "local-only", confirm: true });
  for (const change of [
    { repair_source_id: undefined, repair_group: undefined }, // Old Core ignored both fields.
    { repair_source_id: "other" }, { repair_group: "missing" }, { plans: [] },
    { plans: [plan, plan] }, { plans: [{ ...plan, target_kind: "s3-oss" }] },
    { plans: [{ ...plan, target_location: "/different" }] },
    { pull: { count: 1 } }, { trial: true }, { auto_preview_id: "auto" },
  ]) {
    assert.equal(matchesRepair({ ...preview, ...change }, scope, destination), false);
    assert.equal(repairRequest({ ...preview, ...change }, scope, destination), null);
  }
  assert.equal(repairRequest({ ...preview, preview_id: "" }, scope, destination), null);
  assert.equal(repairRequest({ ...preview, plans: [{ ...plan, copy_count: 0 }] }, scope, destination), null);
}

// Synthetic review targets must fail before navigation or a resize in a regular app.
import { fixturePreview, dismissFixturePreview, existingFixtureDirectory } from "./quietCapture.ts";
for (const target of ["plan_coverage", "plan_repair", "plan_existing", "plan_workspace", "plan_stage", "plan_finish", "timeline_pending", "timeline_ready", "timeline_review", "timeline_batch", "timeline_poster", "timeline_recycle", "dedupe_batch"]) {
  assert.throws(() => fixturePreview(target, false), /hidden fixture/);
  assert.equal(fixturePreview(target, true), target);
}
assert.equal(fixturePreview("plan", false), undefined);
const actions = [];
globalThis.document = { querySelector: selector => ({ click: () => actions.push(selector) }) };
try {
  dismissFixturePreview();
} finally {
  delete globalThis.document;
}
assert.deepEqual(actions, [
  "dialog.archive-repair[open] [data-repair-cancel]",
  "dialog.existing-backup[open] [data-existing-close]",
  "dialog.batch-restore[open] [data-batch-cancel]",
  "button[data-tier-back]",
  "dialog[open] [data-workspace-close]",
]);

assert.equal(existingFixtureDirectory("/private/tmp/hr-hidden-123/Archive"), "/private/tmp/hr-hidden-123/Existing");
for (const root of ["/Volumes/Backup/Archive", "/tmp/hr-hidden-a/../Archive", "", "/tmp/Archive"]) {
  assert.throws(() => existingFixtureDirectory(root));
}
import { existingPreviewMatches, existingTaskMatches } from "./existingBackup.ts";
{
  const file = { asset_id: "item", source_path: "/input/a", backup_path: "/old/b", bytes: 1024 };
  const data = { source_id: "input", root: "/old", checked: 2, unmatched: 1, deferred: 3, skipped: 0,
    preview_id: "once", items: [file] };
  const valid = changes => existingPreviewMatches({ ...data, ...changes }, "input", "/old/");
  assert.ok(valid({}));
  assert.ok(valid({ checked: 1, items: [], preview_id: "" }));
  for (const changes of [{ source_id: "other" }, { root: "/else" }, { checked: 3 }, { deferred: -1 },
    { items: [file, file], checked: 3 }, { preview_id: "" }, { items: [{ ...file, bytes: -5 }] },
    { items: [{ ...file, backup_path: file.source_path }] }]) assert.equal(valid(changes), false);
}

// Restoring a paused check must never expose a mismatched approval token.
{
  const task = { task_id: "review", source_id: "camera", root: "/old", state: "paused",
    matched: 1, total: 3, read_bytes: 12345, reused: 1 };
  const preview = { source_id: "camera", root: "/old", checked: 3, unmatched: 2, deferred: 1, skipped: 0,
    preview_id: "token", items: [{ asset_id: "a", source_path: "/input/a", backup_path: "/old/a", bytes: 55000000 }] };
  const valid = changes => existingTaskMatches({ ...task, ...changes }, "camera", "review");
  assert.ok(existingTaskMatches({ state: "idle" }, "camera"));
  assert.ok(valid({}));
  assert.ok(valid({ state: "completed", preview }));
  for (const changes of [{ source_id: "phone" }, { task_id: "other" }, { state: "other" },
    { read_bytes: -1 }, { preview }, { state: "completed" }, { state: "completed", preview, matched: 0 },
    { state: "completed", preview: { ...preview, root: "/other" } },
    { state: "completed", preview: { ...preview, preview_id: "" } }]) assert.equal(valid(changes), false);
}
