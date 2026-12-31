import "./sources.css";
import { useSourceHealth } from "./useSourceHealth";
import { LibraryCard, type LibraryActions } from "./LibraryCard";
import { getAppearance } from "./appearance";
import { useEffect, useMemo, useRef, useState } from "react";
import type {
  GooglePhotosStatus,
  LedgerSummary,
  LocalCandidate,
  ScanJob,
  Source,
} from "./api";
import {
  IconApplePhotos,
  IconCloud,
  IconDrive,
  IconFolder,
  IconPlus,
  IconPhone,
  IconRefresh,
  IconShield,
  IconSparkles,
  SourceKindIcon,
} from "./icons";
import { sourceIconKind } from "./provenance";
import {
  buildSourcesBoardSummary,
  exactReviewState,
  sourceActivity,
  formatPercent1,
  formatSourceStatsTooltip,
  sortAndFilterBoardRows,
  type BuiltinConnectorId,
  type SourceKindFilter,
  type SourceSortKey,
} from "./sourceStats";
import { tr } from "./i18n";

export type SourcesSubView = "board" | "config";

export interface SourcesWorkspaceProps extends LibraryActions {
  summary: LedgerSummary | null;
  filteredSources: Source[];
  searchQuery: string;
  view: SourcesSubView;
  onViewChange: (next: SourcesSubView) => void;
  needsAlignConfig: boolean;
  alignNudgeDismissed: boolean;
  onDismissAlignNudge: () => void;
  onNavigatePlan: (openCloud?: boolean, location?: string) => void;
  scanning: boolean;
  onNavigateDedupe?: (sourceId?: string, view?: "exact" | "insights") => void;
  onViewSourcePhotos: (sourceId: string) => void;
  jobs: ScanJob[];
  onMobile: () => void;
  runningScanJobs: ScanJob[];
  onCancelJob: (jobId: string) => void;
  candidates: LocalCandidate[];
  discovering: boolean;
  onOpenDiscoverModal: () => void;
  autoScanEnabled: boolean;
  onToggleAutoScan: () => void;
  onRescanSources: (sourceId: string) => void;
  onRescanApplePhotos: () => void;
  onDeleteSource: (sourceId: string, name: string, kind: string) => void;
  onOpenSourceConfig: (kind: BuiltinConnectorId) => void;
  googlePhotosStatus: GooglePhotosStatus | null;
  savedCloudBucket: string;
  busy: boolean;
  coreOnline: boolean;
  formatBytes: (n: number) => string;
  sourceKindLabel: (kind: string) => string;
}

interface ConnectorMeta {
  id: BuiltinConnectorId;
  group: "local" | "cloud";
  title: string;
  subtitle: string;
  tag: string;
  accent: string;
}

const CONNECTOR_METAS: ConnectorMeta[] = [
  {
    id: "apple",
    group: "local",
    title: "Mac 苹果相册",
    subtitle: "原生 PhotoKit 只读索引系统图库，不触碰私有数据库",
    tag: "macOS 原生",
    accent: "#ff375f",
  },
  {
    id: "local",
    group: "local",
    title: "本地文件夹 / 外接硬盘",
    subtitle: "只读扫描电脑目录、外接移动硬盘或相机存储卡",
    tag: "全平台",
    accent: "#0a84ff",
  },
  {
    id: "s3",
    group: "cloud",
    title: "阿里云 OSS / 腾讯云 COS / S3",
    subtitle: "零下载列举云端对象存储桶，支持归档与冷归档只读对齐",
    tag: "对象存储",
    accent: "#ff9f0a",
  },
  {
    id: "takeout",
    group: "cloud",
    title: "Google Photos",
    subtitle: "登录 Google 账号选图导入，或扫描 Takeout 目录",
    tag: "选图导入",
    accent: "#30d158",
  },
  {
    id: "yike",
    group: "cloud",
    title: "一刻相册",
    subtitle: "Mac 可登录官网选图下载，也可扫描已有目录",
    tag: "选图导入",
    accent: "#bf5af2",
  },
];

function renderConnectorIcon(id: BuiltinConnectorId) {
  switch (id) {
    case "apple":
      return <IconApplePhotos size={16} />;
    case "local":
      return <IconFolder size={16} />;
    case "s3":
    case "takeout":
      return <IconCloud size={16} />;
    default:
      return <IconSparkles />;
  }
}

function formatShortScanTime(iso?: string): string {
  if (!iso) return "";
  const date = new Date(iso);
  if (!Number.isFinite(date.getTime())) return "";
  return date.toLocaleString(getAppearance().locale === "en" ? "en-US" : "zh-CN", {
    month: "numeric", day: "numeric", hour: "2-digit", minute: "2-digit",
  });
}

