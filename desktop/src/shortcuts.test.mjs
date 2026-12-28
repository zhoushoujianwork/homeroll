import assert from "node:assert/strict";
import {
  resolveShortcut,
  resolveGoChord,
  formatShortcutForPlatform,
  CHROME_SHORTCUT_DOCS,
  SUGGESTED_SHORTCUT_ACTIONS,
} from "./shortcuts.ts";

const base = {
  metaKey: false,
  ctrlKey: false,
  altKey: false,
  shiftKey: false,
  isTypingTarget: false,
  lightboxOpen: false,
};

// Chrome Cmd+1..8 tab switching (1..7 preserved 100% identically + 8=explore)
assert.deepEqual(resolveShortcut({ ...base, metaKey: true, key: "1" }), { type: "switch_tab", tab: "timeline" });
assert.deepEqual(resolveShortcut({ ...base, ctrlKey: true, key: "2" }), { type: "switch_tab", tab: "dedupe" });
assert.deepEqual(resolveShortcut({ ...base, metaKey: true, key: "3" }), { type: "switch_tab", tab: "overview" });
assert.deepEqual(resolveShortcut({ ...base, metaKey: true, key: "4" }), { type: "switch_tab", tab: "plan" });
assert.deepEqual(resolveShortcut({ ...base, metaKey: true, key: "5" }), { type: "switch_tab", tab: "family" });
assert.deepEqual(resolveShortcut({ ...base, metaKey: true, key: "6" }), { type: "switch_tab", tab: "ai" });
assert.deepEqual(resolveShortcut({ ...base, metaKey: true, key: "7" }), { type: "switch_tab", tab: "settings" });
assert.deepEqual(resolveShortcut({ ...base, metaKey: true, key: "8" }), { type: "switch_tab", tab: "explore" });
assert.deepEqual(resolveShortcut({ ...base, metaKey: true, key: "," }), { type: "switch_tab", tab: "settings" });

// History back/forward, refresh, new source, search (⌘F/⌘L/⌘K), theme cycle, zoom, close, minimize, help
assert.deepEqual(resolveShortcut({ ...base, metaKey: true, key: "[" }), { type: "history_back" });
assert.deepEqual(resolveShortcut({ ...base, metaKey: true, altKey: true, key: "ArrowRight" }), { type: "history_forward" });
assert.deepEqual(resolveShortcut({ ...base, metaKey: true, key: "r" }), { type: "refresh" });
assert.deepEqual(resolveShortcut({ ...base, metaKey: true, key: "t" }), { type: "new_source" });
assert.deepEqual(resolveShortcut({ ...base, metaKey: true, key: "f" }), { type: "focus_search" });
assert.deepEqual(resolveShortcut({ ...base, metaKey: true, key: "l" }), { type: "focus_search" });
assert.deepEqual(resolveShortcut({ ...base, metaKey: true, key: "k" }), { type: "focus_search" });
assert.deepEqual(resolveShortcut({ ...base, ctrlKey: true, key: "K" }), { type: "focus_search" });
assert.deepEqual(resolveShortcut({ ...base, metaKey: true, shiftKey: true, key: "D" }), { type: "cycle_theme" });
assert.deepEqual(resolveShortcut({ ...base, ctrlKey: true, shiftKey: true, key: "d" }), { type: "cycle_theme" });
assert.deepEqual(resolveShortcut({ ...base, metaKey: true, key: "=" }), { type: "zoom_in" });
assert.deepEqual(resolveShortcut({ ...base, metaKey: true, key: "-" }), { type: "zoom_out" });
assert.deepEqual(resolveShortcut({ ...base, metaKey: true, key: "0" }), { type: "zoom_reset" });
assert.deepEqual(resolveShortcut({ ...base, metaKey: true, key: "w" }), { type: "close_or_dismiss" });
assert.deepEqual(resolveShortcut({ ...base, metaKey: true, key: "m" }), { type: "minimize" });
assert.deepEqual(resolveShortcut({ ...base, metaKey: true, key: "/" }), { type: "toggle_help" });

