import assert from "node:assert/strict";
import {
  canStepBack, drillInto, exploreParams, groupLabel, metadataRows,
  photoDate, photoTime, regroup, removeFacet, selectedFacets, stepBack,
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

console.log("Explore drill-down, cross-filtering, Esc tag undo and original photo metadata passed");
