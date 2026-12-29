import assert from "node:assert/strict";
import {
  buildPolicyKeepOverrides,
  computeControlledSelectionStats,
  dedupeCategoryMeta,
  filterExactClustersBySource,
  pickKeepReplicaForCluster,
  insightPage,
  insightPageSize,
} from "./dedupePolicy.ts";
import { translate } from "./i18n.ts";

function makeReplica(overrides) {
  return {
    id: "rep-1",
    asset_id: "asset-1",
    source_id: "src-a",
    uri: "/Users/mikas/Pictures/2025/IMG_0001.JPG",
    original_name: "IMG_0001.JPG",
    size_bytes: 2_000_000,
    sha256: "abc123",
    width: 4000,
    height: 3000,
    quality_score: 90,
    status: "active",
    ...overrides,
  };
}

const cluster1 = {
  sha256: "hash-1",
  asset_id: "asset-1",
  canonical_replica_id: "r1",
  replica_count: 3,
  reclaimable_bytes: 4_500_000,
  replicas: [
    makeReplica({
      id: "r1",
      source_id: "src-a",
      uri: "/Users/mikas/Pictures/Trips/2025/Kyoto/IMG_0001.JPG",
      size_bytes: 2_000_000,
      width: 3000,
      height: 2000,
      quality_score: 85,
    }),
    makeReplica({
      id: "r2",
      source_id: "src-b",
      uri: "/Volumes/SSD/IMG_0001.JPG",
      size_bytes: 2_500_000,
      width: 4000,
      height: 3000,
      quality_score: 95,
    }),
    makeReplica({
      id: "r3",
      source_id: "src-b",
      uri: "/Volumes/SSD/Backup/Deep/Folder/IMG_0001.JPG",
      size_bytes: 3_000_000,
      width: 4000,
      height: 3000,
      quality_score: 95,
    }),
  ],
};

const cluster2 = {
  sha256: "hash-2",
  asset_id: "asset-2",
  canonical_replica_id: "r4",
  replica_count: 2,
  reclaimable_bytes: 1_200_000,
  replicas: [
    makeReplica({
      id: "r4",
      asset_id: "asset-2",
      source_id: "src-a",
      uri: "/Users/mikas/Desktop/copy/IMG_0002.JPG",
      size_bytes: 1_200_000,
      width: 2000,
      height: 1500,
      quality_score: 80,
    }),
    makeReplica({
      id: "r5",
      asset_id: "asset-2",
      source_id: "src-a",
      uri: "/Users/mikas/IMG_0002.JPG",
      size_bytes: 1_200_000,
      width: 4000,
      height: 3000,
      quality_score: 80,
    }),
  ],
};

// 1. "auto" policy
assert.equal(pickKeepReplicaForCluster(cluster1, "auto", ""), "r1");
assert.equal(
  pickKeepReplicaForCluster({ ...cluster1, canonical_replica_id: "" }, "auto", ""),
  "r1"
);
assert.equal(
  pickKeepReplicaForCluster({ ...cluster1, canonical_replica_id: "", replicas: [] }, "auto", ""),
  ""
);

// 2. "prefer_source" policy: picks highest quality_score then size_bytes inside targetSourceId
assert.equal(pickKeepReplicaForCluster(cluster1, "prefer_source", "src-b"), "r3");
assert.equal(pickKeepReplicaForCluster(cluster1, "prefer_source", "src-a"), "r1");
// Fallback to canonical when source has no replica or targetSourceId is empty
assert.equal(pickKeepReplicaForCluster(cluster1, "prefer_source", "src-missing"), "r1");
assert.equal(pickKeepReplicaForCluster(cluster1, "prefer_source", ""), "r1");