// Single-key '?' and '/' outside input, ignored while typing inside input
assert.deepEqual(resolveShortcut({ ...base, key: "?" }), { type: "toggle_help" });
assert.equal(resolveShortcut({ ...base, key: "?", isTypingTarget: true }), null);
assert.deepEqual(resolveShortcut({ ...base, key: "/" }), { type: "focus_search" });
assert.equal(resolveShortcut({ ...base, key: "/", isTypingTarget: true }), null);

// Google g + key Go-To navigation chords
assert.deepEqual(resolveGoChord("p"), { type: "switch_tab", tab: "timeline" });
assert.deepEqual(resolveGoChord("e"), { type: "switch_tab", tab: "explore" });
assert.deepEqual(resolveGoChord("d"), { type: "switch_tab", tab: "dedupe" });
assert.deepEqual(resolveGoChord("s"), { type: "switch_tab", tab: "overview" });
assert.deepEqual(resolveGoChord("a"), { type: "switch_tab", tab: "plan" });
assert.deepEqual(resolveGoChord("f"), { type: "switch_tab", tab: "family" });
assert.deepEqual(resolveGoChord("i"), { type: "switch_tab", tab: "ai" });
assert.deepEqual(resolveGoChord(","), { type: "switch_tab", tab: "settings" });
assert.equal(resolveGoChord("z"), null);

assert.deepEqual(resolveShortcut({ ...base, pendingChord: "g", key: "p" }), { type: "switch_tab", tab: "timeline" });
assert.deepEqual(resolveShortcut({ ...base, pendingChord: "g", key: "E" }), { type: "switch_tab", tab: "explore" });
assert.deepEqual(resolveShortcut({ ...base, pendingChord: "g", key: "d" }), { type: "switch_tab", tab: "dedupe" });
assert.deepEqual(resolveShortcut({ ...base, pendingChord: "g", key: "s" }), { type: "switch_tab", tab: "overview" });
assert.deepEqual(resolveShortcut({ ...base, pendingChord: "g", key: "a" }), { type: "switch_tab", tab: "plan" });
assert.deepEqual(resolveShortcut({ ...base, pendingChord: "g", key: "f" }), { type: "switch_tab", tab: "family" });
assert.deepEqual(resolveShortcut({ ...base, pendingChord: "g", key: "i" }), { type: "switch_tab", tab: "ai" });
assert.deepEqual(resolveShortcut({ ...base, pendingChord: "g", key: "," }), { type: "switch_tab", tab: "settings" });
assert.equal(resolveShortcut({ ...base, pendingChord: "g", key: "d", isTypingTarget: true }), null);

// Lightbox navigation arrows + Google Photos j/k/i shortcuts
assert.deepEqual(resolveShortcut({ ...base, key: "ArrowRight", lightboxOpen: true }), { type: "lightbox_next" });
assert.deepEqual(resolveShortcut({ ...base, key: "ArrowLeft", lightboxOpen: true }), { type: "lightbox_prev" });
assert.equal(resolveShortcut({ ...base, key: "ArrowRight", lightboxOpen: false }), null);
assert.deepEqual(resolveShortcut({ ...base, key: "j", lightboxOpen: true }), { type: "lightbox_next" });
assert.deepEqual(resolveShortcut({ ...base, key: "k", lightboxOpen: true }), { type: "lightbox_prev" });
assert.deepEqual(resolveShortcut({ ...base, key: "i", lightboxOpen: true }), { type: "toggle_lightbox_info" });
assert.equal(resolveShortcut({ ...base, key: "j", lightboxOpen: false }), null);
assert.equal(resolveShortcut({ ...base, key: "i", lightboxOpen: true, isTypingTarget: true }), null);

