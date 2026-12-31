import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { api, type ArchiveCoverageSource, type ExistingBackup, type ExistingCommand, type ExistingPreview, type ExistingRecord } from "./api";
import { formatDiskBytes } from "./archive";
import { existingPreviewMatches, validExistingFile } from "./existingBackup";
import { useExistingTask } from "./useExistingTask";
import { tr } from "./i18n";
import { IconFolder, IconArchiveCheck, IconRefresh } from "./icons";
import "./existingReview.css";

function fileName(path: string) {
  return path.split(/[\\/]/).filter(Boolean).pop() ?? path;
}

function Files({ items }: { items: (ExistingBackup | ExistingRecord)[] }) {
  const [limit, setLimit] = useState(25);
  return <div className="existing-files" tabIndex={0} role="region" aria-label={tr("来源与备份路径")}>
    {items.slice(0, limit).map((item, index) => <div key={index} data-existing-item>
      <details>
        <summary>
          <strong>{fileName(item.source_path)}</strong>
          {fileName(item.source_path) !== fileName(item.backup_path) && <> → {fileName(item.backup_path)}</>}
          <span> · {formatDiskBytes(item.bytes)}</span>
        </summary>
        <div>{tr("来源文件 · {0}", item.source_path)}</div>
        <div>{tr("备份文件 · {0}", item.backup_path)}</div>
        {"verified_at" in item && <div>{new Date(item.verified_at).toLocaleString()}</div>}
      </details>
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
  onRepair?: () => void;
}

export function ExistingBackupDialog({ source, opener, disabled, choose, close, onRepair }: Props) {
  const dialog = useRef<HTMLDialogElement>(null);
  const field = useRef<HTMLInputElement>(null);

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
  const [remaining, setRemaining] = useState(0);
  const [result, setResult] = useState("");
  const saving = phase === "saving";
  const scanning = phase === "scanning";
  const idle = phase === "idle";
  const background = useExistingTask(source.source_id);
  const { task, pending, loading, unavailable } = background;

  const locked = !idle || !!task || pending || loading;
  const path = task?.root ?? root.trim();
  const preview = task ? task.preview : smallPreview;
  const total = preview?.items.reduce((n, item) => n + item.bytes, 0) ?? 0;

  const stage = saving ? "saving" : result ? "success" : preview ? "preview"
    : scanning || task?.state === "running" ? "running" : task?.state === "paused" ? "paused"
    : task?.state === "failed" ? "failed" : "setup";
  const hasMatches = !!preview?.items.length;
  const title = stage === "success" ? tr("登记完成") : stage === "saving" ? tr("正在复核并登记…")
    : stage === "running" ? tr("正在核验备份") : stage === "paused" ? tr("核验已暂停")
    : stage === "failed" ? tr("核验未完成") : stage === "preview"
      ? hasMatches ? tr("找到 {0} 份匹配的备份", preview!.items.length) : tr("未找到匹配的备份")
      : tr("识别已有备份");

  useLayoutEffect(() => {
    const node = dialog.current!;
    node.showModal();
    return () => {
      scan.current?.abort();
      node.close();
      opener.focus({ preventScroll: true });
    };
  }, [opener]);

  // Never focus the confirmation button automatically. A held Return key
  // must not register anything when the preview replaces the progress view.
  useLayoutEffect(() => {
    const node = dialog.current;
    if (!node?.open || pending || (loading && stage !== "success")) return;
    const target = stage === "setup" ? "[data-existing-root]" : stage === "paused" || stage === "failed"
      ? "[data-existing-resume]" : stage === "running" ? "[data-existing-pause], [data-existing-cancel]"
      : stage === "preview" ? "[data-existing-details] > summary" : "[data-existing-close]";
    const preferred = node.querySelector<HTMLElement>(target);
    if (preferred && !preferred.matches(":disabled")) preferred.focus({ preventScroll: true });
    else node.querySelector<HTMLElement>("#existing-title")?.focus({ preventScroll: true });
  }, [stage, loading, pending]);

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
    setRemaining(0);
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
    if (action === "start") setLarge(true);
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
      if (!task) setRemaining(preview.deferred);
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

  const deferred = !task && !hasMatches ? preview?.deferred ?? remaining : 0;
  const repair = !deferred && onRepair;
  const checkLarge = deferred > 0 && <button type="button" data-existing-next className="apple-btn primary"
    disabled={disabled || pending || loading} onClick={() => void control("start")}>
    {tr("核验大文件（{0}）", deferred)}
  </button>;

  return <dialog className="trace-dialog existing-backup" ref={dialog} aria-labelledby="existing-title"
    onCancel={event => { event.preventDefault(); dismiss(); }}
    onKeyDown={event => {
      if (!event.nativeEvent.isComposing && (event.metaKey || event.ctrlKey) && event.key.toLowerCase() === "w") {
        event.preventDefault();
        dismiss();
      }
    }}>
    <div className="apple-sheet review-sheet" data-existing-stage={stage} data-existing-task={task?.state}>
      <div className="review-head">
        <span className="review-symbol" aria-hidden="true">
          {stage === "success" ? <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round"><path d="M5 12l5 5 9-10"/></svg>
            : stage === "paused" ? <svg viewBox="0 0 24 24" fill="currentColor"><rect x="5" y="4" width="5" height="16" rx="1.5"/><rect x="14" y="4" width="5" height="16" rx="1.5"/></svg>
            : stage === "running" || stage === "saving" ? <IconRefresh />
            : stage === "preview" && hasMatches ? <IconArchiveCheck /> : <IconFolder />}
        </span>
        <div className="review-title">
          <h2 id="existing-title" tabIndex={-1} aria-live="polite">{title}</h2>
          <div className="review-source" title={stage === "setup" ? source.name : source.name + " · " + path}>
            <span>{source.name}</span>
            {stage !== "setup" && path && <><span aria-hidden="true">→</span><span data-existing-folder title={path}>{fileName(path)}</span></>}
          </div>
        </div>
        {stage !== "success" && stage !== "saving" && <button type="button" data-existing-close className="sheet-close"
          aria-label={tr("关闭")} title={tr("关闭")} onClick={dismiss}>
          <svg viewBox="0 0 16 16" width="14" height="14" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" aria-hidden="true"><path d="M4 4l8 8m0-8-8 8"/></svg>
        </button>}
      </div>

      {stage === "setup" ? <div className="review-setup">
        <label htmlFor="review-path">{tr("已有备份目录")}</label>
        <div className="existing-path">
          <input id="review-path" ref={field} className="apple-input" data-existing-root value={root} disabled={locked} title={path}
            placeholder={tr("选择文件夹或粘贴路径")} onChange={event => { reset(); setRoot(event.target.value); }}
            onKeyDown={event => {
              if (event.key === "Enter" && !event.nativeEvent.isComposing && !event.metaKey && !event.ctrlKey && !event.altKey && !event.shiftKey) {
                event.preventDefault();
                if (!event.repeat) void review();
              }
            }} />
          <button className="apple-btn secondary" data-existing-choose type="button" disabled={locked} onClick={async () => {
            try {
              const [folder] = await choose();
              if (folder && field.current && !scan.current && !submitted.current) { reset(); setRoot(folder); }
            } catch { setError(tr("无法打开文件夹，请粘贴路径。")); }
          }}>{tr("选择目录…")}</button>
        </div>
        <label className="review-range">
          <input type="checkbox" data-existing-large checked={large} disabled={locked} onChange={event => { reset(); setLarge(event.target.checked); }} />
          {tr("仅核验大文件")}
          <span>{large ? tr("超过 50 MB · 后台运行") : tr("当前范围 ≤ 50 MB")}</span>
        </label>
      </div> : null}

      {stage === "running" && <div className="review-progress" role="progressbar" aria-label={title} />}
      {(stage === "running" || stage === "paused") && <div className="review-note">
        {task ? <>
          {task.restored ? tr("上次匹配 {0} 份，共 {1} 份候选。继续时会重新检查文件是否有变化。", task.matched, task.total) :
          <div className="review-metrics">{tr("共 {0} 份 · 已匹配 {1} 份 · 已读取 {2}", task.total, task.matched, formatDiskBytes(task.read_bytes))}</div>}
          {stage === "running" && <div>{tr("关闭窗口后仍会继续核验。")}</div>}
        </> : tr("正在读取文件并核对完整内容…")}
      </div>}
      {stage === "failed" && <div role="alert" className="review-note">{tr("核验失败。请检查目录权限，确保备份目录与来源互不包含，再重试。")}</div>}
      {stage === "saving" && <div className="review-progress" role="progressbar" aria-label={title} />}
      {stage === "preview" && preview && <>
        <div className="review-note">
          {hasMatches && <strong>{formatDiskBytes(total)} · </strong>}
          {hasMatches ? tr("仅登记核验结果，不移动或删除文件。") : tr("请检查文件夹和核验范围。")}
          {!!(preview.unmatched || preview.skipped) && <div>{tr("未匹配 {0} 份，跳过 {1} 份", preview.unmatched, preview.skipped)}</div>}
        </div>
        <details data-existing-details className="review-disclosure">
          <summary>{tr("核验明细")}</summary>
          <div className="review-note review-totals">{tr(task ? "已核验 {0} · 未匹配 {1} · 暂缓小文件 {2} · 跳过 {3}" : "已核验 {0} · 未匹配 {1} · 暂缓大文件 {2} · 跳过 {3}",
            preview.checked, preview.unmatched, preview.deferred, preview.skipped)}</div>
          {hasMatches && <Files items={preview.items} />}
          <div className="review-note">{tr("仅比对没有本地归档记录的文件，按完整 SHA-256 匹配。")}</div>
          {hasMatches && <div className="review-note">{tr("登记不用于释放空间，也不会跳过自动归档。")}</div>}
        </details>
      </>}
      {stage === "success" && <div className="review-note" role="status" data-existing-result>
        {result}
        <div>{tr("登记不用于释放空间，也不会跳过自动归档。")}</div>
      </div>}
      {error && <div role="alert" className="archive-warning">{error}</div>}
      {unavailable && <div role="alert">{tr("暂时无法读取后台任务，正在重试…")}</div>}
      {loading && !unavailable && stage === "setup" && <div role="status">{tr("正在读取后台任务…")}</div>}

      {(stage === "setup" || stage === "success" || !!error) && <details data-existing-history className="review-disclosure">
        <summary>{tr("历史登记")}{records?.length ? " (" + records.length + ")" : ""}</summary>
        {stage === "setup" && !!records?.length && repair &&
          <button type="button" className="mini-btn" data-existing-repair disabled={locked || disabled}
            onClick={repair}>{tr("预览未登记项")}</button>}
        {historyError ? <button type="button" className="mini-btn" onClick={() => setHistoryVersion(n => n + 1)}>
          {tr("无法读取历史，点按重试")}</button> : !records ? tr("读取中…") :
          records.length ? <Files items={records} /> : tr("此来源还没有登记记录。")}
      </details>}

      {stage !== "saving" && <div className="existing-actions">
        {stage === "success" ? <>
          <button type="button" className={deferred || repair ? "apple-btn secondary" : "apple-btn primary"} data-existing-close onClick={dismiss}>{tr("完成")}</button>
          {checkLarge}
          {repair && <button type="button" className="apple-btn primary" data-existing-repair
            disabled={disabled || pending || loading} onClick={repair}>{tr("预览未登记项")}</button>}
        </>
          : stage === "setup" ? <button type="button" data-existing-preview className="apple-btn primary"
            disabled={!path || disabled || locked} onClick={() => void review()}>{error ? tr("重新核验") : tr("核验备份")}</button>
          : stage === "preview" ? <>
            <button type="button" data-existing-back data-existing-cancel={task ? true : undefined} className="apple-btn secondary"
              disabled={pending} onClick={() => task ? void control("cancel") : reset()}>{task ? tr("清除任务") : tr("返回")}</button>
            {checkLarge}
            {hasMatches && <button type="button" className="apple-btn primary" data-existing-apply disabled={disabled || pending || loading}
              onClick={() => void apply()}>{tr("确认登记 {0} 份", preview!.items.length)}</button>}
          </> : task ? <>
            <button type="button" data-existing-cancel className="apple-btn secondary" disabled={pending}
              onClick={() => void control("cancel")}>{stage === "failed" ? tr("清除任务") : tr("取消核验")}</button>
            {stage === "running" ? <button type="button" data-existing-pause className="apple-btn primary"
              disabled={pending} onClick={() => void control("pause")}>{tr("暂停核验")}</button>
              : <button type="button" data-existing-resume className="apple-btn primary"
                disabled={pending || disabled} onClick={() => void control("resume")}>{tr("继续核验")}</button>}
          </> : <button type="button" data-existing-cancel className="apple-btn secondary" onClick={cancel}>{tr("取消核验")}</button>}
      </div>}
    </div>
  </dialog>;
}
