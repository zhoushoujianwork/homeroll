import { useEffect, useRef, useState } from "react";
import { api, type ArchiveKeys, type Asset, type LibraryOriginal, type S3RestorePreviewResult } from "./api";
import { hasKeys } from "./archive";
import {
  originalPending, originalStatusLabel, parseRestoreStatus, restoreChoice, restorePreferences,
  restoreResultMessage, restoreSummary, restoreWarnings,
} from "./cloudPreview";
import { tr } from "./i18n";
import { RestoredPreview } from "./MobilePreviewPanel";
import { s3LifecycleErrorMessage } from "./s3Lifecycle";

const examplePath = "~/.homeroll/Originals";

export function OriginalLibrarySetting({ online, capture }: { online: boolean; capture: boolean }) {
  const [path, setPath] = useState("");
  useEffect(() => {
    if (!online || capture) return;
    const controller = new AbortController();
    void api.getLibraryOriginal(undefined, controller.signal).then(result => {
      if (!controller.signal.aborted) setPath(result.library_path);
    }).catch(() => {});
    return () => controller.abort();
  }, [online, capture]);
  return (
    <div className="list-row">
      <div className="row-main">
        <div className="row-title">{tr("本机原片库")}</div>
        <div className="row-sub">{tr("取回的原片长期保存在本机，独立于归档目录和外接盘。")}</div>
        {(capture || path) && <div className="row-sub mono original-library-path">{capture ? examplePath : path}</div>}
      </div>
    </div>
  );
}

interface RestoreProps {
  asset: Asset;
  isVideo: boolean;
  online: boolean;
  capture: boolean;
  tier: ReturnType<typeof restorePreferences>["restoreTier"];
  days: number;
  keys: ArchiveKeys;
  vaultReady: boolean;
  openSource: () => void;
  openArchive: () => void;
  notify: (message: string) => void;
  refresh: () => void;
}

