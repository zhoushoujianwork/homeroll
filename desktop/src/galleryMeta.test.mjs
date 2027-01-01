import assert from "node:assert/strict";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { createServer } from "vite";

const vite = await createServer({
  configFile: false,
  esbuild: { jsx: "automatic" },
  server: { middlewareMode: true, hmr: false, watch: null },
  optimizeDeps: { noDiscovery: true },
});
try {
  const { GalleryMeta, SourceMark } = await vite.ssrLoadModule("/src/GalleryMeta.tsx");
  const { setAppearance } = await vite.ssrLoadModule("/src/appearance.ts");
  const mobile = { source_id: "one", source_kind: "local", source_name: "手机直传 · Phone" };
  const album = { source_id: "two", source_kind: "apple-photos", source_name: "Photos" };
  const archive = { source_kind: "s3-oss", archive: true, source_name: "" };
  const render = (asset, props) => renderToStaticMarkup(createElement(GalleryMeta, {
    asset: { id: "a", original_name: "IMG.jpg", ...asset }, onSource() {}, onTag() {}, onLocations() {}, ...props,
  }));
  const same = render({ origins: [mobile, mobile], copy_locations: [mobile, mobile] });
  assert.match(same, /2 处 · 手机直传 · Phone × 2/);
  assert.doesNotMatch(same, /个来源|gallery-extra/);
  const multi = render({ origins: [mobile, album], copy_locations: [mobile, mobile, archive] }, { selectedSourceId: "two" });
  assert.match(multi, /按来源筛选 · Photos" aria-pressed="true"/);
  assert.match(multi, /2 个来源 · 3 处.*云端归档/);
  assert.match(multi, /gallery-extra" aria-hidden="true">\+1/);
  const tags = ["自定义的长标签", "旅行", "收藏", "旅行"];
  assert.match(render({ tags }), /收藏 · 旅行 · 自定义的长标签.*查看标签「收藏」.*查看标签「旅行」/s);
  assert.doesNotMatch(render({}), /按来源筛选|1 处|undefined/);
  const burst = render({ tags, copy_locations: [archive, mobile] }, { burstCount: 7 });
  assert.match(burst, /7 张.*封面 · 2 处/s);
  assert.doesNotMatch(burst, /按来源筛选|查看标签/);
  setAppearance({ language: "en" });
  assert.match(render({ copy_locations: [mobile, archive] }), /Locations and archive · 2 copies.*Cloud archive/);
  assert.match(render({ tags: ["favorite"] }), /View tag favorite/);
  for (const kind of ["mobile", "apple-photos", "s3-oss", "local"]) {
    assert.match(renderToStaticMarkup(createElement(SourceMark, { kind })), /width="16".*stroke-linecap="round"/);
  }
  console.log("Gallery metadata checks passed");
} finally {
  await vite.close();
}
