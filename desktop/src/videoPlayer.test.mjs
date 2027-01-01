import assert from "node:assert/strict";
import { playbackTime, seekTarget } from "./videoPlayback.ts";

assert.equal(playbackTime(0), "0:00");
assert.equal(playbackTime(3599.99), "59:59");
assert.equal(playbackTime(3601), "1:00:01");
assert.equal(playbackTime(370000), "102:46:40");
for (const invalid of [Infinity, NaN, -1]) {
  assert.equal(playbackTime(invalid), "–:––");
  assert.equal(seekTarget(1, invalid), null);
}
assert.equal(seekTarget(Infinity, 30), null);
assert.equal(seekTarget(0, 0), null);
assert.equal(seekTarget(-10, 4), 0);
assert.equal(seekTarget(3.5, 4), 3.5);
assert.equal(seekTarget(10, 4), 4);
