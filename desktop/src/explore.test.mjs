import assert from "node:assert/strict";
import {
  canStepBack, directVideoPlaceholder, drillInto, ExploreCache, exploreParams, groupLabel,
  isDirectVideoGroup, metadataRows, photoDate, photoTime, regroup, removeFacet, selectedFacets,
  shouldSkipExploreFetch, stepBack,
} from "./explore.ts";

const initial = { dimension: "year", facets: {} };
const byYear = drillInto(initial, "2026");
const byMonth = drillInto(byYear, "2026-03");
const byDay = drillInto(byMonth, "2026-03-17");
assert.deepEqual(byYear, { dimension: "month", facets: { year: "2026" } });
assert.equal(byMonth.dimension, "day");
assert.equal(byDay.dimension, "photos");
assert.equal(byDay.facets.day, "2026-03-17");
assert.deepEqual(regroup(byDay.facets, "month"), byYear);
assert.deepEqual(regroup(byDay.facets, "year"), initial);
assert.equal(drillInto(initial, "unknown").dimension, "photos");
assert.equal(groupLabel("year", "unknown"), "未知年份");

// Tag-by-tag entry order & Esc stepBack (LIFO undo)
assert.equal(canStepBack(initial), false);
assert.equal(canStepBack(byYear), true);
assert.deepEqual(selectedFacets(byDay.facets), ["year", "month", "day"]);
const backToDay = stepBack(byDay);
assert.deepEqual(backToDay, { dimension: "day", facets: { year: "2026", month: "2026-03" } });
const backToMonth = stepBack(backToDay);
assert.deepEqual(backToMonth, { dimension: "month", facets: { year: "2026" } });
const backToYear = stepBack(backToMonth);
assert.deepEqual(backToYear, initial);
assert.deepEqual(stepBack(backToYear), initial);

// Cross-dimension entry preserves actual click order and steps back in reverse order
const startPlace = regroup(initial.facets, "place");
assert.equal(canStepBack(startPlace), false);
const inShanghai = drillInto(startPlace, "上海");
const inCamera = drillInto(regroup(inShanghai.facets, "camera"), "Sony A7M4");
const inYearAfterCamera = drillInto(regroup(inCamera.facets, "year"), "2026");
const inMonthAfterYear = drillInto(inYearAfterCamera, "2026-03");
assert.deepEqual(selectedFacets(inMonthAfterYear.facets), ["place", "camera", "year", "month"]);

const undo1 = stepBack(inMonthAfterYear);
assert.deepEqual(undo1.dimension, "month");
assert.deepEqual(selectedFacets(undo1.facets), ["place", "camera", "year"]);
const undo2 = stepBack(undo1);
assert.deepEqual(undo2.dimension, "year");
assert.deepEqual(selectedFacets(undo2.facets), ["place", "camera"]);
const undo3 = stepBack(undo2);
assert.deepEqual(undo3.dimension, "camera");
assert.deepEqual(selectedFacets(undo3.facets), ["place"]);
const undo4 = stepBack(undo3);
assert.deepEqual(undo4, { dimension: "place", facets: {} });
assert.equal(canStepBack(undo4), false);

// Removing a middle tag never resurrects it on subsequent stepBack
const withoutCamera = removeFacet(inMonthAfterYear, "camera");
assert.deepEqual(withoutCamera.dimension, "day");
assert.deepEqual(selectedFacets(withoutCamera.facets), ["place", "year", "month"]);
const withoutYear = removeFacet(withoutCamera, "year");
assert.deepEqual(selectedFacets(withoutYear.facets), ["place"]);
assert.deepEqual(stepBack(withoutYear), { dimension: "place", facets: {} });

// Re-entering a facet moves it to the tail of the tag stack
const reEnteredPlace = drillInto({ dimension: "place", facets: { place: "上海", camera: "Sony A7M4" } }, "北京");
assert.deepEqual(selectedFacets(reEnteredPlace.facets), ["camera", "place"]);
assert.deepEqual(stepBack(reEnteredPlace), { dimension: "place", facets: { camera: "Sony A7M4" } });

// Empty photos view steps back to fallback group dimension
const allPhotos = { dimension: "photos", facets: {} };
assert.equal(canStepBack(allPhotos), true);
assert.deepEqual(stepBack(allPhotos, "camera"), { dimension: "camera", facets: {} });

const city = drillInto(regroup(byMonth.facets, "place"), "北区 & South + West");
const camera = drillInto(regroup(city.facets, "camera"), "A + B");
for (const source of ["@library", "@external", "@cloud-only", "source & 1"]) {
  assert.equal(new URLSearchParams(exploreParams(camera, "", false, source)).get("source_id"), source);
}
const query = new URLSearchParams(exploreParams(camera, "  相机 & 镜头  ", true));
assert.deepEqual(Object.fromEntries(query), {
  year: "2026", month: "2026-03", place: "北区 & South + West", camera: "A + B",
  q: "相机 & 镜头", exclude_archived: "1",
});
assert.deepEqual(regroup(camera.facets, "camera").facets, city.facets);
assert.equal(exploreParams(initial, "   ", false), "");

