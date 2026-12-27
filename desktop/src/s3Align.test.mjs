import assert from "node:assert/strict";
import { emptyCloud, emptyKeys } from "./archive.ts";
import {
  canPreviewS3Align,
  exactMatchedCount,
  isColdStorageClass,
  s3AlignApplyCount,
  s3AlignErrorMessage,
  s3MatchMethodLabel,
  sortedStorageClasses,
  storageClassMeta,
} from "./s3Align.ts";

// Cold storage detection
assert.equal(isColdStorageClass("Archive"), true);
assert.equal(isColdStorageClass("ColdArchive"), true);
assert.equal(isColdStorageClass("DeepColdArchive"), true);
assert.equal(isColdStorageClass("GLACIER"), true);
assert.equal(isColdStorageClass("DEEP_ARCHIVE"), true);
assert.equal(isColdStorageClass("Standard"), false);
assert.equal(isColdStorageClass("IA"), false);

// StorageClass labels and tones
assert.equal(storageClassMeta("Archive").isCold, true);
assert.equal(storageClassMeta("Archive").tone, "warn");
assert.match(storageClassMeta("Archive").label, /Archive/);
assert.match(storageClassMeta("ColdArchive").label, /ColdArchive/);
assert.equal(storageClassMeta("Standard").tone, "subtle");
assert.equal(storageClassMeta("IA").tone, "info");

// Sorting storage classes by count descending and filtering zero entries
const sorted = sortedStorageClasses({
  Standard: 50,
  Archive: 3240,
  ColdArchive: 120,
  IA: 0,
});
assert.deepEqual(
  sorted.map((s) => [s.storageClass, s.count, s.isCold]),
  [
    ["Archive", 3240, true],
    ["ColdArchive", 120, true],
    ["Standard", 50, false],
  ]
);

// Prerequisite gating for preview button
const validCloud = {
  ...emptyCloud,
  endpoint: "https://oss-cn-hangzhou.aliyuncs.com",
  bucket: "family-archive",
};
const validKeys = { access_key_id: "LTAI_test", secret_access_key: "secret_test" };
assert.equal(canPreviewS3Align(emptyCloud, validKeys), false);
assert.equal(canPreviewS3Align(validCloud, emptyKeys), false);
assert.equal(canPreviewS3Align(validCloud, { access_key_id: "LTAI", secret_access_key: "" }), false);
assert.equal(canPreviewS3Align(validCloud, validKeys), true);

// Exact match & apply counts
const report = {
  matched_exact_md5: 120,
  matched_homeroll_key: 30,
  matched_multipart_name_size: 12,
  cloud_only_count: 45,
};
assert.equal(exactMatchedCount(report), 150);
assert.deepEqual(s3AlignApplyCount(report, { includeMultipart: true, indexCloudOnly: true }), {
  archiveMatches: 162,
  cloudOnly: 45,
  totalWrites: 207,
});
assert.deepEqual(s3AlignApplyCount(report, { includeMultipart: false, indexCloudOnly: false }), {
  archiveMatches: 150,
  cloudOnly: 0,
  totalWrites: 150,
});

// Match method labels
assert.equal(s3MatchMethodLabel("exact_md5").tone, "ok");
assert.equal(s3MatchMethodLabel("homeroll_sha16").tone, "ok");
assert.equal(s3MatchMethodLabel("multipart_name_size").tone, "info");
assert.equal(s3MatchMethodLabel("cloud_only").tone, "subtle");

// Error translations
assert.match(s3AlignErrorMessage(new Error("align preview expired")), /过期/);
assert.match(s3AlignErrorMessage(new Error("S3 HTTP 403 AccessDenied")), /HTTP 403/);
assert.match(s3AlignErrorMessage(new Error("S3 credentials are required")), /密钥/);

console.log("S3 / OSS alignment helpers passed");
