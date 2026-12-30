import assert from "node:assert/strict";
import {
  credentialApproval,
  matchesMemberInvitation,
  nextPhonePrompt,
  isMobileListenerStalled,
  mobileArchiveStagePill,
  mobileInboxSummary,
  mobileReceiverLabel,
  mobileReceiverNotice,
  mobileReceiverTone,
  partitionMobileDevices,
} from "./mobileReceiver.ts";

const invitation = {
  session_id: "ps_test", uri: "homeroll-pair://v1/lan?d=fixture", expires_at: 1234,
};
assert.equal(matchesMemberInvitation("mom", invitation), false);
assert.equal(matchesMemberInvitation("mom", { ...invitation, member_id: "dad" }), false);
assert.equal(matchesMemberInvitation("mom", { ...invitation, member_id: "mom" }), true);
assert.equal(matchesMemberInvitation("mom", { ...invitation, member_id: "mom", uri: "" }), false);

const targeted = { ...invitation, member_id: "mom" };
const shared = { ...targeted, share_cloud: true };
assert.equal(matchesMemberInvitation("mom", targeted, true), false);
assert.equal(matchesMemberInvitation("mom", { ...targeted, share_cloud: false }, true), false);
assert.equal(matchesMemberInvitation("mom", { ...targeted, share_cloud: "true" }, true), false);
assert.equal(matchesMemberInvitation("mom", shared), false);
assert.equal(matchesMemberInvitation("dad", shared, true), false);
assert.equal(matchesMemberInvitation("mom", shared, true), true);

const running = {
  running: true,
  enabled: true,
  available: true,
  port: 47892,
};

const disabled = {
  running: false,
  enabled: false,
  available: true,
  port: 47892,
};

const unavailable = {
  running: false,
  enabled: true,
  available: false,
  port: 47892,
};

const stalledPortBusy = {
  running: false,
  enabled: true,
  available: true,
  port: 47892,
  last_error: "listen tcp :47892: bind: address already in use",
};

const stalledOtherError = {
  running: false,
  enabled: true,
  available: true,
  port: 47892,
  last_error: "permission denied",
};

const stalledNoError = {
  running: false,
  enabled: true,
  available: true,
  port: 47892,
};

// Stalled detection, labels, and pill tones
assert.equal(isMobileListenerStalled(true, running), false);
assert.equal(isMobileListenerStalled(true, disabled), false);
assert.equal(isMobileListenerStalled(true, unavailable), false);
assert.equal(isMobileListenerStalled(false, stalledPortBusy), false);
assert.equal(isMobileListenerStalled(true, stalledPortBusy), true);

assert.equal(mobileReceiverLabel(false, running), "不可用");
assert.equal(mobileReceiverLabel(true, null), "不可用");
assert.equal(mobileReceiverLabel(true, running), "接收就绪");
assert.equal(mobileReceiverLabel(true, { ...running, online_count: 0 }), "接收就绪");
assert.equal(mobileReceiverLabel(true, { ...running, online_count: 1 }), "1 台在线");
assert.equal(mobileReceiverLabel(true, { ...running, online_count: 3 }), "3 台在线");
assert.equal(mobileReceiverLabel(true, { ...disabled, online_count: 1 }), "已关闭");
assert.equal(mobileReceiverLabel(false, { ...running, online_count: 1 }), "不可用");
assert.equal(mobileReceiverLabel(true, disabled), "已关闭");
assert.equal(mobileReceiverLabel(true, unavailable), "不可用");
assert.equal(mobileReceiverLabel(true, stalledPortBusy), "未监听");

assert.equal(mobileReceiverTone(false, running), "subtle");
assert.equal(mobileReceiverTone(true, running), "ok");
assert.equal(mobileReceiverTone(true, disabled), "subtle");
assert.equal(mobileReceiverTone(true, unavailable), "subtle");
assert.equal(mobileReceiverTone(true, stalledPortBusy), "warn");

// Notice derivation and retry button gating
assert.equal(mobileReceiverNotice(true, running, ""), null);
assert.equal(mobileReceiverNotice(true, disabled, ""), null);
assert.equal(mobileReceiverNotice(false, stalledPortBusy, ""), null);

const portBusyNotice = mobileReceiverNotice(true, stalledPortBusy, "");
assert.deepEqual(portBusyNotice, {
  message: "局域网端口（47892）被占用，未能自动启动。请关闭冲突进程后重试。",
  canRetry: true,
});

const otherNotice = mobileReceiverNotice(true, stalledOtherError, "");
assert.deepEqual(otherNotice, {
  message: "局域网接收未能启动：permission denied",
  canRetry: true,
});

const fallbackNotice = mobileReceiverNotice(true, stalledNoError, "");
assert.deepEqual(fallbackNotice, {
  message: "局域网接收当前未监听，可尝试重新启动。",
  canRetry: true,
});

// Explicit action error takes precedence and stays unified with retry button when stalled
const actionErrorWhileStalled = mobileReceiverNotice(
  true,
  stalledPortBusy,
  "无法切换局域网接收：bind failed"
);
assert.deepEqual(actionErrorWhileStalled, {
  message: "无法切换局域网接收：bind failed",
  canRetry: true,
});

// Explicit action error when running or disabled does not show listener retry button
const actionErrorWhileRunning = mobileReceiverNotice(
  true,
  running,
  "生成配对二维码失败：timeout"
);
assert.deepEqual(actionErrorWhileRunning, {
  message: "生成配对二维码失败：timeout",
  canRetry: false,
});

// Falls back to listen_addr port when status.port is 0
const listenAddrNotice = mobileReceiverNotice(
  true,
  { ...stalledPortBusy, port: 0, listen_addr: "0.0.0.0:48000" },
  ""
);
assert.equal(
  listenAddrNotice?.message,
  "局域网端口（48000）被占用，未能自动启动。请关闭冲突进程后重试。"
);

