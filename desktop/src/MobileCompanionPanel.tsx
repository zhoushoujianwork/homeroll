import { FamilyInbox } from "./FamilyInbox";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  api,
  type MobileDeviceInfo,
  type MobilePairingSession,
  type PendingMobileRequest,
} from "./api";
import { credentialApproval } from "./mobileReceiver";
import { formatBytes } from "./archive";
import { tr } from "./i18n";
import {
  mobileArchiveStagePill,
  mobileInboxSummary,
  mobileReceiverLabel,
  mobileReceiverNotice,
  mobileReceiverTone,
  partitionMobileDevices,
  type MobileReceiver,
} from "./useMobileReceiver";
import { BrandLogo, IconArchiveCheck, IconCopy, IconRefresh, IconShield } from "./icons";
import "./mobileCompanion.css";

export function SmartphoneIcon() {
  return (
    <svg
      width="17"
      height="17"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.8"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
    >
      <rect x="6" y="2.5" width="12" height="19" rx="2.8" />
      <line x1="10" y1="18" x2="14" y2="18" />
    </svg>
  );
}

export function QrCodeIcon() {
  return (
    <svg
      width="14"
      height="14"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.9"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
    >
      <rect x="3" y="3" width="7" height="7" rx="1.2" />
      <rect x="14" y="3" width="7" height="7" rx="1.2" />
      <rect x="3" y="14" width="7" height="7" rx="1.2" />
      <path d="M14 14h3v3h-3zM20 14v3M14 20h6M20 20h.01" />
    </svg>
  );
}

function WifiSignalIcon() {
  return (
    <svg
      width="15"
      height="15"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="2"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
    >
      <path d="M5 12.55a11 11 0 0 1 14.08 0" />
      <path d="M8.53 16.11a6 6 0 0 1 6.95 0" />
      <circle cx="12" cy="19.5" r="1" fill="currentColor" stroke="none" />
    </svg>
  );
}

function PipelineArrowIcon() {
  return (
    <svg
      width="15"
      height="15"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="2"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
    >
      <line x1="4" y1="12" x2="19" y2="12" />
      <polyline points="13 6 19 12 13 18" />
    </svg>
  );
}

function ChevronRightIcon() {
  return (
    <svg
      width="12"
      height="12"
      viewBox="0 0 16 16"
      fill="none"
      stroke="currentColor"
      strokeWidth="2"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
    >
      <polyline points="6 3.5 10.5 8 6 12.5" />
    </svg>
  );
}

export function qrSvgToDataUrl(svg: string): string {
  const trimmed = svg.trim();
  if (!trimmed || !trimmed.startsWith("<svg")) return "";
  const normalized = /\bxmlns=/.test(trimmed)
    ? trimmed
    : trimmed.replace("<svg", '<svg xmlns="http://www.w3.org/2000/svg"');
  return `data:image/svg+xml;charset=utf-8,${encodeURIComponent(normalized)}`;
}

function resolveEpochMs(timestamp: number): number {
  if (timestamp <= 0) return 0;
  return timestamp > 1e12 ? timestamp : timestamp * 1000;
}

function resolveDeadlineMs(session: MobilePairingSession): number {
  if (session.expires_at > 0) {
    return resolveEpochMs(session.expires_at);
  }
  const ttl = session.ttl_seconds > 0 ? session.ttl_seconds : 600;
  return Date.now() + ttl * 1000;
}

export function formatCountdown(seconds: number): string {
  const safe = Math.max(0, Math.floor(seconds));
  const mins = Math.floor(safe / 60);
  const secs = safe % 60;
  return `${String(mins).padStart(2, "0")}:${String(secs).padStart(2, "0")}`;
}

function formatPlatform(platform: string): string {
  const normalized = platform.trim().toLowerCase();
  if (normalized === "ios" || normalized === "iphone" || normalized === "ipad") {
    return "iOS";
  }
  if (normalized === "android") {
    return "Android";
  }
  return platform.trim() || tr("移动设备");
}

function formatOsPill(platform: string, osVersion?: string): string {
  const cleaned = osVersion?.trim() ?? "";
  if (cleaned) {
    if (/^(ios|ipados|android|macos|harmonyos)\b/i.test(cleaned)) {
      return cleaned;
    }
    const plat = formatPlatform(platform);
    return plat ? `${plat} ${cleaned}` : cleaned;
  }
  return formatPlatform(platform);
}

function resolveModelLabel(model?: string, modelId?: string): string {
  return model?.trim() || modelId?.trim() || "";
}

function resolveModelTooltip(model?: string, modelId?: string): string | undefined {
  const cleanModel = model?.trim() ?? "";
  const cleanId = modelId?.trim() ?? "";
  if (cleanModel && cleanId && cleanId !== cleanModel) {
    return cleanId;
  }
  return undefined;
}

function formatSasCode(raw: string): string {
  const trimmed = raw.trim();
  if (!trimmed) return "———-———";
  const compact = trimmed.replace(/[^0-9A-Za-z]/g, "");
  if (compact.length === 6) {
    return `${compact.slice(0, 3)}-${compact.slice(3)}`;
  }
  return trimmed;
}

function formatLastSeen(iso?: string): string {
  if (!iso) return tr("刚刚");
  const parsed = new Date(iso);
  if (Number.isNaN(parsed.getTime())) return iso;
  return parsed.toLocaleString();
}

