import assert from "node:assert/strict";
import {
  budgetBytesToMB,
  canAttemptMediaPreview,
  cloudPlaceholderState,
  cloudPreviewBudgetPercent,
  cloudTierShortLabel,
  extractMediaExt,
  formatCloudPreviewSummary,
  hasLocalCompanionOrigin,
  isS3URI,
  isWarmupPreviewJob,
  parseRestoreStatus,
  originalPending,
  originalStatusLabel,
  restoreChoice,
  restorePreferences,
  restoreSummary,
  restoreWarnings,
  restoreResultMessage,
  mobilePreviewSyncRequest,
  mobilePreviewTarget,
  publishablePlan,
  restoreTierLabel,
} from "./cloudPreview.ts";

assert.equal(isS3URI("s3://bucket/photo.jpg"), true);
assert.equal(isS3URI("S3://bucket/photo.arw"), true);
assert.equal(isS3URI("/Users/me/photo.jpg"), false);
assert.equal(isS3URI("apple-photos://abc"), false);
assert.equal(isS3URI(""), false);

assert.equal(parseRestoreStatus(""), "none");
assert.equal(parseRestoreStatus('ongoing-request="true"'), "in_progress");
assert.equal(
  parseRestoreStatus('ongoing-request="false", expiry-date="Fri, 01 Jan 2027 00:00:00 GMT"'),
  "restored"
);
assert.equal(parseRestoreStatus("in_progress"), "in_progress");
assert.equal(parseRestoreStatus("restored"), "restored");

// Local file previewability
assert.equal(
  canAttemptMediaPreview({ uri: "/Users/me/a.jpg", name: "a.jpg", mediaType: "photo" }),
  true
);
assert.equal(
  canAttemptMediaPreview({ uri: "/Users/me/a.txt", name: "a.txt", mediaType: "other" }),
  false
);
// Apple photos uses native bridge, not HTTP media endpoint
assert.equal(
  canAttemptMediaPreview({ uri: "apple-photos://id1", name: "a.jpg", mediaType: "photo" }),
  false
);

// Newly indexed originals retain all cloud traffic and restore gates.
for (const [ext, mediaType] of [["MTS", "video"], ["WMV", "video"], ["INSP", "panorama360"]]) {
  const name = "camera." + ext;
  const item = { uri: "s3://bucket/" + name, name, mediaType, cloudPreviewEnabled: true };
  assert.equal(canAttemptMediaPreview({ uri: "/tmp/" + name }), true);
  assert.equal(canAttemptMediaPreview({ ...item, cloudPreviewEnabled: false }), false);
  const cold = { ...item, storageClass: "DeepColdArchive" };
  assert.equal(canAttemptMediaPreview(cold), false);
  assert.equal(canAttemptMediaPreview({ ...cold, restoreStatus: "in_progress" }), false);
  assert.equal(canAttemptMediaPreview({ ...cold, previewCached: true }), true);
  assert.equal(cloudPlaceholderState(cold).tone, "cold");
  assert.ok(cloudPlaceholderState(cold).subLabel.includes(ext));
}

// S3 cold archive: NEVER attempt without previewCached or restored or local companion
assert.equal(
  canAttemptMediaPreview({
    uri: "s3://bucket/2021/DSC0001.ARW",
    name: "DSC0001.ARW",
    mediaType: "raw",
    storageClass: "DeepColdArchive",
    previewCached: false,
    cloudPreviewEnabled: true,
  }),
  false
);
// S3 cold archive WITH local preview cached: MUST render real crisp image
assert.equal(
  canAttemptMediaPreview({
    uri: "s3://bucket/2021/DSC0001.ARW",
    name: "DSC0001.ARW",
    mediaType: "raw",
    storageClass: "DeepColdArchive",
    previewCached: true,
    cloudPreviewEnabled: false,
  }),
  true
);
// S3 cold archive WITH paired local companion: allowed
assert.equal(
  canAttemptMediaPreview({
    uri: "s3://bucket/2021/DSC0001.JPG",
    name: "DSC0001.JPG",
    mediaType: "photo",
    storageClass: "ColdArchive",
    previewCached: false,
    cloudPreviewEnabled: false,
    hasLocalCompanion: true,
  }),
  true
);
// S3 Standard: blocked when cloudPreviewEnabled is false, allowed when true
assert.equal(
  canAttemptMediaPreview({
    uri: "s3://bucket/2025/IMG_1.JPG",
    name: "IMG_1.JPG",
    mediaType: "photo",
    storageClass: "Standard",
    previewCached: false,
    cloudPreviewEnabled: false,
  }),
  false
);
assert.equal(
  canAttemptMediaPreview({
    uri: "s3://bucket/2025/IMG_1.JPG",
    name: "IMG_1.JPG",
    mediaType: "photo",
    storageClass: "Standard",
    previewCached: false,
    cloudPreviewEnabled: true,
  }),
  true
);
// Restored cold archive with preview enabled: allowed
assert.equal(
  canAttemptMediaPreview({
    uri: "s3://bucket/2021/DSC0001.JPG",
    name: "DSC0001.JPG",
    mediaType: "photo",
    storageClass: "Archive",
    restoreStatus: 'ongoing-request="false"',
    previewCached: false,
    cloudPreviewEnabled: true,
  }),
  true
);

