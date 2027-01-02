import "./livePhoto.test.mjs";
import "./galleryMeta.test.mjs";
import "./videoPlayer.test.mjs";
import "./printing.test.mjs";
import "./explore.test.mjs";
import "./photoReview.test.mjs";
import "./discovery.test.mjs";
import "./mobileReceiver.test.mjs";
import "./provenance.test.mjs";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import ts from "typescript";
import {
  appearanceKey, getAppearance, parseAppearance, resolveAppearance, setAppearance, subscribeAppearance,
} from "./appearance.ts";
import { statusText, tr, translate } from "./i18n.ts";
import { general } from "./locales/general.ts";
import { library } from "./locales/library.ts";
import { preferences } from "./locales/preferences.ts";
import { controls } from "./locales/controls.ts";
import { explore } from "./locales/explore.ts";
import { photoReview } from "./locales/photoReview.ts";
import { discovery } from "./locales/discovery.ts";
import { archiveResults } from "./locales/archiveResults.ts";
import { archive } from "./locales/archive.ts";
import { mobile } from "./locales/mobile.ts";
import { cloud } from "./locales/cloud.ts";

const defaults = { language: "zh-CN", theme: "system" };
for (const raw of [null, "null", "{", "[]", '{"theme":"sepia","language":"fr"}']) {
  assert.deepEqual(parseAppearance(raw), defaults);
}
assert.equal(resolveAppearance(defaults, "en-US", true).locale, "zh-CN");
for (const [systemLanguage, expected] of [["zh-Hans", "zh-CN"], ["zh_TW", "zh-CN"], ["en-GB", "en"]]) {
  assert.equal(resolveAppearance({ ...defaults, language: "system" }, systemLanguage, false).locale, expected);
}
assert.equal(resolveAppearance(defaults, "zh", true).palette, "dark");
assert.equal(resolveAppearance({ ...defaults, theme: "light" }, "zh", true).palette, "light");
assert.equal(resolveAppearance({ ...defaults, theme: "dark" }, "zh", false).palette, "dark");

const saved = new Map();
globalThis.window = Object.assign(new EventTarget(), {
  localStorage: { setItem: (key, value) => saved.set(key, value) },
});
const events = [];
const stop = subscribeAppearance(() => events.push(getAppearance()));
assert(setAppearance({ language: "en" }));
assert.equal(tr("照片"), "Photos");
assert.equal(tr("探索"), "Explore");
for (const name of ["HomeRoll", "RollMori"]) {
  assert.equal(statusText(`插件已安装，等待 ${name} 核心引擎桥接启动`), "Installed · Waiting for the RollMori bridge");
}
assert(setAppearance({ theme: "dark" }));
assert.deepEqual(parseAppearance(saved.get(appearanceKey)), { theme: "dark", language: "en" });
assert.equal(saved.size, 1);
stop();
window.localStorage.setItem = () => { throw new Error("Storage disabled"); };
assert.equal(setAppearance(defaults), false);
assert.equal(tr("照片"), "照片");
assert.equal(statusText("插件已安装，等待 HomeRoll 核心引擎桥接启动"), "插件已安装，等待 RollMori 核心引擎桥接启动");
assert.equal(statusText("/Volumes/HomeRoll/旅行"), "/Volumes/HomeRoll/旅行");
assert.equal(events.length, 2);

const entries = [general, library, preferences, controls, explore, photoReview, discovery, archive, archiveResults, mobile, cloud].flatMap(Object.entries);
assert.equal(new Set(entries.map(([s]) => s)).size, entries.length, "Duplicate translation");
for (const [source, english] of entries) {
  const tokens = s => (s.match(/\{\d+\}/g) || []).sort();
  assert(english.trim(), source);
  assert.deepEqual(tokens(source), tokens(english), source);
  assert.equal(translate("zh-CN", source), source);
  assert.equal(translate("en", source), english);
}
const path = "/照片/旅行 {1} $&.heic";
assert.equal(translate("en", "{0}：{1}", path, "keep"), path + ": keep");
assert.equal(translate("en", "toString"), "toString");

// Verify every literal UI message has a translation and enough values for interpolation.
const messages = new Map(entries);
for (const name of ["App.tsx", "PhotoPrinting.tsx", "PrintPluginCatalog.tsx", "PrintStatusPanel.tsx", "PrintControls.tsx", "printing.ts", "BatchSelectionBar.tsx", "marqueeSelect.ts", "SourcesWorkspace.tsx", "SourceConnection.tsx", "sourceStats.ts", "DedupeWorkspace.tsx", "dedupePolicy.ts", "CopyTraceDialog.tsx", "duplicateReview.ts", "SettingsDialog.tsx", "OllamaPanel.tsx", "ollama.ts", "updater.ts", "PhotoExplore.tsx", "LivePhoto.tsx", "explore.ts", "PhotoReviewPanel.tsx", "QuickPhotoSearch.tsx", "photoReview.ts", "jsonLines.ts", "DiscoveryPanel.tsx", "discovery.ts", "ArchivePanel.tsx", "ArchiveResults.tsx", "ArchiveActivity.tsx", "AdvisorActivity.tsx", "archive.ts", "useArchive.ts", "MobileCompanionPanel.tsx", "mobileReceiver.ts", "useMobileReceiver.ts", "S3AlignPanel.tsx", "s3Align.ts", "S3CredentialsBar.tsx", "s3Credentials.ts", "S3LifecyclePanel.tsx", "s3Lifecycle.ts", "CloudPreviewBar.tsx", "MobilePreviewPanel.tsx", "cloudPreview.ts", "YikeSheet.tsx", "SourceDialog.tsx", "GooglePhotosSheet.tsx", "GooglePhotosArchiveCard.tsx", "googlePhotos.ts"]) {
  const file = ts.createSourceFile(name, readFileSync(new URL(name, import.meta.url), "utf8"), ts.ScriptTarget.Latest);
  function visit(node) {
    if (ts.isCallExpression(node) && ts.isIdentifier(node.expression) &&
        node.expression.text === "tr" && ts.isStringLiteral(node.arguments[0])) {
      const source = node.arguments[0].text;
      assert(messages.has(source), "Missing translation in " + name + " · " + source);
      assert.equal(node.arguments.length - 1, new Set(source.match(/\{\d+\}/g) || []).size, source);
    }
    ts.forEachChild(node, visit);
  }
  visit(file);
}
console.log("Appearance preferences and", messages.size, "English messages passed");
