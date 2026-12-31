import assert from "node:assert/strict";
import {
  buildSourcesBoardSummary,
  exactReviewState,
  formatPercent1,
  formatSourceChipTooltip,
  formatSourceStatsTooltip,
  sortAndFilterBoardRows,
  summarizeSourceStats,
} from "./sourceStats.ts";
import { translate } from "./i18n.ts";

const zhTr = (text, ...args) => translate("zh-CN", text, ...args);
const enTr = (text, ...args) => translate("en", text, ...args);

// 1. Missing / undefined / null stats
for (const input of [undefined, null]) {
  assert.deepEqual(summarizeSourceStats(input), {
    hasStats: false,
    totalItems: 0,
    uniqueAssets: 0,
    contributedAssets: 0,
    duplicateItems: 0,
    exclusiveAssets: 0,
    crossSourceOverlap: 0,
    intraSourceDuplicates: 0,
    totalBytes: 0,
    contributionPercent: 0,
    duplicatePercent: 0,
  });
}
assert.equal(formatSourceStatsTooltip(summarizeSourceStats(undefined), zhTr), "");

// 2. 100% new source (Apple Photos)
const appleView = summarizeSourceStats({
  total_items: 1471,
  unique_assets: 1471,
  contributed_assets: 1471,
  duplicate_items: 0,
  exclusive_assets: 1471,
  total_bytes: 5_242_880_000,
});
assert.deepEqual(appleView, {
  hasStats: true,
  totalItems: 1471,
  uniqueAssets: 1471,
  contributedAssets: 1471,
  duplicateItems: 0,
  exclusiveAssets: 1471,
  crossSourceOverlap: 0,
  intraSourceDuplicates: 0,
  totalBytes: 5_242_880_000,
  contributionPercent: 100,
  duplicatePercent: 0,
});
assert.equal(
  formatSourceStatsTooltip(appleView, zhTr),
  "所有数据 1,471 项 · 新增贡献 1,471 张（100%） · 仅此源独有 1,471 张"
);
assert.equal(
  formatSourceStatsTooltip(appleView, enTr),
  "Total 1,471 items · New +1,471 (100%) · Exclusive to this source 1,471"
);

// 3. Mixed source (Aliyun OSS)
const ossView = summarizeSourceStats({
  total_items: 8777,
  unique_assets: 8356,
  contributed_assets: 6403,
  duplicate_items: 2374,
  exclusive_assets: 6403,
  total_bytes: 34_896_609_280,
});
assert.deepEqual(ossView, {
  hasStats: true,
  totalItems: 8777,
  uniqueAssets: 8356,
  contributedAssets: 6403,
  duplicateItems: 2374,
  exclusiveAssets: 6403,
  crossSourceOverlap: 1953,
  intraSourceDuplicates: 421,
  totalBytes: 34_896_609_280,
  contributionPercent: 73,
  duplicatePercent: 27,
});
assert.equal(
  formatSourceStatsTooltip(ossView, zhTr),
  "所有数据 8,777 项 · 源内去重后 8,356 张 · 新增贡献 6,403 张（73%） · 跨源重复 1,953 张 · 源内重复 421 项 · 仅此源独有 6,403 张"
);
assert.equal(
  formatSourceStatsTooltip(ossView, enTr),
  "Total 8,777 items · Unique in source 8,356 · New +6,403 (73%) · Cross-source overlap 1,953 · Intra-source duplicates 421 · Exclusive to this source 6,403"
);

// 4. Fully overlapping source
const overlapView = summarizeSourceStats({
  total_items: 100,
  unique_assets: 100,
  contributed_assets: 0,
  duplicate_items: 100,
  exclusive_assets: 0,
  total_bytes: 120_000_000,
});
assert.deepEqual(overlapView, {
  hasStats: true,
  totalItems: 100,
  uniqueAssets: 100,
  contributedAssets: 0,
  duplicateItems: 100,
  exclusiveAssets: 0,
  crossSourceOverlap: 100,
  intraSourceDuplicates: 0,
  totalBytes: 120_000_000,
  contributionPercent: 0,
  duplicatePercent: 100,
});
assert.equal(
  formatSourceStatsTooltip(overlapView, zhTr),
  "所有数据 100 项 · 新增贡献 0 张（0%） · 跨源重复 100 张"
);