// Placeholders
assert.equal(cloudPlaceholderState({ uri: "/local/photo.jpg", name: "photo.jpg" }), null);

const deepCold = cloudPlaceholderState({
  uri: "s3://b/DSC001.ARW",
  name: "DSC001.ARW",
  mediaType: "raw",
  storageClass: "DeepColdArchive",
});
assert.equal(deepCold?.stateLabel, "深度冷归档 · 未解冻");
assert.equal(deepCold?.subLabel, "ARW · 仅元数据");
assert.equal(deepCold?.tone, "cold");
assert.equal(deepCold?.canRestore, true);

const deepRestoring = cloudPlaceholderState({
  uri: "s3://b/DSC001.ARW",
  name: "DSC001.ARW",
  storageClass: "DeepColdArchive",
  restoreStatus: 'ongoing-request="true"',
});
assert.equal(deepRestoring?.stateLabel, "深度冷归档 · 解冻中…");
assert.equal(deepRestoring?.tone, "restoring");
assert.equal(deepRestoring?.canRestore, false);

const coldArchive = cloudPlaceholderState({
  uri: "s3://b/IMG_1.HEIC",
  name: "IMG_1.HEIC",
  storageClass: "ColdArchive",
});
assert.equal(coldArchive?.stateLabel, "冷归档 · 未解冻");
assert.equal(coldArchive?.subLabel, "HEIC · 仅元数据");

const archive = cloudPlaceholderState({
  uri: "s3://b/IMG_2.JPG",
  name: "IMG_2.JPG",
  storageClass: "Archive",
});
assert.equal(archive?.stateLabel, "归档存储 · 未解冻");

const standardPaused = cloudPlaceholderState({
  uri: "s3://b/IMG_3.JPG",
  name: "IMG_3.JPG",
  storageClass: "Standard",
  cloudPreviewEnabled: false,
});
assert.equal(standardPaused?.stateLabel, "云端原片 · 按需预览");
assert.equal(standardPaused?.subLabel, "JPG · 已省流暂停");
assert.equal(standardPaused?.isCold, false);
assert.equal(standardPaused?.canRestore, false);

// Budget & Summary formatting
assert.equal(budgetBytesToMB(50 * 1024 * 1024), 50);
assert.equal(budgetBytesToMB(0), 50);
assert.equal(
  cloudPreviewBudgetPercent({
    enabled: true,
    has_session_keys: true,
    budget_bytes: 50 * 1024 * 1024,
    bytes_downloaded: 25 * 1024 * 1024,
    fetched_count: 100,
    cache_hits: 50,
    blocked_cold_count: 10,
    local_cache_count: 150,
    local_cache_bytes: 5 * 1024 * 1024,
  }),
  50
);
assert.equal(formatCloudPreviewSummary(null), "云端按需预览：已关闭（0 流量）");
assert.match(
  formatCloudPreviewSummary({
    enabled: false,
    has_session_keys: false,
    budget_bytes: 50 * 1024 * 1024,
    bytes_downloaded: 0,
    fetched_count: 0,
    cache_hits: 0,
    blocked_cold_count: 0,
    local_cache_count: 42,
    local_cache_bytes: 1_500_000,
  }),
  /云端按需预览：已关闭（0 流量）.*本地缓存 42 张/
);
assert.match(
  formatCloudPreviewSummary({
    enabled: true,
    has_session_keys: true,
    budget_bytes: 50 * 1024 * 1024,
    bytes_downloaded: 10 * 1024 * 1024,
    fetched_count: 320,
    cache_hits: 18,
    blocked_cold_count: 5,
    local_cache_count: 320,
    local_cache_bytes: 10 * 1024 * 1024,
  }),
  /已开启 · 本次流量 10\.0 MB \/ 50\.0 MB · 本地缓存 320 张/
);

