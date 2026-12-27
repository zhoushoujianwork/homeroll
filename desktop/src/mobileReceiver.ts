import type { MobileStatus } from "./api";
import { tr } from "./i18n.ts";

export type MobileReceiverStatus = Pick<
  MobileStatus,
  "running" | "enabled" | "available" | "port" | "last_error"
> & {
  listen_addr?: string;
};

export type MobileReceiverTone = "ok" | "warn" | "subtle";

export interface MobileReceiverNotice {
  message: string;
  canRetry: boolean;
}

export function isMobileListenerStalled(
  online: boolean,
  status: MobileReceiverStatus | null
): boolean {
  return Boolean(online && status?.enabled && status.available && !status.running);
}

export function mobileReceiverLabel(
  online: boolean,
  status: MobileReceiverStatus | null
): string {
  if (!online || !status) return tr("不可用");
  if (status.running) return tr("接收就绪");
  if (!status.available) return tr("不可用");
  return status.enabled ? tr("未监听") : tr("已关闭");
}

export function mobileReceiverTone(
  online: boolean,
  status: MobileReceiverStatus | null
): MobileReceiverTone {
  if (online && status?.running) return "ok";
  if (isMobileListenerStalled(online, status)) return "warn";
  return "subtle";
}

export function mobileReceiverNotice(
  online: boolean,
  status: MobileReceiverStatus | null,
  actionError: string
): MobileReceiverNotice | null {
  const stalled = isMobileListenerStalled(online, status);
  const trimmedError = actionError.trim();
  if (trimmedError) {
    return { message: trimmedError, canRetry: stalled };
  }
  if (!stalled || !status) {
    return null;
  }
  const lastError = status.last_error?.trim() ?? "";
  if (lastError) {
    if (/address already in use/i.test(lastError)) {
      const port = status.port > 0
        ? String(status.port)
        : status.listen_addr?.match(/:(\d+)$/)?.[1] ?? "47892";
      return {
        message: tr("局域网端口（{0}）被占用，未能自动启动。请关闭冲突进程后重试。", port),
        canRetry: true,
      };
    }
    return {
      message: tr("局域网接收未能启动：{0}", lastError),
      canRetry: true,
    };
  }
  return {
    message: tr("局域网接收当前未监听，可尝试重新启动。"),
    canRetry: true,
  };
}
