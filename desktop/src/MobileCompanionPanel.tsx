import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  api,
  type MobileDeviceInfo,
  type MobilePairingSession,
  type MobileStatus,
} from "./api";
import { tr } from "./i18n";
import { BrandLogo, IconCopy, IconRefresh, IconShield } from "./icons";
import "./mobileCompanion.css";

function SmartphoneIcon() {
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

function QrCodeIcon() {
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

function qrSvgToDataUrl(svg: string): string {
  const trimmed = svg.trim();
  if (!trimmed || !trimmed.startsWith("<svg")) return "";
  const normalized = /\bxmlns=/.test(trimmed)
    ? trimmed
    : trimmed.replace("<svg", '<svg xmlns="http://www.w3.org/2000/svg"');
  return `data:image/svg+xml;charset=utf-8,${encodeURIComponent(normalized)}`;
}

function resolveDeadlineMs(session: MobilePairingSession): number {
  if (session.expires_at > 0) {
    return session.expires_at > 1e12 ? session.expires_at : session.expires_at * 1000;
  }
  const ttl = session.ttl_seconds > 0 ? session.ttl_seconds : 180;
  return Date.now() + ttl * 1000;
}

function formatCountdown(seconds: number): string {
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

function formatLastSeen(iso?: string): string {
  if (!iso) return tr("刚刚");
  const parsed = new Date(iso);
  if (Number.isNaN(parsed.getTime())) return iso;
  return parsed.toLocaleString();
}

async function copyText(value: string): Promise<boolean> {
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
    document.body.appendChild(textarea);
    textarea.select();
    const ok = document.execCommand("copy");
    document.body.removeChild(textarea);
    return ok;
  } catch {
    return false;
  }
}

export interface MobileCompanionPanelProps {
  online: boolean;
  busy?: boolean;
  notify?: (message: string) => void;
  onLedgerUpdated?: () => void;
}

export function MobileCompanionPanel({
  online,
  busy = false,
  notify,
  onLedgerUpdated,
}: MobileCompanionPanelProps) {
  const [status, setStatus] = useState<MobileStatus | null>(null);
  const [loadingStatus, setLoadingStatus] = useState(false);
  const [statusError, setStatusError] = useState("");
  const [pairing, setPairing] = useState<MobilePairingSession | null>(null);
  const [pairingDeadlineMs, setPairingDeadlineMs] = useState(0);
  const [remainingSec, setRemainingSec] = useState(0);
  const [pairingLoading, setPairingLoading] = useState(false);
  const [pairingError, setPairingError] = useState("");
  const [copiedTarget, setCopiedTarget] = useState<"uri" | "doc" | null>(null);
  const [revokingId, setRevokingId] = useState<string | null>(null);

  const prevIngestedRef = useRef<number | null>(null);
  const copyTimerRef = useRef<number | null>(null);

  const loadStatus = useCallback(
    async (announce = false, silent = false) => {
      if (!online) return;
      if (!silent) {
        setLoadingStatus(true);
        setStatusError("");
      }
      try {
        const next = await api.getMobileStatus();
        setStatus(next);
        setStatusError("");
        if (
          prevIngestedRef.current !== null &&
          next.total_ingested > prevIngestedRef.current
        ) {
          onLedgerUpdated?.();
        }
        prevIngestedRef.current = next.total_ingested;
        if (announce) {
          notify?.(tr("已刷新手机连接状态"));
        }
      } catch (err) {
        if (!silent) {
          const message = err instanceof Error ? err.message : String(err);
          setStatusError(tr("无法读取手机连接状态：{0}", message));
        }
      } finally {
        if (!silent) {
          setLoadingStatus(false);
        }
      }
    },
    [notify, onLedgerUpdated, online]
  );

  useEffect(() => {
    if (online) {
      void loadStatus(false, false);
    }
  }, [online, loadStatus]);

  useEffect(() => {
    if (!pairing || pairingDeadlineMs <= 0) return;
    const tick = () => {
      const left = Math.max(0, Math.ceil((pairingDeadlineMs - Date.now()) / 1000));
      setRemainingSec(left);
    };
    tick();
    const timer = window.setInterval(tick, 1000);
    return () => window.clearInterval(timer);
  }, [pairing, pairingDeadlineMs]);

  useEffect(() => {
    if (!online || !pairing || remainingSec <= 0) return;
    const timer = window.setInterval(() => {
      void loadStatus(false, true);
    }, 3000);
    return () => window.clearInterval(timer);
  }, [online, pairing, remainingSec, loadStatus]);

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

  async function handleStartPairing() {
    if (!online || busy || pairingLoading) return;
    setPairingLoading(true);
    setPairingError("");
    try {
      const session = await api.startMobilePairing();
      const deadline = resolveDeadlineMs(session);
      setPairing(session);
      setPairingDeadlineMs(deadline);
      setRemainingSec(Math.max(0, Math.ceil((deadline - Date.now()) / 1000)));
      void loadStatus(false, true);
    } catch (err) {
      const message = err instanceof Error ? err.message : String(err);
      setPairingError(tr("生成配对二维码失败：{0}", message));
    } finally {
      setPairingLoading(false);
    }
  }

  async function handleCopyUri() {
    if (!pairing?.uri) return;
    const ok = await copyText(pairing.uri);
    if (ok) {
      flashCopied("uri");
      notify?.(tr("已复制配对链接，可直接粘贴到模拟器或 HomeRoll Mobile"));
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
      notify?.(tr("已解除「{0}」的配对权限", device.name || device.id));
      await loadStatus(false, true);
    } catch (err) {
      const message = err instanceof Error ? err.message : String(err);
      notify?.(tr("解除配对失败：{0}", message));
    } finally {
      setRevokingId(null);
    }
  }

  const qrDataUrl = useMemo(
    () => (pairing?.qr_svg ? qrSvgToDataUrl(pairing.qr_svg) : ""),
    [pairing?.qr_svg]
  );

  const devices = useMemo(() => {
    const list = status?.devices ?? [];
    return [...list].sort((a, b) => Number(a.revoked) - Number(b.revoked));
  }, [status?.devices]);

  const activeDeviceCount = useMemo(
    () => devices.filter((d) => !d.revoked).length,
    [devices]
  );

  const endpointText = status
    ? status.host && status.port
      ? `${status.host}:${status.port}`
      : status.listen_addr || "—"
    : "—";

  const pairingExpired = !!pairing && remainingSec <= 0;
  const canGenerateQr =
    online && !busy && !pairingLoading && (status === null || status.running);

  return (
    <>
      <section className="group-section mobile-companion">
        <div className="group-header-row">
          <div className="group-header-left">
            <span className="group-header">{tr("连接手机 · 局域网原片直传")}</span>
            {!online ? (
              <span className="pill warn">{tr("核心服务离线")}</span>
            ) : status?.running ? (
              <span className="pill ok">{tr("局域网监听中")}</span>
            ) : status ? (
              <span className="pill subtle">{tr("未启动")}</span>
            ) : null}
          </div>
          <div className="header-actions">
            <button
              type="button"
              className="icon-btn"
              title={tr("刷新手机连接状态")}
              aria-label={tr("刷新手机连接状态")}
              disabled={!online || loadingStatus}
              onClick={() => void loadStatus(true, false)}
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
                <span className="row-title">
                  {!online
                    ? tr("核心服务未连接")
                    : loadingStatus && !status
                      ? tr("读取中…")
                      : status?.running
                        ? tr("局域网接收服务已就绪")
                        : tr("局域网接收服务未启动")}
                </span>
                {status?.protocol_version ? (
                  <span className="pill subtle mono">
                    v{status.protocol_version}
                  </span>
                ) : null}
              </div>
              <div className="mobile-meta-grid">
                <span className="mobile-meta-item">
                  <span className="mobile-meta-label">{tr("监听地址")}</span>
                  <code className="mono mobile-meta-value">{endpointText}</code>
                </span>
                <span className="mobile-meta-item">
                  <span className="mobile-meta-label">{tr("已接收原片")}</span>
                  <strong className="mobile-meta-value">
                    {tr("{0} 项", status?.total_ingested ?? 0)}
                  </strong>
                </span>
              </div>
              {status?.inbox_dir && (
                <div className="mobile-inbox-path">
                  <span>{tr("收件目录")}：</span>
                  <code className="mono">{status.inbox_dir}</code>
                </div>
              )}
            </div>
            <button
              type="button"
              className="apple-btn primary"
              disabled={!canGenerateQr}
              onClick={() => void handleStartPairing()}
            >
              <QrCodeIcon />
              <span>{pairingLoading ? tr("生成中…") : tr("生成配对二维码")}</span>
            </button>
          </div>

          {(statusError || pairingError) && (
            <div className="mobile-error-row" role="alert">
              <span className="mobile-error-text">{pairingError || statusError}</span>
              <button
                type="button"
                className="mini-btn"
                disabled={!online || loadingStatus}
                onClick={() => {
                  setPairingError("");
                  void loadStatus(false, false);
                }}
              >
                {tr("重试")}
              </button>
            </div>
          )}

          {pairing && (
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
                  <div className="row-title">{tr("使用 HomeRoll Mobile 扫码配对")}</div>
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
                    disabled={!online || busy || pairingLoading}
                    onClick={() => void handleStartPairing()}
                  >
                    <IconRefresh />
                    <span>{pairingLoading ? tr("生成中…") : tr("刷新二维码")}</span>
                  </button>
                  <button
                    type="button"
                    className="mini-btn"
                    onClick={() => setPairing(null)}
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

          {devices.length === 0 ? (
            <div className="mobile-empty-devices">
              {tr(
                "尚未配对手机设备。点击「生成配对二维码」，用手机扫码即可开始局域网原片直传。"
              )}
            </div>
          ) : (
            devices.map((device) => (
              <div
                className={`list-row mobile-device-row ${device.revoked ? "revoked" : ""}`}
                key={device.id}
              >
                <div className="mobile-device-left">
                  <div className="mobile-device-avatar">
                    <SmartphoneIcon />
                  </div>
                  <div className="row-main">
                    <div className="mobile-device-title-row">
                      <span className="row-title">{device.name || device.id}</span>
                      <span className="pill info">{formatPlatform(device.platform)}</span>
                      {device.app_version && (
                        <span className="pill subtle mono">
                          v{device.app_version.replace(/^v/i, "")}
                        </span>
                      )}
                      {device.revoked && (
                        <span className="pill warn">{tr("已解除配对")}</span>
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
                  {!device.revoked && (
                    <button
                      type="button"
                      className="mini-btn danger"
                      disabled={!online || busy || revokingId === device.id}
                      onClick={() => void handleRevoke(device)}
                    >
                      {revokingId === device.id ? tr("解除中…") : tr("解除配对")}
                    </button>
                  )}
                </div>
              </div>
            ))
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
                  {tr("HomeRoll Mobile 官方伴侣（iOS / Android）")}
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
