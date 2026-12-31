import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { api, type CleanupLog, type RestorePreview } from "./api";
import { formatBytes } from "./archive";
import { restoreRequest } from "./duplicateReview";
import { tr } from "./i18n";

export function blockedMessage(reason: RestorePreview["blocked"]) {
  switch (reason) {
    case "occupied": return tr("原位置已有同名文件。请先移开该文件，再重新核验。");
    case "missing": return tr("找不到回收的文件。请检查原磁盘是否已连接，以及废纸篓是否已清空。");
    case "changed": return tr("回收的文件与清理记录不一致，无法放回。");
    case "unsafe": return tr("无法安全访问文件或原位置。请检查目录和权限。");
    case "archive_trashed": return tr("请先在清理历史中恢复本地归档。");
    case "restored": return tr("文件已放回原处，请刷新清理历史。");
    default: return tr("预览内容已变化，请刷新后重试。");
  }
}

type Props = {
  log: CleanupLog;
  opener: HTMLButtonElement;
  disabled: boolean;
  close: () => void;
  onRestore: (updated: CleanupLog) => void;
};

export function RestoreDialog({ log, opener, disabled, close, onRestore }: Props) {
  const dialog = useRef<HTMLDialogElement>(null);
  const submitted = useRef(false);
  const [attempt, setAttempt] = useState(0);
  const [preview, setPreview] = useState<RestorePreview | null>(null);
  const [error, setError] = useState("");
  const [saving, setSaving] = useState(false);
  const request = restoreRequest(log, preview);

  useLayoutEffect(() => {
    const node = dialog.current!;
    const row = opener.closest<HTMLElement>(".dd-history-row");
    node.showModal();
    return () => {
      node.close();
      const focus = opener.isConnected && !opener.disabled ? opener : row;
      focus?.focus({ preventScroll: true });
    };
  }, [opener]);

  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    // React development mode replays effects. Only issue the live request.
    const timer = window.setTimeout(async () => {
      try {
        const result = await api.previewRestore(log.id, signal);
        if (signal.aborted) return;
        if (!result?.log || result.log.id !== log.id) {
          setError(tr("预览内容已变化，请刷新后重试。"));
        } else {
          setPreview(result);
        }
      } catch {
        if (!signal.aborted) setError(tr("无法核验文件。请确认核心服务已连接并支持恢复预览。"));
      }
    }, 0);
    return () => { window.clearTimeout(timer); controller.abort(); };
  }, [log.id, attempt]);

  function retry() {
    setError("");
    setPreview(null);
    setAttempt(n => n + 1);
  }

  async function confirm() {
    if (submitted.current || disabled || !request) return;
    submitted.current = true;
    setSaving(true);
    try {
      const updated = await api.restoreCleanupLog(request);
      if (updated?.id !== log.id || updated.status !== "restored") throw new Error();
      close();
      onRestore(updated);
    } catch {
      setError(tr("未能确认放回结果。请重新核验文件和原位置。"));
      setPreview(null);
      submitted.current = false;
      setSaving(false);
    }
  }

  const warning = error || (preview && !request ? blockedMessage(preview.blocked) : "");
  return <dialog ref={dialog} className="trace-dialog cleanup-restore" aria-labelledby="restore-title"
    aria-describedby="restore-location restore-state"
    onCancel={event => { event.preventDefault(); if (!saving) close(); }}
    onKeyDown={event => {
      if (!event.nativeEvent.isComposing && (event.metaKey || event.ctrlKey) && event.key.toLowerCase() === "w") {
        event.preventDefault();
        if (!saving) close();
      }
    }}>
    <div className="apple-sheet">
      <div className="sheet-head"><h2 id="restore-title">{tr("放回原处")}</h2></div>
      <div className="cleanup-restore-file">
        <strong>{log.original_name}</strong>
        <span>{formatBytes(log.size_bytes)}</span>
      </div>
      <div id="restore-location">
        <div className="row-sub">{tr("原位置")}</div>
        <div className="mono">{log.original_uri}</div>
      </div>
      <div id="restore-state" role={warning ? "alert" : "status"}
        data-restore-blocked={warning ? preview?.blocked || "error" : undefined}>
        {warning || (saving ? tr("正在放回文件…") : request
          ? tr("文件核验通过。确认后将放回原位置，不会覆盖已有文件。")
          : tr("正在核验回收的文件和原位置…"))}
      </div>
      <div className="dd-mark-buttons">
        <button type="button" data-restore-cancel className="apple-btn" disabled={saving} onClick={close}>
          {tr("取消")}
        </button>
        {warning && <button type="button" data-restore-retry className="apple-btn" disabled={disabled} onClick={retry}>
          {tr("重新核验")}
        </button>}
        {request && <button type="button" data-restore-confirm className="apple-btn primary"
          disabled={disabled || saving} onClick={() => void confirm()}>{tr("确认放回")}</button>}
      </div>
    </div>
  </dialog>;
}