// 5. Empty source (zero items -> 0%, no NaN)
const emptyView = summarizeSourceStats({
  total_items: 0,
  unique_assets: 0,
  contributed_assets: 0,
  duplicate_items: 0,
  exclusive_assets: 0,
  total_bytes: 0,
});
assert.deepEqual(emptyView, {
  hasStats: true,
  totalItems: 0,
  uniqueAssets: 0,
  contributedAssets: 0,
  duplicateItems: 0,
  exclusiveAssets: 0,
  crossSourceOverlap: 0,
  intraSourceDuplicates: 0,
  totalBytes: 0,
  contributionPercent: 0,
  duplicatePercent: 0,
});
assert.equal(Number.isNaN(emptyView.contributionPercent), false);
assert.equal(formatSourceStatsTooltip(emptyView, zhTr), "所有数据 0 项 · 新增贡献 0 张");
assert.equal(formatSourceStatsTooltip(emptyView, enTr), "Total 0 items · New 0");

// 6. Clamping / sanity on malformed numbers
const malformedNegative = summarizeSourceStats({
  total_items: -5,
  unique_assets: Number.NaN,
  contributed_assets: Number.POSITIVE_INFINITY,
  duplicate_items: -12,
  exclusive_assets: Number.NEGATIVE_INFINITY,
  total_bytes: -1024,
});
assert.deepEqual(malformedNegative, {
  hasStats: true,
  totalItems: 0,
  uniqueAssets: 0,
  contributedAssets: 0,
  duplicateItems: 0,
  exclusiveAssets: 0,
  crossSourceOverlap: 0,
  intraSourceDuplicates: 0,
  totalBytes: 0,
  contributionPercent: 0,
  duplicatePercent: 0,
});

const malformedOverflow = summarizeSourceStats({
  total_items: 10,
  unique_assets: 25,
  contributed_assets: 40,
  duplicate_items: 0,
  exclusive_assets: 18,
  total_bytes: 512.4,
});
assert.deepEqual(malformedOverflow, {
  hasStats: true,
  totalItems: 10,
  uniqueAssets: 10,
  contributedAssets: 10,
  duplicateItems: 0,
  exclusiveAssets: 10,
  crossSourceOverlap: 0,
  intraSourceDuplicates: 0,
  totalBytes: 512,
  contributionPercent: 100,
  duplicatePercent: 0,
});

// 7. formatSourceChipTooltip with and without stats
assert.equal(
  formatSourceChipTooltip({ name: "本地照片", location: "/Users/mikas/Pictures" }, zhTr),
  "本地照片\n/Users/mikas/Pictures"
);
assert.equal(
  formatSourceChipTooltip({ name: "Apple Photos", location: "" }, enTr),
  "Apple Photos"
);
assert.equal(
  formatSourceChipTooltip(
    {
      name: "阿里云 OSS",
      location: "s3://family-bucket/photos",
      stats: {
        total_items: 8777,
        unique_assets: 8356,
        contributed_assets: 6403,
        duplicate_items: 2374,
        exclusive_assets: 6403,
        total_bytes: 34_896_609_280,
      },
    },
    zhTr
  ),
  "阿里云 OSS\ns3://family-bucket/photos\n所有数据 8,777 项 · 源内去重后 8,356 张 · 新增贡献 6,403 张（73%） · 跨源重复 1,953 张 · 源内重复 421 项 · 仅此源独有 6,403 张"
);

// 8. Board summary, composition segments, connector aggregates, sorting & filtering
assert.equal(formatPercent1(0), "0%");
assert.equal(formatPercent1(38.49), "38.5%");
assert.equal(formatPercent1(100), "100%");
assert.equal(formatPercent1(73.0), "73%");

const makeSource = (id, name, kind, total, contrib, dup, bytes) => ({
  id,
  family_id: "fam_default",
  member_id: "mem_owner",
  name,
  kind,
  location: `/${id}`,
  priority: 60,
  read_only: true,
  stats: {
    total_items: total,
    unique_assets: contrib,
    contributed_assets: contrib,
    duplicate_items: dup,
    exclusive_assets: contrib,
    total_bytes: bytes,
  },
});

const board = buildSourcesBoardSummary(
  {
    sources_count: 7,
    assets_count: 28555,
    replicas_count: 46425,
    reclaimable_bytes: 0,
    sources: [
      makeSource("s_apple", "Mac 苹果相册", "apple-photos", 1471, 1471, 0, 8_000_000_000),
      makeSource("s_drive", "1TB / 媒体库", "local", 23155, 16774, 6381, 290_000_000_000),
      makeSource("s_browse", "图片 / 照片浏览库", "local", 1937, 1937, 0, 238_000_000_000),
      makeSource("s_pics", "本机图片目录 (Pictures)", "local", 10963, 1848, 9115, 282_000_000_000),
      makeSource("s_ip17", "手机直传 · iPhone 17", "local", 109, 109, 0, 1_600_000_000),
      makeSource("s_desk", "桌面 (Desktop)", "local", 13, 13, 0, 66_000_000),
      makeSource("s_oss", "阿里云 OSS 归档桶 · test", "s3-oss", 8777, 6403, 2374, 307_000_000_000),
    ],
  },
  zhTr,
  5
);

