import assert from "node:assert/strict";
import {
  formatSourceChipTooltip,
  formatSourceStatsTooltip,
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
});
const appleTipZh = formatSourceStatsTooltip(appleView, zhTr);
assert.equal(
  appleTipZh,
  "所有数据 1,471 项 · 新增贡献 1,471 张（100%） · 仅此源独有 1,471 张"
);
const appleTipEn = formatSourceStatsTooltip(appleView, enTr);
assert.equal(
  appleTipEn,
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
});
const ossTipZh = formatSourceStatsTooltip(ossView, zhTr);
assert.equal(
  ossTipZh,
  "所有数据 8,777 项 · 源内去重后 8,356 张 · 新增贡献 6,403 张（73%） · 跨源重复 1,953 张 · 源内重复 421 项 · 仅此源独有 6,403 张"
);
const ossTipEn = formatSourceStatsTooltip(ossView, enTr);
assert.equal(
  ossTipEn,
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
});
assert.equal(Number.isNaN(emptyView.contributionPercent), false);
assert.equal(
  formatSourceStatsTooltip(emptyView, zhTr),
  "所有数据 0 项 · 新增贡献 0 张"
);
assert.equal(
  formatSourceStatsTooltip(emptyView, enTr),
  "Total 0 items · New 0"
);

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
});

// 7. formatSourceChipTooltip with and without stats
assert.equal(
  formatSourceChipTooltip(
    { name: "本地照片", location: "/Users/mikas/Pictures" },
    zhTr
  ),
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

console.log("Per-source stats summarization and tooltip formatting tests passed");