export async function copyText(value: string, container: HTMLElement = document.body): Promise<boolean> {
  if (navigator.clipboard?.writeText) {
    try {
      await navigator.clipboard.writeText(value);
      return true;
    } catch {
      // Fallback below for restricted webview contexts.
    }
  }
  try {
    const textarea = document.createElement("textarea");
    textarea.value = value;
    textarea.setAttribute("readonly", "");
    textarea.style.position = "fixed";
    textarea.style.opacity = "0";
    container.appendChild(textarea);
    try {
      textarea.select();
      return document.execCommand("copy");
    } finally {
      textarea.remove();
    }
  } catch {
    return false;
  }
}

export function CredentialRequest({
  request, nowMs, disabled, approve, reject, later,
}: {
  request: PendingMobileRequest;
  nowMs: number;
  disabled: boolean;
  later?: () => void;
  approve: (code: string) => void;
  reject: () => void;
}) {
  const [code, setCode] = useState("");
  const seconds = Math.ceil((resolveEpochMs(request.expires_at) - nowMs) / 1000);
  const expired = !(seconds > 0);
  const inputID = (later ? "prompt-sas-" : "mobile-sas-") + request.request_id;
  return (
    <section className="mobile-discovery-banner" aria-label={tr("同步云归档凭证")}>
      <div className="mobile-discovery-header">
        <div className="mobile-discovery-heading">
          <span className="mobile-discovery-icon"><IconShield /></span>
          <span className="mobile-discovery-title">{tr("同步云归档凭证")}</span>
        </div>
        <span className="pill subtle">{expired ? tr("已过期") : tr("剩余 {0}", formatCountdown(seconds))}</span>
      </div>
      <div className="mobile-discovery-card">
        <dl className="mobile-credential-preview">
          <dt>{tr("接收设备")}</dt>
          <dd><bdi>{request.device_name || "—"}</bdi></dd>
          <dt>{tr("云归档目标")}</dt>
          <dd className="mono"><bdi>{request.cloud_target || "—"}</bdi></dd>
        </dl>
        <p className="mobile-credential-warning">
          {tr("手机将获得此密钥的全部权限，可能超出上面的目录。解除配对不会撤销密钥，需在云服务商处停用。")}
        </p>
        <div className="mobile-discovery-footer">
          <label className="mobile-sas-block" htmlFor={inputID}>
            <span className="mobile-sas-label">{tr("输入手机上的 6 位码，输错需重新申请")}</span>
            <input id={inputID} className="mono mobile-sas-code" type="text"
              autoComplete="off" spellCheck={false} inputMode="numeric" placeholder="000-000"
              disabled={disabled || expired} value={expired ? "" : code}
              onChange={event => {
                const next = event.target.value;
                if (next.length <= 7) setCode(next);
              }} />
          </label>
          <div className="mobile-discovery-actions">
            {later && <button type="button" className="apple-btn secondary" onClick={later}>{tr("稍后处理")}</button>}
            <button type="button" className="apple-btn secondary" disabled={disabled || expired}
              onClick={reject}>{tr("拒绝")}</button>
            <button type="button" className="apple-btn primary"
              disabled={disabled || !credentialApproval(request, code, nowMs)}
              onClick={() => { approve(code); setCode(""); }}>{tr("加密发送凭证")}</button>
          </div>
        </div>
      </div>
    </section>
  );
}

export interface MobileCompanionPanelProps {
  online: boolean;
  busy?: boolean;
  notify?: (message: string) => void;
  receiver: MobileReceiver;
}