const asset = {
  date_source: "photokit", capture_time: "2026-03-16T17:42:00Z",
  metadata: {
    local_time: "2026-03-17T01:42:00", offset: "+08:00", time_basis: "place",
    latitude: 0, longitude: -40.2, altitude: 0, exposure: "1/250", iso: 125,
  },
};
assert.equal(photoDate(asset), "2026-03-17");
assert.equal(photoTime(asset), "2026-03-17 01:42:00 UTC+08:00 · 按地点估算时区");
const details = Object.fromEntries(metadataRows(asset));
assert.match(details["时间"], /Apple 照片/);
assert.match(details.GPS, /^0\.00000, -40\.20000 · 海拔 0 m$/);
assert.equal(details["参数"], "1/250 s · ISO 125");
assert.equal(details["地点"], undefined);
assert.deepEqual(metadataRows({}), []);
assert.equal(photoTime({ date_source: "filename", capture_time: "2026-01-01T00:00:00Z" }), "2026-01-01");

// Direct video original card on last-layer groups with a single video
const singleVideoGroup = {
  key: "2026-08-01", count: 1, cover_id: "ast_vid1",
  cover_replica_id: "rep_vid1", cover_uri: "/Volumes/Media/clip.mp4",
  cover_name: "clip.mp4", cover_media_type: "video",
};
assert.equal(isDirectVideoGroup({ dimension: "day", facets: { year: "2026", month: "2026-08" } }, singleVideoGroup), true);
assert.equal(isDirectVideoGroup({ dimension: "place", facets: {} }, { ...singleVideoGroup, key: "上海" }), true);
assert.equal(isDirectVideoGroup({ dimension: "camera", facets: {} }, { ...singleVideoGroup, key: "DJI" }), true);
assert.equal(isDirectVideoGroup({ dimension: "lens", facets: {} }, { ...singleVideoGroup, key: "24mm" }), true);
assert.equal(isDirectVideoGroup({ dimension: "media_type", facets: {} }, { ...singleVideoGroup, key: "video" }), true);
assert.equal(isDirectVideoGroup({ dimension: "orientation", facets: {} }, { ...singleVideoGroup, key: "landscape" }), true);
assert.equal(isDirectVideoGroup({ dimension: "date_source", facets: {} }, { ...singleVideoGroup, key: "exif" }), true);
assert.equal(isDirectVideoGroup({ dimension: "year", facets: {} }, { ...singleVideoGroup, key: "unknown" }), true);
assert.equal(isDirectVideoGroup({ dimension: "month", facets: {} }, { ...singleVideoGroup, key: "unknown" }), true);
// Intermediate layers (year/month) stay folders even with 1 video
assert.equal(isDirectVideoGroup({ dimension: "year", facets: {} }, { ...singleVideoGroup, key: "2026" }), false);
assert.equal(isDirectVideoGroup({ dimension: "month", facets: { year: "2026" } }, { ...singleVideoGroup, key: "2026-08" }), false);
// Multiple items or single non-video stay folders
assert.equal(isDirectVideoGroup({ dimension: "day", facets: {} }, { ...singleVideoGroup, count: 2 }), false);
assert.equal(isDirectVideoGroup({ dimension: "day", facets: {} }, { ...singleVideoGroup, cover_media_type: "photo", cover_name: "IMG_1.JPG", cover_uri: "/tmp/IMG_1.JPG" }), false);
assert.equal(isDirectVideoGroup({ dimension: "day", facets: {} }, { ...singleVideoGroup, cover_media_type: "", cover_name: "clip.MOV" }), true);
assert.equal(isDirectVideoGroup({ dimension: "photos", facets: {} }, singleVideoGroup), false);
for (const [ext, video] of [["MtS", true], ["WMV", true], ["INSP", false], ["insv", true]]) {
  const cover = { ...singleVideoGroup, cover_media_type: "", cover_name: "", cover_uri: "s3://family/clip." + ext };
  assert.equal(isDirectVideoGroup({ dimension: "day", facets: {} }, cover), video, ext);
}
const placeholder = directVideoPlaceholder(singleVideoGroup);
assert.equal(placeholder.id, "ast_vid1");
assert.equal(placeholder.media_type, "video");
assert.equal(placeholder.canonical_replica_id, "rep_vid1");
assert.equal(placeholder.canonical_uri, "/Volumes/Media/clip.mp4");
assert.equal(placeholder.original_name, "clip.mp4");