// Mounted per asset and preference set. Switching either discards the previous confirmation.
export function RestoreOriginalBar({
  asset, isVideo, online, capture, tier, days, keys, vaultReady, openSource, openArchive, notify, refresh,
}: RestoreProps) {
  const [original, setOriginal] = useState<LibraryOriginal>();
  const [preview, setPreview] = useState<S3RestorePreviewResult | null>(capture ? {
    preview_id: "", days, tier, estimated_hours: "48h", count: 1, total_bytes: asset.size_bytes || 0,
    storage_classes: { DeepColdArchive: 1 }, library_path: examplePath,
  } : null);
  const [selected, setSelected] = useState(true);
  const [confirmCancel, setConfirmCancel] = useState(false);
  const [action, setAction] = useState<"idle" | "preview" | "apply" | "cancel">("idle");
  const [error, setError] = useState("");
  const [statusError, setStatusError] = useState("");
  const active = useRef(false);
  useEffect(() => {
    active.current = true;
    return () => { active.current = false; };
  }, []);

  const status = parseRestoreStatus(asset.restore_status);
  const choice = preview && restoreChoice(preview, status, selected);
  const warnings = restoreWarnings(preview?.warnings);
  const needsKeys = !choice?.save && !hasKeys(keys) && !vaultReady;
  const showConfig = needsKeys || /凭据|密钥|credential/i.test(preview?.library_reason || "");
  const disabled = capture || !online || !asset.id || action !== "idle";
  const pending = originalPending(original?.status);
  const saved = original?.status === "saved";
  const waiting = original?.status === "waiting";
  const mutating = action === "cancel" || action === "apply";
  const refreshRef = useRef(refresh);
  refreshRef.current = refresh;

  useEffect(() => {
    if (!online || capture || mutating || !asset.id) return;
    const controller = new AbortController();
    let timer: number | undefined;
    let wasPending = false;
    async function poll() {
      try {
        const item = await api.getLibraryOriginal(asset.id, controller.signal);
        if (controller.signal.aborted) return;
        setOriginal(item);
        setStatusError("");
        if (item.status !== "waiting") setConfirmCancel(false);
        if (wasPending && item.status === "saved") refreshRef.current();
        wasPending = originalPending(item.status);
        if (!wasPending) return;
      } catch (err) {
        if (controller.signal.aborted) return;
        // An older Core may still support plain restores without the library endpoint.
        if ((err as { status?: number }).status === 404) return;
        setStatusError(s3LifecycleErrorMessage(err));
      }
      timer = window.setTimeout(poll, wasPending ? 4000 : 15000);
    }
    void poll();
    return () => {
      controller.abort();
      window.clearTimeout(timer);
    };
  }, [asset.id, online, capture, mutating]);

  async function review() {
    if (disabled || pending || saved) return;
    setAction("preview");
    setError("");
    try {
      const result = await api.previewS3Restore({ asset_ids: [asset.id], tier, days, save_to_library: true });
      if (status !== "none" && !result.library_only) {
        setError(result.library_reason || tr("云端状态已变化，请刷新后重试。"));
        return;
      }
      setSelected(Boolean(result.library_path?.trim()));
      setPreview(result);
    } catch (err) {
      setError(s3LifecycleErrorMessage(err));
    } finally {
      setAction("idle");
    }
  }

  async function apply() {
    if (disabled || !preview || !choice?.canConfirm || needsKeys || pending || saved) return;
    setAction("apply");
    setError("");
    try {
      const res = await api.applyS3Restore({
        preview_id: preview.preview_id, confirm: true, save_to_library: choice.save,
        ...(!choice.save && hasKeys(keys) ? {
          access_key_id: keys.access_key_id.trim(), secret_access_key: keys.secret_access_key.trim(),
        } : {}),
      });
      const result = restoreResultMessage(res);
      if (res.library_queued) setOriginal({ status: "waiting", library_path: preview.library_path! });
      if (result.failed && active.current && !res.requested_count) setError(result.message);
      else notify(result.message);
      refresh();
    } catch (err) {
      const message = s3LifecycleErrorMessage(err);
      if (active.current) setError(message);
      else notify(message);
    } finally {
      setPreview(null);
      setAction("idle");
    }
  }

  async function cancel() {
    if (disabled || !waiting || !confirmCancel) return;
    setAction("cancel");
    setError("");
    try {
      setOriginal(await api.cancelLibraryOriginal({ asset_id: asset.id, confirm: true }));
    } catch (err) {
      setError(s3LifecycleErrorMessage(err));
    } finally {
      setConfirmCancel(false);
      setAction("idle");
    }
  }

  return (
    <div className="lightbox-cold-bar">
      <div className="lightbox-cold-top">
        {preview && choice && !pending && !saved ? (
          <>
            <span className="restore-summary">
              {preview.count || choice.libraryOnly ? restoreSummary(preview, asset.size_bytes, choice.save)
                : tr("当前没有需要解冻的文件。")}
            </span>
            {choice.available && !choice.libraryOnly && (
              <label className="archive-check" title={preview.library_path}>
                <input type="checkbox" checked={selected} disabled={disabled}
                  onChange={e => setSelected(e.currentTarget.checked)} />
                {tr("存到原片库")}
              </label>
            )}
            <div className="s3-align-buttons">
              {showConfig && (
                <button type="button" className="mini-btn" disabled={disabled} onClick={openSource}>{tr("配置凭据")}</button>
              )}
              <button type="button" className="mini-btn" disabled={disabled}
                onClick={() => { setPreview(null); setError(""); }}>{tr("取消")}</button>
              <button type="button" className="apple-btn primary compact-btn"
                disabled={disabled || !choice.canConfirm || needsKeys} onClick={() => void apply()}>
                {action === "apply" ? tr("正在提交…") : choice.libraryOnly ? tr("确认取回") : tr("确认解冻")}
              </button>
            </div>
          </>
        ) : (
          <>
            <span className="restore-summary" role="status" title={original?.path || original?.message}>
              {original && original.status !== "none" ? originalStatusLabel(original.status)
                : status === "restored" ? tr("原片已解冻，可临时取回。") : status === "in_progress" ? tr("解冻中…") : ""}
            </span>
            {waiting && (confirmCancel ? (
              <div className="s3-align-buttons">
                <span className="row-sub">{tr("仅取消取回，云端解冻将继续。")}</span>
                <button className="mini-btn" disabled={disabled} onClick={() => setConfirmCancel(false)}>{tr("继续等待")}</button>
                <button className="mini-btn" disabled={disabled} onClick={() => void cancel()}>{tr("确认取消取回")}</button>
              </div>
            ) : (
              <button className="mini-btn" disabled={disabled} onClick={() => setConfirmCancel(true)}>{tr("取消取回")}</button>
            ))}
            {!pending && !saved && (
              <button type="button" className="mini-btn" disabled={disabled} onClick={() => void review()}>
                {action === "preview" ? tr("正在评估…") : original?.status === "failed" ? tr("重试取回")
                  : status === "none" ? tr("解冻") : tr("存到原片库")}
              </button>
            )}
            {!isVideo && <RestoredPreview assetID={asset.id} bytes={asset.size_bytes}
              disabled={disabled} openArchive={openArchive} />}
          </>
        )}
      </div>
      {warnings.length > 0 && <div className="s3-lifecycle-note warn">{warnings.join(" ")}</div>}
      {preview && !choice?.available && (preview.library_reason || choice?.libraryOnly) && (
        <div className="archive-warning">{preview.library_reason || tr("本机原片库暂不可用。")}</div>
      )}
      {!preview && original?.status === "failed" && original.message && (
        <div className="archive-warning">{original.message}</div>
      )}
      {(error || statusError) && <div role="alert" className="archive-warning">{error || statusError}</div>}
    </div>
  );
}
