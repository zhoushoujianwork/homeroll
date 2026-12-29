import { useEffect, useState } from "react";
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
  onRelease: () => void;
  releaseDisabled?: boolean;
}

function Preview({ item }: { item: ArchiveResultItem }) {
  const [failed, setFailed] = useState(false);
  const url = item.record_id ? api.archiveResultURL(item.record_id) : api.mediaFileURL(item.local_replica_id);
  const video = item.media_type === "video";
  return <>
    {url && !failed
      ? <img alt="" src={url} loading="lazy" decoding="async" onError={() => setFailed(true)} />
      : <span>{item.name.split(".").pop()?.slice(0, 5).toUpperCase() || "—"}</span>}
    {video && <i aria-label={tr("视频")}><IconPlay /></i>}
  </>;
}

function DiskList({ disks }: Pick<ArchiveResultsPage, "disks">) {
  if (!disks.length) return <small>{tr("尚未设置最终层本地磁盘")}</small>;
  return <div className="results-disks">
    {disks.map(disk => <section key={disk.path}>
      <div className="results-row">
        <IconDrive /><strong>{disk.name}</strong>
        <span>{tr("{0} 份副本", disk.count.toLocaleString())} · {formatDiskBytes(disk.bytes)}</span>
      </div>
      <small>{disk.path}</small>
      {disk.online && disk.total_bytes > 0
        ? <>
          <progress aria-label={disk.name} value={disk.total_bytes - disk.free_bytes} max={disk.total_bytes} />
          <small>{tr("可用 {0} / 共 {1}", formatDiskBytes(disk.free_bytes), formatDiskBytes(disk.total_bytes))}</small>
        </>
        : <small>{disk.online ? tr("容量未知") : tr("离线")}</small>}
    </section>)}
  </div>;
}

export function ArchiveResults({ online, refreshKey, onRelease, releaseDisabled }: Props) {
  const [page, setPage] = useState<ArchiveResultsPage>();
  const [view, setView] = useState<View>("recent");
  const [offset, setOffset] = useState(0);
  const [retry, setRetry] = useState(0);
  const [selected, setSelected] = useState<ArchiveResultItem>();
  const [error, setError] = useState(false);
  const [loading, setLoading] = useState(true);

  useEffect(() => {
    if (!online) return;
    const controller = new AbortController();
    const { signal } = controller;
    setLoading(true);
    setError(false);
    setSelected(undefined);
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

  if (!online) return null;
  if (error) return <div className="results-row">
    {tr("归档成果读取失败")}
    <button type="button" className="apple-btn" onClick={() => setRetry(n => n + 1)}>{tr("重试")}</button>
  </div>;
  if (!page) return null;

  function toggle(next: View) {
    setView(view === next ? "recent" : next);
    setSelected(undefined);
    setOffset(0);
  }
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
      <button type="button" data-results-gallery aria-expanded={gallery} onClick={() => toggle("gallery")}>{tr("照片墙")}</button>
      <button type="button" data-results-disks aria-expanded={view === "disks"} onClick={() => toggle("disks")}>{tr("归档磁盘")}</button>
      <button type="button" data-results-history aria-expanded={view === "history"} onClick={() => toggle("history")}>{tr("归档历史")}</button>
      {view === "recent" && page.total > 0 && <small>{tr("最近归档")}</small>}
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
      : <>
        {selected && <div className="results-detail">
          <div className="results-row">
            <strong>{selected.name}</strong>
            <button type="button" className="apple-btn" onClick={() => setSelected(undefined)}>{tr("关闭")}</button>
          </div>
          <small>{formatDiskBytes(selected.bytes)} · {new Date(selected.archived_at).toLocaleString()} · {tr("归档副本路径")}</small>
          <div>{selected.path}</div>
        </div>}
        {page.total === 0 ? <small>{tr("本地分层归档完成后，副本会显示在这里。")}</small> : <>
          <div className={gallery ? "results-gallery" : "results-strip"}>
            {(gallery ? page.items : page.items.slice(0, 8)).map(item =>
              <button type="button" key={item.path} title={item.name} aria-label={item.name} disabled={loading}
                aria-pressed={selected?.path === item.path} onClick={() => setSelected(selected === item ? undefined : item)}>
                <Preview item={item} />
              </button>)}
          </div>
          {(gallery || selected) && <small>{tr("仅显示本地预览，副本状态以实际核验为准。")}</small>}
        </>}
      </>}
  </section>;
}
