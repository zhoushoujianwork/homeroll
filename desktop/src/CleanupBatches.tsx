import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { api, type BatchResult, type BatchReview, type CleanupBatch, type CleanupLog } from "./api";
import { getAppearance } from "./appearance";
import { formatBytes } from "./archive";
import { matchesBatchResult, reviewBatch } from "./duplicateReview";
import { tr } from "./i18n";
import { blockedMessage } from "./RestoreDialog";

function dateOf(batch: CleanupBatch) {
  return new Date(batch.created_at).toLocaleString(getAppearance().locale);
}

type Selection = { batch: CleanupBatch; opener: HTMLButtonElement };
type Props = { logs: CleanupLog[]; disabled: boolean; online: boolean; onRestore: (ids: string[]) => void };

export function CleanupBatches({ logs, disabled, online, onRestore }: Props) {
  const [batches, setBatches] = useState<CleanupBatch[]>([]);
  const [loaded, setLoaded] = useState(false);
  const [failed, setFailed] = useState(false);
  const [more, setMore] = useState(false);
  const [revision, setRevision] = useState(0);
  const [selection, setSelection] = useState<Selection | null>(null);
  const heading = useRef<HTMLDivElement>(null);
  const recent = logs.map(log => log.id + ":" + log.status).join(",");
  useEffect(() => {
    if (!online) return;
    const controller = new AbortController();
    const { signal } = controller;
    api.cleanupBatches(signal).then(({ batches: rows }) => {
      if (signal.aborted) return;
      if (!Array.isArray(rows) || rows.some(row => !row?.batch_id || !Number.isSafeInteger(row.count) ||
        row.count < 1 || !Number.isSafeInteger(row.bytes) || row.bytes < 0 || !Number.isFinite(Date.parse(row.created_at)))) {
        throw new Error();
      }
      setBatches(rows);
      setLoaded(true);
      setFailed(false);
    }).catch(() => { if (!signal.aborted) setFailed(true); });
    return () => controller.abort();
  }, [recent, online, revision, disabled]);

  function refresh() { setRevision(n => n + 1); }
  function close() {
    const opener = selection?.opener;
    setSelection(null);
    requestAnimationFrame(() => {
      const target = opener?.isConnected && !opener.disabled ? opener : heading.current;
      target?.focus({ preventScroll: true });
    });
  }
  const outdated = selection && !batches.some(b => b.batch_id === selection.batch.batch_id &&
    b.count === selection.batch.count && b.bytes === selection.batch.bytes);
  return <div className="dd-batches">
    <div className="dd-batch-heading" ref={heading} tabIndex={-1}>
      <strong>{tr("按清理任务放回")}</strong>
      <button className="mini-btn" type="button" disabled={!online} onClick={refresh}>{tr("刷新")}</button>
    </div>
    {!online || failed || !batches.length ?
      <div className="dd-batch-note" role="status">{!online ? tr("等待连接") : failed ?
        tr("无法读取任务，请刷新或使用单项记录。") : !loaded ? tr("正在读取清理任务…") : tr("暂无可放回的任务。早期记录可按单项放回。")}</div> :
      <>
        {batches.slice(0, more ? batches.length : 3).map(batch =>
          <div className="dd-batch" key={batch.batch_id}>
            <div><strong>{dateOf(batch)}</strong>
              <div className="row-sub">{tr("待放回 {0} 份 · {1}", batch.count, formatBytes(batch.bytes))}</div>
            </div>
            <button className="mini-btn" type="button" disabled={disabled} data-batch-preview={batch.batch_id}
              aria-label={tr("预览放回 · {0} · {1} 份", dateOf(batch), batch.count)}
              onClick={event => setSelection({ batch, opener: event.currentTarget })}>{tr("预览放回")}</button>
          </div>)}
        {batches.length > 3 && <button type="button" className="mini-btn" aria-expanded={more}
          onClick={() => setMore(!more)}>{more ? tr("收起") : tr("显示全部任务（{0}）", batches.length)}</button>}
      </>}
    {selection && <BatchDialog batch={selection.batch} close={close}
      disabled={disabled || !online || failed || !!outdated}
      onRestore={ids => { refresh(); onRestore(ids); }} />}
  </div>;
}