// singleKeyEnabled: false suppresses single-key shortcuts while keeping Cmd/Ctrl, Escape, and lightbox arrows active
assert.equal(resolveShortcut({ ...base, key: "/", singleKeyEnabled: false }), null);
assert.equal(resolveShortcut({ ...base, key: "?", singleKeyEnabled: false }), null);
assert.equal(resolveShortcut({ ...base, pendingChord: "g", key: "d", singleKeyEnabled: false }), null);
assert.equal(resolveShortcut({ ...base, key: "j", lightboxOpen: true, singleKeyEnabled: false }), null);
assert.equal(resolveShortcut({ ...base, key: "k", lightboxOpen: true, singleKeyEnabled: false }), null);
assert.equal(resolveShortcut({ ...base, key: "i", lightboxOpen: true, singleKeyEnabled: false }), null);
assert.deepEqual(resolveShortcut({ ...base, key: "ArrowRight", lightboxOpen: true, singleKeyEnabled: false }), { type: "lightbox_next" });
assert.deepEqual(resolveShortcut({ ...base, key: "Escape", singleKeyEnabled: false }), { type: "escape" });
assert.deepEqual(resolveShortcut({ ...base, key: "Escape", isTypingTarget: true }), { type: "escape" });
assert.deepEqual(resolveShortcut({ ...base, metaKey: true, key: "w", isTypingTarget: true }), { type: "close_or_dismiss" });
assert.deepEqual(resolveShortcut({ ...base, ctrlKey: true, key: "W", isTypingTarget: true, singleKeyEnabled: false }), { type: "close_or_dismiss" });
assert.deepEqual(resolveShortcut({ ...base, metaKey: true, key: "k", singleKeyEnabled: false }), { type: "focus_search" });
assert.deepEqual(resolveShortcut({ ...base, metaKey: true, shiftKey: true, key: "D", singleKeyEnabled: false }), { type: "cycle_theme" });

// Platform formatting helper
assert.equal(formatShortcutForPlatform("⌘ K", true), "⌘ K");
assert.equal(formatShortcutForPlatform("⌘ K", false), "Ctrl+K");
assert.equal(formatShortcutForPlatform("⌘⇧D", false), "Ctrl+Shift+D");
assert.equal(formatShortcutForPlatform("⌥⌘←", false), "Alt+Ctrl+←");
assert.equal(formatShortcutForPlatform("⌘", false), "Ctrl");
assert.equal(formatShortcutForPlatform("⌥", false), "Alt");
assert.equal(formatShortcutForPlatform("⇧", false), "Shift");

// Docs and Suggested Actions structure
assert.ok(CHROME_SHORTCUT_DOCS.length >= 20);
assert.ok(SUGGESTED_SHORTCUT_ACTIONS.length >= 6);
const suggestedIds = new Set(SUGGESTED_SHORTCUT_ACTIONS.map((a) => a.actionId));
for (const requiredId of [
  "focus_search",
  "goto_dedupe",
  "goto_plan",
  "goto_explore",
  "cycle_theme",
  "new_source",
  "open_settings",
]) {
  assert.ok(suggestedIds.has(requiredId), `Missing suggested action: ${requiredId}`);
}

console.log(
  "shortcuts test passed:",
  CHROME_SHORTCUT_DOCS.length,
  "documented bindings,",
  SUGGESTED_SHORTCUT_ACTIONS.length,
  "suggested actions"
);

for (const modifier of [{ metaKey: true }, { ctrlKey: true }]) {
  const event = { ...base, ...modifier, isTypingTarget: true, lightboxOpen: true, singleKeyEnabled: false };
  for (const key of ["+", "="]) {
    assert.deepEqual(resolveShortcut({ ...event, shiftKey: true, key }), { type: "zoom_in" });
  }
  assert.deepEqual(resolveShortcut({ ...event, key: "P", shiftKey: true }), { type: "command_palette" });
  assert.equal(resolveShortcut({ ...event, key: "=", altKey: true }), null);
}
assert.equal(resolveShortcut({ ...base, key: "f", metaKey: true, ctrlKey: true }), null);

const preferences = new Map();
globalThis.window = { localStorage: {
  getItem: key => preferences.get(key) ?? null,
  setItem: (key, value) => preferences.set(key, value),
} };
const zoom = await import("./fontZoom.ts");
assert.equal(zoom.getFontPercent(), 100);
zoom.changeFont("zoom_in");
assert.equal(zoom.getFontPercent(), 110);
assert.equal((await import("./fontZoom.ts?relaunch")).getFontPercent(), 110);
for (let i = 0; i < 10; i++) zoom.changeFont("zoom_in");
assert.equal(zoom.getFontPercent(), 140);
for (let i = 0; i < 10; i++) zoom.changeFont("zoom_out");
assert.equal(zoom.getFontPercent(), 80);
zoom.changeFont("zoom_reset");
assert.equal(zoom.getFontPercent(), 100);
