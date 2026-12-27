import { useEffect, useRef, useState, type ReactNode } from "react";
import { api, type Asset, type ScanJob } from "./api";
import {
  dimensionNames, drillInto, exploreParams, groupLabel, metadataRows, photoDate, regroup,
  type Dimension, type GroupResponse, type View,
} from "./explore";
import "./explore.css";

const dimensions = Object.keys(dimensionNames) as Dimension[];
const firstView: View = { dimension: "year", facets: {} };
const pageSize = 72;
const formatCount = (n: number) => n.toLocaleString("zh-CN");
const message = (err: unknown) => err instanceof Error ? err.message : String(err);

interface Options {
  active: boolean;
  online: boolean;
  search: string;
  hideArchived: boolean;
  refreshTick: number;
  busy: boolean;
  previewOpen: boolean;
  job?: ScanJob;
  onJob: (job: ScanJob) => void;
  onApple?: () => Promise<void>;
  scrollTop: () => void;
}

export function useExplorer({
  active, online, search, hideArchived, refreshTick, busy, previewOpen, job, onJob, onApple, scrollTop,
}: Options) {
  const [history, setHistory] = useState<View[]>([firstView]);
  const [summary, setSummary] = useState<GroupResponse | null>(null);
  const [assets, setAssets] = useState<Asset[]>([]);
  const [error, setError] = useState("");
  const [jobError, setJobError] = useState("");
  const [starting, setStarting] = useState(false);
  const [more, setMore] = useState(false);
  const [revision, setRevision] = useState(0);
  const [visibleGroups, setVisibleGroups] = useState(pageSize);
  const [dataKey, setDataKey] = useState("");
  const control = useRef<AbortController | null>(null);
  const page = useRef({ key: "", offset: 0 });
  const appleAttempted = useRef(false);
  const localAttempted = useRef(false);
  const view = history[history.length - 1];
  const { dimension } = view;
  const filters = exploreParams(view, search, hideArchived);
  const key = dimension + "?" + filters;
  const ready = key === dataKey;
  const isAlbum = dimension === "photos";
  const running = job?.status === "running";

  function visit(next: View) {
    setHistory(previous => [...previous.slice(-31), next]);
  }
  function reset(to: Dimension = "year") {
    setHistory([{ dimension: to, facets: {} }]);
    scrollTop();
  }
  function retry() {
    setRevision(n => n + 1);
  }

  useEffect(() => {
    if (!active || !online || previewOpen) return;
    const controller = new AbortController();
    const { signal } = controller;
    control.current = controller;
    const changing = page.current.key !== key;
    if (changing) {
      setVisibleGroups(pageSize);
      setAssets([]);
      setDataKey("");
      scrollTop();
    }
    setMore(false);
    setError("");
    // The core counts the entire filtered library. Refreshes keep all loaded
    // pages, while a filter change starts at offset zero again.
    const timer = window.setTimeout(async () => {
      try {
        const limit = changing ? pageSize : Math.max(pageSize, page.current.offset);
        const [result, photos] = await Promise.all([
          api.photoGroups(isAlbum ? "year" : dimension, filters, signal),
          isAlbum ? api.exploreAssets(filters, 0, limit, signal) : null,
        ]);
        if (signal.aborted) return;
        const items = photos?.assets ?? [];
        setAssets(items);
        page.current = { key, offset: items.length };
        setSummary({ ...result, groups: result.groups ?? [] });
        setDataKey(key);
      } catch (err) {
        if (!signal.aborted) setError(message(err));
      }
    }, changing && search.trim() ? 240 : 0);
    return () => {
      window.clearTimeout(timer);
      controller.abort();
    };
  }, [active, online, previewOpen, key, refreshTick, revision, job?.status]);

  // Do not repeatedly hydrate the whole app as each metadata batch finishes.
  useEffect(() => {
    if (!running || !active || isAlbum) return;
    const timer = window.setInterval(retry, 8000);
    return () => window.clearInterval(timer);
  }, [running, active, isAlbum]);

  async function startLocal() {
    if (starting || running || !online) return;
    localAttempted.current = true;
    setStarting(true);
    setJobError("");
    try {
      onJob(await api.startPhotoMetadata());
    } catch (err) {
      setJobError(message(err));
    } finally {
      setStarting(false);
    }
  }

  // One pass per app session, including across tab switches and Strict Mode.
  // Existing Apple sources are refreshed only after the shell confirms access.
  useEffect(() => {
    if (!active || !online || busy || !ready || !summary) return;
    if (summary.apple_pending > 0 && onApple && !appleAttempted.current) {
      appleAttempted.current = true;
      void onApple();
      return;
    }
    if (running || job?.status === "cancelled") localAttempted.current = true;
    if (summary.pending > 0 && !localAttempted.current) void startLocal();
  }, [active, online, busy, ready, summary, onApple, running, job?.status]);

  async function loadMore() {
    if (!isAlbum) {
      setVisibleGroups(n => n + pageSize);
      return;
    }
    const signal = control.current?.signal;
    if (!signal || signal.aborted || !ready || more) return;
    setMore(true);
    setError("");
    try {
      const { assets: batch } = await api.exploreAssets(filters, page.current.offset, pageSize, signal);
      if (signal.aborted) return;
      if (!batch?.length) {
        retry();
        return;
      }
      page.current.offset += batch.length;
      setAssets(existing => {
        const seen = new Set(existing.map(item => item.id));
        return existing.concat(batch.filter(item => !seen.has(item.id)));
      });
    } catch (err) {
      if (!signal.aborted) setError(message(err));
    } finally {
      if (!signal.aborted) setMore(false);
    }
  }

  return {
    view, summary: ready ? summary : null, assets, setAssets, error, jobError, job, starting,
    online, more, loadMore, visibleGroups, startLocal, retry, reset, visit,
    canBack: history.length > 1,
    back() { setHistory(prev => prev.length > 1 ? prev.slice(0, -1) : prev); },
  };
}

