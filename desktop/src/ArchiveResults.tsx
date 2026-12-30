import { useEffect, useRef, useState, type KeyboardEvent } from "react";
import { api, type ArchiveResultItem, type ArchiveResultsPage } from "./api";
import { formatDiskBytes } from "./archive";
import { tr } from "./i18n";
import { IconDrive, IconPlay } from "./icons";
import "./archiveResults.css";

const pageSize = 24;
type View = "recent" | "gallery" | "disks" | "history";
interface Props {
  online: boolean;
  refreshKey: number;
  onConfigure: () => void;
  onRelease: () => void;
  onDisks: (disks: ArchiveResultsPage["disks"]) => void;
  releaseDisabled?: boolean;
}

function Preview({ item, large }: { item: ArchiveResultItem; large?: boolean }) {
  const [failed, setFailed] = useState(false);
  const url = item.record_id ? api.archiveResultURL(item.record_id) : api.mediaFileURL(item.local_replica_id);
  const video = item.media_type === "video";
  return <>
    {url && !failed
      ? <img alt="" src={url} loading={large ? "eager" : "lazy"} decoding="async" onError={() => setFailed(true)} />
      : <span>{large ? tr("本地预览不可用") : item.name.split(".").pop()?.slice(0, 5).toUpperCase() || "—"}</span>}
    {video && !large && <i aria-label={tr("视频")}><IconPlay /></i>}
  </>;
}

function plainKey(event: KeyboardEvent) {
  return !event.nativeEvent.isComposing && !event.metaKey && !event.ctrlKey && !event.altKey && !event.shiftKey;
}

function ArchiveGrid({ items, gallery }: { items: ArchiveResultItem[]; gallery: boolean }) {
  const grid = useRef<HTMLDivElement>(null);
  const dialog = useRef<HTMLDialogElement>(null);
  const stage = useRef<HTMLDivElement>(null);
  const [index, setIndex] = useState(0);
  const [selected, setSelected] = useState(false);
  const [previewing, setPreviewing] = useState(false);
  const current = selected ? items[index] : undefined;

  function select(i: number) {
    setIndex(i);
    setSelected(true);
  }

  function clearSelection() {
    setSelected(false);
    focusItem(index);
  }

  function focusItem(i: number) {
    const tile = grid.current?.children[i] as HTMLButtonElement | undefined;
    tile?.focus({ preventScroll: true });
    tile?.scrollIntoView({ block: "nearest" });
  }

  function openPreview(i: number) {
    select(i);
    setPreviewing(true);
    dialog.current?.showModal();
    stage.current?.focus();
  }

  function navigate(event: KeyboardEvent<HTMLButtonElement>, i: number) {
    if (!plainKey(event)) return;
    if (event.key === " " || event.key === "Enter") {
      event.preventDefault();
      if (!event.repeat) openPreview(i);
      return;
    }
    if (event.key === "Escape" && current) {
      event.preventDefault();
      clearSelection();
      return;
    }
    if (!event.key.startsWith("Arrow") || !grid.current) return;
    event.preventDefault();
    const columns = getComputedStyle(grid.current).gridTemplateColumns.split(" ").length;
    const delta = event.key === "ArrowLeft" ? -1 : event.key === "ArrowRight" ? 1
      : event.key === "ArrowUp" ? -columns : columns;
    const next = i + delta;
    if (next < 0 || next >= items.length) return;
    select(next);
    focusItem(next);
  }

  function previewKey(event: KeyboardEvent<HTMLDialogElement>) {
    const closeShortcut = !event.nativeEvent.isComposing && !event.shiftKey && !event.altKey &&
      event.metaKey !== event.ctrlKey && event.key.toLowerCase() === "w";
    if (!plainKey(event) && !closeShortcut) return;
    if (closeShortcut || event.key === "Escape" || (event.key === " " && !(event.target instanceof HTMLButtonElement))) {
      event.preventDefault();
      if (!event.repeat) dialog.current?.close();
    } else if (event.key === "ArrowLeft" || event.key === "ArrowRight") {
      event.preventDefault();
      select(Math.max(0, Math.min(items.length - 1, index + (event.key === "ArrowLeft" ? -1 : 1))));
      stage.current?.focus();
    }
  }

  return <>
    <div ref={grid} className={gallery ? "results-gallery" : "results-strip"} role="group"
      aria-label={gallery ? tr("照片墙") : tr("最近归档")}>
      {items.map((item, i) =>
        <button type="button" key={item.path} title={item.name} aria-label={item.name}
          tabIndex={i === index ? 0 : -1} aria-pressed={selected && index === i}
          onClick={event => { select(i); event.currentTarget.focus({ preventScroll: true }); }}
          onKeyDown={event => navigate(event, i)} onDoubleClick={() => openPreview(i)}>
          <Preview item={item} />
        </button>)}
    </div>
    {current && <div className="results-detail">
      <div className="results-row">
        <strong>{current.name}</strong>
        <button type="button" className="apple-btn secondary" data-results-preview
          onClick={() => openPreview(index)}>{tr("快速查看")}</button>
        <button type="button" className="apple-btn secondary" onClick={clearSelection}>{tr("关闭")}</button>
      </div>
      <small>{formatDiskBytes(current.bytes)} · {new Date(current.archived_at).toLocaleString()} · {tr("归档副本路径")}</small>
      <div>{current.path}</div>
    </div>}
    <small>{tr("双击或按空格键预览，方向键切换。")}</small>
    <dialog ref={dialog} className="archive-quicklook" aria-label={tr("快速查看")}
      onKeyDown={previewKey} onClose={() => { setPreviewing(false); focusItem(index); }}>
      <div className="quick-toolbar">
        <button type="button" className="apple-btn secondary" data-quick-close
          onClick={() => dialog.current?.close()}>{tr("关闭")}</button>
        <strong aria-live="polite" title={current?.name}>{current?.name}</strong>
        <div className="quick-navigation">
          <button type="button" className="apple-btn secondary" data-quick-prev disabled={index <= 0}
            onClick={() => select(index - 1)}>{tr("上一项")}</button>
          <small>{index + 1} / {items.length}</small>
          <button type="button" className="apple-btn secondary" data-quick-next disabled={index >= items.length - 1}
            onClick={() => select(index + 1)}>{tr("下一项")}</button>
        </div>
      </div>
      <div ref={stage} className="quick-stage" role="group" aria-label={current?.name} tabIndex={-1}>
        {previewing && current && <Preview key={current.path} item={current} large />}
      </div>
      {current && <div className="quick-caption">
        <strong>{current.media_type === "video" ? tr("视频封面预览") : tr("本地缩略图预览")}</strong>
        <small> · {formatDiskBytes(current.bytes)} · {new Date(current.archived_at).toLocaleString()}</small>
        <div>{current.path}</div>
      </div>}
    </dialog>
  </>;
}