export function MobileCompanionPanel({
  online,
  busy = false,
  notify,
  receiver,
}: MobileCompanionPanelProps) {
  const {
    status,
    loading,
    action,
    error,
    pairing,
    pairedName,
    releasePreview,
    releaseResult,
    releaseBusy,
    releaseError,
  } = receiver;
  const pairingLoading = action === "pairing";
  const [remainingSec, setRemainingSec] = useState(0);
  const [copiedTarget, setCopiedTarget] = useState<"uri" | "doc" | null>(null);
  const [revokingId, setRevokingId] = useState<string | null>(null);
  const [revokedExpanded, setRevokedExpanded] = useState(false);
  const [removingId, setRemovingId] = useState<string | null>(null);
  const [clearingRevoked, setClearingRevoked] = useState(false);
  const [pendingAction, setPendingAction] = useState<{
    id: string;
    kind: "approve" | "reject";
  } | null>(null);
  const [nowMs, setNowMs] = useState(() => Date.now());
  const copyTimerRef = useRef<number | null>(null);

  useEffect(() => {
    if (!pairing) return;
    const pairingDeadlineMs = resolveDeadlineMs(pairing);
    const tick = () => {
      const left = Math.max(0, Math.ceil((pairingDeadlineMs - Date.now()) / 1000));
      setRemainingSec(left);
    };
    tick();
    const timer = window.setInterval(tick, 1000);
    return () => window.clearInterval(timer);
  }, [pairing]);

  const allRequests = useMemo(
    () => status?.pending_requests ?? [],
    [status?.pending_requests]
  );

  useEffect(() => {
    if (allRequests.length === 0) return;
    setNowMs(Date.now());
    const timer = window.setInterval(() => setNowMs(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, [allRequests.length]);

  const pendingRequests = allRequests.filter(req => !req.purpose);
  const credentials = allRequests.filter(req => req.purpose === "cloud_credentials");

  useEffect(() => {
    if (!online || !status?.running) return;
    const timer = window.setInterval(() => {
      void receiver.refresh();
    }, 4000);
    return () => window.clearInterval(timer);
  }, [online, status?.running, receiver.refresh]);

  useEffect(() => {
    return () => {
      if (copyTimerRef.current !== null) {
        window.clearTimeout(copyTimerRef.current);
      }
    };
  }, []);

  const flashCopied = useCallback((target: "uri" | "doc") => {
    setCopiedTarget(target);
    if (copyTimerRef.current !== null) {
      window.clearTimeout(copyTimerRef.current);
    }
    copyTimerRef.current = window.setTimeout(() => {
      setCopiedTarget(null);
      copyTimerRef.current = null;
    }, 2200);
  }, []);

  async function handleCopyUri() {
    if (!pairing?.uri || pairingExpired) return;
    const ok = await copyText(pairing.uri);
    if (ok) {
      flashCopied("uri");
      notify?.(tr("已复制配对链接，可直接粘贴到模拟器或 RollMori Mobile"));
    } else {
      notify?.(tr("复制失败，请手动选中上方配对链接复制"));
    }
  }

  async function handleCopyProtocolPath() {
    const ok = await copyText("docs/MOBILE_PROTOCOL.md");
    if (ok) {
      flashCopied("doc");
      notify?.(tr("已复制协议文档路径：docs/MOBILE_PROTOCOL.md"));
    }
  }

  async function handleRevoke(device: MobileDeviceInfo) {
    if (!online || busy || revokingId) return;
    setRevokingId(device.id);
    try {
      await api.revokeMobileDevice(device.id);
      notify?.(tr("已解除「{0}」的配对。如已共享云端密钥，请轮换密钥以撤销访问。", device.name || device.id));
      await receiver.refresh();
    } catch (err) {
      const message = err instanceof Error ? err.message : String(err);
      notify?.(tr("解除配对失败：{0}", message));
    } finally {
      setRevokingId(null);
    }
  }

  async function handleRemoveRevoked(device: MobileDeviceInfo) {
    if (!online || busy || removingId !== null || clearingRevoked) return;
    setRemovingId(device.id);
    try {
      await api.removeMobileDevice(device.id);
      await receiver.refresh();
      notify?.(
        tr(
          "已移除「{0}」的历史记录（已备份到图库的照片不受影响）",
          device.name || device.id
        )
      );
    } catch (err) {
      const message = err instanceof Error ? err.message : String(err);
      notify?.(tr("移除历史记录失败：{0}", message));
    } finally {
      setRemovingId(null);
    }
  }

  async function handleClearRevoked() {
    if (!online || busy || clearingRevoked || removingId !== null || revokedDevices.length === 0) {
      return;
    }
    setClearingRevoked(true);
    try {
      const res = await api.clearRevokedMobileDevices();
      setRevokedExpanded(false);
      await receiver.refresh();
      notify?.(
        tr(
          "已清空 {0} 条已解绑设备历史记录（已备份到图库的照片不受影响）",
          res.removed
        )
      );
    } catch (err) {
      const message = err instanceof Error ? err.message : String(err);
      notify?.(tr("清空历史记录失败：{0}", message));
    } finally {
      setClearingRevoked(false);
    }
  }

  async function handleApproveCredentials(req: PendingMobileRequest, code: string) {
    const approval = credentialApproval(req, code, Date.now());
    if (!approval || !online || busy || pendingAction) return;
    setPendingAction({ id: req.request_id, kind: "approve" });
    try {
      await api.approveMobileCredentials(approval);
      notify?.(tr("已批准发送，请在手机上确认导入结果。"));
    } catch {
      notify?.(tr("凭证发送未确认，请在手机上检查结果或重新申请。"));
    } finally {
      await receiver.refresh();
      setPendingAction(null);
    }
  }

  async function handleApproveDiscovery(req: PendingMobileRequest) {
    if (!online || busy || pendingAction) return;
    setPendingAction({ id: req.request_id, kind: "approve" });
    try {
      await api.approveMobileDiscovery(req.request_id);
      notify?.(tr("已批准「{0}」加入局域网直传", req.device_name || req.request_id));
      await receiver.refresh();
    } catch (err) {
      const message = err instanceof Error ? err.message : String(err);
      notify?.(tr("批准连接失败：{0}", message));
      await receiver.refresh();
    } finally {
      setPendingAction(null);
    }
  }

  async function handleRejectDiscovery(req: PendingMobileRequest) {
    if (!online || busy || pendingAction) return;
    setPendingAction({ id: req.request_id, kind: "reject" });
    try {
      await api.rejectMobileDiscovery(req.request_id);
      notify?.(req.purpose === "cloud_credentials"
        ? tr("已拒绝发送云归档凭证。")
        : tr("已拒绝「{0}」的连接请求", req.device_name || req.request_id));
      await receiver.refresh();
    } catch (err) {
      const message = err instanceof Error ? err.message : String(err);
      notify?.(tr("拒绝连接失败：{0}", message));
      await receiver.refresh();
    } finally {
      setPendingAction(null);
    }
  }

  async function handlePreviewRelease() {
    if (!online || busy || releaseBusy) return;
    await receiver.previewInboxRelease();
  }

  async function handleApplyRelease() {
    if (!online || busy || releaseBusy || !releasePreview) return;
    const res = await receiver.applyInboxRelease(true);
    if (res) {
      notify?.(
        tr(
          "已将 {0} 项已归档暂存移入废纸篓，释放 {1}，可在废纸篓或清理记录撤销",
          res.trashed_count,
          formatBytes(res.reclaimed_bytes)
        )
      );
    }
  }

  const qrDataUrl = useMemo(
    () => (pairing?.qr_svg ? qrSvgToDataUrl(pairing.qr_svg) : ""),
    [pairing?.qr_svg]
  );

  const { activeDevices, revokedDevices } = useMemo(
    () => partitionMobileDevices(status?.devices),
    [status?.devices]
  );

  const activeDeviceCount = activeDevices.length;

  useEffect(() => {
    if (revokedDevices.length === 0) {
      setRevokedExpanded(false);
    }
  }, [revokedDevices.length]);

  const endpointText = status
    ? status.host && status.port
      ? `${status.host}:${status.port}`
      : status.listen_addr || "—"
    : "—";

  const pairingExpired = !!pairing && remainingSec <= 0;
  const canGenerateQr = online && Boolean(status?.running) && !busy && !action;
  const receiverTone = mobileReceiverTone(online, status);
  const receiverNotice = mobileReceiverNotice(online, status, error);
  const archiveStagePill = mobileArchiveStagePill(status);
  const inbox = mobileInboxSummary(status);
  const showReleaseSection =
    inbox.hasStagingOrReleasable || Boolean(releasePreview) || Boolean(releaseResult) || Boolean(releaseError);

  return (
    <>
      <section className="group-section mobile-companion">
        <div className="group-header-row">
          <div className="group-header-left">
            <span className="group-header">{tr("局域网原片直传")}</span>
          </div>
          <div className="header-actions">
            <button
              type="button"
              className="icon-btn"
              title={tr("刷新手机连接状态")}
              aria-label={tr("刷新手机连接状态")}
              disabled={!online || loading || Boolean(action)}
              onClick={() => void receiver.refresh(true)}
            >
              <IconRefresh />
            </button>
          </div>
        </div>

        <div className="inset-list">
          <div className="list-row mobile-status-row">
            <span className="mobile-status-icon">
              <SmartphoneIcon />
            </span>
            <div className="row-main">
              <div className="mobile-title-line">
                <span className="row-title" id="mobile-receiver-label">{tr("局域网接收")}</span>
                <span className={`pill ${receiverTone}`} role="status">
                  {loading && !status ? tr("读取中…") : mobileReceiverLabel(online, status)}
                </span>
              </div>
              <div className="row-sub mobile-switch-hint">
                {status?.running && online ? tr("已配对的手机可以通过局域网传送原片。") :
                  tr("开启后可扫码配对并接收原片。关闭时保留已配对设备。")}
              </div>
              <div className="mobile-meta-grid">
                {online && status?.running && <span className="mobile-meta-item">
                  <span className="mobile-meta-label">{tr("监听地址")}</span>
                  <code className="mono mobile-meta-value">{endpointText}</code>
                </span>}
                <span className="mobile-meta-item">
                  <span className="mobile-meta-label">{tr("已接收原片")}</span>
                  <strong className="mobile-meta-value">
                    {tr("{0} 项", status?.total_ingested ?? 0)}
                  </strong>
                </span>
              </div>
            </div>
            <button type="button" role="switch" aria-labelledby="mobile-receiver-label"
              aria-checked={Boolean(status?.enabled)} className="mobile-receiver-switch"
              disabled={!online || !status?.available || Boolean(action)}
              onClick={() => void receiver.setEnabled(!status?.enabled)}>
              <span aria-hidden="true" />
            </button>
          </div>

          {online && <FamilyInbox />}

          {receiverNotice && (
            <div className="mobile-error-row" role="alert">
              <span className="mobile-error-text">{receiverNotice.message}</span>
              {receiverNotice.canRetry && (
                <button
                  type="button"
                  className="mini-btn mobile-retry-btn"
                  disabled={!online || Boolean(action)}
                  onClick={() => void receiver.setEnabled(true)}
                >
                  {action === "listener" ? tr("启动中…") : tr("重试监听")}
                </button>
              )}
            </div>
          )}

          {credentials.map(req => (
            <CredentialRequest key={JSON.stringify([req.request_id, req.device_name, req.cloud_target])}
              request={req} nowMs={nowMs}
              disabled={!online || !status?.running || busy || pendingAction !== null}
              approve={code => void handleApproveCredentials(req, code)}
              reject={() => void handleRejectDiscovery(req)} />
          ))}

          {status && (
            <div className="mobile-pipeline-section" role="region" aria-label={tr("双阶段存储流转")}>
              <div className="mobile-pipeline-header">
                <span className="mobile-pipeline-heading">{tr("双阶段存储流转")}</span>
              </div>

              <div className="mobile-pipeline-flow">
                <div className="mobile-pipeline-stage">
                  <div className="mobile-stage-head">
                    <span className="mobile-stage-title-group">
                      <span className="mobile-stage-index">1</span>
                      <span className="mobile-stage-title">{tr("分设备暂存")}</span>
                    </span>
                    <span className="pill subtle mobile-stage-stat">
                      {inbox.stagingCount > 0
                        ? tr("{0} 项 · {1}", inbox.stagingCount, formatBytes(inbox.stagingBytes))
                        : tr("暂无暂存")}
                    </span>
                  </div>
                  <code className="mono mobile-pipeline-path" title={status.inbox_dir || ""}>
                    {status.inbox_dir || "—"}
                  </code>
                  <div className="mobile-stage-sub">
                    {tr("手机原片先按设备落盘暂存，自动入库去重。")}
                  </div>
                </div>

                <div
                  className={`mobile-pipeline-connector ${
                    status.archive_configured && status.auto_archive_enabled ? "active" : ""
                  }`}
                  aria-hidden="true"
                >
                  <PipelineArrowIcon />
                </div>

                <div className="mobile-pipeline-stage">
                  <div className="mobile-stage-head">
                    <span className="mobile-stage-title-group">
                      <span className="mobile-stage-index">2</span>
                      <span className="mobile-stage-title">{tr("统一聚合归档")}</span>
                    </span>
                    <span className={`pill ${archiveStagePill.tone}`}>
                      {archiveStagePill.label}
                    </span>
                  </div>
                  {status.archive_configured && status.archive_target_label ? (
                    <code
                      className="mono mobile-pipeline-path"
                      title={status.archive_target_label}
                    >
                      {status.archive_target_label}
                    </code>
                  ) : (
                    <div className="mobile-pipeline-empty">{tr("未配置归档目录")}</div>
                  )}
                  <div className="mobile-stage-sub">
                    {status.archive_configured
                      ? tr("统一聚合写入家庭归档目录，原片安全留档。")
                      : tr("在「归档同步」配置目录后，即可统一归档手机原片。")}
                  </div>
                </div>
              </div>

              {showReleaseSection && (
                <div className="mobile-release-stack">
                  {inbox.hasStagingOrReleasable && (
                    <div className="mobile-release-row">
                      <div className="mobile-release-summary">
                        <div className="mobile-release-primary">
                          {inbox.releasableCount > 0 ? (
                            <span className="mobile-release-metric">
                              {tr(
                                "可释放 {0} 项 · {1}",
                                inbox.releasableCount,
                                formatBytes(inbox.releasableBytes)
                              )}
                            </span>
                          ) : (
                            <span className="mobile-release-metric muted">
                              {tr("待归档 {0} 项 · 暂不可释放", inbox.stagingCount)}
                            </span>
                          )}
                        </div>
                        <div className="mobile-release-sub">
                          {inbox.releasableCount > 0
                            ? inbox.pendingArchiveCount > 0
                              ? tr("另有 {0} 项待归档，完成后可释放", inbox.pendingArchiveCount)
                              : tr("暂存原片均已确认写入统一归档")
                            : tr("完成统一归档校验后，即可安全释放本机暂存空间。")}
                        </div>
                      </div>
                      <button
                        type="button"
                        className="apple-btn secondary mobile-release-btn"
                        disabled={
                          !online ||
                          busy ||
                          inbox.releasableCount === 0 ||
                          releaseBusy !== null
                        }
                        onClick={() => void handlePreviewRelease()}
                      >
                        {releaseBusy === "preview"
                          ? tr("正在生成预览…")
                          : tr("预览释放已归档暂存")}
                      </button>
                    </div>
                  )}

                  {releaseError && (
                    <div className="mobile-release-error" role="alert">
                      {releaseError}
                    </div>
                  )}

                  {releasePreview && (
                    <div
                      className="mobile-release-confirm"
                      role="region"
                      aria-label={tr("释放已归档暂存预览")}
                    >
                      <div className="mobile-release-confirm-head">
                        <span className="row-title">{tr("释放已归档暂存预览")}</span>
                        <span className="pill info">{tr("Dry-Run 预览")}</span>
                      </div>

                      <div className="mobile-release-confirm-metrics">
                        <div className="mobile-release-confirm-count">
                          {releasePreview.trashable_count > 0
                            ? tr(
                                "可移入废纸篓 {0} 项 · 预计释放 {1}",
                                releasePreview.trashable_count,
                                formatBytes(releasePreview.reclaimable_bytes)
                              )
                            : tr("当前没有可移入废纸篓的已归档暂存文件")}
                        </div>
                        {(releasePreview.skipped_offline_count ?? 0) > 0 && (
                          <div className="mobile-release-skipped">
                            {tr(
                              "另有 {0} 项因归档目录离线或未校验已安全跳过",
                              releasePreview.skipped_offline_count ?? 0
                            )}
                          </div>
                        )}
                        {releasePreview.target_location && (
                          <div className="mobile-release-target">
                            <span>{tr("已核验归档目录")}：</span>
                            <code className="mono">{releasePreview.target_location}</code>
                          </div>
                        )}
                      </div>

                      <div className="mobile-release-safety">
                        <span className="mobile-release-safety-icon">
                          <IconShield />
                        </span>
                        <span>
                          {tr(
                            "仅将已确认写入统一归档目录的手机暂存文件移入系统废纸篓（可随时撤销），统一归档副本不受影响，手机端也不会重复上传。"
                          )}
                        </span>
                      </div>

                      <div className="mobile-release-confirm-actions">
                        <button
                          type="button"
                          className="apple-btn secondary"
                          disabled={releaseBusy === "apply"}
                          onClick={receiver.clearReleasePreview}
                        >
                          {tr("取消")}
                        </button>
                        <button
                          type="button"
                          className="apple-btn danger"
                          disabled={
                            !online ||
                            busy ||
                            releaseBusy !== null ||
                            releasePreview.trashable_count === 0
                          }
                          onClick={() => void handleApplyRelease()}
                        >
                          {releaseBusy === "apply"
                            ? tr("移入废纸篓中…")
                            : tr("确认移入废纸篓")}
                        </button>
                      </div>
                    </div>
                  )}

                  {releaseResult && (
                    <div className="mobile-release-success" role="status">
                      <span className="mobile-release-success-icon">
                        <IconArchiveCheck />
                      </span>
                      <span className="mobile-release-success-text">
                        {tr(
                          "已将 {0} 项已归档暂存移入废纸篓，释放 {1}，可在废纸篓或清理记录撤销",
                          releaseResult.trashed_count,
                          formatBytes(releaseResult.reclaimed_bytes)
                        )}
                      </span>
                      <button
                        type="button"
                        className="mini-btn"
                        onClick={receiver.clearReleaseResult}
                      >
                        {tr("收起")}
                      </button>
                    </div>
                  )}
                </div>
              )}
            </div>
          )}

          {pendingRequests.length > 0 && (
            <div className="mobile-discovery-banner" role="region" aria-label={tr("局域网设备请求加入")}>
              <div className="mobile-discovery-header">
                <div className="mobile-discovery-heading">
                  <span className="mobile-discovery-icon">
                    <WifiSignalIcon />
                  </span>
                  <span className="mobile-discovery-title">{tr("局域网设备请求加入")}</span>
                  <span className="pill info">{tr("免扫码配对")}</span>
                </div>
                {pendingRequests.length > 1 && (
                  <span className="pill subtle">
                    {tr("{0} 台待确认", pendingRequests.length)}
                  </span>
                )}
              </div>

              <div className="mobile-discovery-list">
                {pendingRequests.map((req) => {
                  const modelLabel = resolveModelLabel(req.device_model, req.device_model_id);
                  const modelTooltip = resolveModelTooltip(req.device_model, req.device_model_id);
                  const osLabel = formatOsPill(req.platform, req.os_version);
                  const deadlineMs = resolveEpochMs(req.expires_at);
                  const leftSec =
                    deadlineMs > 0 ? Math.max(0, Math.ceil((deadlineMs - nowMs) / 1000)) : null;
                  const requestExpired = leftSec !== null && leftSec <= 0;
                  const isActing = pendingAction?.id === req.request_id;
                  const isApproving = isActing && pendingAction?.kind === "approve";
                  const isRejecting = isActing && pendingAction?.kind === "reject";

                  return (
                    <div
                      className={`mobile-discovery-card ${requestExpired ? "expired" : ""}`}
                      key={req.request_id}
                    >
                      <div className="mobile-discovery-device-row">
                        <div className="mobile-device-avatar mobile-discovery-avatar">
                          <SmartphoneIcon />
                        </div>
                        <div className="row-main">
                          <div className="mobile-device-title-row">
                            <span className="row-title">
                              {req.device_name || req.request_id}
                            </span>
                            {modelLabel && (
                              <span
                                className="pill mobile-model-pill"
                                title={modelTooltip}
                              >
                                {modelLabel}
                              </span>
                            )}
                            <span className="pill info">{osLabel}</span>
                            {req.app_version && (
                              <span className="pill subtle mono">
                                v{req.app_version.replace(/^v/i, "")}
                              </span>
                            )}
                          </div>
                        </div>
                        {leftSec !== null && (
                          <span
                            className={`pill mobile-countdown ${requestExpired ? "warn" : "subtle"}`}
                          >
                            {requestExpired
                              ? tr("已过期")
                              : tr("剩余 {0}", formatCountdown(leftSec))}
                          </span>
                        )}
                      </div>

                      <div className="mobile-discovery-footer">
                        <div className="mobile-sas-block">
                          <span className="mobile-sas-label">
                            {tr("核对手机端验证码一致后批准")}
                          </span>
                          <code className="mono mobile-sas-code">
                            {formatSasCode(req.sas_code)}
                          </code>
                        </div>

                        <div className="mobile-discovery-actions">
                          <button
                            type="button"
                            className="apple-btn secondary"
                            disabled={!online || busy || pendingAction !== null}
                            onClick={() => void handleRejectDiscovery(req)}
                          >
                            {isRejecting ? tr("拒绝中…") : tr("拒绝")}
                          </button>
                          <button
                            type="button"
                            className="apple-btn primary"
                            disabled={!online || busy || pendingAction !== null || requestExpired}
                            onClick={() => void handleApproveDiscovery(req)}
                          >
                            {isApproving ? tr("批准中…") : tr("批准加入")}
                          </button>
                        </div>
                      </div>
                    </div>
                  );
                })}
              </div>
            </div>
          )}

          <div className="mobile-pairing-row">
            <div className="row-main" role="status">
              <div className="row-title">{pairedName ? tr("已配对「{0}」", pairedName) : tr("配对手机")}</div>
              {!pairedName && <div className="row-sub">{tr("在 RollMori Mobile 中扫描二维码。")}</div>}
            </div>
            {!pairing && <button type="button" className="apple-btn primary" disabled={!canGenerateQr}
              onClick={() => void receiver.startPairing()}>
              <QrCodeIcon />
              <span>{pairingLoading ? tr("生成中…") : tr("生成配对二维码")}</span>
            </button>}
          </div>

          {pairing && online && status?.running && (
            <div className="mobile-qr-stage">
              <div className={`mobile-qr-card ${pairingExpired ? "expired" : ""}`}>
                {qrDataUrl ? (
                  <img
                    className="mobile-qr-img"
                    src={qrDataUrl}
                    alt={tr("手机局域网配对二维码")}
                  />
                ) : (
                  <div className="mobile-qr-fallback">
                    {tr("二维码暂不可用，请复制下方配对链接")}
                  </div>
                )}
                {pairingExpired && (
                  <div className="mobile-qr-expired-badge">
                    <span className="pill warn">{tr("已过期")}</span>
                  </div>
                )}
              </div>

              <div className="mobile-qr-details">
                <div className="mobile-qr-head">
                  <div className="row-title">{tr("使用 RollMori Mobile 扫码配对")}</div>
                  <span
                    className={`pill mobile-countdown ${pairingExpired ? "warn" : "info"}`}
                  >
                    {pairingExpired
                      ? tr("二维码已过期")
                      : tr("剩余 {0}", formatCountdown(remainingSec))}
                  </span>
                </div>

                <p className="mobile-qr-hint">
                  {tr(
                    "单次有效，通过 X25519 + AES-256-GCM 局域网加密交换凭证，不经由任何云端服务器。"
                  )}
                </p>

                <div className="mobile-qr-endpoint">
                  <span className="mobile-meta-label">{tr("局域网地址")}</span>
                  <code className="mono mobile-meta-value">
                    {pairing.host}:{pairing.port}
                  </code>
                </div>

                <code className="mono mobile-uri-box" title={pairing.uri}>
                  {pairing.uri}
                </code>

                <div className="mobile-qr-actions">
                  <button
                    type="button"
                    className="apple-btn secondary"
                    disabled={pairingExpired}
                    onClick={() => void handleCopyUri()}
                  >
                    <IconCopy />
                    <span>
                      {copiedTarget === "uri" ? tr("已复制链接") : tr("复制配对链接")}
                    </span>
                  </button>
                  <button
                    type="button"
                    className={`apple-btn ${pairingExpired ? "primary" : "secondary"}`}
                    disabled={!canGenerateQr}
                    onClick={() => void receiver.startPairing()}
                  >
                    <IconRefresh />
                    <span>{pairingLoading ? tr("生成中…") : tr("刷新二维码")}</span>
                  </button>
                  <button
                    type="button"
                    className="mini-btn"
                    onClick={receiver.closePairing}
                  >
                    {tr("收起")}
                  </button>
                </div>
              </div>
            </div>
          )}

          <div className="mobile-devices-subheader">
            <span>{tr("已配对设备（{0}）", activeDeviceCount)}</span>
          </div>

          {activeDevices.length === 0 ? (
            <div className="mobile-empty-devices">
              {tr("尚未配对手机设备。")}
            </div>
          ) : (
            activeDevices.map((device) => {
              const modelLabel = resolveModelLabel(device.device_model, device.device_model_id);
              const modelTooltip = resolveModelTooltip(device.device_model, device.device_model_id);
              const osLabel = formatOsPill(device.platform, device.os_version);

              return (
                <div className="list-row mobile-device-row" key={device.id}>
                  <div className="mobile-device-left">
                    <div className="mobile-device-avatar">
                      <SmartphoneIcon />
                    </div>
                    <div className="row-main">
                      <div className="mobile-device-title-row">
                        <span className="row-title">{device.name || device.id}</span>
                        {modelLabel && (
                          <span
                            className="pill mobile-model-pill"
                            title={modelTooltip}
                          >
                            {modelLabel}
                          </span>
                        )}
                        <span className="pill info">{osLabel}</span>
                        {device.app_version && (
                          <span className="pill subtle mono">
                            v{device.app_version.replace(/^v/i, "")}
                          </span>
                        )}
                      </div>
                      <div className="row-sub">
                        {tr(
                          "已上传 {0} 项 · 最近活跃 {1}",
                          device.uploaded_count,
                          formatLastSeen(device.last_seen_at || device.created_at)
                        )}
                      </div>
                    </div>
                  </div>
                  <div className="row-meta">
                    <button
                      type="button"
                      className="mini-btn danger"
                      disabled={!online || busy || revokingId === device.id}
                      onClick={() => void handleRevoke(device)}
                    >
                      {revokingId === device.id ? tr("解除中…") : tr("解除配对")}
                    </button>
                  </div>
                </div>
              );
            })
          )}

          {revokedDevices.length > 0 && (
            <div className="mobile-revoked-section">
              <div className="mobile-revoked-footer">
                <button
                  type="button"
                  className="mobile-revoked-toggle"
                  aria-expanded={revokedExpanded}
                  aria-controls="mobile-revoked-history-list"
                  onClick={() => setRevokedExpanded((prev) => !prev)}
                >
                  <span className="mobile-revoked-chevron">
                    <ChevronRightIcon />
                  </span>
                  <span className="mobile-revoked-toggle-label">
                    {tr("历史已解绑设备（{0}）", revokedDevices.length)}
                  </span>
                </button>
                <button
                  type="button"
                  className="mobile-history-clear-btn"
                  disabled={!online || busy || clearingRevoked || removingId !== null}
                  onClick={() => void handleClearRevoked()}
                >
                  {clearingRevoked ? tr("清空中…") : tr("清空历史")}
                </button>
              </div>

              {revokedExpanded && (
                <div
                  id="mobile-revoked-history-list"
                  className="mobile-revoked-list"
                >
                  {revokedDevices.map((device) => {
                    const modelLabel = resolveModelLabel(
                      device.device_model,
                      device.device_model_id
                    );
                    const modelTooltip = resolveModelTooltip(
                      device.device_model,
                      device.device_model_id
                    );
                    const osLabel = formatOsPill(device.platform, device.os_version);
                    const isRemoving = removingId === device.id;

                    return (
                      <div
                        className="list-row mobile-device-row revoked"
                        key={device.id}
                      >
                        <div className="mobile-device-left">
                          <div className="mobile-device-avatar">
                            <SmartphoneIcon />
                          </div>
                          <div className="row-main">
                            <div className="mobile-device-title-row">
                              <span className="row-title">{device.name || device.id}</span>
                              {modelLabel && (
                                <span
                                  className="pill mobile-model-pill"
                                  title={modelTooltip}
                                >
                                  {modelLabel}
                                </span>
                              )}
                              <span className="pill info">{osLabel}</span>
                              {device.app_version && (
                                <span className="pill subtle mono">
                                  v{device.app_version.replace(/^v/i, "")}
                                </span>
                              )}
                              <span className="pill warn">{tr("已解除配对")}</span>
                            </div>
                            <div className="row-sub">
                              {tr(
                                "已上传 {0} 项 · 最近活跃 {1}",
                                device.uploaded_count,
                                formatLastSeen(device.last_seen_at || device.created_at)
                              )}
                            </div>
                          </div>
                        </div>
                        <div className="row-meta">
                          <button
                            type="button"
                            className="mini-btn"
                            disabled={!online || busy || clearingRevoked || removingId !== null}
                            onClick={() => void handleRemoveRevoked(device)}
                          >
                            {isRemoving ? tr("移除中…") : tr("移除记录")}
                          </button>
                        </div>
                      </div>
                    );
                  })}
                </div>
              )}
            </div>
          )}
        </div>
      </section>

      <section className="group-section mobile-showcase-section">
        <div className="group-header-row">
          <span className="group-header">{tr("官方伴侣与开放协议")}</span>
          <span className="pill subtle">{tr("开源协议 · 无 DRM 锁定")}</span>
        </div>

        <div className="mobile-showcase-card">
          <div className="mobile-showcase-head">
            <div className="mobile-showcase-brand">
              <BrandLogo size={32} className="mobile-showcase-logo" />
              <div className="row-main">
                <div className="mobile-showcase-title">
                  {tr("RollMori Mobile 官方伴侣（iOS / Android）")}
                </div>
                <div className="mobile-showcase-sub">
                  {tr("面向家庭日常拍摄的原生移动伴侣，零账号服务器、无持续订阅。")}
                </div>
              </div>
            </div>
            <span className="pill ok mobile-buyout-pill">
              {tr("一次买断 · Apple 家人共享")}
            </span>
          </div>

          <div className="mobile-feature-grid">
            <div className="mobile-feature-item">
              <div className="mobile-feature-title">{tr("原生后台增量备份")}</div>
              <div className="mobile-feature-desc">
                {tr("锁屏或切至后台持续传输，不中断、不掉线。")}
              </div>
            </div>
            <div className="mobile-feature-item">
              <div className="mobile-feature-title">
                {tr("Live Photo 无损配对 + SHA-256 去重")}
              </div>
              <div className="mobile-feature-desc">
                {tr("完整保留实况原片与动图配对，上传前自动按哈希去重。")}
              </div>
            </div>
            <div className="mobile-feature-item">
              <div className="mobile-feature-title">
                {tr("局域网直传 + BYOS 云端直传")}
              </div>
              <div className="mobile-feature-desc">
                {tr("在家走局域网直传本机，外出直传自有 OSS / COS / R2 / S3。")}
              </div>
            </div>
            <div className="mobile-feature-item">
              <div className="mobile-feature-title">
                {tr("一次买断 · Apple 家人共享")}
              </div>
              <div className="mobile-feature-desc">
                {tr("零账号服务器、无持续订阅，支持全家多台设备安心备份。")}
              </div>
            </div>
          </div>

          <div className="mobile-protocol-bar">
            <div className="mobile-protocol-info">
              <span className="mobile-protocol-icon">
                <IconShield />
              </span>
              <div className="row-main">
                <div className="mobile-protocol-title">
                  {tr("透明开放核心 · 零 DRM 锁定")}
                </div>
                <div className="mobile-protocol-desc">
                  {tr(
                    "homeroll-pair://v1 配对与局域网接入协议完全开源，兼容官方伴侣与社区客户端。"
                  )}
                </div>
              </div>
            </div>
            <div className="mobile-protocol-actions">
              <code className="mono mobile-doc-chip">docs/MOBILE_PROTOCOL.md</code>
              <button
                type="button"
                className="mini-btn"
                onClick={() => void handleCopyProtocolPath()}
              >
                {copiedTarget === "doc" ? tr("已复制路径") : tr("复制协议路径")}
              </button>
            </div>
          </div>
        </div>
      </section>
    </>
  );
}
