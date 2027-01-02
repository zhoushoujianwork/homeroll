import assert from "node:assert/strict";
import { test } from "node:test";
import { hoverDelay, reveal, scheduleLiveHover } from "./liveHover.ts";

test("Live Photo hover waits, cancels stale reads and plays only a verified companion", async t => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const plays = [];
  const lookups = [];
  const begin = id => scheduleLiveHover(id, (key, signal) =>
    new Promise(resolve => lookups.push({ key, signal, resolve })), replica => plays.push(replica));
  const local = { status: "verified", uri: "/fixtures/clip.mov", replica_id: "r1" };
  const timer = t.mock.timers;
  begin("brief").abort();
  begin("slow");
  timer.tick(hoverDelay - 1);
  assert.equal(lookups.length, 0);
  timer.tick(1);
  assert.equal(lookups[0].key, "slow");
  const remote = begin("remote");
  assert.ok(lookups[0].signal.aborted);
  lookups[0].resolve({ asset_id: "slow", copies: [local] });
  timer.tick(hoverDelay);
  lookups[1].resolve({ asset_id: "remote", copies: [{ ...local, uri: "s3://bucket/clip.mov" }] });
  await Promise.resolve();
  assert.ok(remote.signal.aborted);
  assert.deepEqual(plays, []);
  const playing = begin("local");
  timer.tick(hoverDelay);
  lookups[2].resolve({ asset_id: "local", copies: [local] });
  await Promise.resolve();
  assert.deepEqual(plays, ["r1"]);
  begin("next").abort();
  assert.ok(playing.signal.aborted);
});

test("a rapid pass cannot start verification, even across 100 tiles", t => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  let reads = 0;
  assert.ok(hoverDelay >= 120 && hoverDelay <= 200);
  for (let i = 0; i < 100; i++) {
    const scheduled = scheduleLiveHover(String(i), () => { reads++; }, assert.fail);
    t.mock.timers.tick(100);
    scheduled.abort();
  }
  t.mock.timers.tick(1000);
  assert.equal(reads, 0);
});

test("show only after the first decoded frame, never after cancellation", () => {
  const shown = [];
  const callbacks = [];
  const canceled = [];
  const video = {
    classList: { add: token => shown.push(token) },
    requestVideoFrameCallback: cb => callbacks.push(cb),
    cancelVideoFrameCallback: id => canceled.push(id),
  };
  const stale = new AbortController();
  reveal(video, stale.signal);
  stale.abort();
  callbacks[0]();
  assert.deepEqual(canceled, [1]);
  reveal(video, new AbortController().signal);
  assert.deepEqual(shown, []);
  callbacks[1]();
  assert.deepEqual(shown, ["is-playing"]);
});
