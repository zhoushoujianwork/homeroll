import type { MobilePairingSession, MobileStatus, PendingMobileRequest } from "./api";
import { tr } from "./i18n.ts";

// Older Core versions accept a body but issue a generic code. Never show
// one as a member invitation, even when it has a valid URI and QR image.
export function matchesMemberInvitation(id: string, session: MobilePairingSession, shareCloud = false): boolean {
  if (shareCloud ? session.share_cloud !== true : session.share_cloud !== undefined && session.share_cloud !== false) return false;
  return Boolean(id && session.member_id === id && session.session_id &&
    session.uri?.startsWith("homeroll-pair://v1/lan?d=") && Number.isFinite(session.expires_at));
}

export type MobileReceiverStatus = Pick<
  MobileStatus,
  "running" | "enabled" | "available" | "port" | "last_error" | "online_count"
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
  if (status.running) {
    const count = status.online_count ?? 0;
    return count > 0 ? tr("{0} 台在线", count) : tr("接收就绪");
  }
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

export type MobilePipelineStatus = Pick<
  MobileStatus,
  | "archive_configured"
  | "archive_target_label"
  | "auto_archive_enabled"
  | "auto_archive_state"
  | "inbox_staging_count"
  | "inbox_staging_bytes"
  | "inbox_releasable_count"
  | "inbox_releasable_bytes"
>;

export interface MobileArchiveStagePill {
  label: string;
  tone: MobileReceiverTone;
}

export function mobileArchiveStagePill(
  status: MobilePipelineStatus | null
): MobileArchiveStagePill {
  if (!status?.archive_configured) {
    return { label: tr("未配置归档目录"), tone: "warn" };
  }
  if (status.auto_archive_enabled) {
    return { label: tr("自动归档已开启"), tone: "ok" };
  }
  return { label: tr("手动归档"), tone: "subtle" };
}

export interface MobileInboxSummary {
  stagingCount: number;
  stagingBytes: number;
  releasableCount: number;
  releasableBytes: number;
  pendingArchiveCount: number;
  hasStagingOrReleasable: boolean;
}

export function mobileInboxSummary(
  status: MobilePipelineStatus | null
): MobileInboxSummary {
  const stagingCount = Math.max(0, status?.inbox_staging_count ?? 0);
  const stagingBytes = Math.max(0, status?.inbox_staging_bytes ?? 0);
  const releasableCount = Math.max(0, status?.inbox_releasable_count ?? 0);
  const releasableBytes = Math.max(0, status?.inbox_releasable_bytes ?? 0);
  const pendingArchiveCount = Math.max(0, stagingCount - releasableCount);
  return {
    stagingCount,
    stagingBytes,
    releasableCount,
    releasableBytes,
    pendingArchiveCount,
    hasStagingOrReleasable: stagingCount > 0 || releasableCount > 0,
  };
}

export interface PartitionedMobileDevices<T extends { revoked: boolean }> {
  activeDevices: T[];
  revokedDevices: T[];
}

export function partitionMobileDevices<T extends { revoked: boolean }>(
  devices: readonly T[] | null | undefined
): PartitionedMobileDevices<T> {
  const activeDevices: T[] = [];
  const revokedDevices: T[] = [];
  if (!devices) return { activeDevices, revokedDevices };
  for (const device of devices) {
    if (device.revoked) {
      revokedDevices.push(device);
    } else {
      activeDevices.push(device);
    }
  }
  return { activeDevices, revokedDevices };
}

/** The desktop never receives the expected code. Only a phone's displayed SAS can authorize export. */
export function credentialApproval(
  request: PendingMobileRequest,
  code: string,
  nowMs: number
) {
  const deadline = request.expires_at > 1e12 ? request.expires_at : request.expires_at * 1000;
  const digits = /^(\d{3})[- ]?(\d{3})$/.exec(code.trim());
  if (request.purpose !== "cloud_credentials" || !request.cloud_target?.trim() ||
      !request.device_name.trim() || !request.request_id || !Number.isFinite(deadline) ||
      deadline <= nowMs || !digits) return null;
  return {
    request_id: request.request_id,
    confirm_credentials: true as const,
    sas_code: digits[1] + "-" + digits[2],
  };
}

// Keep the current phone selected even when a newer request arrives first in the list.
export function nextPhonePrompt(requests: readonly PendingMobileRequest[], current: string,
  deferred: ReadonlySet<string>, now: number) {
  const valid = requests.filter(r => r.request_id && !deferred.has(r.request_id) &&
    Number.isFinite(r.expires_at) && (r.expires_at > 1e12 ? r.expires_at : r.expires_at * 1000) > now &&
    (r.purpose === "cloud_credentials" ? !!r.cloud_target && !!r.device_name :
      !r.purpose && /^\d{3}-?\d{3}$/.test(r.sas_code)));
  return valid.find(r => r.request_id === current) ?? valid[0];
}

export function pairingCloudFeedback(requested: boolean, included?: boolean) {
  if (included === true) return tr("电脑已在加密的配对回复中加入云端密钥。请在手机上核对并按需开启公网同步。");
  if (requested) return tr("本次仅连接局域网。请检查电脑的云端凭证，更新两端 App 后重新邀请。");
  return tr("本次仅连接局域网。");
}

export function familyInboxAction(action: "preview" | "enable" | "disable" | "check", ticket?: string) {
  if (action === "check") return { action, confirm: true };
  if (action === "preview") return { action };
  if (action === "disable") return { action, confirm: true };
  return ticket ? { action, preview_id: ticket, confirm: true } : null;
}
