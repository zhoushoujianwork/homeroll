import assert from "node:assert/strict";
import { test } from "node:test";
import { hoverDelay, scheduleLiveHover } from "./liveHover.ts";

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
