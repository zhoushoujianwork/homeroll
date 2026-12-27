import { useCallback, useEffect, useRef, useState, type ReactNode } from "react";
import { api, type Asset, type ScanJob } from "./api";
import {
  canStepBack, dimensionNames, drillInto, exploreParams, groupLabel, metadataRows,
  photoDate, regroup, removeFacet, selectedFacets, stepBack,
  type Dimension, type GroupResponse, type View,
} from "./explore";
import { tr } from "./i18n";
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

type NavState = { view: View; fallback: Dimension };
const initialNav: NavState = { view: firstView, fallback: "year" };

export function useExplorer({
  active, online, search, hideArchived, refreshTick, busy, previewOpen, job, onJob, onApple, scrollTop,
}: Options) {
  const [nav, setNav] = useState<NavState>(initialNav);
  const [summary, setSummary] = useState<GroupResponse | null>(null);
  const [assets, setAssets] = useState<Asset[]>([]);
  const [error, setError] = useState("");
  const [jobError, setJobError] = useState("");
  const [starting, setStarting] = useState(false);
  const [more, setMore] = useState(false);
  const [refreshing, setRefreshing] = useState(false);
  const [revision, setRevision] = useState(0);
  const [visibleGroups, setVisibleGroups] = useState(pageSize);
  const [dataKey, setDataKey] = useState("");
  const control = useRef<AbortController | null>(null);
  const page = useRef({ key: "", offset: 0 });
  const appleAttempted = useRef(false);
  const localAttempted = useRef(false);
  const { view } = nav;
  const { dimension } = view;
  const filters = exploreParams(view, search, hideArchived);
  const key = dimension + "?" + filters;
  const ready = key === dataKey;
  const isAlbum = dimension === "photos";
  const running = job?.status === "running";

  const visit = useCallback((next: View) => {
    setNav(previous => ({
      view: next,
      fallback: previous.view.dimension !== "photos" ? previous.view.dimension : previous.fallback,
    }));
  }, []);
  const back = useCallback(() => {
    setNav(previous => {
      const next = stepBack(previous.view, previous.fallback);
      if (next === previous.view) return previous;
      return {
        view: next,
        fallback: next.dimension !== "photos" ? next.dimension : previous.fallback,
      };
    });
  }, []);
  function reset(to: Dimension = "year") {
    setNav({ view: { dimension: to, facets: {} }, fallback: to });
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
    setRefreshing(true);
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
      } finally {
        if (!signal.aborted) setRefreshing(false);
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
    if (!active || !online || busy || previewOpen || !ready || !summary) return;
    if (summary.apple_pending > 0 && onApple && !appleAttempted.current) {
      appleAttempted.current = true;
      void onApple();
      return;
    }
    if (running || job?.status === "cancelled") localAttempted.current = true;
    if (summary.pending > 0 && !localAttempted.current) void startLocal();
  }, [active, online, busy, previewOpen, ready, summary, onApple, running, job?.status]);

  async function loadMore() {
    if (!isAlbum) {
      setVisibleGroups(n => n + pageSize);
      return;
    }
    const signal = control.current?.signal;
    if (!signal || signal.aborted || !ready || more || refreshing) return;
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
    online, more, refreshing, loadMore, visibleGroups, startLocal, retry, reset, visit,
    canBack: canStepBack(view),
    back,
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
  const selected = selectedFacets(facets);
  const groups = summary?.groups ?? [];
  const album = dimension === "photos";
  const remaining = (album ? (summary?.total ?? 0) - assets.length : groups.length - state.visibleGroups);
  const pending = summary?.pending ?? 0;
  const running = job?.status === "running";
  const completed = job?.processed_items ?? job?.scanned_files ?? 0;
  const total = job?.total_items ?? 0;
  return (
    <section className="page-stack photo-explore" aria-label={tr("探索照片")}>
      <div className="explore-tools">
        <div className="segmented explore-modes" role="group" aria-label={tr("选择分组方式")}>
          {dimensions.map(d => (
            <button type="button" key={d} className={dimension === d ? "active" : ""}
              aria-pressed={dimension === d} onClick={() => dimension !== d && visit(regroup(facets, d))}>
              {tr(dimensionNames[d])}
            </button>
          ))}
        </div>
        <button type="button" className={album ? "mini-btn active-toggle" : "mini-btn"}
          aria-pressed={album} onClick={() => !album && visit({ dimension: "photos", facets })}>
          {tr("查看照片")}
        </button>
      </div>
      {(selected.length > 0 || state.canBack) && (
        <div className="explore-facets" aria-label={tr("当前筛选")}>
          {state.canBack && (
            <button type="button" className="explore-link explore-back" onClick={state.back}
              aria-label={tr("返回 (Esc)")}
              title={selected.length > 0 ? tr("按 Esc 逐个撤回标签") : tr("按 Esc 返回分组视图")}>
              <span>‹ {tr("返回")}</span>
              <kbd className="explore-kbd" aria-hidden="true">Esc</kbd>
            </button>
          )}
          {selected.map((d, index) => {
            const label = groupLabel(d, facets[d]!);
            const isLast = index === selected.length - 1;
            return (
              <button type="button" key={d} className="explore-chip"
                title={isLast ? tr("移除{0} · {1} (Esc)", tr(dimensionNames[d]), label) : tr("移除{0} · {1}", tr(dimensionNames[d]), label)}
                onClick={() => visit(removeFacet(view, d))}>
                <span>{label}</span> ×
              </button>
            );
          })}
          {selected.length > 0 && <button type="button" className="explore-link" onClick={() => state.reset()}>{tr("清除筛选")}</button>}
        </div>
      )}
      <div className="explore-summary">
        <div>
          <strong>{album ? tr("照片") : tr(dimensionNames[dimension])}</strong>
          {summary && <span>{album ? tr("{0} 项", formatCount(summary.total)) : tr("{0} 组 · {1} 项", formatCount(groups.length), formatCount(summary.total))}</span>}
        </div>
        {online && (running || state.starting || pending > 0) && (
          <div className="explore-progress" role="status">
            {running ? (
              <>
                <span>{tr("正在补全拍摄信息")} · {formatCount(completed)}{total ? " / " + formatCount(total) : ""}</span>
                <button type="button" className="explore-link" onClick={() => onCancel(job.id)}>{tr("停止")}</button>
              </>
            ) : state.starting ? tr("正在准备补全拍摄信息…") : (
              <button type="button" className="explore-link" onClick={state.startLocal}>
                {tr("补全拍摄信息（{0} 项）", formatCount(pending))}
              </button>
            )}
          </div>
        )}
      </div>
      {dimension === "place" && <span className="explore-hint">{tr("根据 GPS 离线匹配附近城市 · GeoNames")}</span>}
      {state.jobError && <div role="alert" className="explore-error">{state.jobError}</div>}
      {!online ? <div className="explore-empty">{tr("等待连接 HomeRoll 核心服务…")}</div> :
        !summary && !error ? <div className="explore-empty" role="status">{tr("正在整理照片…")}</div> :
        summary && summary.total === 0 ? <div className="explore-empty">{tr("没有符合条件的照片")}</div> :
        summary && (album ? (
          <div className="photo-grid explore-photos" style={{ gridTemplateColumns: `repeat(auto-fill, minmax(${tileSize}px, 1fr))` }}>
            {assets.map(asset => (
              <button type="button" className="photo-frame clickable" key={asset.id} title={asset.original_name}
                onClick={() => onOpen(asset.id)}>
                {thumb(asset)}
                <span className="tile-date">{photoDate(asset)}</span>
                {asset.archived && <span className="tile-archived-badge">{tr("已归档")}</span>}
              </button>
            ))}
          </div>
        ) : (
          <div className="explore-grid">
            {groups.slice(0, state.visibleGroups).map(group => {
              const label = groupLabel(dimension, group.key);
              return (
                <button type="button" key={group.key} className="explore-group" title={label} aria-label={label + " · " + tr("{0} 项", formatCount(group.count))}
                  onClick={() => visit(drillInto(view, group.key))}>
                  {thumb({ id: group.cover_id, canonical_replica_id: group.cover_replica_id,
                    canonical_uri: group.cover_uri, original_name: group.cover_name, media_type: group.cover_media_type })}
                  <span className="explore-caption">
                    <strong>{label}</strong>
                    <span>{tr("{0} 项", formatCount(group.count))}</span>
                  </span>
                </button>
              );
            })}
          </div>
        ))}
      {online && error && <div className="explore-error" role="alert">{error} <button type="button" className="explore-link" onClick={state.retry}>{tr("重试")}</button></div>}
      {online && remaining > 0 && (
        <button className="apple-btn secondary explore-more" disabled={more || (album && state.refreshing)} type="button" onClick={state.loadMore}>
          {more ? tr("正在载入…") : album ? tr("载入更多 · 还有 {0} 项", formatCount(remaining)) : tr("载入更多 · 还有 {0} 组", formatCount(remaining))}
        </button>
      )}
    </section>
  );
}

export function CaptureInfo({ asset }: { asset: Asset }) {
  const rows = metadataRows(asset);
  if (!rows.length) return null;
  const highlights = [
    photoDate(asset), asset.metadata?.place && tr("{0} 附近", asset.metadata.place), asset.metadata?.camera,
  ].filter(Boolean);
  return (
    <details className="capture-info">
      <summary><b>{tr("拍摄信息")}</b><span>{highlights.join(" · ")}</span></summary>
      <dl>{rows.map(([name, value]) => <div key={name}><dt>{name}</dt><dd>{value}</dd></div>)}</dl>
    </details>
  );
}
