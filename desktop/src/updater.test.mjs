import assert from "node:assert/strict";
import {
  applyUpdatePreview,
  formatChannelLabel,
  formatToolbarBadge,
  formatUpdateBytes,
  formatVersionDetail,
  shouldConfirmBeforeQuit,
} from "./updater.ts";

const releaseInfo = {
  version: "0.9.0",
  build: 9,
  channel: "release",
  prerelease: false,
};

const devInfo = {
  version: "0.9.0",
  build: 9,
  channel: "dev",
  prerelease: true,
};

// 1. Normal release & dev badges
const bRelease = formatToolbarBadge(releaseInfo, {
  phase: "up_to_date",
  installed_version: "0.9.0",
  installed_build: 9,
  channel: "release",
  auto_check: true,
  auto_download: false,
});
assert.equal(bRelease.label, "v0.9.0");
assert.equal(bRelease.tone, "neutral");
assert.equal(bRelease.showDot, false);
assert.match(bRelease.ariaLabel, /v0\.9\.0/);
assert.match(bRelease.ariaLabel, /Build 9/);

const bDev = formatToolbarBadge(devInfo, {
  phase: "disabled",
  installed_version: "0.9.0",
  installed_build: 9,
  channel: "dev",
  auto_check: true,
  auto_download: false,
});
assert.equal(bDev.label, "v0.9.0 Dev");
assert.equal(bDev.tone, "neutral");
assert.equal(bDev.showDot, false);

// 2. Long pre-release version stays compact without duplicating "Dev"
const bLong = formatToolbarBadge(
  { version: "0.9.0-beta.12", build: 12, channel: "dev", prerelease: true },
  null
);
assert.equal(bLong.label, "v0.9.0-beta.12");
assert.equal(bLong.tone, "neutral");

// 3. Checking phase
const bChecking = formatToolbarBadge(releaseInfo, {
  phase: "checking",
  installed_version: "0.9.0",
  installed_build: 9,
  channel: "release",
  auto_check: true,
  auto_download: false,
});
assert.equal(bChecking.label, "检查中…");
assert.equal(bChecking.tone, "progress");

// 4. Available phase shows target version, dot, and accessible installed+target label
const bAvail = formatToolbarBadge(releaseInfo, {
  phase: "available",
  installed_version: "0.9.0",
  installed_build: 9,
  channel: "release",
  target_version: "0.9.1",
  target_build: 10,
  auto_check: true,
  auto_download: false,
});
assert.equal(bAvail.label, "↑ 0.9.1");
assert.equal(bAvail.tone, "available");
assert.equal(bAvail.showDot, true);
assert.match(bAvail.ariaLabel, /v0\.9\.0/);
assert.match(bAvail.ariaLabel, /v0\.9\.1/);

// 5. Downloading & verifying
const bDown = formatToolbarBadge(releaseInfo, {
  phase: "downloading",
  installed_version: "0.9.0",
  installed_build: 9,
  channel: "release",
  target_version: "0.9.1",
  progress: 42.4,
  auto_check: true,
  auto_download: false,
});
assert.equal(bDown.label, "42%");
assert.equal(bDown.tone, "progress");
assert.equal(bDown.showDot, true);

const bVerify = formatToolbarBadge(releaseInfo, {
  phase: "verifying",
  installed_version: "0.9.0",
  installed_build: 9,
  channel: "release",
  target_version: "0.9.1",
  auto_check: true,
  auto_download: false,
});
assert.equal(bVerify.label, "校验中…");
assert.equal(bVerify.tone, "progress");
assert.equal(bVerify.showDot, true);

// 6. Ready & armed install-on-quit
const bReady = formatToolbarBadge(releaseInfo, {
  phase: "ready",
  installed_version: "0.9.0",
  installed_build: 9,
  channel: "release",
  target_version: "0.9.1",
  install_on_quit: false,
  auto_check: true,
  auto_download: false,
});
assert.equal(bReady.label, "↑ 就绪");
assert.equal(bReady.tone, "ready");
assert.equal(bReady.showDot, true);

const bOnQuit = formatToolbarBadge(releaseInfo, {
  phase: "ready",
  installed_version: "0.9.0",
  installed_build: 9,
  channel: "release",
  target_version: "0.9.1",
  install_on_quit: true,
  auto_check: true,
  auto_download: false,
});
assert.equal(bOnQuit.label, "退出安装");
assert.equal(bOnQuit.tone, "ready");

// 7. Error phase
const bErr = formatToolbarBadge(releaseInfo, {
  phase: "error",
  installed_version: "0.9.0",
  installed_build: 9,
  channel: "release",
  error: "Ed25519 signature mismatch",
  auto_check: true,
  auto_download: false,
});
assert.equal(bErr.label, "更新失败");
assert.equal(bErr.tone, "error");
assert.equal(bErr.showDot, true);

// 8. Detail, channel, bytes, quit confirmation, preview overlay
assert.equal(formatVersionDetail("0.9.0", 9, "dev"), "v0.9.0 · Build 9");
assert.equal(formatChannelLabel("dev", false), "Dev");
assert.equal(formatChannelLabel("release", false), "Release");
assert.equal(formatUpdateBytes(0), "0 B");
assert.equal(formatUpdateBytes(1024 * 1024 * 12.4), "12.4 MB");
assert.equal(shouldConfirmBeforeQuit(0), false);
assert.equal(shouldConfirmBeforeQuit(2), true);

const previewed = applyUpdatePreview(null, null, {
  phase: "downloading",
  target_version: "0.9.1",
  progress: 42,
});
assert.equal(previewed?.phase, "downloading");
assert.equal(previewed?.progress, 42);
assert.equal(applyUpdatePreview(previewed, null, { clear: true }), null);

console.log("updater test passed: all badge, formatting, quit-guard, and preview cases verified");
