import assert from "node:assert/strict";
import { onOptionsCleared, alignmentKey, clearOptions, optionGeneration, savedAlignment, savedNumber, saveOption } from "./rememberedOptions.ts";

globalThis.window = new EventTarget();
globalThis.localStorage = {
  getItem(key) { return this[key] ?? null; },
  setItem(key, value) { this[key] = value; },
  removeItem(key) { delete this[key]; },
  other: "preserve",
};
const limits = [100, 1000, 0];
assert.equal(savedNumber("people", limits), undefined);
saveOption("people", 0);
assert.equal(savedNumber("people", limits), 0);
assert.equal(savedNumber("search", limits), undefined);
saveOption("search", 1000);
saveOption("search", undefined);
assert.equal(savedNumber("search", limits), undefined);
saveOption("people", -1);
assert.equal(savedNumber("people", limits), undefined);
const first = await alignmentKey("private.example/a");
const second = await alignmentKey("private.example/b");
assert.ok(first && second && first !== second);
saveOption(first, { indexCloudOnly: false, includeMultipart: true, secret: "never", confirm: true });
assert.deepEqual(savedAlignment(first), { indexCloudOnly: false, includeMultipart: true });
assert.equal(savedAlignment(second), undefined);
assert.doesNotMatch(JSON.stringify(localStorage), /private|never|confirm/);
saveOption("capacity", 500);
const previous = optionGeneration();
let updates = 0;
const stop = onOptionsCleared(() => updates++);
assert.ok(clearOptions());
assert.equal(updates, 1);
stop();
assert.equal(savedAlignment(first), undefined);
assert.equal(savedNumber("capacity", [500]), undefined);
assert.equal(saveOption("capacity", 500, previous), false);
assert.equal(localStorage.other, "preserve");
globalThis.localStorage = undefined;
assert.equal(savedNumber("search", limits), undefined);
assert.equal(saveOption("capacity", 500), false);
assert.equal(clearOptions(), false);
console.log("Remembered choices: isolation, allowlist, opt-out, reset and unavailable storage passed");
