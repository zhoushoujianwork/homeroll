import { useEffect, useRef, useState } from "react";
import {
  api,
  type GoogleOAuthStartResult,
  type GooglePhotosStatus,
  type GooglePickerSessionStatus,
  type ScanJob,
} from "./api";
import {
  canSaveGoogleConfig,
  googleOAuthScopesSummary,
  googlePhotosAccountLabel,
  googlePhotosErrorMessage,
  googlePhotosPermissionBadge,
  googlePickerSummaryText,
} from "./googlePhotos";
import { tr } from "./i18n";
import { IconExternalLink, IconRefresh } from "./icons";
import "./googlePhotos.css";

interface GooglePhotosSheetProps {
  online: boolean;
  onClose: () => void;
  onJob: (job: ScanJob) => void;
  onPickFolder: (allowCreate: boolean, message: string) => Promise<string[]>;
  onStatusChanged?: (status: GooglePhotosStatus) => void;
  notify: (message: string) => void;
}

type SheetTab = "online" | "takeout";

export function GooglePhotosSheet({
  online,
  onClose,
  onJob,
  onPickFolder,
  onStatusChanged,
  notify,
}: GooglePhotosSheetProps) {
  const [activeTab, setActiveTab] = useState<SheetTab>("online");
  const [status, setStatus] = useState<GooglePhotosStatus | null>(null);
  const [loadingStatus, setLoadingStatus] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  // OAuth credentials & session
  const [clientId, setClientId] = useState("");
  const [clientSecret, setClientSecret] = useState("");
  const [oauthSession, setOauthSession] = useState<GoogleOAuthStartResult | null>(null);

  // Picker session & download directory
  const [downloadDir, setDownloadDir] = useState("");
  const [pickerSession, setPickerSession] = useState<GooglePickerSessionStatus | null>(null);

  // Takeout tab state
  const [takeoutName, setTakeoutName] = useState("");
  const [takeoutPath, setTakeoutPath] = useState("");

  const mountedRef = useRef(true);
  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  // Load Google Photos status on open
  useEffect(() => {
    if (!online) {
      setLoadingStatus(false);
      return;
    }
    let cancelled = false;
    setLoadingStatus(true);
    setError("");
    void api
      .getGooglePhotosStatus()
      .then((res) => {
        if (cancelled) return;
        setStatus(res);
        setDownloadDir((prev) => prev || res.default_download_dir || "");
        if (res.last_error && !res.connected) {
          setError(res.last_error);
        }
      })
      .catch((err) => {
        if (!cancelled) setError(googlePhotosErrorMessage(err));
      })
      .finally(() => {
        if (!cancelled) setLoadingStatus(false);
      });
    return () => {
      cancelled = true;
    };
  }, [online]);

  // Poll OAuth status while waiting for browser callback
  useEffect(() => {
    if (!oauthSession || !online) return;
    let active = true;
    const poll = async () => {
      try {
        const res = await api.getGooglePhotosOAuthStatus(oauthSession.session_id);
        if (!active || !mountedRef.current) return;
        if (res.state === "connected") {
          setOauthSession(null);
          const nextStatus = res.status ?? (await api.getGooglePhotosStatus());
          if (!active || !mountedRef.current) return;
          setStatus(nextStatus);
          setDownloadDir((prev) => prev || nextStatus.default_download_dir || "");
          onStatusChanged?.(nextStatus);
          notify(tr("已连接 Google Photos：{0}", googlePhotosAccountLabel(nextStatus)));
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

  // Poll Picker session while user picks photos in browser
  useEffect(() => {
    if (!pickerSession || pickerSession.media_items_set || !online) return;
    let active = true;
    const poll = async () => {
      try {
        const updated = await api.getGooglePickerSession(pickerSession.id);
        if (!active || !mountedRef.current) return;
        setPickerSession(updated);
      } catch (err) {
        if (!active || !mountedRef.current) return;
        setPickerSession(null);
        setError(googlePhotosErrorMessage(err));
      }
    };
    const timer = window.setInterval(() => void poll(), 2000);
    return () => {
      active = false;
      window.clearInterval(timer);
    };
  }, [pickerSession?.id, pickerSession?.media_items_set, online]);

  async function handleSaveCredentials() {
    if (!canSaveGoogleConfig(clientId, clientSecret) || busy) return;
    setBusy(true);
    setError("");
    try {
      const next = await api.saveGooglePhotosConfig({
        client_id: clientId.trim(),
        client_secret: clientSecret.trim(),
      });
      setStatus(next);
      setClientSecret("");
      onStatusChanged?.(next);
      notify(tr("已保存 Google OAuth 凭据"));
    } catch (err) {
      setError(googlePhotosErrorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  async function handleStartOAuth() {
    if (busy) return;
    setBusy(true);
    setError("");
    try {
      if (canSaveGoogleConfig(clientId, clientSecret)) {
        const saved = await api.saveGooglePhotosConfig({
          client_id: clientId.trim(),
          client_secret: clientSecret.trim(),
        });
        setStatus(saved);
        setClientSecret("");
        onStatusChanged?.(saved);
      } else if (!status?.configured) {
        setError(tr("请先保存 Google OAuth 凭据"));
        setBusy(false);
        return;
      }
      // Read-only by default for Sources; write access is requested explicitly in Archive Sync.
      const session = await api.startGooglePhotosOAuth({
        open_browser: true,
        allow_write: false,
      });
      setOauthSession(session);
    } catch (err) {
      setError(googlePhotosErrorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  async function handleDisconnect() {
    if (busy) return;
    setBusy(true);
    setError("");
    try {
      const next = await api.disconnectGooglePhotos();
      setStatus(next);
      setOauthSession(null);
      setPickerSession(null);
      onStatusChanged?.(next);
      notify(tr("已断开 Google Photos 连接"));
    } catch (err) {
      setError(googlePhotosErrorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  async function handleCreatePickerSession() {
    if (busy) return;
    setBusy(true);
    setError("");
    try {
      const created = await api.createGooglePickerSession({ open_browser: true });
      setPickerSession({
        id: created.id,
        picker_uri: created.picker_uri,
        media_items_set: created.media_items_set,
        expire_time: created.expire_time,
      });
    } catch (err) {
      setError(googlePhotosErrorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  async function handleConfirmPickerImport() {
    if (!pickerSession?.media_items_set || busy) return;
    setBusy(true);
    setError("");
    try {
      const job = await api.startGooglePickerImportJob({
        session_id: pickerSession.id,
        download_dir: downloadDir.trim() || undefined,
        confirm: true,
      });
      onJob(job);
      const count =
        pickerSession.items_count ??
        ((pickerSession.photo_count ?? 0) + (pickerSession.video_count ?? 0));
      notify(tr("已将 Google Photos 选中的 {0} 项加入后台下载与去重导入", count));
      onClose();
    } catch (err) {
      setError(googlePhotosErrorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  async function handleSubmitTakeout(e: React.FormEvent) {
    e.preventDefault();
    if (!takeoutPath.trim() || busy) return;
    setBusy(true);
    setError("");
    try {
      const job = await api.startTakeoutScanJob({
        source_name: takeoutName.trim() || "Google Takeout",
        path: takeoutPath.trim(),
      });
      onJob(job);
      notify(tr("已将 Google Takeout 加入后台扫描"));
      onClose();
    } catch (err) {
      setError(googlePhotosErrorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  function copyLink(url: string) {
    void navigator.clipboard
      ?.writeText(url)
      .then(() => notify(tr("已复制 {0} 到剪贴板", tr("链接"))))
      .catch(() => {});
  }

  const permBadge = googlePhotosPermissionBadge(status);
  const scopesSummary = googleOAuthScopesSummary(status?.scopes);

  return (
    <div className="sheet-backdrop" onClick={onClose}>
      <div className="apple-sheet gp-sheet" onClick={(e) => e.stopPropagation()}>
        <div className="sheet-head">
          <div className="gp-sheet-title">
            <h2>{tr("接入 ·")} Google Photos</h2>
            {!loadingStatus && <span className={`pill ${permBadge.tone}`}>{permBadge.label}</span>}
          </div>
          <button type="button" className="sheet-close" onClick={onClose} aria-label={tr("关闭")}>
            ✕
          </button>
        </div>

        <div className="segmented full" role="tablist" aria-label="Google Photos">
          <button
            type="button"
            role="tab"
            aria-selected={activeTab === "online"}
            className={activeTab === "online" ? "active" : ""}
            onClick={() => {
              setActiveTab("online");
              setError("");
            }}
          >
            {tr("在线授权与选图导入 (Picker API)")}
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={activeTab === "takeout"}
            className={activeTab === "takeout" ? "active" : ""}
            onClick={() => {
              setActiveTab("takeout");
              setError("");
            }}
          >
            {tr("Google Takeout 离线全量导入")}
          </button>
        </div>

        <div className="gp-sheet-body">
          {error && (
            <div role="alert" className="sheet-error">
              {error}
            </div>
          )}

          {activeTab === "online" ? (
            loadingStatus ? (
              <div className="sheet-note gp-loading-row">
                <span className="s3-spin" aria-hidden>
                  <IconRefresh />
                </span>
                <span>{tr("读取中…")}</span>
              </div>
            ) : !status?.connected ? (
              <div className="gp-section-stack">
                <div className="sheet-note">
                  {tr("默认只读授权（仅用于在线选图导入与对齐，不会向 Google Photos 写入）")}
                </div>

                <details className="gp-guide">
                  <summary>{tr("如何获取 Google Desktop OAuth 凭据（3 步配置指南）")}</summary>
                  <ol className="gp-guide-steps">
                    <li>
                      {tr(
                        "1. 打开 Google Cloud Console 创建或选择一个项目，启用 Google Photos Picker API（选图导入）与 Photos Library API（追加归档上传）。"
                      )}
                    </li>
                    <li>
                      {tr("2. 在「OAuth 同意屏幕」中将你的 Google 账号加入测试用户（或发布应用）。")}
                    </li>
                    <li>
                      {tr(
                        "3. 在「凭据 → 创建凭据 → OAuth 客户端 ID」中选择「桌面应用 (Desktop app)」，将 Client ID 与 Client Secret 粘贴到下方（仅保存在本机）。"
                      )}
                    </li>
                  </ol>
                </details>

                <label className="field">
                  <span>
                    Client ID
                    {status?.configured && status.client_id_hint && (
                      <em className="gp-saved-hint">
                        {" "}
                        · {tr("已保存凭据：{0}", status.client_id_hint)}
                      </em>
                    )}
                  </span>
                  <input
                    className="apple-input"
                    spellCheck={false}
                    value={clientId}
                    disabled={busy || !!oauthSession}
                    placeholder="1234567890-xxxx.apps.googleusercontent.com"
                    onChange={(e) => setClientId(e.target.value)}
                  />
                </label>

                <label className="field">
                  <span>Client Secret</span>
                  <input
                    className="apple-input"
                    type="password"
                    autoComplete="off"
                    value={clientSecret}
                    disabled={busy || !!oauthSession}
                    placeholder="GOCSPX-..."
                    onChange={(e) => setClientSecret(e.target.value)}
                  />
                </label>

                {oauthSession ? (
                  <div className="gp-waiting-card">
                    <div className="gp-waiting-head">
                      <span className="s3-spin" aria-hidden>
                        <IconRefresh />
                      </span>
                      <strong>{tr("正在等待浏览器完成 Google 授权…")}</strong>
                    </div>
                    <div className="row-sub">
                      {tr("若浏览器未自动打开，请点击下方链接继续：")}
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
                        onClick={() => copyLink(oauthSession.auth_url)}
                      >
                        {tr("复制链接")}
                      </button>
                      <button
                        type="button"
                        className="mini-btn"
                        onClick={() => setOauthSession(null)}
                      >
                        {tr("取消授权")}
                      </button>
                    </div>
                  </div>
                ) : (
                  <div className="gp-btn-row">
                    <button
                      type="button"
                      className="apple-btn secondary"
                      disabled={!online || busy || !canSaveGoogleConfig(clientId, clientSecret)}
                      onClick={() => void handleSaveCredentials()}
                    >
                      {busy ? tr("保存中…") : tr("保存凭据")}
                    </button>
                    <button
                      type="button"
                      className="apple-btn primary"
                      disabled={
                        !online ||
                        busy ||
                        (!status?.configured && !canSaveGoogleConfig(clientId, clientSecret))
                      }
                      onClick={() => void handleStartOAuth()}
                    >
                      {busy ? tr("正在启动授权…") : tr("打开浏览器授权 Google 账号")}
                    </button>
                  </div>
                )}
              </div>
            ) : (
              <div className="gp-section-stack">
                <div className="gp-account-card">
                  <div className="row-main">
                    <div className="gp-account-title">
                      <strong>{googlePhotosAccountLabel(status)}</strong>
                      <span className={`pill ${permBadge.tone}`}>{permBadge.label}</span>
                    </div>
                    <div className="row-sub">
                      {tr(
                        "已索引 {0} 项 · 已归档上传 {1} 项",
                        status.indexed_count,
                        status.uploaded_count
                      )}
                    </div>
                    <div className="gp-scope-pills">
                      {scopesSummary.hasPicker && (
                        <span className="pill subtle">{tr("已支持选图导入")}</span>
                      )}
                      {status.write_enabled && (
                        <span className="pill ok">{tr("已支持追加归档")}</span>
                      )}
                    </div>
                  </div>
                  <button
                    type="button"
                    className="mini-btn danger"
                    disabled={busy || !online}
                    onClick={() => void handleDisconnect()}
                  >
                    {tr("断开连接")}
                  </button>
                </div>

                <label className="field">
                  <span>{tr("照片下载与索引目录")}</span>
                  <div className="path-picker-row">
                    <input
                      className="apple-input grow"
                      value={downloadDir}
                      disabled={busy}
                      onChange={(e) => setDownloadDir(e.target.value)}
                      placeholder={status.default_download_dir}
                    />
                    <button
                      type="button"
                      className="apple-btn secondary"
                      disabled={busy}
                      onClick={async () => {
                        const [picked] = await onPickFolder(
                          true,
                          tr("选择 Google Photos 选图导入的本地下载目录（支持新建文件夹）")
                        );
                        if (picked) setDownloadDir(picked);
                      }}
                    >
                      {tr("选择目录…")}
                    </button>
                  </div>
                </label>

                {!pickerSession ? (
                  <>
                    <div className="sheet-note">
                      {tr(
                        "Google Photos Picker API 允许你在浏览器中精准勾选要导入的照片或视频（无需授予全库读取权限）。RollMori 会将原片下载到上方目录并自动入库去重。"
                      )}
                    </div>
                    <div className="sheet-actions">
                      <button type="button" className="apple-btn secondary" onClick={onClose}>
                        {tr("取消")}
                      </button>
                      <button
                        type="button"
                        className="apple-btn primary"
                        disabled={!online || busy}
                        onClick={() => void handleCreatePickerSession()}
                      >
                        {busy ? tr("正在创建选图会话…") : tr("打开 Google Photos 选择照片")}
                      </button>
                    </div>
                  </>
                ) : !pickerSession.media_items_set ? (
                  <div className="gp-waiting-card">
                    <div className="gp-waiting-head">
                      <span className="s3-spin" aria-hidden>
                        <IconRefresh />
                      </span>
                      <strong>{tr("请在浏览器中选择要导入的照片或视频，选完点击 Done…")}</strong>
                    </div>
                    <div className="gp-waiting-actions">
                      <a
                        className="mini-btn primary-lite gp-link-btn"
                        href={pickerSession.picker_uri}
                        target="_blank"
                        rel="noopener noreferrer"
                      >
                        <IconExternalLink />
                        <span>{tr("重新打开选图页面")}</span>
                      </a>
                      <button
                        type="button"
                        className="mini-btn"
                        onClick={() => copyLink(pickerSession.picker_uri)}
                      >
                        {tr("复制链接")}
                      </button>
                      <button
                        type="button"
                        className="mini-btn"
                        onClick={() => setPickerSession(null)}
                      >
                        {tr("取消选图")}
                      </button>
                    </div>
                  </div>
                ) : (
                  <div className="gp-picker-ready">
                    <div className="group-header-row">
                      <strong>{googlePickerSummaryText(pickerSession)}</strong>
                      <button
                        type="button"
                        className="mini-btn"
                        disabled={busy}
                        onClick={() => setPickerSession(null)}
                      >
                        {tr("重新选择")}
                      </button>
                    </div>
                    {!!pickerSession.sample_items?.length && (
                      <div className="gp-sample-list">
                        {pickerSession.sample_items.slice(0, 6).map((item) => (
                          <div className="gp-sample-row" key={item.id}>
                            <span className="mono gp-sample-name" title={item.filename}>
                              {item.filename}
                            </span>
                            <span className="pill subtle">
                              {item.type === "VIDEO" ? tr("视频（Video）") : tr("照片（Photo）")}
                            </span>
                          </div>
                        ))}
                      </div>
                    )}
                    <div className="sheet-actions">
                      <button
                        type="button"
                        className="apple-btn secondary"
                        disabled={busy}
                        onClick={() => setPickerSession(null)}
                      >
                        {tr("取消")}
                      </button>
                      <button
                        type="button"
                        className="apple-btn primary"
                        disabled={!online || busy}
                        onClick={() => void handleConfirmPickerImport()}
                      >
                        {busy ? tr("正在启动导入…") : tr("确认导入并去重")}
                      </button>
                    </div>
                  </div>
                )}
              </div>
            )
          ) : (
            <form className="sheet-form" onSubmit={handleSubmitTakeout}>
              <div className="sheet-note">
                {tr("自动解析 Google Takeout 解压目录中的")}{" "}
                <code>.supplemental-metadata.json</code>
                {tr("，恢复精确拍摄时间并与本地照片去重对齐。")}
              </div>
              <label className="field">
                <span>{tr("名称（可选）")}</span>
                <input
                  className="apple-input"
                  value={takeoutName}
                  onChange={(e) => setTakeoutName(e.target.value)}
                  placeholder="Google Takeout"
                />
              </label>
              <label className="field">
                <span>{tr("Takeout 解压目录")}</span>
                <div className="path-picker-row">
                  <input
                    className="apple-input grow"
                    value={takeoutPath}
                    onChange={(e) => setTakeoutPath(e.target.value)}
                    placeholder="/Volumes/1TB/Takeout/Google Photos"
                    required
                  />
                  <button
                    className="apple-btn secondary"
                    type="button"
                    onClick={async () => {
                      const [picked] = await onPickFolder(
                        false,
                        tr("选择 Google Takeout 解压目录（RollMori 仅只读扫描）")
                      );
                      if (picked) setTakeoutPath(picked);
                    }}
                  >
                    {tr("选择目录…")}
                  </button>
                </div>
              </label>
              <div className="sheet-actions">
                <button className="apple-btn secondary" type="button" onClick={onClose}>
                  {tr("取消")}
                </button>
                <button className="apple-btn primary" type="submit" disabled={!online || busy}>
                  {busy ? tr("正在只读扫描...") : tr("开始只读扫描")}
                </button>
              </div>
            </form>
          )}
        </div>
      </div>
    </div>
  );
}