// 3. "clean_source" policy: picks best replica outside targetSourceId so targetSourceId copies can be trashed
assert.equal(pickKeepReplicaForCluster(cluster1, "clean_source", "src-b"), "r1");
assert.equal(pickKeepReplicaForCluster(cluster1, "clean_source", "src-a"), "r3");
// Fallback to canonical when ALL replicas belong to targetSourceId
assert.equal(pickKeepReplicaForCluster(cluster2, "clean_source", "src-a"), "r4");
assert.equal(pickKeepReplicaForCluster(cluster1, "clean_source", ""), "r1");

// 4. "highest_quality" policy: quality_score DESC -> pixels DESC -> size_bytes DESC -> id ASC
assert.equal(pickKeepReplicaForCluster(cluster1, "highest_quality", ""), "r3");
assert.equal(pickKeepReplicaForCluster(cluster2, "highest_quality", ""), "r5");

// Tie-breaker by id ASC when quality, pixels, size are identical
const tieCluster = {
  ...cluster2,
  canonical_replica_id: "z-rep",
  replicas: [
    makeReplica({ id: "z-rep", quality_score: 90, width: 1000, height: 1000, size_bytes: 500 }),
    makeReplica({ id: "a-rep", quality_score: 90, width: 1000, height: 1000, size_bytes: 500 }),
  ],
};
assert.equal(pickKeepReplicaForCluster(tieCluster, "highest_quality", ""), "a-rep");

// 5. "shortest_path" policy: depth ASC -> uri.length ASC -> quality_score DESC
assert.equal(pickKeepReplicaForCluster(cluster1, "shortest_path", ""), "r2");
assert.equal(pickKeepReplicaForCluster(cluster2, "shortest_path", ""), "r5");

const sameDepthCluster = {
  ...cluster2,
  canonical_replica_id: "long",
  replicas: [
    makeReplica({ id: "long", uri: "/a/b/very-long-name.jpg", quality_score: 99 }),
    makeReplica({ id: "short", uri: "/a/b/x.jpg", quality_score: 70 }),
  ],
};
assert.equal(pickKeepReplicaForCluster(sameDepthCluster, "shortest_path", ""), "short");

// 6. buildPolicyKeepOverrides
const overrides = buildPolicyKeepOverrides([cluster1, cluster2], "shortest_path", "");
assert.deepEqual(overrides, {
  "asset-1": "r2",
  "asset-2": "r5",
});

const cleanOverrides = buildPolicyKeepOverrides([cluster1, cluster2], "clean_source", "src-a");
assert.deepEqual(cleanOverrides, {
  "asset-1": "r3",
  "asset-2": "r4", // fallback to canonical since all cluster2 replicas are in src-a
});

// 7. filterExactClustersBySource
assert.equal(filterExactClustersBySource([cluster1, cluster2], "").length, 2);
assert.deepEqual(
  filterExactClustersBySource([cluster1, cluster2], "src-b").map((c) => c.asset_id),
  ["asset-1"]
);
assert.deepEqual(
  filterExactClustersBySource([cluster1, cluster2], "src-a").map((c) => c.asset_id),
  ["asset-1", "asset-2"]
);
assert.equal(filterExactClustersBySource([cluster1, cluster2], "src-none").length, 0);

// 8. computeControlledSelectionStats
const statsAll = computeControlledSelectionStats([cluster1, cluster2], {}, new Set());
assert.deepEqual(statsAll, {
  activeGroups: 2,
  skippedGroups: 0,
  trashableCopies: 3, // r2+r3 from cluster1, r5 from cluster2
  reclaimableBytes: 2_500_000 + 3_000_000 + 1_200_000,
});

const statsWithOverridesAndSkip = computeControlledSelectionStats(
  [cluster1, cluster2],
  { "asset-1": "r3" },
  new Set(["asset-2"])
);
assert.deepEqual(statsWithOverridesAndSkip, {
  activeGroups: 1,
  skippedGroups: 1,
  trashableCopies: 2, // r1+r2
  reclaimableBytes: 2_000_000 + 2_500_000,
});

