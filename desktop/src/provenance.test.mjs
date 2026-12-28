import assert from "node:assert/strict";
import {
  assetMatchesSource,
  compactOriginDir,
  compactSourceLabel,
  distinctOrigins,
  extraOriginCount,
  formatOriginTooltip,
  primaryOrigin,
  sourceIconKind,
} from "./provenance.ts";

// compactSourceLabel
assert.equal(compactSourceLabel(undefined), "");
assert.equal(compactSourceLabel(""), "");
assert.equal(
  compactSourceLabel({ source_name: "手机直传 · mikas 的手机 (iPhone 17)", device_name: "mikas 的手机" }),
  "mikas 的手机"
);
assert.equal(
  compactSourceLabel("手机直传 · mikas 的手机 (iPhone 17)"),
  "mikas 的手机"
);
assert.equal(
  compactSourceLabel("手机直传·Mom's Phone (iPhone 16 Pro)"),
  "Mom's Phone"
);
assert.equal(compactSourceLabel("Mac 苹果相册（系统图库）"), "Mac 苹果相册（系统图库）");
assert.equal(
  compactSourceLabel("我的外接移动硬盘备份盘 (Western Digital 4TB)"),
  "我的外接移动硬盘备份盘"
);
assert.equal(compactSourceLabel("本地照片"), "本地照片");

// compactOriginDir
assert.equal(compactOriginDir(undefined), "");
assert.equal(compactOriginDir("   /  "), "");
assert.equal(compactOriginDir("/DCIM/Camera/"), "DCIM/Camera");
assert.equal(compactOriginDir("DCIM\\100APPLE"), "DCIM/100APPLE");
assert.equal(compactOriginDir("Pictures/Trips/2024日本行/原片"), "…/2024日本行/原片");
assert.equal(
  compactOriginDir("/Users/mikas/Pictures/very-long-archive-folder/2024-summer-vacation/raw-exports"),
  "…/raw-exports"
);
assert.equal(
  compactOriginDir("very-long-top-level-directory-name/sub-album"),
  "…/sub-album"
);
assert.equal(compactOriginDir("相册"), "相册");

// primaryOrigin & distinctOrigins & extraOriginCount
assert.equal(primaryOrigin(null), null);
assert.equal(primaryOrigin({}), null);

const legacyAsset = {
  source_id: "src-local",
  source_name: "本机图片目录",
  source_kind: "local",
  origin_dir: "2024日本行/原片",
};
assert.deepEqual(primaryOrigin(legacyAsset), {
  source_id: "src-local",
  source_name: "本机图片目录",
  source_kind: "local",
  origin_dir: "2024日本行/原片",
});
assert.equal(extraOriginCount(legacyAsset), 0);

const multiOriginAsset = {
  source_id: "src-phone",
  source_name: "手机直传 · mikas 的手机 (iPhone 17)",
  source_kind: "local",
  origin_dir: "DCIM/Camera",
  origins: [
    {
      source_id: "src-phone",
      source_name: "手机直传 · mikas 的手机 (iPhone 17)",
      source_kind: "local",
      device_name: "mikas 的手机",
      device_model: "iPhone 17",
      origin_dir: "DCIM/Camera",
      is_mobile: true,
    },
    {
      source_id: "src-phone",
      source_name: "手机直传 · mikas 的手机 (iPhone 17)",
      source_kind: "local",
      origin_dir: "DCIM/Camera",
      is_mobile: true,
    },
    {
      source_id: "src-mac",
      source_name: "Mac 苹果相册",
      source_kind: "apple-photos",
      origin_dir: "最近项目",
    },
  ],
};
assert.equal(primaryOrigin(multiOriginAsset)?.device_name, "mikas 的手机");
assert.equal(distinctOrigins(multiOriginAsset).length, 2);
assert.equal(extraOriginCount(multiOriginAsset), 1);
assert.equal(
  formatOriginTooltip(multiOriginAsset),
  "手机直传 · mikas 的手机 (iPhone 17) · DCIM/Camera\nMac 苹果相册 · 最近项目"
);

// assetMatchesSource
assert.equal(assetMatchesSource(multiOriginAsset, ""), true);
assert.equal(assetMatchesSource(multiOriginAsset, "src-phone"), true);
assert.equal(assetMatchesSource(multiOriginAsset, "src-mac"), true);
assert.equal(assetMatchesSource(multiOriginAsset, "src-other"), false);

// sourceIconKind
assert.equal(sourceIconKind("local", true, "iPhone"), "mobile");
assert.equal(sourceIconKind("mobile-companion", false, "Phone"), "mobile");
assert.equal(sourceIconKind("local", false, "手机直传 · mikas 的手机"), "mobile");
assert.equal(sourceIconKind("apple-photos", false, "Mac 苹果相册"), "apple");
assert.equal(sourceIconKind("photokit", false, "System Library"), "apple");
assert.equal(sourceIconKind("s3-oss", false, "Aliyun OSS"), "cloud");
assert.equal(sourceIconKind("google-photos", false, "Google Takeout"), "cloud");
assert.equal(sourceIconKind("yike-import", false, "一刻相册"), "cloud");
assert.equal(sourceIconKind("local", false, "本机图片目录"), "folder");

console.log("Source provenance formatting, origin deduplication, filtering and icon kind tests passed");

import { copySourceGroups } from "./provenance.ts";
const driveCopy = {source_kind:"local", source_name:"SSD"};
const ossCopy = {source_kind:"s3-oss", source_name:"OSS"};
const backupCopy = {source_kind:"local", source_name:"", archive:true};
assert.deepEqual(copySourceGroups([driveCopy, driveCopy, ossCopy, backupCopy]), [
  {location:driveCopy, count:2}, {location:ossCopy, count:1}, {location:backupCopy, count:1}
]);
assert.deepEqual(copySourceGroups([]), []);
