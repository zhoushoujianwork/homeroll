import assert from "node:assert/strict";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { windowDragProps, windowNoDragProps } from "./windowDrag.ts";

// React must preserve both strings. Tauri interprets an absent or bare
// attribute differently from an explicit "false" or "deep".
const toolbar = createElement("header", windowDragProps,
  createElement("div", null, "Photos"),
  createElement("div", windowNoDragProps, createElement("button", null, "Add")),
);
assert.equal(
  renderToStaticMarkup(toolbar),
  '<header data-tauri-drag-region="deep"><div>Photos</div><div data-tauri-drag-region="false"><button>Add</button></div></header>',
);
for (const props of [windowDragProps, windowNoDragProps]) {
  assert.deepEqual(Object.keys(props), ["data-tauri-drag-region"], "Only Tauri should handle window gestures");
}
console.log("Toolbar drag regions and control exclusions passed");
