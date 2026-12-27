import assert from "node:assert/strict";
import { resolveShortcut, CHROME_SHORTCUT_DOCS } from "./shortcuts.ts";

const base = {
  metaKey: false,
  ctrlKey: false,
  altKey: false,
  shiftKey: false,
  isTypingTarget: false,
  lightboxOpen: false,
};

// Chrome Cmd+1..7 tab switching
assert.deepEqual(resolveShortcut({ ...base, metaKey: true, key: "1" }), { type: "switch_tab", tab: "timeline" });
assert.deepEqual(resolveShortcut({ ...base, ctrlKey: true, key: "2" }), { type: "switch_tab", tab: "dedupe" });
assert.deepEqual(resolveShortcut({ ...base, metaKey: true, key: "3" }), { type: "switch_tab", tab: "overview" });
assert.deepEqual(resolveShortcut({ ...base, metaKey: true, key: "4" }), { type: "switch_tab", tab: "plan" });
assert.deepEqual(resolveShortcut({ ...base, metaKey: true, key: "5" }), { type: "switch_tab", tab: "family" });
assert.deepEqual(resolveShortcut({ ...base, metaKey: true, key: "6" }), { type: "switch_tab", tab: "ai" });
assert.deepEqual(resolveShortcut({ ...base, metaKey: true, key: "7" }), { type: "switch_tab", tab: "settings" });
assert.deepEqual(resolveShortcut({ ...base, metaKey: true, key: "," }), { type: "switch_tab", tab: "settings" });

// History back/forward, refresh, new source, search, zoom, close, minimize, help
assert.deepEqual(resolveShortcut({ ...base, metaKey: true, key: "[" }), { type: "history_back" });
assert.deepEqual(resolveShortcut({ ...base, metaKey: true, altKey: true, key: "ArrowRight" }), { type: "history_forward" });
assert.deepEqual(resolveShortcut({ ...base, metaKey: true, key: "r" }), { type: "refresh" });
assert.deepEqual(resolveShortcut({ ...base, metaKey: true, key: "t" }), { type: "new_source" });
assert.deepEqual(resolveShortcut({ ...base, metaKey: true, key: "f" }), { type: "focus_search" });
assert.deepEqual(resolveShortcut({ ...base, metaKey: true, key: "l" }), { type: "focus_search" });
assert.deepEqual(resolveShortcut({ ...base, metaKey: true, key: "=" }), { type: "zoom_in" });
assert.deepEqual(resolveShortcut({ ...base, metaKey: true, key: "-" }), { type: "zoom_out" });
assert.deepEqual(resolveShortcut({ ...base, metaKey: true, key: "0" }), { type: "zoom_reset" });
assert.deepEqual(resolveShortcut({ ...base, metaKey: true, key: "w" }), { type: "close_or_dismiss" });
assert.deepEqual(resolveShortcut({ ...base, metaKey: true, key: "m" }), { type: "minimize" });
assert.deepEqual(resolveShortcut({ ...base, metaKey: true, key: "/" }), { type: "toggle_help" });

// '?' opens help outside input, ignored while typing inside input
assert.deepEqual(resolveShortcut({ ...base, key: "?" }), { type: "toggle_help" });
assert.equal(resolveShortcut({ ...base, key: "?", isTypingTarget: true }), null);

// Lightbox navigation arrows
assert.deepEqual(resolveShortcut({ ...base, key: "ArrowRight", lightboxOpen: true }), { type: "lightbox_next" });
assert.equal(resolveShortcut({ ...base, key: "ArrowRight", lightboxOpen: false }), null);

assert.ok(CHROME_SHORTCUT_DOCS.length >= 10);
console.log("shortcuts test passed:", CHROME_SHORTCUT_DOCS.length, "documented bindings");
