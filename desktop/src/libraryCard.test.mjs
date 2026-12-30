import assert from "node:assert/strict";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { createServer } from "vite";

// Render the actual TSX without opening a port, launching a window or contacting Core.
const vite = await createServer({
  configFile: false,
  esbuild: { jsx: "automatic" },
  server: { middlewareMode: true, hmr: false, watch: null },
  optimizeDeps: { noDiscovery: true },
});
try {
  const { LibraryCard } = await vite.ssrLoadModule("/src/LibraryCard.tsx");
  const { SourcesWorkspace } = await vite.ssrLoadModule("/src/SourcesWorkspace.tsx");
  const { setAppearance } = await vite.ssrLoadModule("/src/appearance.ts");
  const library = { photos: 2, videos: 1, bytes: 1024, source_id: "internal", path: "/originals",
    total_bytes: 8192, available_bytes: 4096 };
  const actions = { onViewLibrary() {}, onManageLibrary() {} };
  const card = (view, data) => renderToStaticMarkup(createElement(LibraryCard, { view, library: data, ...actions }));
  const settings = card("settings", library);
  assert.match(settings, /2 张照片 · 1 个视频/);
  assert.match(settings, /1\.02 KB.*4\.10 KB/);
  assert.match(settings, /\/originals/);
  assert.doesNotMatch(settings, /library-manage/);
  const compact = card("archive", library);
  assert.match(compact, /独立于归档分层/);
  assert.doesNotMatch(compact, /tier-card|data-tier-index|draggable|移除|备份/);
  assert.match(card("sources", undefined), /受保护/);
  const empty = card("sources", { ...library, photos: 0, videos: 0, total_bytes: 0 });
  assert.doesNotMatch(empty, /library-view" disabled/);
  const { SourceScope } = await vite.ssrLoadModule("/src/SourceScope.tsx");
  const scope = renderToStaticMarkup(createElement(SourceScope, {
    sources: [{ name: "OSS", id: "bucket", location: "s3://photos" }], value: "@library", onChange() {},
  }));
  assert.match(scope, /aria-pressed="true"[^>]*>本机原片库.*外部来源.*仅云端.*value="bucket"/s);
  assert.doesNotMatch(empty, /<meter|NaN/);

  const sources = ["s3-oss", "local", "apple-photos"].map(kind => ({
    name: kind, id: kind, kind, location: "/" + kind,
  }));
  const render = (view, rows) => renderToStaticMarkup(createElement(SourcesWorkspace, {
    ...actions, library, view, summary: { sources: rows, sources_count: rows.length },
    filteredSources: rows, searchQuery: "", runningScanJobs: [], candidates: [
      { name: "Pending", path: "/pending" }, { name: "Connected", path: "/old", already_connected: true },
    ], formatBytes: String, sourceKindLabel: String, coreOnline: true,
  }));
  const board = render("board", sources);
  assert.ok(board.indexOf("library-card") < board.indexOf("src-mode-bar"));
  assert.match(board, /data-origin="local".*data-origin="cloud"/s);
  assert.equal(board.match(/src-grid-item/g)?.length, 3);
  assert.equal(board.match(/ghost-danger/g)?.length, 3);
  assert.match(render("board", []), /library-card.*尚未接入照片输入源/s);
  const config = render("config", sources);
  assert.match(config, /library-card.*src-discover-examples.*Pending/s);
  assert.doesNotMatch(config, /\/old/);
  setAppearance({ language: "en" });
  assert.match(card("sources", library), /RollMori Originals.*Protected.*2 photos · 1 video/s);
  console.log("Library summaries, source groups and independent discovery passed");
} finally {
  await vite.close();
}
