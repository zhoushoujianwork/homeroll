import assert from "node:assert/strict";
import { cloudKey, emptyCloud, normalizedCloud, settingsKey } from "./archive.ts";
import {
  archivePrefixForCloud,
  defaultStorageClassLabel,
  defaultStorageClassShortLabel,
  estimateLifecycleCost,
  extractLifecycleCoverage,
  formatCNY,
  isPresetDays,
  LIFECYCLE_PRESETS,
  nextSuggestedRule,
  rulesMatchPreset,
  s3LifecycleErrorMessage,
  thumbsPrefixForCloud,
  validateLifecycleRules,
} from "./s3Lifecycle.ts";

// All presets must be valid
for (const preset of LIFECYCLE_PRESETS) {
  const result = validateLifecycleRules(preset.rules, { requireAtLeastOne: true });
  assert.equal(result.valid, true, `Preset ${preset.id} should be valid: ${result.errors.join("; ")}`);
}

// Empty rules: valid unless requireAtLeastOne is true
assert.equal(validateLifecycleRules([]).valid, true);
assert.equal(validateLifecycleRules([], { requireAtLeastOne: true }).valid, false);

// Strictly increasing days & colder storage classes
const badOrder = validateLifecycleRules([
  { after_days: 365, storage_class: "Archive" },
  { after_days: 365, storage_class: "DeepColdArchive" },
]);
assert.equal(badOrder.valid, false);

const badTierOrder = validateLifecycleRules([
  { after_days: 180, storage_class: "ColdArchive" },
  { after_days: 365, storage_class: "Archive" },
]);
assert.equal(badTierOrder.valid, false);

const dupTier = validateLifecycleRules([
  { after_days: 180, storage_class: "Archive" },
  { after_days: 730, storage_class: "Archive" },
]);
assert.equal(dupTier.valid, false);

const zeroDays = validateLifecycleRules([{ after_days: 0, storage_class: "IA" }]);
assert.equal(zeroDays.valid, false);

// Minimum billing warning when < min days
const shortCold = validateLifecycleRules([{ after_days: 90, storage_class: "ColdArchive" }]);
assert.equal(shortCold.valid, true);
assert.equal(shortCold.warnings.length, 1);

// Next suggested rule progression
assert.deepEqual(nextSuggestedRule([]), { after_days: 365, storage_class: "Archive" });
assert.deepEqual(nextSuggestedRule([{ after_days: 365, storage_class: "Archive" }]), {
  after_days: 1095,
  storage_class: "ColdArchive",
});
assert.equal(nextSuggestedRule([{ after_days: 1095, storage_class: "DeepColdArchive" }]), null);

// Prefix helpers
assert.equal(archivePrefixForCloud({ prefix: "family" }), "family/homeroll-archive");
assert.equal(thumbsPrefixForCloud({ prefix: "/family/" }), "family/homeroll-thumbs");
assert.equal(archivePrefixForCloud({ prefix: "" }), "homeroll-archive");
assert.equal(thumbsPrefixForCloud({ prefix: "" }), "homeroll-thumbs");

// Coverage extraction (nested & flat)
const nestedCov = extractLifecycleCoverage({
  bucket: "b",
  prefix: "family",
  remote_rules: [],
  coverage: {
    total_cloud_assets: 200,
    with_local_preview: 150,
    missing_preview_standard: 30,
    missing_preview_cold: 20,
    cold_archive_count: 80,
  },
});
assert.equal(nestedCov?.coveragePercent, 75);
assert.equal(nestedCov?.missing_preview_standard, 30);
assert.equal(nestedCov?.cold_archive_count, 80);

const flatCov = extractLifecycleCoverage({
  bucket: "b",
  prefix: "family",
  remote_rules: [],
  total_cloud_assets: 100,
  with_local_preview: 50,
  missing_preview_standard: 50,
  missing_preview_cold: 0,
  cold_archive_count: 10,
});
assert.equal(flatCov?.coveragePercent, 50);

// ArchiveCloud policy preservation + credential stability (cloudKey ignores policy fields)
const baseCloud = {
  ...emptyCloud,
  endpoint: "https://oss-cn-hangzhou.aliyuncs.com",
  bucket: "family-photos",
  prefix: "home",
};
const withPolicy = {
  ...baseCloud,
  default_storage_class: "auto_by_age",
  require_local_preview: true,
  upload_standard_thumbnail: true,
  lifecycle_rules: [{ after_days: 365, storage_class: "Archive" }],
};
assert.equal(cloudKey(withPolicy), cloudKey(baseCloud), "Policy edits must keep session AK/SK bound to same bucket");
const normalized = normalizedCloud(withPolicy);
assert.equal(normalized.default_storage_class, "auto_by_age");
assert.equal(normalized.require_local_preview, true);
assert.equal(normalized.upload_standard_thumbnail, true);
assert.deepEqual(normalized.lifecycle_rules, [{ after_days: 365, storage_class: "Archive" }]);

const baseDraft = {
  target_kind: "s3-oss",
  target_location: "",
  volume_name: "",
  screenshot_mode: "compress",
  screenshot_quality: 78,
  screenshot_max_edge: 1920,
  burst_mode: "best_only",
  keep_one_source: true,
  cloud: baseCloud,
};
assert.notEqual(
  settingsKey({ ...baseDraft, cloud: withPolicy }),
  settingsKey(baseDraft),
  "Policy changes must mark archive draft unsaved"
);

assert.equal(isPresetDays(30), true);
assert.equal(isPresetDays(365), true);
assert.equal(isPresetDays(90), false);
assert.match(defaultStorageClassLabel("auto_by_age"), /auto_by_age/);
assert.equal(defaultStorageClassShortLabel("DeepColdArchive"), "深度冷归档 DeepColdArchive");
assert.match(s3LifecycleErrorMessage("lifecycle preview expired"), /重新预览/);
assert.match(s3LifecycleErrorMessage("HTTP 403 AccessDenied"), /HTTP 403/);

// Cost estimation & preset matching
assert.equal(LIFECYCLE_PRESETS.length, 4);
assert.equal(rulesMatchPreset(LIFECYCLE_PRESETS[0].rules, LIFECYCLE_PRESETS[0]), true);
assert.equal(rulesMatchPreset([], LIFECYCLE_PRESETS[0]), false);

const est500 = estimateLifecycleCost(500, LIFECYCLE_PRESETS[0].rules, "Standard", true);
assert.equal(est500.targetClass, "DeepColdArchive");
assert.equal(est500.standardMonthlyCNY, 60);
assert.equal(est500.steadyMonthlyCNY, 3.75);
assert.equal(est500.savingsPercent, 94);
assert.equal(formatCNY(est500.steadyMonthlyCNY), "¥3.8");
assert.equal(formatCNY(est500.standardYearlyCNY), "¥720");
assert.equal(est500.thumbMonthlyCNY > 0 && est500.thumbMonthlyCNY < 1, true);

// Core flat preview_ready_count coverage extraction
const coreFlatCov = extractLifecycleCoverage({
  bucket: "zhoushoujianisliferecord",
  prefix: "",
  remote_rules: [],
  total_cloud_assets: 8356,
  preview_ready_count: 1953,
  missing_preview_standard_count: 0,
  missing_preview_cold_count: 6403,
});
assert.equal(coreFlatCov?.total_cloud_assets, 8356);
assert.equal(coreFlatCov?.with_local_preview, 1953);
assert.equal(coreFlatCov?.missing_preview_cold, 6403);
assert.equal(coreFlatCov?.coveragePercent, 23);

console.log("S3 lifecycle rules, validation, coverage, cost estimator and policy persistence passed");
