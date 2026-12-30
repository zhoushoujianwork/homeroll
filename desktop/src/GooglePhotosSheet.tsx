import { ConfirmSourceAction, SourceDialog } from "./SourceDialog";
import { useEffect, useEffectEvent, useRef, useState } from "react";
import {
  api,
  type GoogleOAuthStartResult,
  type GooglePhotosStatus,
  type GooglePickerSessionStatus,
  type ScanJob,
} from "./api";
import {
  canRestoreGoogleClient,
  canSaveGoogleConfig,
  canStartGoogleOAuth,
  canImportGoogleSelection,
  googlePickerDeadline,
  googleDesktopClient,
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
  const [reload, setReload] = useState(0);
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

  const [pollError, setPollError] = useState("");
  const deadline = useRef(0);
  const file = useRef<HTMLInputElement>(null);
  const mountedRef = useRef(true);
  const pendingOAuth = useRef("");
  const connected = useEffectEvent((next: GooglePhotosStatus) => {
    onStatusChanged?.(next);
    notify(tr("已连接 Google Photos：{0}", googlePhotosAccountLabel(next)));
  });
  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      if (pendingOAuth.current) void api.cancelGooglePhotosOAuth(pendingOAuth.current).catch(() => {});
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
  }, [online, reload]);

  // Wait for each response before scheduling another. Parent SSE renders must
  // not restart polling, and a network failure must not discard the session.
  useEffect(() => {
    if (!oauthSession || !online || busy || pollError) return;
    let active = true;
    let timer: number;
    const poll = async () => {
      try {
        const res = await api.getGooglePhotosOAuthStatus(oauthSession.session_id);
        if (!active) return;
        if (res.state === "pending") {
          timer = window.setTimeout(poll, 1500);
          return;
        }
        if (res.state === "connected") {
          const next = res.status ?? (await api.getGooglePhotosStatus());
          if (!active) return;
          setStatus(next);
          setDownloadDir(prev => prev || next.default_download_dir || "");
          connected(next);
        } else {
          setError(googlePhotosErrorMessage(res.error || tr("未知错误")));
        }
        pendingOAuth.current = "";
        setOauthSession(null);
      } catch (err) {
        if (active) setPollError(googlePhotosErrorMessage(err));
      }
    };
    timer = window.setTimeout(poll, 1500);
    return () => { active = false; window.clearTimeout(timer); };
  }, [oauthSession, online, busy, pollError]);

  useEffect(() => {
    if (!pickerSession || busy) return;
    const ready = pickerSession.media_items_set;
    const expires = ready ? Date.parse(pickerSession.expire_time ?? "") : deadline.current;
    const expire = () => {
      setPickerSession(null);
      setPollError("");
      setError(tr("选图会话已过期，请重新选择照片。"));
    };
    const remaining = expires - Date.now();
    if (remaining <= 0) { expire(); return; }
    let active = true;
    const timeout = Number.isFinite(remaining) ? window.setTimeout(() => {
      active = false;
      expire();
    }, remaining) : undefined;
    const poll = async () => {
      try {
        const next = await api.getGooglePickerSession(pickerSession.id);
        if (!active) return;
        deadline.current = Math.min(deadline.current, googlePickerDeadline(next, Date.now()));
        setPickerSession({ ...next, picker_uri: next.picker_uri || pickerSession.picker_uri });
      } catch (err) {
        if (active) setPollError(googlePhotosErrorMessage(err));
      }
    };
    const timer = !ready && online && !pollError
      ? window.setTimeout(poll, Math.max(1000, pickerSession.poll_interval_ms || 2000))
      : undefined;
    return () => {
      active = false;
      window.clearTimeout(timer);
      window.clearTimeout(timeout);
    };
  }, [pickerSession, busy, online, pollError]);

  async function cancelOAuth() {
    if (!oauthSession || busy) return;
    setBusy(true);
    setError("");
    setPollError("");
    try {
      const result = await api.cancelGooglePhotosOAuth(oauthSession.session_id);
      if (!result.cancelled) {
        const next = await api.getGooglePhotosStatus();
        setStatus(next);
        onStatusChanged?.(next);
      }
      pendingOAuth.current = "";
      setOauthSession(null);
    } catch (err) {
      setError(googlePhotosErrorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  async function loadClient(input: HTMLInputElement) {
    const selected = input.files?.[0];
    input.value = "";
    if (!selected) return;
    setBusy(true);
    setError("");
    setClientId("");
    setClientSecret("");
    try {
      const client = selected.size <= 65536 && googleDesktopClient(await selected.text());
      if (!client) throw new Error();
      setClientId(client.id);
      setClientSecret(client.secret);
    } catch {
      setError(tr("请选择 Google 桌面应用的 OAuth 客户端 JSON 文件。"));
    } finally {
      setBusy(false);
    }
  }

  async function restoreClient() {
    if (!online || busy || oauthSession || !canRestoreGoogleClient(status)) return;
    setBusy(true);
    setError("");
    try {
      const next = await api.restoreGooglePhotosClient({ confirm: true });
      setStatus(next);
      setClientId("");
      setClientSecret("");
      onStatusChanged?.(next);
      notify(tr("已恢复 RollMori 默认配置"));
    } catch (err) {
      setError(googlePhotosErrorMessage(err));
    } finally {
      setBusy(false);
    }
  }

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
      setClientId("");
      onStatusChanged?.(next);
      notify(tr("已保存 Google OAuth 凭据"));
    } catch (err) {
      setError(googlePhotosErrorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  async function handleStartOAuth() {
    if (busy || !online || !canStartGoogleOAuth(!!status?.configured, clientId, clientSecret)) return;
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
        setClientId("");
        onStatusChanged?.(saved);
      }
      if (!mountedRef.current) return;
      // Read-only by default for Sources; write access is requested explicitly in Archive Sync.
      const session = await api.startGooglePhotosOAuth({
        open_browser: true,
        allow_write: false,
      });
      if (!mountedRef.current) {
        await api.cancelGooglePhotosOAuth(session.session_id);
        return;
      }
      pendingOAuth.current = session.session_id;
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
      setPollError("");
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
      deadline.current = googlePickerDeadline(created, Date.now());
      // Creation never returns a selection summary, even for a ready session.
      setPickerSession({ ...created, media_items_set: false });
    } catch (err) {
      setError(googlePhotosErrorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  async function handleConfirmPickerImport() {
    if (!pickerSession || !online || !canImportGoogleSelection(pickerSession, Date.now()) || busy) return;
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
      if (mountedRef.current) onClose();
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
      if (mountedRef.current) onClose();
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

  const editingClient = !!(clientId.trim() || clientSecret.trim());
  const permBadge = googlePhotosPermissionBadge(status);
  const scopesSummary = googleOAuthScopesSummary(status?.scopes);

  return (
    <SourceDialog title="Google Photos" onClose={onClose}
      badge={!loadingStatus && <span className={`pill ${permBadge.tone}`}>{permBadge.label}</span>}>
        <div className="segmented full" role="group" aria-label="Google Photos">
          <button
            type="button"
            aria-pressed={activeTab === "online"}
            className={activeTab === "online" ? "active" : ""}
            onClick={() => {
              setActiveTab("online");
              setError("");
            }}
          >
            {tr("登录选图")}
          </button>
          <button
            type="button"
            aria-pressed={activeTab === "takeout"}
            disabled={busy || !!oauthSession || !!pickerSession}
            className={activeTab === "takeout" ? "active" : ""}
            onClick={() => {
              setActiveTab("takeout");
              setError("");
            }}
          >
            {tr("Google Takeout")}
          </button>
        </div>

        <div className="gp-sheet-body">
          {pollError && <div className="sheet-error" role="alert">
            {pollError} <button type="button" className="mini-btn" disabled={!online || busy}
              onClick={() => setPollError("")}>{tr("重试")}</button>
          </div>}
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
            ) : !status ? (
              <div className="gp-section-stack">
                <div className="sheet-note">{tr("无法读取 Google 账号配置，请检查本机服务。")}</div>
                <button type="button" className="apple-btn secondary" disabled={!online}
                  onClick={() => setReload(n => n + 1)}>{tr("重试")}</button>
              </div>
            ) : !status.connected ? (
              <div className="gp-section-stack">
                <div className="sheet-note">
                  {tr("默认只读授权（仅用于在线选图导入与对齐，不会向 Google Photos 写入）")}
                </div>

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
                        disabled={busy}
                        onClick={() => void cancelOAuth()}
                      >
                        {tr("取消授权")}
                      </button>
                    </div>
                  </div>
                ) : (
                  <>
                    {status.configured ? (
                      <button type="button" className="apple-btn primary"
                        disabled={!online || busy || editingClient}
                        onClick={() => void handleStartOAuth()}>
                        {tr("连接 Google 账号")}
                      </button>
                    ) : (
                      <div className="row-sub">
                        {tr("此版本未预置 Google 登录配置。请先导入桌面 OAuth 客户端 JSON，或手动填写凭据。")}
                      </div>
                    )}
                    <details className="gp-guide" key={status.client_source ?? String(status.configured)}
                      open={!status.configured} onToggle={event => {
                        if (!event.currentTarget.open && status.configured) {
                          setClientId("");
                          setClientSecret("");
                        }
                      }}>
                      <summary>{status.configured
                        ? tr("高级选项 · Google OAuth 客户端")
                        : tr("配置 Google 登录")}</summary>
                      <div className="gp-section-stack gp-client-settings">
                        {status.configured && <div className="row-sub">{status.client_source === "app"
                          ? tr("当前使用 RollMori 默认配置。")
                          : tr("当前使用自定义客户端。")}</div>}
                        {canRestoreGoogleClient(status) && <ConfirmSourceAction
                          label={tr("恢复 RollMori 默认配置…")} confirmLabel={tr("确认恢复")}
                          description={tr("将移除此 Mac 保存的自定义 Google 客户端凭据。下次登录会使用 RollMori 默认配置，已导入的照片和视频会保留。")}
                          disabled={!online || busy} onConfirm={() => void restoreClient()} />}
                        <details className="gp-guide">
                          <summary>{tr("如何获取 Google Desktop OAuth 凭据（3 步配置指南）")}</summary>
                          <ol className="gp-guide-steps">
                            <li>
                              {tr(
                                "在 Google Cloud Console 选择项目，启用 Google Photos Picker API。"
                              )}
                            </li>
                            <li>
                              {tr("在「OAuth 同意屏幕」中将你的 Google 账号加入测试用户（或发布应用）。")}
                            </li>
                            <li>
                              {tr(
                                "创建「桌面应用」OAuth 客户端，下载 JSON 或手动填写下方两项。"
                              )}
                            </li>
                          </ol>
                        </details>

                        <input type="file" hidden accept=".json,application/json" ref={file}
                          onChange={e => void loadClient(e.currentTarget)} />
                        <button type="button" className="apple-btn secondary" disabled={busy || !!oauthSession}
                          onClick={() => file.current?.click()}>{tr("从 Google 客户端 JSON 填写凭据…")}</button>
                        <label className="field">
                          <span>
                            Client ID
                            {status.client_source === "custom" && status.client_id_hint && (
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
                        <div className="gp-btn-row">
                          <button type="button" className="apple-btn secondary"
                            disabled={!online || busy || !canSaveGoogleConfig(clientId, clientSecret)}
                            onClick={() => void handleSaveCredentials()}>
                            {tr("保存凭据")}
                          </button>
                          <button type="button" className="apple-btn primary"
                            disabled={!online || busy || !canSaveGoogleConfig(clientId, clientSecret)}
                            onClick={() => void handleStartOAuth()}>
                            {tr("保存并连接 Google 账号")}
                          </button>
                        </div>
                      </div>
                    </details>
                  </>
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
                    {!scopesSummary.hasPicker && <div className="sheet-error" role="alert">
                      {tr("缺少选图权限，请断开后重新登录并允许访问所选照片。")}
                    </div>}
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
                        "只下载你在浏览器中选定的照片和视频，不自动同步全库。Google 可能移除位置信息或转码视频，完整导出请使用 Takeout。"
                      )}
                    </div>
                    <div className="sheet-actions">
                      <button type="button" className="apple-btn secondary" onClick={onClose}>
                        {tr("取消")}
                      </button>
                      <button
                        type="button"
                        className="apple-btn primary"
                        disabled={!online || busy || !scopesSummary.hasPicker}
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
                        onClick={() => { setPickerSession(null); setPollError(""); setError(""); }}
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
                        onClick={() => { setPickerSession(null); setPollError(""); setError(""); }}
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
                        onClick={() => { setPickerSession(null); setPollError(""); setError(""); }}
                      >
                        {tr("取消")}
                      </button>
                      <button
                        type="button"
                        className="apple-btn primary"
                        disabled={!online || busy || !canImportGoogleSelection(pickerSession, Date.now())}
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
    </SourceDialog>
  );
}
