import assert from "node:assert/strict";
import {
  isMobileListenerStalled,
  mobileReceiverLabel,
  mobileReceiverNotice,
  mobileReceiverTone,
} from "./mobileReceiver.ts";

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

console.log("Mobile receiver status, tone, notice, and retry checks passed");