assert.equal(board.totalItems, 46425);
assert.equal(board.uniqueAssets, 28555);
assert.equal(board.deduplicatedItems, 17870);
assert.equal(board.dedupeRatePercent, 38.5);
assert.equal(board.contributionRatePercent, 61.5);
assert.deepEqual(board.kindCounts, { local: 5, apple: 1, cloud: 1 });
assert.equal(board.connectors.s3.count, 1);
assert.equal(board.connectors.s3.totalItems, 8777);
assert.equal(board.connectors.s3.contributedAssets, 6403);
assert.equal(board.connectors.local.count, 5);
assert.equal(board.connectors.local.totalItems, 23155 + 1937 + 10963 + 109 + 13);

// Top 5 named + 1 "other" roll-up = 6 segments
assert.equal(board.segments.length, 6);
assert.equal(board.segments[0].id, "s_drive");
assert.equal(board.segments[1].id, "s_oss");
assert.equal(board.segments[5].isOther, true);
assert.equal(board.segments[5].label, "其他 2 个源");
assert.equal(board.segments[5].contributed, 122);

// Sorting & filtering
const byDupes = sortAndFilterBoardRows(board.rows, "all", "duplicates");
assert.equal(byDupes[0].source.id, "s_pics");
assert.equal(byDupes[1].source.id, "s_drive");
assert.equal(byDupes[2].source.id, "s_oss");

const byContrib = sortAndFilterBoardRows(board.rows, "all", "contributed");
assert.equal(byContrib[0].source.id, "s_drive");
assert.equal(byContrib[1].source.id, "s_oss");

const cloudOnly = sortAndFilterBoardRows(board.rows, "cloud", "default");
assert.equal(cloudOnly.length, 1);
assert.equal(cloudOnly[0].source.id, "s_oss");

// Empty ledger safety
const emptyBoard = buildSourcesBoardSummary(null, enTr);
assert.equal(emptyBoard.sourcesCount, 0);
assert.equal(emptyBoard.totalItems, 0);
assert.equal(emptyBoard.segments.length, 0);
assert.equal(emptyBoard.rows.length, 0);

console.log("Per-source stats summarization, board aggregation, and tooltip tests passed");

const indexed = { sources_count: 8, dedupe_breakdown: {
  total_multi_assets: 2409, total_extra_replicas: 6911, reclaimable_copies: 0,
}};
assert.equal(exactReviewState(null, false).kind, "connect");
assert.equal(exactReviewState({ sources_count: 1 }, false).kind, "unknown");
assert.deepEqual(exactReviewState(indexed, false), { kind: "clear", groups: 2409 });
const withLocal = { sources_count: 2, dedupe_breakdown: {
  reclaimable_groups: 1, reclaimable_copies: 2, reclaimable_bytes: 240,
}};
assert.deepEqual(exactReviewState(withLocal, false), { kind: "review", groups: 1, copies: 2, bytes: 240 });
assert.equal(exactReviewState(withLocal, true).kind, "scanning");

const { sourceActivity } = await import("./sourceStats.ts");
const disk = { id: "disk", name: "Travel", location: "/Volumes/Trip", kind: "local" };
const failure = { kind: "rescan", location: disk.id, status: "failed", updated_at: "2026-12-12T12:00:00Z" };
const bulk = { ...failure, location: "all-local", updated_at: "2026-12-12T13:00:00Z" };
const online = { state: "online" };
assert.equal(sourceActivity(disk, undefined, []).state, "unknown");
assert.equal(sourceActivity(disk, online, [bulk]).state, "online");
assert.equal(sourceActivity(disk, online, [failure]).state, "failed");
assert.equal(sourceActivity(disk, { state: "offline" }, [failure]).state, "offline");
assert.equal(sourceActivity(disk, { state: "denied" }, []).blocked, true);
assert.equal(sourceActivity(disk, online, [failure, { ...bulk, status: "completed" }]).state, "online");
assert.equal(sourceActivity(disk, online, [{ ...bulk, status: "running" }]).state, "running");
assert.equal(sourceActivity({ ...disk, kind: "s3-oss" }, {state:"managed"}, [{ ...bulk, status: "running" }]).state, "managed");
assert.equal(sourceActivity({ ...disk, name: "手机直传 · iPhone" }, online, []).inbox, true);
assert.equal(sourceActivity({ ...disk, location: "/Users/test/Pictures/RollMori Mobile Inbox/phone" }, online, []).inbox, true);
assert.equal(sourceActivity({ ...disk, kind:"google-photos", location:"google-photos://photos" }, undefined, []).folder, false);