assert.equal(hasLocalCompanionOrigin({ canonical_uri: "s3://b/a.jpg", origins: [{ source_id: "1", source_name: "OSS", source_kind: "s3-oss" }] }), false);
assert.equal(hasLocalCompanionOrigin({ canonical_uri: "s3://b/a.jpg", origins: [{ source_id: "1", source_name: "OSS", source_kind: "s3-oss" }, { source_id: "2", source_name: "Mac", source_kind: "local" }] }), true);
assert.equal(extractMediaExt("photo.heic", "", "photo"), "HEIC");
assert.equal(cloudTierShortLabel("IA"), "低频存储");
const offer = { count: 1, days: 3, estimated_hours: "48h", total_bytes: 1048576, preview_id: "p", library_path: "/originals" };
const retrieve = { ...offer, count: 0, library_only: true };
assert.deepEqual(restoreChoice(offer, "none", true), { save: true, libraryOnly: false, available: true, canConfirm: true });
assert.equal(restoreChoice(offer, "none", false).save, false);
assert.equal(restoreChoice({ ...offer, count: 2 }, "none", true).canConfirm, false);
assert.match(restoreResultMessage({ requested_count: 1, library_queued: false, errors: ["queue"] }).message, /已提交解冻/);
assert.equal(restoreChoice({ ...offer, library_path: "" }, "none", true).save, false);
assert.equal(restoreChoice({ ...offer, preview_id: "" }, "none", true).canConfirm, false);
for (const phase of ["restored", "in_progress"]) {
  assert.equal(restoreChoice(offer, phase, true).canConfirm, false);
  assert.equal(restoreChoice(retrieve, phase, false).canConfirm, true);
  assert.equal(restoreChoice(retrieve, phase, false).save, true);
  assert.equal(restoreChoice({ ...retrieve, library_path: " " }, phase, true).canConfirm, false);
}
assert.equal(restoreSummary(retrieve, 0, true), "仅取回原片 · 1.0 MB · 取回和流量可能收费");
assert.match(restoreSummary(offer, 0, true), /解冻后保留 3 天.*48h.*取回和流量可能收费/);
for (const state of ["waiting", "downloading", "saved", "cancelled", "failed"]) {
  assert.ok(originalStatusLabel(state));
  assert.equal(originalPending(state), ["waiting", "downloading"].includes(state));
}
assert.equal(originalStatusLabel("none"), "");
assert.equal(restoreResultMessage({ requested_count: 0, already_restored_count: 0, library_queued: true }).failed, false);
assert.equal(restoreResultMessage({ library_queued: true, errors: ["denied"] }).failed, true);
assert.deepEqual(restorePreferences(), { restoreDays: 1, restoreTier: "Standard" });
assert.deepEqual(restorePreferences(30, "invalid"), restorePreferences());
assert.deepEqual(restorePreferences(3, "Bulk"), { restoreDays: 3, restoreTier: "Bulk" });
assert.deepEqual(restorePreferences(7, "Expedited"), { restoreDays: 7, restoreTier: "Expedited" });
assert.equal(restoreSummary({ count: 1, days: 3, estimated_hours: "48h", total_bytes: 1048576 }),
  "解冻后保留 3 天 · 预计等待 48h · 1.0 MB · 可能收费");
assert.equal(restoreSummary({ count: 2, days: 1 }, 1024), "2 项 · 解冻后保留 1 天 · 1.0 KB · 可能收费");
assert.deepEqual(restoreWarnings(["解冻冷归档原图将产生取回费用及临时可读副本存储费用，请在确认后提交。", "特殊提示"]), ["特殊提示"]);
assert.deepEqual(restoreWarnings(null), []);
assert.equal(isWarmupPreviewJob({ kind: "s3_preview_warmup" }), true);
assert.equal(isWarmupPreviewJob({ kind: "warmup_previews" }), true);
assert.equal(isWarmupPreviewJob({ kind: "s3_warmup_previews" }), true);
assert.equal(isWarmupPreviewJob({ kind: "archive_align" }), false);
assert.match(restoreTierLabel("Standard"), /Standard/);

console.log("Cloud preview helpers and cold-archive placeholder logic passed");

const plan = { state: "ready", target: "photos/a", generated: 7, bytes: 90, plan_id: "p" };
assert.equal(publishablePlan(plan, "photos/a"), "p");
assert.equal(publishablePlan(plan, "photos/b"), null);
for (const patch of [{ state: "publishing" }, { state: "failed" }, { generated: 0 }, { bytes: 0 }, { plan_id: "" }]) {
  assert.equal(publishablePlan({ ...plan, ...patch }, "photos/a"), null);
}
const restore = { requested_count: 0, already_restored_count: 0, errors: null };
assert.equal(restoreResultMessage(restore).failed, true);
assert.equal(restoreResultMessage({ ...restore, requested_count: 1 }).failed, false);
assert.equal(restoreResultMessage({ ...restore, already_restored_count: 2 }).failed, false);
for (const requested_count of [0, 1]) {
  const message = restoreResultMessage({ ...restore, requested_count, errors: ["HTTP 403"] });
  assert.equal(message.failed, true);
  assert.match(message.message, /HTTP 403/);
}

const target = mobilePreviewTarget({ bucket: " photos ", prefix: "/My Path/旅行/" });
assert.equal(target, "photos/My Path/旅行");
assert.equal(mobilePreviewTarget({ bucket: "photos", prefix: "/" }), "photos");
assert.equal(mobilePreviewTarget({ bucket: "", prefix: "sub" }), "");
assert.deepEqual(mobilePreviewSyncRequest(target, true, true), { publish_when_ready: true, target });
assert.equal(mobilePreviewSyncRequest(target, false, true), null);
assert.equal(mobilePreviewSyncRequest(target, true, false), null);
assert.equal(mobilePreviewSyncRequest("", true, true), null);
