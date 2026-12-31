import { useState } from "react";
import { api, type ArchiveDeletionState, type CleanupLog, type CleanupMarkPreview, type DeletionScope } from "./api";
import { formatBytes } from "./archive";
import { RestoreDialog } from "./RestoreDialog";
import { tr } from "./i18n";

const scopes: DeletionScope[] = ["replica", "local_archive", "cloud_archive", "all_archives"];

function scopeLabel(scope: DeletionScope) {
  switch (scope) {
    case "replica": return tr("仅此副本");
    case "local_archive": return tr("本地归档");
    case "cloud_archive": return tr("云端归档");
    case "all_archives": return tr("本地和云端归档");
  }
}

function archiveState(state?: ArchiveDeletionState) {
  switch (state) {
    case "pending": return tr("待处理");
    case "absent": return tr("已核对缺失");
    case "not_selected": return tr("未选中");
    default: return tr("未知");
  }
}

interface Props {
  log: CleanupLog;
  size: string;
  disabled: boolean;
  onRestore: (log: CleanupLog) => void;
  onMarked: (log: CleanupLog) => void;
}

export function CleanupHistoryRow({ log, size, disabled, onRestore, onMarked }: Props) {
  const [opener, setOpener] = useState<HTMLButtonElement | null>(null);
  const [open, setOpen] = useState(false);
  const [review, setReview] = useState(false);
  const scope = log.deletion_scope ?? "replica";
  const trashed = log.status === "trashed";
  return (
    <div className="dd-history-row" tabIndex={-1}>
      <div className="dd-history-info">
        <div className="dd-history-main">
          <div className="dd-history-title-row">
            <span className="dd-history-name" title={log.original_name}>{log.original_name}</span>
            <span className="dd-history-size mono">{size}</span>
          </div>
          <div className="dd-history-path mono" title={log.original_uri}>{log.original_uri}</div>
          <div className="dd-history-status">
            {trashed ? tr("已移入废纸篓") : log.status === "restored" ? tr("已放回原处") : tr("未知")}
            {" · "}{scopeLabel(scope)}
            {scope !== "replica" && trashed && <> · {tr("本地 {0} · 云端 {1}", archiveState(log.local_state), archiveState(log.cloud_state))}</>}
          </div>
        </div>
        {!review && !open && (log.archive_trashed || (trashed && (scope === "all_archives" || scope === "local_archive") && log.local_state === "pending")) &&
          <button className="mini-btn" type="button" disabled={disabled} onClick={() => setReview(true)}>
            {log.archive_trashed ? tr("恢复本地归档") : tr("预览回收归档")}
          </button>}
        {trashed && !log.archive_trashed && !open && !review && <>
          <button className="mini-btn" type="button" disabled={disabled} onClick={() => setOpen(true)}>
            {tr("管理删除标记")}
          </button>
          <button className="mini-btn" type="button" disabled={disabled} data-restore-preview={log.id}
            onClick={event => setOpener(event.currentTarget)}>
            {tr("放回原处")}
          </button>
        </>}
      </div>
      {opener && <RestoreDialog log={log} opener={opener} disabled={disabled}
        close={() => setOpener(null)} onRestore={onRestore} />}
      {review && <ArchiveTrashReview key={String(log.archive_trashed)} log={log} disabled={disabled} onMarked={onMarked} close={() => setReview(false)} />}
      {trashed && !log.archive_trashed && open && <MarkEditor key={scope} logId={log.id} initial={scope} disabled={disabled}
        close={() => setOpen(false)} onMarked={onMarked} />}
    </div>
  );
}

function MarkEditor({ logId, initial, disabled, close, onMarked }: {
  logId: string; initial: DeletionScope; disabled: boolean; close: () => void; onMarked: Props["onMarked"];
}) {
  const [scope, setScope] = useState(initial);
  const [preview, setPreview] = useState<CleanupMarkPreview | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const blocked = disabled || busy || scope === initial;

  async function submit() {
    if (blocked) return;
    setError("");
    setBusy(true);
    try {
      if (!preview) {
        const next = await api.previewCleanupMark(logId, scope);
        if (!next.preview_id) throw new Error(tr("请重新预览删除标记。"));
        setPreview(next);
      } else {
        const updated = await api.applyCleanupMark(preview.preview_id);
        onMarked(updated);
        close();
      }
    } catch (err) {
      setPreview(null);
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="dd-mark-editor">
      <label>{tr("标记范围")}
        <select className="apple-input" value={scope} disabled={busy || disabled} onChange={event => {
          setScope(event.currentTarget.value as DeletionScope);
          setPreview(null);
          setError("");
        }}>
          {scopes.map(option => <option key={option} value={option}>{scopeLabel(option)}</option>)}
        </select>
      </label>
      <div>{scope === "replica" ? tr("只保留副本删除记录，取消归档标记，允许后续同步补回。")
        : tr("阻止选中归档补回，未删除归档文件。云端删除需单独授权。")}</div>
      {preview && <strong role="status">{tr("涉及归档路径：本地 {0} 条 · 云端 {1} 条", preview.local_count, preview.cloud_count)}</strong>}
      {error && <div role="alert" className="archive-warning">{error}</div>}
      <div className="dd-mark-buttons">
        <button className="mini-btn" type="button" disabled={busy} onClick={close}>{tr("取消")}</button>
        <button className="mini-btn primary-lite" type="button" disabled={blocked} onClick={() => void submit()}>
          {preview ? tr("确认更新标记") : tr("预览影响")}
        </button>
      </div>
    </div>
  );
}

function ArchiveTrashReview({ log, disabled, onMarked, close }: Pick<Props, "log" | "disabled" | "onMarked"> & { close: () => void }) {
  const restore = !!log.archive_trashed;
  const [plan, setPlan] = useState<Awaited<ReturnType<typeof api.previewMarkedTrash>> | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  async function submit() {
    if (busy || disabled) return;
    setBusy(true);
    setError("");
    try {
      if (!plan) {
        setPlan(await api.previewMarkedTrash(log.id, restore));
      } else {
        onMarked(await api.applyMarkedTrash(plan.preview_id));
        close();
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
      setPlan(null);
    } finally {
      setBusy(false);
    }
  }
  return <div className="dd-mark-editor">
    <strong>{restore ? tr("恢复本地归档") : tr("本地归档移入废纸篓")}</strong>
    <div>{restore ? tr("恢复归档文件后，可调整删除标记。") : tr("仅在另一份完整原件通过校验后允许回收。云端对象保持不变。")}</div>
    {plan && <div className="mono" style={{overflowWrap:"anywhere"}}>{plan.path} · {formatBytes(plan.bytes)}</div>}
    {error && <div role="alert" className="archive-warning">{error}</div>}
    <div className="dd-mark-buttons">
      <button type="button" className="mini-btn" disabled={busy} onClick={close}>{tr("取消")}</button>
      <button type="button" className="mini-btn primary-lite" disabled={disabled || busy} onClick={() => void submit()}>
        {!plan ? tr("校验并预览") : restore ? tr("确认恢复归档") : tr("确认移入废纸篓")}
      </button>
    </div>
  </div>;
}