function DiskList({ disks }: Pick<ArchiveResultsPage, "disks">) {
  if (!disks.length) return <small>{tr("尚未设置最终层本地磁盘")}</small>;
  return <div className="results-disks">
    {disks.map(disk => <section key={disk.path}>
      <details>
        <summary title={disk.path}>
          <IconDrive /><strong>{disk.name}</strong>
          <span>{tr("{0} 份副本", disk.count.toLocaleString())} · {formatDiskBytes(disk.bytes)}</span>
        </summary>
        <small>{disk.path}</small>
      </details>
      {disk.online && disk.total_bytes > 0
        ? <>
          <progress aria-label={disk.name} value={disk.total_bytes - disk.free_bytes} max={disk.total_bytes} />
          <small>{tr("可用 {0} / 共 {1}", formatDiskBytes(disk.free_bytes), formatDiskBytes(disk.total_bytes))}</small>
        </>
        : <small>{disk.online ? tr("容量未知") : tr("离线")}</small>}
    </section>)}
  </div>;
}

export function ArchiveResults({ online, onConfigure, refreshKey, onRelease, releaseDisabled, onDisks }: Props) {
  const [page, setPage] = useState<ArchiveResultsPage>();
  const [view, setView] = useState<View>("recent");
  const [offset, setOffset] = useState(0);
  const [retry, setRetry] = useState(0);
  const [showEmpty, setShowEmpty] = useState(false);
  const [error, setError] = useState(false);
  const [loading, setLoading] = useState(true);

  useEffect(() => {
    if (!online) return;
    const controller = new AbortController();
    const { signal } = controller;
    setLoading(true);
    setError(false);
    void api.archiveResults(offset, pageSize, signal).then(result => {
      if (signal.aborted) return;
      if (!Array.isArray(result?.items)) {
        setPage(undefined);
        return;
      }
      if (offset && !result.items.length) {
        setOffset(0);
        return;
      }
      setPage(result);
    }).catch(err => {
      if (signal.aborted) return;
      setPage(undefined);
      // Older Core versions can return a plain text 404.
      if (err?.status !== 404 && !(err instanceof SyntaxError)) setError(true);
    }).finally(() => { if (!signal.aborted) setLoading(false); });
    return () => controller.abort();
  }, [online, refreshKey, offset, retry]);

  useEffect(() => {
    onDisks(online && page ? page.disks : []);
  }, [onDisks, page, online]);

  if (!online) return null;
  if (error) return <div className="results-row">
    {tr("归档成果读取失败")}
    <button type="button" className="apple-btn" onClick={() => setRetry(n => n + 1)}>{tr("重试")}</button>
  </div>;
  if (!page) return null;

  function switchView(next: View) {
    if (view === next) return;
    setView(next);
    setOffset(0);
  }
  if (!page.total && !showEmpty) return <section className="archive-results results-empty">
    <div className="results-row">
      <IconDrive /><strong>{tr("归档磁盘")}</strong>
      <button type="button" className="mini-btn" onClick={() => { switchView("disks"); setShowEmpty(true); }}>{tr("查看")}</button>
    </div>
    <div className="results-row">
      <span>{page.disks.length ? tr("已设置 {0} 个本地归档目标", page.disks.length) : tr("尚未设置最终层本地磁盘")}</span>
      <button type="button" className="apple-btn primary" onClick={onConfigure}>{tr("设置分层存储")}</button>
    </div>
  </section>;
  const count = tr("{0} 份副本", page.total.toLocaleString());
  const gallery = view === "gallery";
  return <section className="archive-results" data-ready={!loading} aria-busy={loading}>
    <div className="results-row">
      <strong>{tr("归档成果")}</strong>
      <small>{tr("本地分层账本")}</small>
      <button type="button" data-results-release className="apple-btn" disabled={releaseDisabled || loading}
        onClick={onRelease}>{tr("可释放空间 · 预览")}</button>
    </div>
    <div className="results-stats">
      <div><b title={page.bytes.toLocaleString() + " B"}>{formatDiskBytes(page.bytes)}</b> {count}</div>
      {page.eligible > 0 ? <div title={tr("每个活跃本地原件至少有一份最终层本地归档记录即计入。")}>
        <div className="results-row"><small>{tr("已有本地归档的原件")}</small>
          <strong>{page.covered.toLocaleString()} / {page.eligible.toLocaleString()}</strong>
        </div>
        <progress aria-label={tr("已有本地归档的原件")} value={page.covered} max={page.eligible} />
      </div> : <small>{tr("暂无活跃本地原件")}</small>}
    </div>
    <div className="results-controls">
      <div role="group" aria-label={tr("归档视图")} className="results-segments">
        <button type="button" data-results-recent aria-pressed={view === "recent"} onClick={() => switchView("recent")}>{tr("最近归档")}</button>
        <button type="button" data-results-gallery aria-pressed={gallery} onClick={() => switchView("gallery")}>{tr("照片墙")}</button>
        <button type="button" data-results-disks aria-pressed={view === "disks"} onClick={() => switchView("disks")}>{tr("归档磁盘")}</button>
        <button type="button" data-results-history aria-pressed={view === "history"} onClick={() => switchView("history")}>{tr("归档历史")}</button>
      </div>
      {gallery && (offset > 0 || page.has_more) && <div className="results-paging">
        <button type="button" data-results-prev disabled={loading || !offset} onClick={() => setOffset(offset - pageSize)}>{tr("上一页")}</button>
        <small>{offset / pageSize + 1} / {Math.ceil(page.total / pageSize)}</small>
        <button type="button" data-results-next disabled={loading || !page.has_more} onClick={() => setOffset(offset + pageSize)}>{tr("下一页")}</button>
      </div>}
    </div>
    {view === "disks" ? <DiskList disks={page.disks} /> : view === "history"
      ? <div className="results-history">{page.history.length ? page.history.map(day =>
        <div key={day.day}><time>{day.day}</time><span>{tr("{0} 份副本", day.count.toLocaleString())}</span><strong>{formatDiskBytes(day.bytes)}</strong></div>
      ) : <small>{tr("暂无归档历史")}</small>}</div>
      : loading ? <small>{tr("读取中…")}</small>
      : page.total === 0 ? <small>{tr("本地分层归档完成后，副本会显示在这里。")}</small>
      : <ArchiveGrid key={view} gallery={gallery} items={gallery ? page.items : page.items.slice(0, 8)} />}
  </section>;
}