// Stale override falls back safely to canonical
const statsStaleOverride = computeControlledSelectionStats(
  [cluster2],
  { "asset-2": "non-existent" },
  new Set()
);
assert.deepEqual(statsStaleOverride, {
  activeGroups: 1,
  skippedGroups: 0,
  trashableCopies: 1,
  reclaimableBytes: 1_200_000,
});

// 9. dedupeCategoryMeta colors, tones, and English translations
const expectedColors = {
  reclaimable_local: "#ff9f0a",
  cloud_backed_up: "#30d158",
  photos_library: "#ff375f",
  cloud_intra_dup: "#0a84ff",
  sequence_frames: "#bf5af2",
  same_path_overlap: "#8e8e93",
};
for (const [key, expectedColor] of Object.entries(expectedColors)) {
  const meta = dedupeCategoryMeta(key);
  assert.equal(meta.color, expectedColor, `Color mismatch for ${key}`);
  assert.ok(meta.label.length > 0);
  assert.ok(meta.shortLabel.length > 0);
  assert.ok(meta.guidance.length > 0);
  assert.notEqual(translate("en", meta.label), meta.label, `Missing EN label for ${key}`);
  assert.notEqual(translate("en", meta.shortLabel), meta.shortLabel, `Missing EN shortLabel for ${key}`);
  assert.notEqual(translate("en", meta.guidance), meta.guidance, `Missing EN guidance for ${key}`);
}
for (const [key, label] of [["cloud_backed_up", "本地与云端"], ["cloud_intra_dup", "云端多路径"]]) {
  const meta = dedupeCategoryMeta(key);
  assert.equal(meta.shortLabel, label);
  assert.match(meta.guidance, /只读/);
  assert.doesNotMatch(meta.guidance, /同一云端存储桶|健康的双份异地备份|相同哈希对象/);
  assert.match(translate("en", meta.guidance), /read-only/i);
}
assert.equal(translate("en", "第 {0}–{1} 组，共 {2} 组", 401, 414, 414), "Groups 401–414 of 414");
const category = "cloud_intra_dup";
const breakdown = { categories: [
  { key: category, groups: 414 },
  { key: "cloud_backed_up", groups: 1917 },
  { key: "sequence_frames", groups: 78 },
  { key: "reclaimable_local", groups: 12 },
] };
const first = { category, breakdown, insights: Array(80), offset: 0, limit: insightPageSize };
assert.deepEqual(insightPage(first, category),
  { total: 414, offset: 0, count: 80, limit: 80, last: 400, supported: true });
assert.deepEqual(insightPage({ ...first, offset: 400, insights: Array(14) }, category),
  { total: 414, offset: 400, count: 14, limit: 80, last: 400, supported: true });
assert.equal(insightPage({ ...first, category: "" }, "").total, 2409);
assert.equal(insightPage(first, "unknown").last, 0);
assert.equal(insightPage({ ...first, offset: 400,
  breakdown: { categories: [{ key: category, groups: 160 }] } }, category).last, 80);
for (const key of ["offset", "limit", "category"]) {
  const oldCore = insightPage({ ...first, [key]: undefined }, category);
  assert.equal(oldCore.supported, false);
  assert.equal(oldCore.last, 0);
}
assert.equal(
  translate("zh-CN", "额外索引记录 {0} 条 · 估算大小 {1}，不代表可释放空间", 441, "739 MB"),
  "额外索引记录 441 条 · 估算大小 739 MB，不代表可释放空间"
);

const fallbackMeta = dedupeCategoryMeta("unknown_future_category");
assert.equal(fallbackMeta.color, "#8e8e93");
assert.equal(fallbackMeta.tone, "subtle");
assert.notEqual(translate("en", fallbackMeta.label), fallbackMeta.label);
assert.notEqual(translate("en", fallbackMeta.shortLabel), fallbackMeta.shortLabel);
assert.notEqual(translate("en", fallbackMeta.guidance), fallbackMeta.guidance);

console.log("dedupePolicy tests passed");
