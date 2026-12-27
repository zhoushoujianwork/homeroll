import { useEffect, useRef, useState } from "react";
import {
  api,
  type ArchiveConfig,
  type GoogleOAuthStartResult,
  type GooglePhotosArchivePreviewResult,
  type GooglePhotosStatus,
  type ScanJob,
} from "./api";
import { formatBytes } from "./archive";
import {
  canConfirmGoogleArchive,
  GOOGLE_PHOTOS_DEFAULT_ALBUM,
  GOOGLE_PHOTOS_LIMIT_OPTIONS,
  googlePhotosAccountLabel,
  googlePhotosErrorMessage,
  googlePhotosLimitLabel,
  googlePhotosPermissionBadge,
  isGooglePhotosWriteEnabled,
} from "./googlePhotos";
import { tr } from "./i18n";
import { IconExternalLink, IconRefresh } from "./icons";
import "./googlePhotos.css";

interface GooglePhotosArchiveCardProps {
  online: boolean;
  disabled: boolean;
  screenshotMode: ArchiveConfig["screenshot_mode"];
  burstMode: ArchiveConfig["burst_mode"];
  statusVersion?: number;
  onOpenConnect?: () => void;
  onJob?: (job: ScanJob) => void;
  onStatusChanged?: (status: GooglePhotosStatus) => void;
  notify?: (message: string) => void;
}

