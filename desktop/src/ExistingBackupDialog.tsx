import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { api, type ArchiveCoverageSource, type ExistingBackup, type ExistingCommand, type ExistingPreview, type ExistingRecord } from "./api";
import { formatDiskBytes } from "./archive";
import { existingPreviewMatches, validExistingFile } from "./existingBackup";
import { useExistingTask } from "./useExistingTask";
import { tr } from "./i18n";

function Files({ items }: { items: (ExistingBackup | ExistingRecord)[] }) {
  const [limit, setLimit] = useState(25);
  return <div className="existing-files" tabIndex={0} role="region" aria-label={tr("来源与备份路径")}>
    {items.slice(0, limit).map((item, index) => <div key={index} data-existing-item>
      <strong>{formatDiskBytes(item.bytes)}</strong>
      {"verified_at" in item && <span> · {new Date(item.verified_at).toLocaleString()}</span>}
      <div>{tr("来源文件 · {0}", item.source_path)}</div>
      <div>{tr("备份文件 · {0}", item.backup_path)}</div>
    </div>)}
    {items.length > limit && <button type="button" className="mini-btn"
      onClick={() => setLimit(n => n + 25)}>{tr("显示更多文件")}</button>}
  </div>;
}

interface Props {
  source: ArchiveCoverageSource;
  opener: HTMLButtonElement;
  disabled: boolean;
  choose: () => Promise<string[]>;
  close: () => void;
}