export function SourcesWorkspace(props: SourcesWorkspaceProps) {
  const {
    summary,
    filteredSources,
    searchQuery,
    view,
    onViewChange,
    needsAlignConfig,
    alignNudgeDismissed,
    onDismissAlignNudge,
    onNavigatePlan,
    onNavigateDedupe,
    onViewSourcePhotos,
    runningScanJobs,
    onCancelJob,
    candidates,
    discovering,
    onOpenDiscoverModal,
    autoScanEnabled,
    onToggleAutoScan,
    onRescanSources,
    onRescanApplePhotos,
    onDeleteSource,
    onOpenSourceConfig,
    googlePhotosStatus,
    savedCloudBucket,
    busy,
    coreOnline,
    formatBytes,
    sourceKindLabel,
  } = props;

  const [sortKey, setSortKey] = useState<SourceSortKey>("default");
  const [kindFilter, setKindFilter] = useState<SourceKindFilter>("all");
  const [highlightedIds, setHighlightedIds] = useState<string[]>([]);
  const rowRefs = useRef<Record<string, HTMLDivElement | null>>({});

  const jobs = props.jobs ?? [];
  const lastFinished = jobs.reduce((last, job) => job.finished_at && job.finished_at > last ? job.finished_at : last, "");
  const health = useSourceHealth(summary?.sources ?? [], coreOnline && view === "board", lastFinished);
  const review = exactReviewState(summary, props.scanning);
  const board = useMemo(() => buildSourcesBoardSummary(summary, tr, 5), [summary]);

  // Respect global toolbar search filter if user typed a search query while on overview.
  const searchVisibleIds = useMemo(() => {
    if (!searchQuery.trim()) return null;
    return new Set(filteredSources.map((s) => s.id));
  }, [filteredSources, searchQuery]);

  const visibleRows = useMemo(() => {
    const base = searchVisibleIds
      ? board.rows.filter((r) => searchVisibleIds.has(r.source.id))
      : board.rows;
    return sortAndFilterBoardRows(base, kindFilter, sortKey);
  }, [board.rows, kindFilter, searchVisibleIds, sortKey]);

  const pending = useMemo(() => candidates.filter(c => !c.already_connected), [candidates]);
  const pendingDiscoverCount = pending.length;
  const en = getAppearance().locale === "en";
  // Preserve the chosen sort order within each external source family.
  const groups = [
    { key: "local", title: en ? "Local & system libraries" : "本机与系统图库",
      rows: visibleRows.filter(row => row.group !== "cloud") },
    { key: "cloud", title: en ? "Cloud & imported libraries" : "云端与第三方相册",
      rows: visibleRows.filter(row => row.group === "cloud") },
  ];

  // Count how many distinct kind groups exist to decide whether to show kind filter pills.
  const activeKindGroupsCount =
    (board.kindCounts.local > 0 ? 1 : 0) +
    (board.kindCounts.apple > 0 ? 1 : 0) +
    (board.kindCounts.cloud > 0 ? 1 : 0);

  useEffect(() => {
    if (kindFilter !== "all") {
      if (
        (kindFilter === "local" && board.kindCounts.local === 0) ||
        (kindFilter === "apple-photos" && board.kindCounts.apple === 0) ||
        (kindFilter === "cloud" && board.kindCounts.cloud === 0)
      ) {
        setKindFilter("all");
      }
    }
  }, [board.kindCounts, kindFilter]);

  function handleSelectSegment(sourceIds: string[]) {
    if (sourceIds.length === 0) return;
    const same =
      highlightedIds.length === sourceIds.length &&
      sourceIds.every((id) => highlightedIds.includes(id));
    if (same) {
      setHighlightedIds([]);
      return;
    }
    setHighlightedIds(sourceIds);
    // Ensure target row is visible even if a kind filter was active.
    if (kindFilter !== "all") setKindFilter("all");
    const firstId = sourceIds[0];
    window.requestAnimationFrame(() => {
      rowRefs.current[firstId]?.scrollIntoView({ behavior: "smooth", block: "nearest" });
    });
  }

  const kindBreakdownParts: string[] = [];
  if (board.kindCounts.local > 0) kindBreakdownParts.push(tr("本地 {0}", board.kindCounts.local));
  if (board.kindCounts.apple > 0) kindBreakdownParts.push(tr("苹果 {0}", board.kindCounts.apple));
  if (board.kindCounts.cloud > 0) kindBreakdownParts.push(tr("云端 {0}", board.kindCounts.cloud));

  const renderConfigCard = (card: ConnectorMeta) => {
    const agg = board.connectors[card.id];
    let connected = false;
    let statusBadge = tr(card.tag);
    let cta = tr("配置接入");

    if (card.id === "apple" && agg.count > 0) {
      connected = true;
      statusBadge = tr("已启用 · 只读");
      cta = tr("管理 / 重新索引");
    } else if (card.id === "local" && agg.count > 0) {
      connected = true;
      statusBadge = tr("已接入 {0} 个", agg.count);
      cta = tr("添加更多目录");
    } else if (card.id === "s3" && (agg.count > 0 || savedCloudBucket)) {
      connected = true;
      statusBadge = savedCloudBucket
        ? tr("已启用 · {0}", savedCloudBucket)
        : tr("已启用 · {0} 个桶", agg.count);
      cta = tr("管理输入源");
    } else if (card.id === "takeout") {
      if (googlePhotosStatus?.connected) {
        connected = true;
        statusBadge = googlePhotosStatus.write_enabled
          ? tr("已启用 · 读写备份点")
          : tr("已启用 · 只读");
        cta = tr("管理授权 / 选图");
      } else if (agg.count > 0) {
        connected = true;
        statusBadge = tr("已接入 {0} 个", agg.count);
        cta = tr("管理导入 / 授权");
      }
    } else if (card.id === "yike" && agg.count > 0) {
      connected = true;
      statusBadge = tr("已接入 {0} 个", agg.count);
      cta = tr("继续导入");
    }

    return (
      <button
        key={card.id}
        type="button"
        className={`src-config-card ${connected ? "connected" : ""}`}
        onClick={() => onOpenSourceConfig(card.id)}
        disabled={!coreOnline}
      >
        <div className="src-config-card-head">
          <span
            className="src-config-icon"
            style={{
              color: card.accent,
              background: `color-mix(in srgb, ${card.accent} 14%, transparent)`,
            }}
          >
            {renderConnectorIcon(card.id)}
          </span>
          <span className={`pill ${connected ? "ok" : "subtle"} src-config-status`}>
            {statusBadge}
          </span>
        </div>

        <div className="src-config-card-body">
          <div className="src-config-title">{tr(card.title)}</div>
          <div className="src-config-desc">{tr(card.subtitle)}</div>
        </div>

        {connected && agg.totalItems > 0 && (
          <div className="src-config-live-metrics">
            <span>{tr("所有 {0}", agg.totalItems.toLocaleString())}</span>
            <span className="src-config-dot" aria-hidden="true">·</span>
            <span className="src-config-live-new">
              {tr("新增 +{0}", agg.contributedAssets.toLocaleString())}
            </span>
            {agg.totalBytes > 0 && (
              <>
                <span className="src-config-dot" aria-hidden="true">·</span>
                <span className="mono">{formatBytes(agg.totalBytes)}</span>
              </>
            )}
          </div>
        )}

        <div className="src-config-card-foot">
          <span className="src-config-cta">
            <IconPlus />
            <span>{cta}</span>
          </span>
          <span className="src-config-arrow" aria-hidden="true">→</span>
        </div>
      </button>
    );
  };

  return (
    <div className="page-stack src-workspace" data-health-ready={view === "board" && !health.pending && !health.failed}>
      <LibraryCard view="sources" library={props.library}
        onViewLibrary={props.onViewLibrary} onManageLibrary={props.onManageLibrary} />
      {/* 顶部模式切换栏：数据看板 vs 接入配置 */}
      <div className="src-mode-bar">
        <div className="segmented src-mode-segmented" role="tablist" aria-label={tr("输入源视图切换")}
          onKeyDown={event => {
            if (event.metaKey || event.ctrlKey || event.altKey || event.shiftKey || event.nativeEvent.isComposing) return;
            if (event.key !== "ArrowLeft" && event.key !== "ArrowRight") return;
            event.preventDefault();
            const next = view === "board" ? "config" : "board";
            onViewChange(next);
            event.currentTarget.querySelector<HTMLButtonElement>('[aria-selected="false"]')?.focus();
          }}>
          <button
            type="button"
            role="tab"
            aria-selected={view === "board"}
            tabIndex={view === "board" ? 0 : -1}
            className={`seg-btn ${view === "board" ? "active" : ""}`}
            onClick={() => onViewChange("board")}
          >
            <span>{en ? "Sources" : "我的来源"}</span>
            {board.sourcesCount > 0 && (
              <span className="src-seg-count">{board.sourcesCount}</span>
            )}
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={view === "config"}
            tabIndex={view === "config" ? 0 : -1}
            className={`seg-btn ${view === "config" ? "active" : ""}`}
            onClick={() => onViewChange("config")}
          >
            <span>{tr("接入配置")}</span>
            {pendingDiscoverCount > 0 && (
              <span className="src-seg-badge">{pendingDiscoverCount}</span>
            )}
          </button>
        </div>

        <div className="src-mode-actions">
          {view === "board" && board.sourcesCount > 0 && (
            <>
              <button type="button" className="mini-btn" data-source-action="refresh"
                onClick={health.refresh} disabled={!coreOnline || health.pending}>
                <IconRefresh />
                {health.pending ? (en ? "Checking…" : "检查中…") : (en ? "Check connections" : "刷新连接")}
              </button>
              <button type="button" className="mini-btn" onClick={() => onRescanSources("")}
                disabled={busy || props.scanning || !coreOnline || !board.rows.some(row =>
                  sourceActivity(row.source, health.rows?.get(row.source.id), []).folder)}>
                {en ? "Rescan folders" : "重扫全部目录"}
              </button>
            </>
          )}
          {view === "config" && (
            <button type="button" className="mini-btn" data-source-action="mobile" onClick={props.onMobile}>
              <IconPhone size={14}/>{en ? "Connect phone" : "接入手机"}
            </button>
          )}
        </div>
      </div>
      {view === "board" && health.failed && (
        <div className="src-health-error" role="status">
          {en ? "Connection check failed. Check again to retry." : "暂时无法读取连接状态，请刷新连接。"}
        </div>
      )}

      {/* 后台独立运行中的扫描任务 */}
      {runningScanJobs.length > 0 && (
        <div className="group-section">
          <div className="group-header">
            {tr("后台扫描任务 (")}{runningScanJobs.length}{tr(") · 不阻塞界面，可自由切换页面")}
          </div>
          <div className="inset-list">
            {runningScanJobs.map((job) => (
              <div className="list-row" key={job.id}>
                <div className="row-main">
                  <div className="job-title-row">
                    <span className="status-dot scanning" />
                    <span className="row-title">{job.source_name}</span>
                    <span className="pill info">{tr("后台运行中")}</span>
                  </div>
                  <div className="row-sub mono">
                    {tr("已索引")} {job.media_indexed} {tr("项（新增")} {job.new_assets} {tr("· 已匹配")} {job.duplicate_hits} {tr("· 跳过")}{" "}
                    {job.skipped_unchanged}{tr("）")}
                    {job.bytes_hashed > 0 ? tr(" · 已读取 {0}", formatBytes(job.bytes_hashed)) : ""}
                    {job.current_file ? ` · ${job.current_file}` : ""}
                  </div>
                </div>
                <div className="row-meta">
                  <button
                    type="button"
                    className="mini-btn danger"
                    onClick={() => onCancelJob(job.id)}
                  >
                    {tr("停止")}
                  </button>
                </div>
              </div>
            ))}
          </div>
        </div>
      )}

      {/* ==================== 视图 1：数据看板 ==================== */}
      {view === "board" && (
        <>
          {!summary ? (
            <div className="empty-card src-board-empty" role="status">
              {coreOnline ? tr("正在读取输入源…") : tr("等待连接 RollMori 核心服务…")}
            </div>
          ) : board.sourcesCount === 0 ? (
            <div className="empty-card src-board-empty">
              <div className="empty-icon">
                <IconDrive />
              </div>
              <div className="empty-title">{tr("尚未接入照片输入源")}</div>
              <p className="empty-desc">
                {en ? "Connect a folder, photo library, phone or cloud storage." : "接入文件夹、系统相册、手机或云存储，查看照片与归档状态。"}
              </p>
              <button
                type="button"
                className="apple-btn primary"
                onClick={() => onViewChange("config")}
              >
                <IconPlus />
                <span>{tr("前往接入配置")}</span>
              </button>
            </div>
          ) : (
            <>
              <div className="src-overview-line">
                <span>{en ? `${board.uniqueAssets.toLocaleString()} unique items` : `去重后共 ${board.uniqueAssets.toLocaleString()} 项`}</span>
                {coreOnline && onNavigateDedupe && review.kind === "review" && (
                  <button type="button" className="src-text-link" onClick={() => onNavigateDedupe("", "exact")}>
                    {en ? `Review duplicates · up to ${formatBytes(review.bytes)}` : `核对重复文件 · 预计可释放 ${formatBytes(review.bytes)}`} ›
                  </button>
                )}
                {coreOnline && onNavigateDedupe && review.kind === "clear" && review.groups > 0 && (
                  <button type="button" className="src-text-link" onClick={() => onNavigateDedupe("", "exact")}>{tr("查看保留原因")} ›</button>
                )}
                {needsAlignConfig && !alignNudgeDismissed && review.kind !== "review" && (
                  <div>
                    <button type="button" className="src-text-link" onClick={() => onNavigatePlan(false)}>{tr("设置归档")} ›</button>
                    <button type="button" className="banner-close" onClick={onDismissAlignNudge} title={tr("暂不提醒")}>✕</button>
                  </div>
                )}
              </div>
              <section className="src-table-card" aria-label={tr("输入源明细")}>
                <div className="src-table-toolbar">
                  <div className="src-table-toolbar-left">
                    <span className="src-table-title">
                      {tr("输入源明细 ({0})", visibleRows.length)}
                    </span>
                    {activeKindGroupsCount > 1 && (
                      <div className="src-filter-pills" role="group" aria-label={tr("按类型筛选输入源")}>
                        <button
                          type="button"
                          className={`src-pill-btn ${kindFilter === "all" ? "active" : ""}`}
                          aria-pressed={kindFilter === "all"} onClick={() => setKindFilter("all")}
                        >
                          {tr("全部")}
                        </button>
                        {board.kindCounts.local > 0 && (
                          <button
                            type="button"
                            className={`src-pill-btn ${kindFilter === "local" ? "active" : ""}`}
                            aria-pressed={kindFilter === "local"} onClick={() => setKindFilter("local")}
                          >
                            {tr("本地 {0}", board.kindCounts.local)}
                          </button>
                        )}
                        {board.kindCounts.apple > 0 && (
                          <button
                            type="button"
                            className={`src-pill-btn ${kindFilter === "apple-photos" ? "active" : ""}`}
                            aria-pressed={kindFilter === "apple-photos"} onClick={() => setKindFilter("apple-photos")}
                          >
                            {tr("苹果 {0}", board.kindCounts.apple)}
                          </button>
                        )}
                        {board.kindCounts.cloud > 0 && (
                          <button
                            type="button"
                            className={`src-pill-btn ${kindFilter === "cloud" ? "active" : ""}`}
                            aria-pressed={kindFilter === "cloud"} onClick={() => setKindFilter("cloud")}
                          >
                            {tr("云端 {0}", board.kindCounts.cloud)}
                          </button>
                        )}
                      </div>
                    )}
                  </div>

                  <select className="src-order" aria-label={tr("排序方式")} value={sortKey}
                    onChange={event => setSortKey(event.target.value as SourceSortKey)}>
                    <option value="default">{en ? "Default order" : "默认排序"}</option>
                    <option value="total">{tr("所有数据")}</option>
                    <option value="contributed">{tr("新增贡献")}</option>
                    <option value="duplicates">{tr("重复记录")}</option>
                  </select>
                </div>
                <div className="src-grid-body">
                  {visibleRows.length === 0 ? (
                    <div className="src-grid-empty">
                      {tr("当前筛选条件下暂无输入源")}
                    </div>
                  ) : (
                    groups.filter(group => group.rows.length).map(group => (
                      <section key={group.key} aria-label={group.title}>
                        <h3 className="src-origin-group" data-origin={group.key}>
                          {group.key === "cloud" ? <IconCloud size={14} /> : <IconFolder size={14} />}
                          {group.title}<span>{group.rows.length}</span>
                        </h3>
                        {group.rows.map((row) => {
                          const s = row.source;
                          const st = row.stats;
                          const info = health.rows?.get(s.id);
                          const { state, folder, blocked, latest, inbox } = sourceActivity(s, info, jobs);
                          const apple = s.kind === "apple-photos";
                          const bucket = s.kind === "s3-oss";
                          const google = s.kind === "google-photos";
                          const iconKind = sourceIconKind(s.kind, inbox, s.name);
                          const status = {
                            online: inbox ? (en ? "Inbox available" : "暂存区可用") : (en ? "Online" : "在线"),
                            offline: inbox ? (en ? "Inbox offline" : "暂存区离线") : (en ? "Offline" : "离线"),
                            denied: en ? "Access required" : "需要授权",
                            running: en ? "Scanning…" : "扫描中…",
                            failed: en ? "Scan failed" : "扫描失败",
                            managed: apple ? "PhotoKit" : sourceKindLabel(s.kind),
                            unknown: health.pending ? (en ? "Checking…" : "检查中…") : (en ? "Unknown" : "状态未知"),
                          }[state];
                          const highlighted = highlightedIds.includes(s.id);
                          const tooltip = formatSourceStatsTooltip(st, tr);
                          const shortTime = formatShortScanTime(s.last_scan_at);

                          return (
                            <div
                              key={s.id}
                              ref={(el) => {
                                rowRefs.current[s.id] = el;
                              }}
                              data-source-id={s.id}
                              className={`src-grid-row src-grid-item ${highlighted ? "highlighted" : ""}`}
                            >
                              <div className="src-col-identity">
                                <span className="src-kind-avatar" style={{ color: row.color,
                                  background: `color-mix(in srgb, ${row.color} 14%, transparent)` }}>
                                  <SourceKindIcon kind={iconKind} size={18} />
                                </span>
                                <div className="src-identity-text">
                                  <button type="button" className="src-identity-name-btn" onClick={() => onViewSourcePhotos(s.id)}
                                    title={s.name + " · " + tr("在照片流中筛选此来源")}>{en && inbox ? s.name.replace(/^手机直传\s*·\s*/, "Phone · ") : s.name}</button>
                                  <div className="src-identity-sub">
                                    <span data-source-state={state} className="src-health-label">{status}</span>
                                    {st.hasStats && <span title={tooltip}>{st.totalItems.toLocaleString()}{en ? " items" : " 项"} · {formatBytes(st.totalBytes)}</span>}
                                  </div>
                                </div>
                              </div>
                              <button className="src-archive-link" type="button" disabled={!coreOnline}
                                title={en ? "Source size from archive records. Open Archive." : "按归档记录统计的来源原始大小，前往归档同步"}
                                onClick={() => onNavigatePlan(false)}>
                                <strong>{info ? formatBytes(info.archived_bytes) : "—"}</strong>
                                <span>{en ? "Archived" : "已归档"}{info ? (en ? ` · ${info.archived_assets} items` : ` ${info.archived_assets} 项`) : ""}</span>
                              </button>
                              <div className="src-col-actions">
                                {state === "running" && latest ? (
                                  latest.location === "all-local" ? null :
                                  <button type="button" className="src-row-btn" onClick={() => onCancelJob(latest.id)}>{tr("停止")}</button>
                                ) : blocked ? (
                                  <button type="button" data-source-action="check" className="src-row-btn"
                                    disabled={!coreOnline || health.pending} onClick={health.refresh}>
                                    {en ? "Check again" : "重新检查"}
                                  </button>
                                ) : inbox ? (
                                  <button type="button" className="src-row-btn" data-source-action="mobile" onClick={props.onMobile}>
                                    {en ? "Phone" : "手机管理"}
                                  </button>
                                ) : folder || apple ? (
                                  <button type="button" className="src-row-btn" data-source-action="rescan"
                                    onClick={() => apple ? onRescanApplePhotos() : onRescanSources(s.id)}
                                    disabled={busy || !coreOnline}>
                                    {state === "failed" ? (en ? "Retry" : "重试") : tr("重扫")}
                                  </button>
                                ) : (bucket || google) && (
                                  <button type="button" className="src-row-btn" disabled={busy || !coreOnline}
                                    onClick={() => onOpenSourceConfig(bucket ? "s3" : "takeout")}>
                                    {en ? "Manage" : "管理"}
                                  </button>
                                )}
                              </div>
                              <details className="src-details">
                                <summary aria-label={(en ? "Details for " : "查看详情 · ") + s.name}>{en ? "Details" : "详情"}</summary>
                                <div className="src-details-body">
                                  <div className="src-full-path">{s.location}</div>
                                  {shortTime && <div>{en ? "Last successful scan" : "最近扫描成功"} · {shortTime}</div>}
                                  {state === "failed" && <div>{latest?.error}</div>}
                                  {state === "denied" && <div>{en ? "Allow folder access in system settings, then check again." : "请在系统设置中允许访问此目录，再重新检查。"}</div>}
                                  {state === "offline" && <div>{en ? "Reconnect the original drive or mount the folder, then check again." : "请重新连接原硬盘或挂载目录，再重新检查。"}</div>}
                                  <div className="src-detail-actions">
                                    {st.hasStats && <span>{tr("新增贡献 +{0}", st.contributedAssets.toLocaleString())}</span>}
                                    {st.duplicateItems > 0 && onNavigateDedupe &&
                                      <button className="src-row-btn" type="button" onClick={() => onNavigateDedupe(s.id)}>
                                        {tr("重复记录")} {st.duplicateItems.toLocaleString()} ›
                                      </button>}
                                    {bucket && <button type="button" className="src-row-btn" disabled={busy || !coreOnline}
                                      onClick={() => onNavigatePlan(true, s.location)}>{tr("对齐")}</button>}
                                    {google && <button type="button" className="src-row-btn" disabled={busy || !coreOnline}
                                      onClick={() => onOpenSourceConfig("takeout")}>{tr("授权")}</button>}
                                    {inbox && folder && <button type="button" className="src-row-btn" data-source-action="rescan"
                                      disabled={busy || !coreOnline || blocked || state === "running"} onClick={() => onRescanSources(s.id)}>
                                      {en ? "Rescan inbox" : "重扫暂存区"}
                                    </button>}
                                    <button type="button" className="src-row-btn ghost-danger"
                                      onClick={() => onDeleteSource(s.id, s.name, s.kind)}
                                      disabled={busy || !coreOnline || state === "running"}
                                      title={tr("仅移除台账索引，不删除磁盘原文件")}>
                                      {en ? "Remove index" : "移除索引"}
                                    </button>
                                  </div>
                                </div>
                              </details>
                            </div>
                          );
                        })}
                      </section>
                    ))
                  )}
                </div>

                <div className="src-table-footer">
                  <button type="button" className="mini-btn" aria-pressed={autoScanEnabled}
                    onClick={onToggleAutoScan} title={tr("开启后每 10 分钟自动增量扫描已接入的本地目录")}>
                    {autoScanEnabled ? tr("自动增量扫描：开") : tr("自动增量扫描：关")}
                  </button>
                  <span className="src-footer-shield"><IconShield />{en ? "Read-only scans" : "扫描不改动原件"}</span>
                </div>
              </section>
              <details className="src-analysis">
                <summary>{tr("输入源数据总览")}</summary>
                <section className="src-hero-card" aria-label={tr("输入源数据总览")}>
                  <div className="src-hero-kpis">
                    <div className="src-kpi">
                      <div className="src-kpi-label">{tr("各源总数据")}</div>
                      <div className="src-kpi-value">{board.totalItems.toLocaleString()}</div>
                      <div className="src-kpi-sub">
                        {board.totalBytes > 0
                          ? tr("{0} 个源 · 共 {1}", board.sourcesCount, formatBytes(board.totalBytes))
                          : tr("{0} 个已接入输入源", board.sourcesCount)}
                      </div>
                    </div>

                    <div className="src-kpi-divider" />

                    <div className="src-kpi">
                      <div className="src-kpi-label">{tr("聚合后唯一照片")}</div>
                      <div className="src-kpi-value accent-ok">{board.uniqueAssets.toLocaleString()}</div>
                      <div className="src-kpi-sub">
                        {tr("有效留存 {0}", formatPercent1(board.contributionRatePercent))}
                      </div>
                    </div>

                    <div className="src-kpi-divider" />

                    <div className="src-kpi">
                      <div className="src-kpi-label">{tr("额外副本")}</div>
                      {board.deduplicatedItems > 0 && onNavigateDedupe ? (
                        <button
                          type="button"
                          className="src-kpi-value src-kpi-value-btn accent-warn"
                          onClick={() => onNavigateDedupe("", "insights")}
                          title={tr("前往去重清理查看明细")}
                        >
                          {board.deduplicatedItems.toLocaleString()}
                        </button>
                      ) : (
                        <div className={`src-kpi-value ${board.deduplicatedItems > 0 ? "accent-warn" : ""}`}>
                          {board.deduplicatedItems.toLocaleString()}
                        </div>
                      )}
                      <div className="src-kpi-sub">
                        {board.deduplicatedItems > 0 && onNavigateDedupe ? (
                          <button
                            type="button"
                            className="src-kpi-link"
                            onClick={() => onNavigateDedupe("", "insights")}
                          >
                            {tr("查看副本构成")}
                          </button>
                        ) : (
                          tr("额外副本占比 {0}", formatPercent1(board.dedupeRatePercent))
                        )}
                      </div>
                    </div>

                    <div className="src-kpi-divider" />

                    <div className="src-kpi">
                      <div className="src-kpi-label">{tr("输入源结构")}</div>
                      <div className="src-kpi-value">{board.sourcesCount}</div>
                      <div className="src-kpi-sub">
                        {kindBreakdownParts.join(" · ") || tr("只读索引")}
                      </div>
                    </div>
                  </div>

                  {board.segments.length > 0 && (
                    <div className="src-comp-section">
                      <div className="src-comp-head">
                        <span className="src-comp-title">
                          {tr("唯一照片贡献分布")}
                        </span>
                        <span className="src-comp-hint">
                          {highlightedIds.length > 0
                            ? tr("已高亮选中来源 · 再次点击取消")
                            : tr("按各源首次汇入总库的新增占比 · 点击可定位来源")}
                        </span>
                      </div>

                      <div className="src-comp-bar" role="list" aria-label={tr("唯一照片贡献分布")}>
                        {board.segments.map((seg) => {
                          const active =
                            highlightedIds.length > 0 &&
                            seg.sourceIds.some((id) => highlightedIds.includes(id));
                          const dimmed = highlightedIds.length > 0 && !active;
                          return (
                            <button
                              key={seg.id}
                              type="button"
                              className={`src-comp-seg ${active ? "active" : ""} ${dimmed ? "dimmed" : ""}`}
                              style={{
                                flexGrow: Math.max(seg.contributed, 1),
                                background: seg.color,
                              }}
                              title={`${seg.label} · ${tr("新增贡献 +{0}", seg.contributed.toLocaleString())} (${formatPercent1(seg.percent)})`}
                              onClick={() => handleSelectSegment(seg.sourceIds)}
                            />
                          );
                        })}
                      </div>

                      <div className="src-comp-legend">
                        {board.segments.map((seg) => {
                          const active =
                            highlightedIds.length > 0 &&
                            seg.sourceIds.some((id) => highlightedIds.includes(id));
                          return (
                            <button
                              key={seg.id}
                              type="button"
                              className={`src-legend-chip ${active ? "active" : ""}`}
                              onClick={() => handleSelectSegment(seg.sourceIds)}
                              title={tr("新增贡献 +{0}", seg.contributed.toLocaleString())}
                            >
                              <span className="src-legend-dot" style={{ background: seg.color }} />
                              <span className="src-legend-name">{seg.label}</span>
                              <span className="src-legend-pct">{formatPercent1(seg.percent)}</span>
                            </button>
                          );
                        })}
                      </div>
                    </div>
                  )}
                </section>
              </details>
            </>
          )}
        </>
      )}

      {/* ==================== 视图 2：接入配置 ==================== */}
      {view === "config" && (
        <div className="src-config-stack">
          {/* 顶部自动发现本机目录横幅卡 */}
          <section className="src-discover-card">
            <div className="src-discover-left">
              <span className="src-discover-icon" aria-hidden="true">
                <IconFolder size={18} />
              </span>
              <div className="src-discover-text">
                <div className="src-discover-title">{tr("自动发现本机与外接盘照片目录")}</div>
                <div className="src-discover-sub">
                  {discovering
                    ? tr("正在只读探测图片、桌面、下载目录及外接移动硬盘…")
                    : pendingDiscoverCount > 0
                    ? tr("已发现 {0} 个尚未接入的照片目录，支持逐项勾选后一键只读接入", pendingDiscoverCount)
                    : tr("快速探测本机常用目录与已挂载外接硬盘，按需挑选接入")}
                </div>
                {!discovering && pending.length > 0 && (
                  <div className="src-discover-examples">
                    {pending.slice(0, 3).map(candidate => (
                      <span key={candidate.path} title={candidate.path}>{candidate.name || candidate.path}</span>
                    ))}
                    {pending.length > 3 && <span>+{pending.length - 3}</span>}
                  </div>
                )}
              </div>
            </div>
            <button
              type="button"
              className="apple-btn primary compact-btn"
              onClick={onOpenDiscoverModal}
              disabled={!coreOnline}
            >
              {discovering
                ? tr("探测中…")
                : pendingDiscoverCount > 0
                ? tr("查看待接入 ({0})", pendingDiscoverCount)
                : tr("开始探测")}
            </button>
          </section>

          {/* 分组 1：本机与系统图库（2 列对称） */}
          <section className="src-config-group">
            <div className="src-config-group-head">
              <span className="group-header">{tr("本机与系统图库")}</span>
              <span className="src-config-group-sub">
                {tr("优先推荐 · 零上传本机直扫")}
              </span>
            </div>
            <div className="src-config-grid cols-2">
              {CONNECTOR_METAS.filter((c) => c.group === "local").map(renderConfigCard)}
            </div>
          </section>

          {/* 分组 2：云端对象存储与第三方相册（3 列对称） */}
          <section className="src-config-group">
            <div className="src-config-group-head">
              <span className="group-header">{tr("云端存储与第三方相册")}</span>
              <span className="src-config-group-sub">
                {tr("跨设备云端聚合与零下载对齐")}
              </span>
            </div>
            <div className="src-config-grid cols-3">
              {CONNECTOR_METAS.filter((c) => c.group === "cloud").map(renderConfigCard)}
            </div>
          </section>

          <div className="src-config-footnote">
            <IconShield />
            <span>
              {tr("只读保护：接入任何本地目录、苹果相册或云端存储桶都仅读取元数据与哈希指纹，绝不改动或删除原始文件。")}
            </span>
          </div>
        </div>
      )}
    </div>
  );
}
