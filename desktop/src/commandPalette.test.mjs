import assert from "node:assert/strict";
import { loadLastCommand, paletteResults, rememberCommand } from "./paletteCommands.ts";

const prefs = new Map();
globalThis.window = {
  localStorage: {
    getItem: k => prefs.get(k) ?? null,
    setItem: (k, v) => prefs.set(k, v),
  },
};

const initial = paletteResults("", loadLastCommand());
assert.equal(initial[0].id, "focus_search");
assert.equal(new Set(initial.map(i => i.id)).size, initial.length);
assert.deepEqual(paletteResults("", "unavailable"), initial);
rememberCommand("zoom_reset");
const reopened = paletteResults(" ", loadLastCommand());
assert.deepEqual(reopened[0].command, { type: "zoom_reset" });
assert.deepEqual(reopened.slice(1), initial.filter(i => i.id !== "zoom_reset"));
assert.deepEqual(paletteResults("字体", loadLastCommand()).map(i => i.id), ["zoom_in", "zoom_out", "zoom_reset"]);
assert.equal(paletteResults("PhOtOs", loadLastCommand())[0].id, "timeline");
assert.equal(paletteResults("font increase", null)[0].id, "zoom_in");
assert.deepEqual(paletteResults("missing", null), []);
assert.equal(loadLastCommand(), "zoom_reset");
delete globalThis.window;
assert.doesNotThrow(() => rememberCommand("zoom_out"));
assert.equal(loadLastCommand(), null);
console.log("Command palette tests passed");
