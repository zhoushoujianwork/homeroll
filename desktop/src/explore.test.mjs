import assert from "node:assert/strict";
import { drillInto, exploreParams, groupLabel, metadataRows, photoDate, photoTime, regroup } from "./explore.ts";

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
console.log("Explore drill-down, cross-filtering and original photo metadata passed");