export function ExploreIcon() {
  return (
    <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinejoin="round" aria-hidden="true">
      <circle cx="12" cy="12" r="9.3" />
      <path d="M16.4 7.6 13.6 13.6 7.6 16.4 10.4 10.4Z" />
    </svg>
  );
}

export function PhotoExplorer({ state, thumb, onOpen, onCancel, tileSize }: {
  state: ReturnType<typeof useExplorer>;
  thumb: (asset: Partial<Asset>) => ReactNode;
  onOpen: (id: string) => void;
  onCancel: (id: string) => void;
  tileSize: number;
}) {
  const { view, assets, summary, job, visit, online, more, error } = state;
  const { dimension, facets } = view;
  const selected = dimensions.filter(d => facets[d]);
  const groups = summary?.groups ?? [];
  const album = dimension === "photos";
  const remaining = (album ? (summary?.total ?? 0) - assets.length : groups.length - state.visibleGroups);
  const pending = summary?.pending ?? 0;
  const running = job?.status === "running";
  const completed = job?.processed_items ?? job?.scanned_files ?? 0;
  const total = job?.total_items ?? 0;
  return (
    <section className="page-stack photo-explore" aria-label="探索照片">
      <div className="explore-tools">
        <div className="segmented explore-modes" role="group" aria-label="选择分组方式">
          {dimensions.map(d => (
            <button type="button" key={d} className={dimension === d ? "active" : ""}
              aria-pressed={dimension === d} onClick={() => dimension !== d && visit(regroup(facets, d))}>
              {dimensionNames[d]}
            </button>
          ))}
        </div>
        <button type="button" className={album ? "mini-btn active-toggle" : "mini-btn"}
          aria-pressed={album} onClick={() => !album && visit({ dimension: "photos", facets })}>
          查看照片
        </button>
      </div>
      {(selected.length > 0 || state.canBack) && (
        <div className="explore-facets" aria-label="当前筛选">
          {state.canBack && <button type="button" className="explore-link" onClick={state.back}>‹ 返回</button>}
          {selected.map(d => {
            const label = groupLabel(d, facets[d]!);
            return (
              <button type="button" key={d} className="explore-chip" title={"移除" + dimensionNames[d] + " · " + label}
                onClick={() => visit({ dimension, facets: regroup(facets, d).facets })}>
                <span>{label}</span> ×
              </button>
            );
          })}
          {selected.length > 0 && <button type="button" className="explore-link" onClick={() => state.reset()}>清除筛选</button>}
        </div>
      )}
      <div className="explore-summary">
        <div>
          <strong>{album ? "照片" : dimensionNames[dimension]}</strong>
          {summary && <span>{album ? "" : formatCount(groups.length) + " 组 · "}{formatCount(summary.total)} 项</span>}
        </div>
        {online && (running || state.starting || pending > 0) && (
          <div className="explore-progress" role="status">
            {running ? (
              <>
                <span>正在补全拍摄信息 · {formatCount(completed)}{total ? " / " + formatCount(total) : ""}</span>
                <button type="button" className="explore-link" onClick={() => onCancel(job.id)}>停止</button>
              </>
            ) : state.starting ? "正在准备补全拍摄信息…" : (
              <button type="button" className="explore-link" onClick={state.startLocal}>
                补全拍摄信息（{formatCount(pending)} 项）
              </button>
            )}
          </div>
        )}
      </div>
      {dimension === "place" && <span className="explore-hint">根据 GPS 离线匹配附近城市 · GeoNames</span>}
      {state.jobError && <div role="alert" className="explore-error">{state.jobError}</div>}
      {!online ? <div className="explore-empty">等待连接 HomeRoll 核心服务…</div> :
        !summary && !error ? <div className="explore-empty" role="status">正在整理照片…</div> :
        summary && summary.total === 0 ? <div className="explore-empty">没有符合条件的照片</div> :
        summary && (album ? (
          <div className="photo-grid explore-photos" style={{ gridTemplateColumns: `repeat(auto-fill, minmax(${tileSize}px, 1fr))` }}>
            {assets.map(asset => (
              <button type="button" className="photo-frame clickable" key={asset.id} title={asset.original_name}
                onClick={() => onOpen(asset.id)}>
                {thumb(asset)}
                <span className="tile-date">{photoDate(asset)}</span>
                {asset.archived && <span className="tile-archived-badge">已归档</span>}
              </button>
            ))}
          </div>
        ) : (
          <div className="explore-grid">
            {groups.slice(0, state.visibleGroups).map(group => {
              const label = groupLabel(dimension, group.key);
              return (
                <button type="button" key={group.key} className="explore-group" title={label}
                  onClick={() => visit(drillInto(view, group.key))}>
                  {thumb({ id: group.cover_id, canonical_replica_id: group.cover_replica_id,
                    canonical_uri: group.cover_uri, original_name: group.cover_name, media_type: group.cover_media_type })}
                  <span className="explore-caption">
                    <strong>{label}</strong>
                    <span>{formatCount(group.count)} 项</span>
                  </span>
                </button>
              );
            })}
          </div>
        ))}
      {online && error && <div className="explore-error" role="alert">{error} <button type="button" className="explore-link" onClick={state.retry}>重试</button></div>}
      {online && remaining > 0 && (
        <button className="apple-btn secondary explore-more" disabled={more} type="button" onClick={state.loadMore}>
          {more ? "正在载入…" : "载入更多 · 还有 " + formatCount(remaining) + (album ? " 项" : " 组")}
        </button>
      )}
    </section>
  );
}

export function CaptureInfo({ asset }: { asset: Asset }) {
  const rows = metadataRows(asset);
  if (!rows.length) return null;
  const highlights = [
    photoDate(asset), asset.metadata?.place && asset.metadata.place + " 附近", asset.metadata?.camera,
  ].filter(Boolean);
  return (
    <details className="capture-info">
      <summary><b>拍摄信息</b><span>{highlights.join(" · ")}</span></summary>
      <dl>{rows.map(([name, value]) => <div key={name}><dt>{name}</dt><dd>{value}</dd></div>)}</dl>
    </details>
  );
}