function BatchDialog({ batch, disabled, close, onRestore }: {
  batch: CleanupBatch; disabled: boolean; close: () => void; onRestore: Props["onRestore"];
}) {
  const modal = useRef<HTMLDialogElement>(null);
  const cancel = useRef<HTMLButtonElement>(null);
  const submitted = useRef(false);
  const [attempt, setAttempt] = useState(0);
  const [preview, setPreview] = useState<BatchReview | null>(null);
  const [result, setResult] = useState<BatchResult | null>(null);
  const [error, setError] = useState("");
  const [saving, setSaving] = useState(false);
  const [limit, setLimit] = useState(30);
  const [onlyBlocked, setOnlyBlocked] = useState(false);
  const review = preview && reviewBatch(batch, preview);

  useLayoutEffect(() => {
    const node = modal.current!;
    node.showModal();
    cancel.current?.focus();
    return () => node.close();
  }, []);
  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    const timer = window.setTimeout(async () => {
      try {
        const data = await api.previewBatch(batch.batch_id, signal);
        if (signal.aborted) return;
        if (!reviewBatch(batch, data)) setError(tr("任务内容已变化，请关闭并刷新任务。"));
        else setPreview(data);
      } catch {
        if (!signal.aborted) setError(tr("无法核验任务，请重新核验。"));
      }
    }, 0);
    return () => { window.clearTimeout(timer); controller.abort(); };
  }, [batch, attempt]);

  useEffect(() => {
    if (!preview?.preview_id || result || saving) return;
    const timer = window.setTimeout(() => {
      setPreview(null);
      setError(tr("核验已过期，请重新核验。"));
      cancel.current?.focus();
    }, 5 * 60 * 1000);
    return () => window.clearTimeout(timer);
  }, [preview, result, saving]);

  async function confirm() {
    if (!preview || !review?.body || submitted.current || disabled || result) return;
    submitted.current = true;
    setSaving(true);
    try {
      const outcome = await api.restoreBatch(review.body);
      if (!matchesBatchResult(preview, outcome)) throw new Error();
      setResult(outcome);
      setOnlyBlocked(!!outcome.skipped.length);
      setLimit(30);
      onRestore(outcome.restored_ids);
    } catch {
      setPreview(null);
      setError(tr("未能确认放回结果，请刷新任务后重新核验。"));
      submitted.current = false;
      onRestore([]);
    } finally {
      setSaving(false);
      requestAnimationFrame(() => cancel.current?.focus());
    }
  }

  const skipped = new Map(result?.skipped.map(item => [item.log_id, item.blocked]));
  const rows = preview?.items.map(({ log, blocked }) => ({
    log, blocked: result ? skipped.get(log.id) ?? "" : blocked,
  })) ?? [];
  const blockedCount = rows.filter(item => item.blocked).length;
  const visible = onlyBlocked ? rows.filter(item => item.blocked) : rows;
  const restored = result && !blockedCount;
  const warning = error || (disabled && !result && !saving ? tr("请关闭并检查连接和任务状态。") : "");
  return <dialog className="trace-dialog cleanup-restore batch-restore" ref={modal} aria-labelledby="batch-title"
    onCancel={event => { event.preventDefault(); if (!saving) close(); }}
    onKeyDown={event => {
      if (!event.nativeEvent.isComposing && (event.metaKey || event.ctrlKey) && event.key.toLowerCase() === "w") {
        event.preventDefault();
        if (!saving) close();
      }
    }}>
    <div className="apple-sheet">
      <div className="sheet-head"><h2 id="batch-title">{restored ? tr("已放回原处") : result ? tr("放回结果") : tr("按清理任务放回")}</h2></div>
      {!restored && <div className="row-sub">{dateOf(batch)} · {tr("共 {0} 份", batch.count)} · {formatBytes(batch.bytes)}</div>}
      <div role={warning ? "alert" : "status"} data-batch-result={result?.restored_ids.length}>
        {warning || (restored ? tr("共 {0} 份", result.restored_ids.length) + " · " + formatBytes(batch.bytes) : result ? tr("已放回 {0} 份，跳过 {1} 份", result.restored_ids.length, blockedCount) :
          saving ? tr("正在逐一核验并放回文件…") :
          review ? tr("可放回 {0} 份，跳过 {1} 份。不会覆盖已有文件。", review.count, blockedCount) :
            tr("正在核验文件和原位置，尚未移动文件…"))}
      </div>
      {!!blockedCount && <label className="dd-batch-filter">
        <input type="checkbox" checked={onlyBlocked} onChange={e => { setOnlyBlocked(e.target.checked); setLimit(30); }} />
        {tr("只看跳过的文件")}
      </label>}
      {!!visible.length && <div className="dd-batch-files" tabIndex={0} key={String(onlyBlocked) + String(!!result)}
        role="region" aria-label={tr("文件和原位置")}>
        {visible.slice(0, limit).map(({ log, blocked }) =>
          <div className="dd-batch-file" key={log.id} data-batch-item={log.id} data-batch-blocked={blocked || undefined}>
            <details>
              <summary>
                <strong>{log.original_name}</strong>
                <span>{formatBytes(log.size_bytes)}</span>
              </summary>
              <div className="mono">{log.original_uri}</div>
            </details>
            {blocked ? <div>{tr("跳过 · {0}", blockedMessage(blocked))}</div>
              : !restored && result ? <div>{tr("已放回原处")}</div> : null}
          </div>)}
        {visible.length > limit && <button className="mini-btn" type="button"
          onClick={() => setLimit(n => n + 30)}>{tr("显示更多文件")}</button>}
      </div>}
      <div className="dd-mark-buttons">
        <button ref={cancel} type="button" className={restored ? "apple-btn primary" : "apple-btn"} disabled={saving}
          data-batch-cancel={result ? undefined : true} data-batch-done={result ? true : undefined}
          onClick={close}>{result ? tr("完成") : tr("取消")}</button>
        {!result && !saving && !disabled && (error || !!blockedCount) &&
          <button type="button" className="apple-btn" data-batch-retry onClick={() => {
            setPreview(null); setError(""); setLimit(30); setOnlyBlocked(false);
            setAttempt(n => n + 1); cancel.current?.focus();
          }}>{tr("重新核验")}</button>}
        {!result && review?.body && <button type="button" className="apple-btn primary" data-batch-confirm
          disabled={disabled || saving} onClick={() => void confirm()}>{tr("确认放回 {0} 份", review.count)}</button>}
      </div>
    </div>
  </dialog>;
}