// Two-stage storage pipeline status pills
assert.deepEqual(mobileArchiveStagePill(null), {
  label: "未配置归档目录",
  tone: "warn",
});
assert.deepEqual(mobileArchiveStagePill({ archive_configured: false }), {
  label: "未配置归档目录",
  tone: "warn",
});
assert.deepEqual(
  mobileArchiveStagePill({ archive_configured: true, auto_archive_enabled: false }),
  {
    label: "手动归档",
    tone: "subtle",
  }
);
assert.deepEqual(
  mobileArchiveStagePill({ archive_configured: true, auto_archive_enabled: true }),
  {
    label: "自动归档已开启",
    tone: "ok",
  }
);

// Inbox staging & releasable counters
assert.deepEqual(mobileInboxSummary(null), {
  stagingCount: 0,
  stagingBytes: 0,
  releasableCount: 0,
  releasableBytes: 0,
  pendingArchiveCount: 0,
  hasStagingOrReleasable: false,
});
assert.deepEqual(
  mobileInboxSummary({
    inbox_staging_count: 14,
    inbox_staging_bytes: 52_000_000,
    inbox_releasable_count: 9,
    inbox_releasable_bytes: 34_000_000,
  }),
  {
    stagingCount: 14,
    stagingBytes: 52_000_000,
    releasableCount: 9,
    releasableBytes: 34_000_000,
    pendingArchiveCount: 5,
    hasStagingOrReleasable: true,
  }
);
assert.deepEqual(
  mobileInboxSummary({
    inbox_staging_count: 3,
    inbox_staging_bytes: 9_000_000,
    inbox_releasable_count: 5,
    inbox_releasable_bytes: 12_000_000,
  }),
  {
    stagingCount: 3,
    stagingBytes: 9_000_000,
    releasableCount: 5,
    releasableBytes: 12_000_000,
    pendingArchiveCount: 0,
    hasStagingOrReleasable: true,
  }
);

// Active vs revoked device partitioning
assert.deepEqual(partitionMobileDevices(null), {
  activeDevices: [],
  revokedDevices: [],
});
assert.deepEqual(partitionMobileDevices([]), {
  activeDevices: [],
  revokedDevices: [],
});
assert.deepEqual(
  partitionMobileDevices([
    { id: "mob_old", revoked: true },
    { id: "mob_active_1", revoked: false },
    { id: "mob_old_2", revoked: true },
    { id: "mob_active_2", revoked: false },
  ]),
  {
    activeDevices: [
      { id: "mob_active_1", revoked: false },
      { id: "mob_active_2", revoked: false },
    ],
    revokedDevices: [
      { id: "mob_old", revoked: true },
      { id: "mob_old_2", revoked: true },
    ],
  }
);
assert.deepEqual(
  partitionMobileDevices([{ id: "mob_only_revoked", revoked: true }]),
  {
    activeDevices: [],
    revokedDevices: [{ id: "mob_only_revoked", revoked: true }],
  }
);

console.log("Mobile receiver status, tone, notice, pipeline, partitioning, and retry checks passed");

const now = 1_800_000_000_000;
const request = {
  request_id: "abc",
  purpose: "cloud_credentials",
  cloud_target: "test/photos",
  device_name: "Phone",
  expires_at: now / 1000 + 120,
  sas_code: "",
};
for (const input of ["012345", "012-345", "012 345"]) {
  assert.deepEqual(credentialApproval(request, input, now), {
    request_id: "abc",
    confirm_credentials: true,
    sas_code: "012-345",
  });
}
for (const input of ["", "12345", "123-4567", "A12-345", "123_456"]) {
  assert.equal(credentialApproval(request, input, now), null);
}
for (const patch of [
  { purpose: undefined, sas_code: "012-345" }, { purpose: "other" },
  { cloud_target: "" }, { device_name: " " }, { request_id: "" },
  { expires_at: now }, { expires_at: now / 1000 }, { expires_at: NaN },
]) {
  assert.equal(credentialApproval({ ...request, ...patch }, "012345", now), null);
}

{
  const pair = {request_id:"pair", expires_at: 42, sas_code:"123-456"};
  const keys = {request_id:"keys", expires_at: 41, purpose:"cloud_credentials", cloud_target:"a", device_name:"phone"};
  const pick = (id="", skip=[], now=40000) => nextPhonePrompt([keys,pair], id, new Set(skip), now)?.request_id;
  assert.equal(pick(), "keys");
  assert.equal(pick("pair"), "pair");
  assert.equal(pick("", ["keys"]), "pair");
  assert.equal(pick("keys", [], 41000), "pair");
  assert.equal(pick("", [], 42000), undefined);
  assert.equal(nextPhonePrompt([{...pair,purpose:"other"}],"",new Set(),40000), undefined);
}

import { familyInboxAction, pairingCloudFeedback } from "./mobileReceiver.ts";
assert.notEqual(pairingCloudFeedback(true, true), pairingCloudFeedback(true, false));
assert.equal(pairingCloudFeedback(true), pairingCloudFeedback(true, false));
assert.notEqual(pairingCloudFeedback(false), pairingCloudFeedback(true, false));
assert.deepEqual(familyInboxAction("check", "unused"), {action:"check",confirm:true});
assert.deepEqual(familyInboxAction("preview"), {action: "preview"});
assert.equal(familyInboxAction("enable", ""), null);
assert.deepEqual(familyInboxAction("enable","fixture"), {action:"enable",preview_id:"fixture",confirm:true});
assert.deepEqual(familyInboxAction("disable","stale"), {action:"disable",confirm:true});