// ExploreCache: hit, LRU eviction, stale vs fresh check, and mutation sync
const cache = new ExploreCache(2);
const makeSummary = (dimension, total) => ({
  dimension,
  groups: [],
  total,
  pending: 0,
  apple_pending: 0,
});
cache.set("year?", {
  summary: makeSummary("year", 100),
  assets: [],
  offset: 0,
  refreshTick: 1,
  revision: 0,
});
cache.set("month?year=2026", {
  summary: makeSummary("month", 42),
  assets: [],
  offset: 0,
  refreshTick: 1,
  revision: 0,
});
assert.equal(cache.size, 2);

// Fresh vs stale fetch skipping
const yearEntry = cache.get("year?"); // promotes "year?" to MRU
assert.equal(yearEntry?.summary.total, 100);
assert.equal(shouldSkipExploreFetch(yearEntry, 1, 0, false), true);
assert.equal(shouldSkipExploreFetch(yearEntry, 2, 0, false), false); // stale refreshTick -> SWR revalidate
assert.equal(shouldSkipExploreFetch(yearEntry, 1, 1, false), false); // manual retry revision -> revalidate
assert.equal(shouldSkipExploreFetch(yearEntry, 1, 0, true), false);  // metadata job running -> revalidate
assert.equal(shouldSkipExploreFetch(undefined, 1, 0, false), false); // cache miss -> fetch

// Adding a 3rd key evicts LRU ("month?year=2026"), keeping recently accessed "year?"
cache.set("photos?year=2026&month=2026-03", {
  summary: makeSummary("year", 2),
  assets: [
    { id: "a1", media_type: "photo", date_source: "exif", date_reliable: true, category: "family", primary_sha256: "h1", tags: [] },
    { id: "a2", media_type: "photo", date_source: "exif", date_reliable: true, category: "family", primary_sha256: "h2", tags: [] },
  ],
  offset: 2,
  refreshTick: 1,
  revision: 0,
});
assert.equal(cache.size, 2);
assert.equal(cache.peek("month?year=2026"), undefined);
assert.equal(cache.peek("year?")?.summary.total, 100);

// In-place asset mutation (delete / tag / category) keeps cache & offset synchronized
const afterDelete = cache.updateAssets("photos?year=2026&month=2026-03", list => list.filter(a => a.id !== "a1"));
assert.equal(afterDelete?.assets.length, 1);
assert.equal(afterDelete?.offset, 1);
assert.equal(afterDelete?.assets[0].id, "a2");

const afterTag = cache.updateAssets("photos?year=2026&month=2026-03", list =>
  list.map(a => (a.id === "a2" ? { ...a, tags: ["收藏"] } : a))
);
assert.deepEqual(afterTag?.assets[0].tags, ["收藏"]);
assert.equal(cache.updateAssets("missing-key", []), undefined);

// Explicit delete & clear
assert.equal(cache.delete("year?"), true);
assert.equal(cache.delete("year?"), false);
assert.equal(cache.size, 1);
cache.clear();
assert.equal(cache.size, 0);

const singleOriginDetails = Object.fromEntries(metadataRows({
  source_id: "src-phone",
  source_name: "手机直传 · mikas 的手机 (iPhone 17)",
  origin_dir: "DCIM/Camera",
}));
assert.equal(singleOriginDetails["来源设备"], "手机直传 · mikas 的手机 (iPhone 17)");
assert.equal(singleOriginDetails["原始目录"], "DCIM/Camera");

const multiOriginDetails = Object.fromEntries(metadataRows({
  origins: [
    { source_id: "src-1", source_name: "mikas 的手机", source_kind: "local", origin_dir: "DCIM/Camera" },
    { source_id: "src-2", source_name: "Mac 备份", source_kind: "local", origin_dir: "2024日本行/原片" },
  ],
}));
assert.equal(multiOriginDetails["来源设备"], "mikas 的手机 · Mac 备份");
assert.equal(multiOriginDetails["原始目录"], "mikas 的手机: DCIM/Camera · Mac 备份: 2024日本行/原片");

console.log("Explore drill-down, cross-filtering, Esc tag undo, original photo metadata, provenance and LRU view cache passed");

import { localLiveReplica } from "./mediaKind.ts";
const companion = { replica_id: "r1", uri: "/photos/IMG_001.mov", status: "verified" };
const paired = { asset_id: "motion", copies: [companion] };
assert.equal(localLiveReplica("motion", paired), "r1");
assert.equal(localLiveReplica("still", paired), undefined);
for (const patch of [{ status: "changed" }, { status: "unverified" }, { status: "unavailable" },
  { uri: "s3://cold/photo.mov" }, { uri: "apple-photos://identifier" }, { replica_id: "" }]) {
  const remote = { ...companion, ...patch };
  assert.equal(localLiveReplica("motion", { ...paired, copies: [remote] }), undefined);
  assert.equal(localLiveReplica("motion", { ...paired, copies: [remote, companion] }), "r1");
}
