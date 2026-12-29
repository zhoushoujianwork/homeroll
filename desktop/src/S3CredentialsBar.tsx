import { useEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import {
  api,
  type AliyunProvisionResult,
  type ArchiveCloud,
  type ArchiveKeys,
  type S3CredentialStatus,
} from "./api";
import { hasCloud, hasKeys, normalizedCloud } from "./archive";
import { tr } from "./i18n";
import { IconShield } from "./icons";
import {
  aliyunWizardPermissions,
  bundleFilename,
  inferAliyunEndpointForRegion,
  inferAliyunRegionFromEndpoint,
  permissionModeMeta,
  s3CredentialsErrorMessage,
  validateBundlePassphrase,
  validateImportBundleJson,
  vaultBackendLabel,
} from "./s3Credentials";
import "./cloudPreview.css";

const defaultPermissions = aliyunWizardPermissions();

export interface S3CredentialsBarProps {
  cloud: ArchiveCloud;
  keys: ArchiveKeys;
  s3Vault: S3CredentialStatus | null;
  vaultMatches: boolean;
  disabled?: boolean;
  online?: boolean;
  defaultDeviceLabel?: string;
  previewWizardForCapture?: boolean;
  onRefreshVault: () => Promise<S3CredentialStatus | null>;
  onAppliedCloud?: (nextCloud?: ArchiveCloud) => void | Promise<void>;
  notify?: (message: string) => void;
}

export function S3CredentialsBar({
  cloud,
  keys,
  s3Vault,
  vaultMatches,
  disabled = false,
  online = true,
  defaultDeviceLabel = "",
  previewWizardForCapture = false,
  onRefreshVault,
  onAppliedCloud,
  notify,
}: S3CredentialsBarProps) {
  const [barBusy, setBarBusy] = useState(false);
  const [barError, setBarError] = useState("");
  const [confirmClear, setConfirmClear] = useState(false);

  // Multi-device Export / Import modal state
  const [bundleModal, setBundleModal] = useState<null | "export" | "import">(null);
  const [exportPassphrase, setExportPassphrase] = useState("");
  const [exportConfirm, setExportConfirm] = useState("");
  const [exportDeviceLabel, setExportDeviceLabel] = useState("");
  const [exportResult, setExportResult] = useState<{
    bundle_json: string;
    bucket: string;
    endpoint: string;
    device_label?: string;
  } | null>(null);
  const [importPassphrase, setImportPassphrase] = useState("");
  const [importJson, setImportJson] = useState("");
  const [importFileName, setImportFileName] = useState("");
  const [importApplyConfig, setImportApplyConfig] = useState(true);
  const [bundleBusy, setBundleBusy] = useState(false);
  const [bundleError, setBundleError] = useState("");

  // Aliyun OSS One-Click RAM Provisioning Wizard modal state
  const [wizardOpen, setWizardOpen] = useState(false);
  const [wizBucket, setWizBucket] = useState("");
  const [wizRegion, setWizRegion] = useState("");
  const [wizEndpoint, setWizEndpoint] = useState("");
  const [wizPrefix, setWizPrefix] = useState("");
  const [wizMode, setWizMode] = useState(defaultPermissions.mode);
  const [wizAllowRestore, setWizAllowRestore] = useState(defaultPermissions.allow_restore);
  const [wizDeviceLabel, setWizDeviceLabel] = useState("");
  const [wizAdminSource, setWizAdminSource] = useState<string>("manual");
  const [wizAdminAK, setWizAdminAK] = useState("");
  const [wizAdminSK, setWizAdminSK] = useState("");
  const [wizBusy, setWizBusy] = useState<"idle" | "preview" | "apply">("idle");
  const [wizError, setWizError] = useState("");
  const [wizResult, setWizResult] = useState<AliyunProvisionResult | null>(null);

  const canSaveToVault = online && !disabled && !barBusy && hasCloud(cloud) && hasKeys(keys);
  const profiles = s3Vault?.aliyun_cli_profiles ?? [];

  useEffect(() => {
    setConfirmClear(false);
    setBarError("");
  }, [cloud.endpoint, cloud.bucket, cloud.prefix, cloud.path_style]);

  // Close open modal on Escape
  useEffect(() => {
    if (!bundleModal && !wizardOpen) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.stopPropagation();
        if (bundleModal && !bundleBusy) setBundleModal(null);
        else if (wizardOpen && wizBusy === "idle") setWizardOpen(false);
      }
    };
    window.addEventListener("keydown", onKeyDown, true);
    return () => window.removeEventListener("keydown", onKeyDown, true);
  }, [bundleModal, bundleBusy, wizardOpen, wizBusy]);

  async function copyText(text: string, message?: string) {
    try {
      await navigator.clipboard.writeText(text);
      notify?.(message || tr("已复制到剪贴板"));
    } catch {
      notify?.(tr("复制失败，请手动全选复制"));
    }
  }

  async function handleSaveToVault() {
    if (!canSaveToVault) return;
    setBarBusy(true);
    setBarError("");
    try {
      const norm = normalizedCloud(cloud);
      const res = await api.saveS3Credentials({
        endpoint: norm.endpoint,
        region: norm.region,
        bucket: norm.bucket,
        prefix: norm.prefix,
        path_style: norm.path_style,
        access_key_id: keys.access_key_id.trim(),
        secret_access_key: keys.secret_access_key.trim(),
        ...(defaultDeviceLabel.trim() ? { device_label: defaultDeviceLabel.trim() } : {}),
      });
      await onRefreshVault();
      notify?.(tr("已将云端密钥安全保存到 {0}", vaultBackendLabel(res.backend)));
    } catch (err) {
      setBarError(s3CredentialsErrorMessage(err));
    } finally {
      setBarBusy(false);
    }
  }

  async function handleClearVault() {
    if (!online || disabled || barBusy) return;
    setBarBusy(true);
    setBarError("");
    try {
      await api.clearS3Credentials();
      setConfirmClear(false);
      await onRefreshVault();
      notify?.(tr("已清除本机安全存储中的云端密钥"));
    } catch (err) {
      setBarError(s3CredentialsErrorMessage(err));
    } finally {
      setBarBusy(false);
    }
  }

  function openBundleModal(tab: "export" | "import") {
    setBundleError("");
    setExportResult(null);
    setExportPassphrase("");
    setExportConfirm("");
    setExportDeviceLabel("");
    setImportPassphrase("");
    setImportJson("");
    setImportFileName("");
    setImportApplyConfig(true);
    setBundleModal(tab);
  }

  async function handleExportBundle() {
    if (bundleBusy || !online) return;
    const errMsg = validateBundlePassphrase(exportPassphrase, exportConfirm);
    if (errMsg) {
      setBundleError(errMsg);
      return;
    }
    setBundleBusy(true);
    setBundleError("");
    try {
      const res = await api.exportS3CredentialBundle({
        passphrase: exportPassphrase,
        ...(exportDeviceLabel.trim() ? { device_label: exportDeviceLabel.trim() } : {}),
      });
      setExportResult(res);
      notify?.(tr("已生成口令加密的跨设备凭证包"));
    } catch (err) {
      setBundleError(s3CredentialsErrorMessage(err));
    } finally {
      setBundleBusy(false);
    }
  }

  function handleDownloadBundle() {
    if (!exportResult) return;
    const blob = new Blob([exportResult.bundle_json], { type: "application/json;charset=utf-8" });
    const url = URL.createObjectURL(blob);
    const link = document.createElement("a");
    link.href = url;
    link.download = bundleFilename(exportResult.bucket, exportResult.device_label || exportDeviceLabel);
    document.body.appendChild(link);
    link.click();
    link.remove();
    window.setTimeout(() => URL.revokeObjectURL(url), 1000);
    notify?.(tr("已开始下载加密凭证包文件"));
  }

  async function handleImportFileSelect(file: File | null) {
    if (!file) return;
    try {
      const text = await file.text();
      setImportJson(text);
      setImportFileName(file.name);
      setBundleError("");
    } catch {
      setBundleError(tr("无法读取所选文件，请重试或直接粘贴 JSON"));
    }
  }

  async function handleImportBundle() {
    if (bundleBusy || !online) return;
    const jsonErr = validateImportBundleJson(importJson);
    if (jsonErr) {
      setBundleError(jsonErr);
      return;
    }
    const passErr = validateBundlePassphrase(importPassphrase);
    if (passErr) {
      setBundleError(passErr);
      return;
    }
    setBundleBusy(true);
    setBundleError("");
    try {
      const res = await api.importS3CredentialBundle({
        passphrase: importPassphrase,
        bundle_json: importJson.trim(),
        apply_cloud_config: importApplyConfig,
      });
      await onRefreshVault();
      if (importApplyConfig && res.endpoint && res.bucket) {
        await onAppliedCloud?.({
          ...cloud,
          endpoint: res.endpoint,
          region: res.region || cloud.region || inferAliyunRegionFromEndpoint(res.endpoint) || "oss-cn-hangzhou",
          bucket: res.bucket,
          prefix: res.prefix ?? "",
          path_style: Boolean(res.path_style),
        });
      } else {
        await onAppliedCloud?.();
      }
      setBundleModal(null);
      notify?.(tr("已安全导入加密凭证包并保存到 {0}", vaultBackendLabel(res.backend)));
    } catch (err) {
      setBundleError(s3CredentialsErrorMessage(err));
    } finally {
      setBundleBusy(false);
    }
  }

  function openProvisionWizard() {
    const norm = normalizedCloud(cloud);
    setWizBucket(norm.bucket);
    const inferredRegion = norm.region || inferAliyunRegionFromEndpoint(norm.endpoint) || "oss-cn-hangzhou";
    setWizRegion(inferredRegion);
    setWizEndpoint(norm.endpoint || inferAliyunEndpointForRegion(inferredRegion));
    setWizPrefix(norm.prefix);
    setWizMode(defaultPermissions.mode);
    setWizAllowRestore(defaultPermissions.allow_restore);
    setWizDeviceLabel(defaultDeviceLabel.trim());
    const preferred = profiles.find((p) => p.is_current) ?? profiles[0];
    setWizAdminSource(preferred ? `profile:${preferred.name}` : "manual");
    setWizAdminAK("");
    setWizAdminSK("");
    setWizError("");
    setWizResult(null);
    setWizardOpen(true);
    if (!previewWizardForCapture) void onRefreshVault();
  }

  const captureOpened = useRef(false);
  useEffect(() => {
    if (!previewWizardForCapture || captureOpened.current) return;
    captureOpened.current = true;
    openProvisionWizard();
  }, [previewWizardForCapture]);

  function resetWizardPreview() {
    if (wizResult) setWizResult(null);
    if (wizError) setWizError("");
  }

  async function runProvision(confirm: boolean) {
    if (previewWizardForCapture || wizBusy !== "idle" || !online) return;
    if (!wizBucket.trim()) {
      setWizError(tr("请先填写存储桶名称"));
      return;
    }
    const isProfile = wizAdminSource.startsWith("profile:");
    const profileName = isProfile ? wizAdminSource.slice("profile:".length) : "";
    if (!isProfile && (Boolean(wizAdminAK.trim()) !== Boolean(wizAdminSK.trim()))) {
      setWizError(tr("请同时填写临时管理员 AccessKey ID 与 Secret，或选择已配置的 aliyun CLI Profile"));
      return;
    }
    setWizBusy(confirm ? "apply" : "preview");
    setWizError("");
    try {
      const region = wizRegion.trim() || inferAliyunRegionFromEndpoint(wizEndpoint) || "oss-cn-hangzhou";
      const endpoint = wizEndpoint.trim() || inferAliyunEndpointForRegion(region);
      const res = await api.provisionAliyunOSS({
        bucket: wizBucket.trim(),
        endpoint,
        region,
        prefix: wizPrefix.trim().replace(/^\/+|\/+$/g, ""),
        path_style: Boolean(cloud.path_style),
        ...aliyunWizardPermissions(wizMode, wizAllowRestore),
        device_label: wizDeviceLabel.trim() || undefined,
        ...(isProfile
          ? { aliyun_profile: profileName }
          : wizAdminAK.trim()
          ? {
              admin_access_key_id: wizAdminAK.trim(),
              admin_secret_access_key: wizAdminSK.trim(),
            }
          : {}),
        save_to_local_vault: true,
        confirm,
      });
      setWizResult(res);
      if (confirm && res.applied) {
        await onRefreshVault();
        await onAppliedCloud?.({
          ...cloud,
          endpoint: res.endpoint || endpoint,
          region: res.region || region,
          bucket: res.bucket || wizBucket.trim(),
          prefix: res.prefix ?? wizPrefix.trim().replace(/^\/+|\/+$/g, ""),
          path_style: Boolean(cloud.path_style),
        });
        notify?.(
          tr(
            "已创建最小权限子账号 {0} 并安全保存到 {1}",
            res.ram_user_name,
            vaultBackendLabel(res.vault_backend)
          )
        );
        setWizardOpen(false);
      }
    } catch (err) {
      setWizError(s3CredentialsErrorMessage(err));
    } finally {
      setWizBusy("idle");
    }
  }

  const backendName = vaultBackendLabel(s3Vault?.backend);
  const permBadge = permissionModeMeta(s3Vault?.permission_mode);

  return (
    <div className={`s3-vault-bar ${vaultMatches ? "saved" : ""}`}>
      <div className="s3-vault-bar-main">
        {vaultMatches && s3Vault ? (
          <>
            <div className="s3-vault-status-line">
              <span className="pill ok s3-vault-badge">
                <IconShield />
                <span>{tr("已安全保存 · {0}", backendName)}</span>
              </span>
              {s3Vault.access_key_hint && (
                <span className="mono s3-vault-hint">{s3Vault.access_key_hint}</span>
              )}
              {s3Vault.permission_mode && (
                <span className={`pill ${permBadge.tone}`}>{permBadge.label}</span>
              )}
              {s3Vault.ram_user_name && (
                <span className="s3-vault-meta mono" title={s3Vault.ram_user_name}>
                  {s3Vault.ram_user_name}
                </span>
              )}
            </div>
            <div className="s3-vault-actions">
              <button
                type="button"
                className="mini-btn"
                disabled={disabled || !online || barBusy}
                onClick={() => openBundleModal("export")}
              >
                {tr("跨设备导出")}
              </button>
              <button
                type="button"
                className="mini-btn"
                disabled={disabled || !online || barBusy}
                onClick={openProvisionWizard}
              >
                {tr("阿里云开通向导")}
              </button>
              {confirmClear ? (
                <span className="s3-vault-clear-confirm">
                  <button
                    type="button"
                    className="mini-btn danger"
                    disabled={barBusy || !online}
                    onClick={() => void handleClearVault()}
                  >
                    {tr("确认清除")}
                  </button>
                  <button
                    type="button"
                    className="mini-btn"
                    disabled={barBusy}
                    onClick={() => setConfirmClear(false)}
                  >
                    {tr("取消")}
                  </button>
                </span>
              ) : (
                <button
                  type="button"
                  className="mini-btn"
                  disabled={disabled || !online || barBusy}
                  onClick={() => setConfirmClear(true)}
                >
                  {tr("清除已存密钥")}
                </button>
              )}
            </div>
          </>
        ) : (
          <>
            <div className="s3-vault-status-line">
              <span className="s3-vault-note">
                {tr("密钥仅在本次运行中使用，也可保存到本机系统安全存储（macOS 钥匙串 / Windows DPAPI）")}
              </span>
              {s3Vault?.saved && s3Vault.bucket && (
                <span className="s3-vault-other-note">
                  {tr("本机安全存储当前保存的是存储桶：{0}", s3Vault.bucket)}
                </span>
              )}
            </div>
            <div className="s3-vault-actions">
              <button
                type="button"
                className="mini-btn primary-lite"
                disabled={!canSaveToVault}
                title={!canSaveToVault ? tr("填写存储桶、服务地址与 AK/SK 后可保存") : undefined}
                onClick={() => void handleSaveToVault()}
              >
                {barBusy ? tr("保存中…") : tr("保存到本机安全存储")}
              </button>
              <button
                type="button"
                className="mini-btn"
                disabled={disabled || !online || barBusy}
                onClick={() => openBundleModal("import")}
              >
                {tr("导入加密凭证包")}
              </button>
              <button
                type="button"
                className="mini-btn"
                disabled={disabled || !online || barBusy}
                onClick={openProvisionWizard}
              >
                {tr("阿里云开通向导")}
              </button>
            </div>
          </>
        )}
      </div>

      {barError && (
        <div role="alert" className="archive-warning s3-vault-error">
          {barError}
        </div>
      )}

      {/* Multi-Device Export / Import Modal */}
      {bundleModal &&
        createPortal(
          <div
            className="sheet-backdrop s3-vault-backdrop"
            onClick={() => {
              if (!bundleBusy) setBundleModal(null);
            }}
          >
            <div
              className="apple-sheet s3-vault-sheet"
              role="dialog"
              aria-modal="true"
              aria-label={tr("跨设备加密凭证包")}
              onClick={(e) => e.stopPropagation()}
            >
              <div className="sheet-head">
                <h2>{tr("跨设备加密凭证包")}</h2>
                <button
                  type="button"
                  className="sheet-close"
                  disabled={bundleBusy}
                  aria-label={tr("关闭")}
                  onClick={() => setBundleModal(null)}
                >
                  ✕
                </button>
              </div>

              <div className="segmented s3-vault-tabs" role="tablist">
                <button
                  type="button"
                  role="tab"
                  aria-selected={bundleModal === "export"}
                  className={`seg-btn ${bundleModal === "export" ? "active" : ""}`}
                  disabled={bundleBusy}
                  onClick={() => {
                    setBundleError("");
                    setBundleModal("export");
                  }}
                >
                  {tr("跨设备导出")}
                </button>
                <button
                  type="button"
                  role="tab"
                  aria-selected={bundleModal === "import"}
                  className={`seg-btn ${bundleModal === "import" ? "active" : ""}`}
                  disabled={bundleBusy}
                  onClick={() => {
                    setBundleError("");
                    setBundleModal("import");
                  }}
                >
                  {tr("导入加密凭证包")}
                </button>
              </div>

              <div className="s3-vault-modal-body">
                {bundleModal === "export" ? (
                  <>
                    <div className="sheet-note">
                      {tr(
                        "使用 AES-256-GCM + PBKDF2 口令加密，安全复制到另一台 Mac/Windows 导入，绝不进入云端台账。"
                      )}
                    </div>
                    <div className="field-pair">
                      <label className="field">
                        <span>{tr("加密口令（至少 8 位）")}</span>
                        <input
                          type="password"
                          autoComplete="new-password"
                          className="apple-input"
                          value={exportPassphrase}
                          disabled={bundleBusy}
                          placeholder={tr("输入至少 8 位口令")}
                          onChange={(e) => {
                            setExportPassphrase(e.target.value);
                            setBundleError("");
                          }}
                        />
                      </label>
                      <label className="field">
                        <span>{tr("确认口令")}</span>
                        <input
                          type="password"
                          autoComplete="new-password"
                          className="apple-input"
                          value={exportConfirm}
                          disabled={bundleBusy}
                          placeholder={tr("再次输入口令")}
                          onChange={(e) => {
                            setExportConfirm(e.target.value);
                            setBundleError("");
                          }}
                        />
                      </label>
                    </div>
                    <label className="field">
                      <span>{tr("目标设备标识（可选）")}</span>
                      <input
                        className="apple-input"
                        value={exportDeviceLabel}
                        disabled={bundleBusy}
                        placeholder="mom-windows"
                        onChange={(e) => setExportDeviceLabel(e.target.value)}
                      />
                    </label>

                    {!exportResult ? (
                      <div className="sheet-actions">
                        <button
                          type="button"
                          className="apple-btn secondary"
                          disabled={bundleBusy}
                          onClick={() => setBundleModal(null)}
                        >
                          {tr("取消")}
                        </button>
                        <button
                          type="button"
                          className="apple-btn primary"
                          disabled={bundleBusy || !online || !s3Vault?.saved}
                          onClick={() => void handleExportBundle()}
                        >
                          {bundleBusy ? tr("正在加密生成…") : tr("生成加密凭证包")}
                        </button>
                      </div>
                    ) : (
                      <div className="s3-bundle-result">
                        <div className="group-header-row">
                          <strong>{tr("已生成加密凭证包")}</strong>
                          <span className="row-sub mono">
                            {exportResult.bucket} · {exportResult.endpoint}
                          </span>
                        </div>
                        <textarea
                          readOnly
                          rows={6}
                          className="apple-input s3-vault-code-area mono"
                          aria-label={tr("加密凭证包 JSON")}
                          value={exportResult.bundle_json}
                        />
                        <div className="s3-vault-result-actions">
                          <button
                            type="button"
                            className="apple-btn secondary"
                            onClick={() =>
                              void copyText(exportResult.bundle_json, tr("已复制加密凭证包"))
                            }
                          >
                            {tr("复制加密凭证包")}
                          </button>
                          <button
                            type="button"
                            className="apple-btn primary"
                            onClick={handleDownloadBundle}
                          >
                            {tr("下载 .homeroll-cred 文件")}
                          </button>
                        </div>
                      </div>
                    )}
                  </>
                ) : (
                  <>
                    <div className="sheet-note">
                      {tr(
                        "选择从另一台设备导出的 .homeroll-cred 文件或直接粘贴加密 JSON，输入相同口令后解密并保存到本机系统安全存储。"
                      )}
                    </div>
                    <div className="s3-bundle-file-row">
                      <label className="apple-btn secondary s3-file-picker-btn">
                        <span>{tr("选择 .homeroll-cred 文件")}</span>
                        <input
                          type="file"
                          accept=".homeroll-cred,.json"
                          disabled={bundleBusy}
                          onChange={(e) => void handleImportFileSelect(e.target.files?.[0] ?? null)}
                        />
                      </label>
                      {importFileName && (
                        <span className="row-sub mono">{importFileName}</span>
                      )}
                    </div>
                    <label className="field">
                      <span>{tr("加密凭证包 JSON")}</span>
                      <textarea
                        rows={5}
                        className="apple-input s3-vault-code-area mono"
                        value={importJson}
                        disabled={bundleBusy}
                        placeholder='{"format":"homeroll-s3-cred-bundle-v1", ...}'
                        onChange={(e) => {
                          setImportJson(e.target.value);
                          setBundleError("");
                        }}
                      />
                    </label>
                    <label className="field">
                      <span>{tr("解密口令")}</span>
                      <input
                        type="password"
                        autoComplete="current-password"
                        className="apple-input"
                        value={importPassphrase}
                        disabled={bundleBusy}
                        placeholder={tr("输入导出时设置的口令")}
                        onChange={(e) => {
                          setImportPassphrase(e.target.value);
                          setBundleError("");
                        }}
                      />
                    </label>
                    <label className="archive-check">
                      <input
                        type="checkbox"
                        checked={importApplyConfig}
                        disabled={bundleBusy}
                        onChange={(e) => setImportApplyConfig(e.target.checked)}
                      />
                      <span>{tr("同时应用桶路由配置")}</span>
                    </label>
                    <div className="sheet-actions">
                      <button
                        type="button"
                        className="apple-btn secondary"
                        disabled={bundleBusy}
                        onClick={() => setBundleModal(null)}
                      >
                        {tr("取消")}
                      </button>
                      <button
                        type="button"
                        className="apple-btn primary"
                        disabled={bundleBusy || !online}
                        onClick={() => void handleImportBundle()}
                      >
                        {bundleBusy ? tr("正在解密导入…") : tr("解密并保存到本机安全存储")}
                      </button>
                    </div>
                  </>
                )}

                {bundleError && (
                  <div role="alert" className="sheet-error">
                    {bundleError}
                  </div>
                )}
              </div>
            </div>
          </div>,
          document.body
        )}

      {/* Aliyun OSS One-Click RAM Provisioning Wizard Modal */}
      {wizardOpen &&
        createPortal(
          <div
            className="sheet-backdrop s3-vault-backdrop"
            onClick={() => {
              if (wizBusy === "idle") setWizardOpen(false);
            }}
          >
            <div
              className="apple-sheet s3-vault-sheet s3-wizard-sheet"
              role="dialog"
              aria-modal="true"
              aria-label={tr("阿里云 OSS 最小权限子账号开通向导")}
              onClick={(e) => e.stopPropagation()}
            >
              <div className="sheet-head">
                <h2>{tr("阿里云 OSS 最小权限子账号开通向导")}</h2>
                <button
                  type="button"
                  className="sheet-close"
                  disabled={wizBusy !== "idle"}
                  aria-label={tr("关闭")}
                  onClick={() => setWizardOpen(false)}
                >
                  ✕
                </button>
              </div>

              <div className="s3-vault-modal-body">
                <div className="field-pair">
                  <label className="field">
                    <span>{tr("存储桶（Bucket）")}</span>
                    <input
                      className="apple-input"
                      value={wizBucket}
                      disabled={wizBusy !== "idle"}
                      placeholder="family-photos"
                      onChange={(e) => {
                        setWizBucket(e.target.value);
                        resetWizardPreview();
                      }}
                    />
                  </label>
                  <label className="field">
                    <span>{tr("区域（Region）")}</span>
                    <input
                      className="apple-input"
                      value={wizRegion}
                      disabled={wizBusy !== "idle"}
                      placeholder="oss-cn-hangzhou"
                      onChange={(e) => {
                        const val = e.target.value;
                        setWizRegion(val);
                        if (!wizEndpoint.trim() || wizEndpoint.includes(".aliyuncs.com")) {
                          const inferred = inferAliyunEndpointForRegion(val);
                          if (inferred) setWizEndpoint(inferred);
                        }
                        resetWizardPreview();
                      }}
                    />
                  </label>
                </div>

                <div className="field-pair">
                  <label className="field">
                    <span>{tr("服务地址（Endpoint）")}</span>
                    <input
                      className="apple-input"
                      value={wizEndpoint}
                      disabled={wizBusy !== "idle"}
                      placeholder="https://oss-cn-hangzhou.aliyuncs.com"
                      onChange={(e) => {
                        setWizEndpoint(e.target.value);
                        resetWizardPreview();
                      }}
                    />
                  </label>
                  <label className="field">
                    <span>{tr("目录前缀（可选）")}</span>
                    <input
                      className="apple-input"
                      value={wizPrefix}
                      disabled={wizBusy !== "idle"}
                      placeholder="family"
                      onChange={(e) => {
                        setWizPrefix(e.target.value);
                        resetWizardPreview();
                      }}
                    />
                  </label>
                </div>

                <div className="s3-wizard-section">
                  <span className="s3-wizard-label">{tr("权限模式")}</span>
                  <div className="s3-mode-cards" role="radiogroup" aria-label={tr("权限模式")}>
                    <button
                      type="button"
                      role="radio"
                      aria-checked={wizMode === "readonly"}
                      className={`s3-mode-card ${wizMode === "readonly" ? "active" : ""}`}
                      disabled={wizBusy !== "idle"}
                      onClick={() => {
                        setWizMode("readonly");
                        resetWizardPreview();
                      }}
                    >
                      <div className="s3-mode-card-head">
                        <strong>{tr("只读输入源")}</strong>
                        <span className="pill info">{tr("只读")}</span>
                      </div>
                      <p>{tr("仅列表、元数据与读生命周期，无写无删")}</p>
                    </button>

                    <button
                      type="button"
                      role="radio"
                      aria-checked={wizMode === "backup_full"}
                      className={`s3-mode-card ${wizMode === "backup_full" ? "active" : ""}`}
                      disabled={wizBusy !== "idle"}
                      onClick={() => {
                        setWizMode("backup_full");
                        resetWizardPreview();
                      }}
                    >
                      <div className="s3-mode-card-head">
                        <strong>{tr("全量备份（默认）")}</strong>
                        <span className="pill ok">{tr("防删")}</span>
                      </div>
                      <p>
                        {tr("允许读取、上传和管理生命周期，禁止直接删除对象或存储桶")}
                      </p>
                    </button>
                  </div>

                  {wizMode === "backup_full" && (
                    <label className="archive-check">
                      <input
                        type="checkbox"
                        checked={wizAllowRestore}
                        disabled={wizBusy !== "idle"}
                        onChange={(e) => {
                          setWizAllowRestore(e.target.checked);
                          resetWizardPreview();
                        }}
                      />
                      <span>{tr("允许手动解冻归档文件（oss:RestoreObject）。提交解冻可能产生费用。")}</span>
                    </label>
                  )}
                </div>

                <label className="field">
                  <span>{tr("设备标识（一设备一独立子账号，丢机可单独吊销）")}</span>
                  <input
                    className="apple-input"
                    value={wizDeviceLabel}
                    disabled={wizBusy !== "idle"}
                    placeholder="mac-mini / mom-windows"
                    onChange={(e) => {
                      setWizDeviceLabel(e.target.value);
                      resetWizardPreview();
                    }}
                  />
                </label>

                <div className="s3-wizard-section">
                  <label className="field">
                    <span>{tr("管理员凭据来源")}</span>
                    <select
                      className="apple-input"
                      value={wizAdminSource}
                      disabled={wizBusy !== "idle"}
                      onChange={(e) => {
                        setWizAdminSource(e.target.value);
                        resetWizardPreview();
                      }}
                    >
                      {profiles.map((p) => (
                        <option key={p.name} value={`profile:${p.name}`}>
                          {tr("本机 aliyun CLI Profile：{0}", p.name)}
                          {p.is_current ? ` (${tr("当前默认")})` : ""}
                          {p.access_key_hint ? ` · ${p.access_key_hint}` : ""}
                        </option>
                      ))}
                      <option value="manual">{tr("手动输入临时管理员 AK/SK（仅本次使用）")}</option>
                    </select>
                  </label>

                  {wizAdminSource === "manual" && (
                    <div className="field-pair">
                      <label className="field">
                        <span>{tr("临时管理员 AccessKey ID")}</span>
                        <input
                          type="password"
                          autoComplete="off"
                          className="apple-input"
                          value={wizAdminAK}
                          disabled={wizBusy !== "idle"}
                          placeholder="LTAI..."
                          onChange={(e) => {
                            setWizAdminAK(e.target.value);
                            resetWizardPreview();
                          }}
                        />
                      </label>
                      <label className="field">
                        <span>{tr("临时管理员 AccessKey Secret")}</span>
                        <input
                          type="password"
                          autoComplete="off"
                          className="apple-input"
                          value={wizAdminSK}
                          disabled={wizBusy !== "idle"}
                          placeholder="••••••••"
                          onChange={(e) => {
                            setWizAdminSK(e.target.value);
                            resetWizardPreview();
                          }}
                        />
                      </label>
                    </div>
                  )}
                </div>

                <div className="s3-wizard-preview-trigger">
                  <button
                    type="button"
                    className="apple-btn secondary"
                    disabled={previewWizardForCapture || wizBusy !== "idle" || !online || !wizBucket.trim()}
                    onClick={() => void runProvision(false)}
                  >
                    {wizBusy === "preview"
                      ? tr("正在检查权限并生成策略…")
                      : tr("检查权限并生成最小策略预览")}
                  </button>
                </div>

                {wizError && (
                  <div role="alert" className="sheet-error">
                    {wizError}
                  </div>
                )}

                {wizResult && (
                  <div className="s3-wizard-result">
                    <div className="s3-wizard-result-head">
                      <span className={`pill ${wizResult.can_auto_provision ? "ok" : "warn"}`}>
                        {wizResult.can_auto_provision
                          ? tr("可自动开通")
                          : tr("当前账号无 RAM 建用户权限")}
                      </span>
                      <span className="row-sub mono">
                        {tr("子账号：{0}", wizResult.ram_user_name)}
                      </span>
                    </div>

                    {wizResult.caller_identity_arn && (
                      <div className="row-sub mono">
                        {tr("调用身份：{0}", wizResult.caller_identity_arn)}
                      </div>
                    )}

                    {!wizResult.can_auto_provision && wizResult.permission_reason && (
                      <div className="archive-warning">{wizResult.permission_reason}</div>
                    )}

                    {wizResult.warnings && wizResult.warnings.length > 0 && (
                      <div className="s3-lifecycle-note warn">{wizResult.warnings.join(" ")}</div>
                    )}

                    <details className="s3-xml-details" open={!wizResult.can_auto_provision}>
                      <summary>
                        {tr("查看最小权限策略 JSON（{0}）", wizResult.policy_name)}
                      </summary>
                      <pre className="s3-xml-pre">{wizResult.policy_document_json}</pre>
                      <div className="s3-vault-inline-copy">
                        <button
                          type="button"
                          className="mini-btn"
                          onClick={() =>
                            void copyText(wizResult.policy_document_json, tr("已复制策略 JSON"))
                          }
                        >
                          {tr("复制策略 JSON")}
                        </button>
                      </div>
                    </details>

                    {!wizResult.can_auto_provision &&
                      wizResult.manual_cli_commands &&
                      wizResult.manual_cli_commands.length > 0 && (
                        <div className="s3-manual-cli-box">
                          <div className="group-header-row">
                            <strong>{tr("在管理员电脑上运行以下命令即可手动开通")}</strong>
                            <button
                              type="button"
                              className="mini-btn"
                              onClick={() =>
                                void copyText(
                                  wizResult.manual_cli_commands!.join("\n"),
                                  tr("已复制 CLI 命令")
                                )
                              }
                            >
                              {tr("复制 CLI 命令")}
                            </button>
                          </div>
                          <pre className="s3-xml-pre">
                            {wizResult.manual_cli_commands.join("\n")}
                          </pre>
                        </div>
                      )}

                    <div className="sheet-actions">
                      <button
                        type="button"
                        className="apple-btn secondary"
                        disabled={wizBusy !== "idle"}
                        onClick={() => setWizardOpen(false)}
                      >
                        {tr("关闭")}
                      </button>
                      {wizResult.can_auto_provision && (
                        <button
                          type="button"
                          className="apple-btn primary"
                          disabled={previewWizardForCapture || wizBusy !== "idle" || !online}
                          onClick={() => void runProvision(true)}
                        >
                          {wizBusy === "apply"
                            ? tr("正在创建子账号并写入安全存储…")
                            : tr("确认自动创建子账号并安全写入本机钥匙串")}
                        </button>
                      )}
                    </div>
                  </div>
                )}

                {!wizResult && (
                  <div className="sheet-actions">
                    <button
                      type="button"
                      className="apple-btn secondary"
                      disabled={wizBusy !== "idle"}
                      onClick={() => setWizardOpen(false)}
                    >
                      {tr("取消")}
                    </button>
                  </div>
                )}
              </div>
            </div>
          </div>,
          document.body
        )}
    </div>
  );
}