export function ExistingBackupDialog({ source, opener, disabled, choose, close }: Props) {
  const dialog = useRef<HTMLDialogElement>(null);
  const field = useRef<HTMLInputElement>(null);
  const initialFocus = useRef(true);
  const reviewButton = useRef<HTMLButtonElement>(null);
  const historySummary = useRef<HTMLElement>(null);
  const scan = useRef<AbortController | null>(null);
  const submitted = useRef(false);
  const [root, setRoot] = useState("");
  const [large, setLarge] = useState(false);
  const [phase, setPhase] = useState<"idle" | "scanning" | "saving">("idle");
  const [smallPreview, setPreview] = useState<ExistingPreview | null>(null);
  const [records, setRecords] = useState<ExistingRecord[] | null>(null);
  const [historyError, setHistoryError] = useState(false);
  const [historyVersion, setHistoryVersion] = useState(0);
  const [error, setError] = useState("");
  const [result, setResult] = useState("");
  const saving = phase === "saving";
  const scanning = phase === "scanning";
  const idle = phase === "idle";
  const background = useExistingTask(source.source_id);
  const { task, pending, loading, unavailable } = background;
  const active = task?.state === "running" || task?.state === "paused";
  const locked = !idle || !!task || pending || loading;
  const path = task?.root ?? root.trim();
  const preview = task ? task.preview : smallPreview;
  const total = preview?.items.reduce((n, item) => n + item.bytes, 0) ?? 0;

  useLayoutEffect(() => {
    const node = dialog.current!;
    node.showModal();
    return () => {
      scan.current?.abort();
      node.close();
      opener.focus({ preventScroll: true });
    };
  }, [opener]);

  // Scanning replaces the preview button and registration removes the
  // confirmation button. Keep keyboard focus inside the modal in both cases.
  useLayoutEffect(() => {
    const node = dialog.current;
    if (!node?.open || pending || loading || saving) return;
    if (!initialFocus.current && node.contains(document.activeElement) && document.activeElement !== node) return;
    initialFocus.current = false;
    if (result) historySummary.current?.focus();
    else if (active || scanning) node.querySelector<HTMLButtonElement>(scanning ? "[data-existing-cancel]" : "[data-existing-pause], [data-existing-resume]")?.focus();
    else if (task) node.querySelector<HTMLElement>("[data-existing-task]")?.focus();
    else if (!path) field.current?.focus();
    else reviewButton.current?.focus();
  }, [phase, result, loading, pending, task?.state]);

  useEffect(() => {
    const controller = new AbortController();
    const signal = controller.signal;
    setHistoryError(false);
    setRecords(null);
    api.existingBackups(source.source_id, signal).then(({ items }) => {
      if (signal.aborted) return;
      if (!Array.isArray(items) || !items.every(item => validExistingFile(item) &&
          Number.isFinite(Date.parse(item.verified_at)))) throw new Error();
      setRecords(items);
    }).catch(() => { if (!signal.aborted) setHistoryError(true); });
    return () => controller.abort();
  }, [source.source_id, historyVersion]);

  function reset() {
    setPreview(null);
    setError("");
    setResult("");
  }
  function cancel() {
    scan.current?.abort();
    scan.current = null;
    setPhase("idle");
    requestAnimationFrame(() => field.current?.focus());
  }
  function dismiss() {
    if (submitted.current) return;
    scan.current?.abort();
    close();
  }

  async function control(action: ExistingCommand["action"]) {
    if (!idle || pending || loading || submitted.current) return;
    reset();
    if (task) {
      setRoot(task.root);
      setLarge(true);
    }
    try {
      if (action === "start" && !task && !disabled && path) {
        await background.control({ action, source_id: source.source_id, root: path });
      } else if (action !== "start" && task) {
        await background.control({ action, task_id: task.task_id });
      }
    } catch (err) {
      setError((err as { status?: number })?.status === 409
        ? tr("核验任务冲突，请检查其他来源是否正在核验。")
        : tr("操作未确认，请检查目录权限和最新任务状态。"));
    }
  }

  async function review() {
    if (scan.current || !path || disabled || locked || submitted.current) return;
    if (large) return control("start");
    const controller = new AbortController();
    scan.current = controller;
    reset();
    setPhase("scanning");
    try {
      const data = await api.previewExisting(source.source_id, path, controller.signal);
      if (controller.signal.aborted) return;
      if (!existingPreviewMatches(data, source.source_id, path)) throw new Error();
      setPreview(data);
    } catch {
      if (!controller.signal.aborted) setError(tr("核验失败。请检查目录权限，确保备份目录与来源互不包含，再重试。"));
    } finally {
      if (scan.current === controller) {
        scan.current = null;
        setPhase("idle");
      }
    }
  }

  async function apply() {
    if (!preview?.items.length || !idle || pending || loading || submitted.current || disabled ||
        !existingPreviewMatches(preview, source.source_id, path)) return;
    submitted.current = true;
    setPhase("saving");
    try {
      const { registered, bytes } = await api.registerExisting(preview.preview_id);
      if (!Number.isSafeInteger(registered) || registered < 0 || registered > preview.items.length ||
          !Number.isSafeInteger(bytes) || bytes < 0 || bytes > total) throw new Error();
      setResult(registered ? tr("新登记 {0} 份 · {1}", registered, formatDiskBytes(bytes)) : tr("没有新增登记。请查看历史记录。"));
    } catch (err) {
      setError((err as { status?: number })?.status === 409
        ? tr("预览已失效或文件有变化，请重新核验。")
        : tr("无法确认登记结果。请先查看历史记录，再重新核验。"));
    } finally {
      setPreview(null);
      if (task) {
        setRoot(task.root);
        setLarge(true);
        background.reload();
      }
      setHistoryVersion(n => n + 1);
      setPhase("idle");
      submitted.current = false;
    }
  }

  return <dialog className="trace-dialog existing-backup" ref={dialog} aria-labelledby="existing-title"
    onCancel={event => { event.preventDefault(); dismiss(); }}
    onKeyDown={event => {
      if (!event.nativeEvent.isComposing && (event.metaKey || event.ctrlKey) && event.key.toLowerCase() === "w") {
        event.preventDefault();
        dismiss();
      }
    }}>
    <div className="apple-sheet">
      <div className="sheet-head">
        <h2 id="existing-title">{tr("识别已有备份")}</h2>
        <button type="button" data-existing-close disabled={saving} className="mini-btn" onClick={dismiss}>{tr("关闭")}</button>
      </div>
      <div>
        <strong>{source.name}</strong>
        <div className="archive-count">{tr("核对无归档记录和仅云端的文件。只有两份文件完整的 SHA-256 一致才会列出。")}</div>
      </div>
      <div className="existing-path">
        <input ref={field} className="apple-input" data-existing-root value={task?.root ?? root} disabled={locked} title={path}
          aria-label={tr("已有备份目录")} placeholder={tr("输入已有备份目录的绝对路径")}
          onChange={event => { reset(); setRoot(event.target.value); }} />
        <button className="mini-btn" type="button" disabled={locked} onClick={async () => {
          const [folder] = await choose();
          if (folder && dialog.current?.open && !scan.current && !submitted.current) { reset(); setRoot(folder); }
        }}>{tr("选择目录…")}</button>
      </div>
      <label><input type="checkbox" data-existing-large checked={!!task || large} disabled={locked}
        onChange={event => { reset(); setLarge(event.target.checked); }} /> {tr("仅核验超过 50 MB 的文件（后台运行）")}</label>
      <div className="archive-count">{tr("登记只保存核验记录，不移动文件，不用于释放空间，也不会跳过自动归档。")}</div>
      {error && <div role="alert" className="archive-warning">{error}</div>}
      {result && <strong role="status" data-existing-result>{result}</strong>}
      {unavailable && <div role="alert">{tr("暂时无法读取后台任务，正在重试…")}</div>}
      {loading && !unavailable && <div role="status">{tr("正在读取后台任务…")}</div>}
      {task && <div data-existing-task={task.state} tabIndex={-1}>
        <strong role="status">{task.state === "paused" ? tr("核验已暂停，可稍后继续。") :
          task.state === "running" ? tr("正在核验，关闭此窗口后仍会继续。") :
          task.state === "completed" ? tr("大文件核验完成") :
          tr("核验失败。请检查目录权限，确保备份目录与来源互不包含，再重试。")}</strong>
        {task.restored ? <div className="archive-count">{tr("上次匹配 {0} 份，共 {1} 份候选。继续时会重新检查文件是否有变化。", task.matched, task.total)}</div> :
        active && <div className="archive-count">{tr("候选 {0} 份 · 匹配 {1} 份 · 复用 {2} 份 · 本次读取 {3}",
          task.total, task.matched, task.reused, formatDiskBytes(task.read_bytes))}</div>}
      </div>}
      {scanning && <div role="status">{tr("正在读取文件并核对完整内容…")}</div>}
      {preview && <>
        <div role="status">
          <strong>{tr("匹配 {0} 份 · {1}", preview.items.length, formatDiskBytes(total))}</strong>
          <div className="archive-count">{tr(task ? "已核验 {0} · 未匹配 {1} · 暂缓小文件 {2} · 跳过 {3}" : "已核验 {0} · 未匹配 {1} · 暂缓大文件 {2} · 跳过 {3}",
            preview.checked, preview.unmatched, preview.deferred, preview.skipped)}</div>
        </div>
        {preview.items.length > 0 && <Files items={preview.items} />}
      </>}
      <div className="existing-actions">
        {task ? <>
          <button type="button" data-existing-cancel className="apple-btn" disabled={pending || saving}
            onClick={() => void control("cancel")}>{active ? tr("取消核验") : tr("清除任务")}</button>
          {task.state === "running" && <button type="button" data-existing-pause className="apple-btn"
            disabled={pending} onClick={() => void control("pause")}>{tr("暂停核验")}</button>}
          {(task.state === "paused" || task.state === "failed") && <button type="button" data-existing-resume className="apple-btn primary"
            disabled={pending || disabled} onClick={() => void control("resume")}>{tr("继续核验")}</button>}
        </> : scanning ? <button type="button" data-existing-cancel className="apple-btn" onClick={cancel}>{tr("取消核验")}</button>
          : <button type="button" ref={reviewButton} data-existing-preview className={preview?.items.length ? "apple-btn" : "apple-btn primary"}
            disabled={!path || disabled || locked} onClick={() => void review()}>{preview || error ? tr("重新核验") : tr("核验备份")}</button>}
        {!!preview?.items.length && <button type="button" className="apple-btn primary" data-existing-apply
          disabled={disabled || saving || pending || loading} onClick={() => void apply()}>
          {saving ? tr("正在复核并登记…") : tr("确认登记 {0} 份", preview.items.length)}
        </button>}
      </div>
      <details data-existing-history>
        <summary ref={historySummary}>{tr("历史登记")} {records && "(" + records.length + ")"}</summary>
        {historyError ? <button type="button" className="mini-btn" onClick={() => setHistoryVersion(n => n + 1)}>
          {tr("无法读取历史，点按重试")}</button> : !records ? tr("读取中…") :
          records.length ? <Files items={records} /> : tr("此来源还没有登记记录。")}
      </details>
    </div>
  </dialog>;
}