export function GooglePhotosArchiveCard({
  online,
  disabled,
  screenshotMode,
  burstMode,
  statusVersion = 0,
  onOpenConnect,
  onJob,
  onStatusChanged,
  notify,
}: GooglePhotosArchiveCardProps) {
  const [expanded, setExpanded] = useState(false);
  const [status, setStatus] = useState<GooglePhotosStatus | null>(null);
  const [albumTitle, setAlbumTitle] = useState(GOOGLE_PHOTOS_DEFAULT_ALBUM);
  const [limit, setLimit] = useState<number>(0);
  const [phase, setPhase] = useState<"idle" | "authorizing" | "previewing" | "starting">("idle");
  const [oauthSession, setOauthSession] = useState<GoogleOAuthStartResult | null>(null);
  const [preview, setPreview] = useState<GooglePhotosArchivePreviewResult | null>(null);
  const [error, setError] = useState("");
  const mountedRef = useRef(true);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  useEffect(() => {
    if (!online) return;
    let cancelled = false;
    void api
      .getGooglePhotosStatus()
      .then((res) => {
        if (!cancelled) setStatus(res);
      })
      .catch(() => {});
    return () => {
      cancelled = true;
    };
  }, [online, statusVersion]);

  // Clear preview if album/limit/rules change
  useEffect(() => {
    setPreview(null);
  }, [albumTitle, limit, screenshotMode, burstMode]);

  // Poll OAuth upgrade to write-enabled backup destination
  useEffect(() => {
    if (!oauthSession || !online) return;
    let active = true;
    const poll = async () => {
      try {
        const res = await api.getGooglePhotosOAuthStatus(oauthSession.session_id);
        if (!active || !mountedRef.current) return;
        if (res.state === "connected") {
          setOauthSession(null);
          const next = res.status ?? (await api.getGooglePhotosStatus());
          if (!active || !mountedRef.current) return;
          setStatus(next);
          onStatusChanged?.(next);
          if (next.write_enabled) {
            notify?.(tr("已开启 Google Photos 写入权限，现可作为全量备份点使用"));
          }
        } else if (res.state === "error") {
          setOauthSession(null);
          setError(googlePhotosErrorMessage(res.error || tr("未知错误")));
        }
      } catch (err) {
        if (!active || !mountedRef.current) return;
        setOauthSession(null);
        setError(googlePhotosErrorMessage(err));
      }
    };
    const timer = window.setInterval(() => void poll(), 1500);
    return () => {
      active = false;
      window.clearInterval(timer);
    };
  }, [oauthSession, online, notify, onStatusChanged]);

  async function handleEnableWriteBackup() {
    if (disabled || !online || phase !== "idle") return;
    setPhase("authorizing");
    setError("");
    try {
      const session = await api.startGooglePhotosOAuth({
        open_browser: true,
        allow_write: true,
      });
      setOauthSession(session);
    } catch (err) {
      setError(googlePhotosErrorMessage(err));
    } finally {
      setPhase("idle");
    }
  }

  async function handlePreview() {
    if (disabled || !online || phase !== "idle") return;
    if (!isGooglePhotosWriteEnabled(status)) {
      setError(tr("未授权写入权限，无法作为备份点推送。"));
      return;
    }
    setPhase("previewing");
    setError("");
    setPreview(null);
    try {
      const res = await api.previewGooglePhotosArchive({
        album_title: albumTitle.trim() || GOOGLE_PHOTOS_DEFAULT_ALBUM,
        screenshot_mode: screenshotMode,
        burst_mode: burstMode,
        limit,
      });
      setPreview(res);
    } catch (err) {
      setError(googlePhotosErrorMessage(err));
    } finally {
      setPhase("idle");
    }
  }

  async function handleConfirmUpload() {
    if (!preview?.preview_id || disabled || !online || phase !== "idle") return;
    setPhase("starting");
    setError("");
    try {
      const job = await api.startGooglePhotosArchiveJob({
        preview_id: preview.preview_id,
        confirm: true,
      });
      setPreview(null);
      onJob?.(job);
      notify?.(
        tr("已启动 Google Photos 相册归档上传（相册：{0}）", preview.album_title || albumTitle)
      );
    } catch (err) {
      setError(googlePhotosErrorMessage(err));
    } finally {
      setPhase("idle");
    }
  }

  const permBadge = googlePhotosPermissionBadge(status);
  const writeReady = isGooglePhotosWriteEnabled(status);
  const canConfirm = canConfirmGoogleArchive(preview, disabled || !online || phase !== "idle");
  const uploadCount = preview
    ? preview.plan.copy_count + (preview.plan.compress_count ?? 0)
    : 0;
  const skippedOther = preview
    ? (preview.plan.skip_count ?? 0) + (preview.plan.burst_skipped_count ?? 0)
    : 0;

  return (
    <section className="group-section gp-archive-section">
      <button
        type="button"
        className="archive-disclosure archive-rules gp-archive-toggle"
        aria-expanded={expanded}
        onClick={() => setExpanded(!expanded)}
      >
        <span>{tr("Google Photos 云端相册归档（追加上传）")}</span>
        <small>
          {status?.connected
            ? `${googlePhotosAccountLabel(status)} · ${permBadge.label}`
            : tr("未连接")}
        </small>
        <span aria-hidden>{expanded ? "⌃" : "⌄"}</span>
      </button>

      {expanded && (
        <div className="inset-list gp-archive-body">
          <div className="list-row gp-archive-status-row">
            <div className="row-main">
              <div className="gp-account-title">
                <span className="row-title">
                  {status?.connected
                    ? `${tr("已连接")} · ${googlePhotosAccountLabel(status)}`
                    : "Google Photos"}
                </span>
                <span className={`pill ${permBadge.tone}`}>{permBadge.label}</span>
              </div>
              <div className="row-sub">
                {!status?.connected
                  ? tr(
                      "将本地照片按增量追加上传到指定 Google Photos 相册（已上传和重复项自动跳过，绝不修改或删除云端已有相册）。"
                    )
                  : !writeReady
                  ? tr(
                      "当前 Google Photos 仅为只读数据源。开启写入权限设为备份点后，将按全量备份策略同步所有未归档照片。"
                    )
                  : tr(
                      "已设为全量备份点：默认全量备份所有未归档照片（自动去重跳过已上传项，源文件保持不变）。"
                    )}
              </div>
            </div>
            {!status?.connected ? (
              <button
                type="button"
                className="apple-btn secondary"
                disabled={!online}
                onClick={onOpenConnect}
              >
                {tr("前往连接 Google Photos")}
              </button>
            ) : !writeReady ? (
              <button
                type="button"
                className="apple-btn primary"
                disabled={!online || disabled || phase !== "idle" || !!oauthSession}
                onClick={() => void handleEnableWriteBackup()}
              >
                {phase === "authorizing"
                  ? tr("正在启动授权…")
                  : tr("授权写入权限（设为备份点）")}
              </button>
            ) : (
              <span className="row-sub gp-uploaded-counter">
                {tr("已归档 {0} 项", status.uploaded_count)}
              </span>
            )}
          </div>

          {oauthSession && (
            <div className="gp-archive-inner">
              <div className="gp-waiting-card">
                <div className="gp-waiting-head">
                  <span className="s3-spin" aria-hidden>
                    <IconRefresh />
                  </span>
                  <strong>{tr("正在等待浏览器完成 Google 授权…")}</strong>
                </div>
                <div className="gp-waiting-actions">
                  <a
                    className="mini-btn primary-lite gp-link-btn"
                    href={oauthSession.auth_url}
                    target="_blank"
                    rel="noopener noreferrer"
                  >
                    <IconExternalLink />
                    <span>{tr("打开授权页面")}</span>
                  </a>
                  <button
                    type="button"
                    className="mini-btn"
                    onClick={() => setOauthSession(null)}
                  >
                    {tr("取消授权")}
                  </button>
                </div>
              </div>
            </div>
          )}

          {writeReady && (
            <div className="gp-archive-inner">
              <div className="gp-archive-fields">
                <label>
                  {tr("目标相册名称")}
                  <input
                    className="apple-input"
                    value={albumTitle}
                    disabled={disabled || phase !== "idle"}
                    placeholder={GOOGLE_PHOTOS_DEFAULT_ALBUM}
                    onChange={(e) => setAlbumTitle(e.target.value)}
                  />
                </label>
                <label>
                  {tr("单次上传上限")}
                  <select
                    className="apple-input"
                    value={limit}
                    disabled={disabled || phase !== "idle"}
                    onChange={(e) => setLimit(Number(e.target.value))}
                  >
                    {GOOGLE_PHOTOS_LIMIT_OPTIONS.map((opt) => (
                      <option key={opt} value={opt}>
                        {googlePhotosLimitLabel(opt)}
                      </option>
                    ))}
                  </select>
                </label>
              </div>

              <div className="archive-actions">
                <div className="row-sub">
                  {tr(
                    "将本地照片按增量追加上传到指定 Google Photos 相册（已上传和重复项自动跳过，绝不修改或删除云端已有相册）。"
                  )}
                </div>
                <button
                  type="button"
                  className="apple-btn secondary"
                  disabled={disabled || !online || phase !== "idle"}
                  onClick={() => void handlePreview()}
                >
                  {phase === "previewing"
                    ? tr("正在计算待上传列表…")
                    : tr("预览推送到 Google Photos")}
                </button>
              </div>

              {error && (
                <div role="alert" className="archive-warning">
                  {error}
                </div>
              )}

              {preview && (
                <div className="gp-archive-preview">
                  <div className="group-header-row">
                    <strong>{preview.album_title || albumTitle}</strong>
                    <strong>
                      {tr(
                        "预计上传 {0} 项 · {1}",
                        uploadCount,
                        formatBytes(preview.plan.estimated_write_bytes ?? preview.plan.total_copy_bytes)
                      )}
                    </strong>
                  </div>
                  <div className="row-sub">
                    {tr("已在 Google Photos 中跳过 {0} 项", preview.plan.already_archived_count ?? 0)}
                    {skippedOther > 0 ? ` · ${tr("跳过重复/截图/连拍 {0} 项", skippedOther)}` : ""}
                    {preview.plan.non_local_count
                      ? ` · ${tr("无本地文件 {0}", preview.plan.non_local_count)}`
                      : ""}
                  </div>
                  {uploadCount === 0 && (
                    <div className="row-sub">
                      {tr("本次没有需要上传到 Google Photos 的本地照片")}
                    </div>
                  )}
                  <div className="s3-align-actions">
                    <div />
                    <div className="s3-align-buttons">
                      <button
                        type="button"
                        className="apple-btn secondary"
                        disabled={phase !== "idle"}
                        onClick={() => setPreview(null)}
                      >
                        {tr("取消")}
                      </button>
                      <button
                        type="button"
                        className="apple-btn primary"
                        disabled={!canConfirm}
                        onClick={() => void handleConfirmUpload()}
                      >
                        {phase === "starting"
                          ? tr("正在启动上传…")
                          : tr("确认上传到 Google Photos")}
                      </button>
                    </div>
                  </div>
                </div>
              )}
            </div>
          )}

          {!writeReady && error && (
            <div className="gp-archive-inner">
              <div role="alert" className="archive-warning">
                {error}
              </div>
            </div>
          )}
        </div>
      )}
    </section>
  );
}
