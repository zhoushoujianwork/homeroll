import "./dedupe.css";
import { CleanupBatches } from "./CleanupBatches";
import { CleanupHistoryRow } from "./CleanupHistoryRow";
import { useMemo, useState, type ReactNode } from "react";
import type {
  CleanupLog,
  DedupeCluster,
  DedupeInsightItem,
  DedupeOverviewResponse,
  LedgerSummary,
  ScanJob,
  SimilarCluster,
  Source,
} from "./api";
import { AdvisorActivity } from "./AdvisorActivity";
import {
  IconCopy,
  IconShield,
  SourceKindIcon,
} from "./icons";
import { sourceIconKind } from "./provenance";
import {
  buildPolicyKeepOverrides,
  computeControlledSelectionStats,
  dedupeCategoryMeta,
  filterExactClustersBySource,
  insightPage,
  type KeepPolicyId,
} from "./dedupePolicy";
import { tr } from "./i18n";

export type DedupeSubView = "exact" | "insights" | "similar" | "discarded" | "history";

export interface DedupeWorkspaceProps {
  subView: DedupeSubView;
  onSubViewChange: (next: DedupeSubView) => void;
  sourceId: string;
  onSourceIdChange: (next: string) => void;
  insightCategory: string;
  onInsightCategoryChange: (next: string) => void;
  onInsightPageChange: (offset: number) => void;
  sources: Source[];
  summary: LedgerSummary | null;
  overview: DedupeOverviewResponse | null;
  overviewLoading: boolean;
  overviewError: string;
  onRetryOverview: () => void;
  exactClusters: DedupeCluster[];
  exactReady: boolean;
  exactPending: boolean;
  exactError?: string;
  onRetryExact: () => void;
  similarClusters: SimilarCluster[];
  similarReady: boolean;
  similarPending: boolean;
  similarError?: string;
  onRetrySimilar: () => void;
  discardedCount: number;
  discardedLoading: boolean;
  onPreviewAllDiscarded: () => void;
  keepOverrides: Record<string, string>;
  onApplyKeepOverrides: (next: Record<string, string>) => void;
  skippedAssetIds: ReadonlySet<string>;
  onToggleSkipAsset: (assetId: string) => void;
  onResetSkippedAssets: () => void;
  cleanupLogs: CleanupLog[];
  onCleanupMarked: (log: CleanupLog) => void;
  onBatchRestore: (ids: string[]) => void;
  onRestoreCleanup: (log: CleanupLog) => void;
  runningCleanupJobs: ScanJob[];
  onCancelJob: (jobId: string) => void;
  advisorJobs: ScanJob[];
  stoppingAdvice: ReadonlySet<string>;
  onCancelAdvisor: (jobId: string) => Promise<boolean>;
  onDismissAdvisor: (jobId: string) => void;
  aiBusy: boolean;
  runningAIAdviseCount: number;
  ollamaBusy: boolean;
  onRunAdvisor: () => void;
  onPreviewExact: (
    filteredClusters: DedupeCluster[],
    skippedIds: ReadonlySet<string>
  ) => void;
  previewBusy?: boolean;
  onInspectInsight: (item: DedupeInsightItem) => void;
  onNavigatePlan: () => void;
  busy: boolean;
  coreOnline: boolean;
  formatBytes: (n: number) => string;
  renderExactGrid: (
    filteredClusters: DedupeCluster[],
    skippedIds: ReadonlySet<string>,
    onToggleSkip: (assetId: string) => void
  ) => ReactNode;
  renderSimilarGrid: () => ReactNode;
  renderDiscardedGrid: () => ReactNode;
}

const INSIGHT_CATEGORIES = [
  "cloud_backed_up",
  "photos_library",
  "cloud_intra_dup",
  "sequence_frames",
  "same_path_overlap",
] as const;

const protectionReason: Record<(typeof INSIGHT_CATEGORIES)[number], string> = {
  cloud_backed_up: "本地与云端都有记录，保留本地副本",
  photos_library: "由「照片」管理，保护图库完整性",
  cloud_intra_dup: "多个云端位置有记录，不删除云端文件",
  sequence_frames: "保留每一帧，避免中断素材序列",
  same_path_overlap: "多个来源指向同一文件，不额外占用空间",
};

export function DedupeWorkspace(props: DedupeWorkspaceProps) {
  const {
    subView,
    onSubViewChange,
    sourceId,
    onSourceIdChange,
    insightCategory,
    onInsightCategoryChange,
    onInsightPageChange,
    sources,
    summary,
    overview,
    overviewLoading,
    overviewError,
    onRetryOverview,
    exactClusters,
    exactReady,
    exactPending,
    exactError,
    onRetryExact,
    similarClusters,
    similarReady,
    similarPending,
    similarError,
    onRetrySimilar,
    discardedCount,
    discardedLoading,
    onPreviewAllDiscarded,
    keepOverrides,
    onApplyKeepOverrides,
    skippedAssetIds,
    onToggleSkipAsset,
    onResetSkippedAssets,
    cleanupLogs,
    onCleanupMarked,
    onRestoreCleanup,
    onBatchRestore,
    runningCleanupJobs,
    onCancelJob,
    advisorJobs,
    stoppingAdvice,
    onCancelAdvisor,
    onDismissAdvisor,
    aiBusy,
    runningAIAdviseCount,
    ollamaBusy,
    onRunAdvisor,
    onPreviewExact,
    previewBusy,
    onInspectInsight,
    onNavigatePlan,
    busy,
    coreOnline,
    formatBytes,
    renderExactGrid,
    renderSimilarGrid,
    renderDiscardedGrid,
  } = props;

  const [policy, setPolicy] = useState<KeepPolicyId>("auto");
  const [policySourceId, setPolicySourceId] = useState<string>("");

  const sourceById = useMemo(() => {
    const map = new Map<string, Source>();
    for (const s of sources) map.set(s.id, s);
    return map;
  }, [sources]);

  // A previous source's response may still be on screen during a refresh.
  const scopedOverview = (overview?.source_id ?? "") === sourceId ? overview : null;
  const breakdown = scopedOverview?.breakdown ?? (sourceId ? null : summary?.dedupe_breakdown);

  const filteredExact = useMemo(
    () => filterExactClustersBySource(exactClusters, sourceId),
    [exactClusters, sourceId]
  );

  const selectionStats = useMemo(
    () =>
      computeControlledSelectionStats(
        filteredExact,
        keepOverrides,
        skippedAssetIds
      ),
    [filteredExact, keepOverrides, skippedAssetIds]
  );

  const categoryCountMap = useMemo(() => {
    const map = new Map<string, { groups: number; extra: number; bytes: number }>();
    for (const c of breakdown?.categories ?? []) {
      map.set(c.key, {
        groups: c.groups,
        extra: c.extra_replicas,
        bytes: c.bytes,
      });
    }
    return map;
  }, [breakdown]);

  const protectedCategories = INSIGHT_CATEGORIES.filter(
    (key) => (categoryCountMap.get(key)?.groups ?? 0) > 0
  );
  const nonActionableTotal = protectedCategories.reduce(
    (sum, key) => sum + (categoryCountMap.get(key)?.groups ?? 0), 0
  );

  const activeSourceName = sourceId ? sourceById.get(sourceId)?.name || "" : "";

  function applyPolicy(nextPolicy: KeepPolicyId, nextTargetSourceId: string) {
    setPolicy(nextPolicy);
    setPolicySourceId(nextTargetSourceId);
    if (filteredExact.length === 0) return;
    if (
      (nextPolicy === "prefer_source" || nextPolicy === "clean_source") &&
      !nextTargetSourceId
    ) {
      return;
    }
    const overrides = buildPolicyKeepOverrides(
      filteredExact,
      nextPolicy,
      nextTargetSourceId
    );
    onApplyKeepOverrides({ ...keepOverrides, ...overrides });
  }

  function handlePolicyChange(nextPolicy: KeepPolicyId) {
    if (nextPolicy === "prefer_source" || nextPolicy === "clean_source") {
      const target = policySourceId || sourceId || sources[0]?.id || "";
      applyPolicy(nextPolicy, target);
      return;
    }
    applyPolicy(nextPolicy, "");
  }

  function openInsightsFor(category: string) {
    onInsightCategoryChange(category);
    onSubViewChange("insights");
  }

  const activeCounts = categoryCountMap.get(insightCategory);
  const page = scopedOverview && !overviewLoading && !overviewError && subView === "insights"
    ? insightPage(scopedOverview, insightCategory) : null;
  const pagination = page && page.total > 0 && (
    <nav className="dd-insight-pages" aria-label={tr("索引明细分页")}>
      <span aria-live="polite">
        {tr("第 {0}–{1} 组，共 {2} 组", (page.offset + 1).toLocaleString(),
          (page.offset + page.count).toLocaleString(), page.total.toLocaleString())}
      </span>
      {!page.supported ? (
        <span>{tr("请更新并重启 RollMori Core 以启用分页。")}</span>
      ) : page.last > 0 && (
        <div>
          <button className="mini-btn" type="button" disabled={!page.offset}
            onClick={() => onInsightPageChange(0)}>{tr("首页")}</button>
          <button className="mini-btn" type="button" disabled={!page.offset}
            onClick={() => onInsightPageChange(Math.max(0, page.offset - page.limit))}>{tr("上一页")}</button>
          <strong>{Math.floor(page.offset / page.limit) + 1} / {page.last / page.limit + 1}</strong>
          <button className="mini-btn" type="button" disabled={page.offset >= page.last}
            onClick={() => onInsightPageChange(Math.min(page.last, page.offset + page.limit))}>{tr("下一页")}</button>
          <button className="mini-btn" type="button" disabled={page.offset >= page.last}
            onClick={() => onInsightPageChange(page.last)}>{tr("末页")}</button>
        </div>
      )}
    </nav>
  );
  const cloudDetails = insightCategory === "cloud_backed_up" || insightCategory === "cloud_intra_dup";
  const activeInsightGuidance = insightCategory
    ? tr(dedupeCategoryMeta(insightCategory).guidance)
    : tr("这些记录仅供核对位置。云端关联不代表备份已验证，估算大小不代表可释放空间。");

  return (
    <div className="page-stack dd-workspace">
      {/* 极简顶部导航栏：仅保留「完全相同 / 画面相似」两个核心视图 + 来源筛选 + 回收站 */}
      <div className="dd-topbar">
        <div
          className="segmented dd-primary-tabs"
          role="tablist"
          aria-label={tr("去重视图切换")}
        >
          <button
            type="button"
            role="tab"
            aria-selected={subView === "exact" || subView === "insights"}
            className={`seg-btn ${subView === "exact" || subView === "insights" ? "active" : ""}`}
            onClick={() => onSubViewChange("exact")}
          >
            <span>{tr("完全相同")}</span>
            {filteredExact.length > 0 && (
              <span className="dd-tab-badge warn">{filteredExact.length.toLocaleString()}</span>
            )}
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={subView === "similar"}
            className={`seg-btn ${subView === "similar" ? "active" : ""}`}
            onClick={() => onSubViewChange("similar")}
          >
            <span>{tr("画面相似")}</span>
            {similarClusters.length > 0 && (
              <span className="dd-tab-badge">{similarClusters.length.toLocaleString()}</span>
            )}
          </button>
          {subView !== "similar" && (discardedCount > 0 || subView === "discarded") && (
            <button
              type="button"
              role="tab"
              aria-selected={subView === "discarded"}
              className={`seg-btn ${subView === "discarded" ? "active" : ""}`}
              onClick={() => onSubViewChange("discarded")}
            >
              <span>{tr("待清理")}</span>
              {discardedCount > 0 && (
                <span className="dd-tab-badge warn">{discardedCount.toLocaleString()}</span>
              )}
            </button>
          )}
        </div>

        {subView !== "similar" && <div className="dd-topbar-right">
          {sources.length > 1 && (
            <select
              className="apple-input dd-source-select"
              aria-label={tr("按输入源筛选重复项")}
              value={sourceId}
              onChange={(e) => onSourceIdChange(e.target.value)}
            >
              <option value="">{tr("全部来源")}</option>
              {sources.map((s) => (
                <option key={s.id} value={s.id}>
                  {s.name}
                </option>
              ))}
            </select>
          )}

          <button
            type="button"
            aria-pressed={subView === "history"}
            className={`mini-btn dd-trash-btn ${subView === "history" ? "active-toggle" : ""}`}
            onClick={() =>
              onSubViewChange(subView === "history" ? "exact" : "history")
            }
          >
            <span>{tr("回收站")}</span>
            {cleanupLogs.length > 0 && (
              <span className="dd-trash-count">{cleanupLogs.length}{cleanupLogs.length === 60 ? '+' : ''}</span>
            )}
          </button>
        </div>}
      </div>

      {/* 后台清理进度（有任务时始终可见） */}
      {runningCleanupJobs.length > 0 && (
        <div className="group-section">
          {runningCleanupJobs.map((job) => {
            const total = job.total_items ?? 0;
            const done = job.processed_items ?? 0;
            const pct = total > 0 ? Math.min(100, Math.round((done / total) * 100)) : 0;
            return (
              <div className="align-job-card" key={job.id}>
                <div className="align-job-top">
                  <div className="job-title-row">
                    <span className="status-dot scanning" />
                    <span className="row-title">
                      {tr("后台清理 ·")} {job.source_name || tr("低占用移入废纸篓")}
                    </span>
                    <span className={`pill ${job.queued ? "warn" : "info"}`}>
                      {job.queued ? tr("排队中") : total > 0 ? `${pct}%` : tr("准备中")}
                    </span>
                  </div>
                  <button
                    className="mini-btn danger"
                    type="button"
                    onClick={() => onCancelJob(job.id)}
                  >
                    {tr("停止清理")}
                  </button>
                </div>
                <div className="align-progress-track">
                  <div
                    className={`align-progress-fill ${job.queued || total === 0 ? "indeterminate" : ""}`}
                    style={{ width: !job.queued && total > 0 ? `${pct}%` : "38%" }}
                  />
                </div>
                <div className="row-sub mono">
                  {tr(
                    "已处理 {0} / {1} · 已移入废纸篓 {2} 份（共 {3}）",
                    done,
                    total,
                    job.trashed_count ?? 0,
                    formatBytes(job.reclaimed_bytes ?? 0)
                  )}
                </div>
                {job.current_file && (
                  <div className="row-sub mono">
                    {tr("当前文件：")}
                    {job.current_file}
                  </div>
                )}
              </div>
            );
          })}
        </div>
      )}

      {/* AI 参谋任务条（仅在运行或有结果时显示） */}
      <AdvisorActivity
        jobs={advisorJobs}
        online={coreOnline}
        stopping={stoppingAdvice}
        cancel={onCancelAdvisor}
        dismiss={onDismissAdvisor}
      />

      {/* ==================== 视图 1：完全相同（核心清理页） ==================== */}
      {subView === "exact" && (
        <>
          {exactError && (
            <div className="dd-error-banner">
              <span>{exactError}</span>
              <button type="button" className="mini-btn" onClick={onRetryExact}>
                {tr("重试")}
              </button>
            </div>
          )}

          {!exactReady && filteredExact.length === 0 ? (
            !exactError && exactPending && (
              <div className="empty-card dd-loading-card">
                <div className="empty-title">{tr("正在检查重复照片…")}</div>
              </div>
            )
          ) : filteredExact.length > 0 ? (
            <>
              {/* 一行清晰的保留策略与清理动作条 */}
              <div className="dd-action-strip">
                <div className="dd-action-summary">
                  <strong>
                    {tr("发现 {0} 组完全相同的照片", selectionStats.activeGroups.toLocaleString())}
                  </strong>
                  <span className="dd-action-sub">
                    {tr(
                      "预计清理 {0} 份 · 共 {1}",
                      selectionStats.trashableCopies.toLocaleString(),
                      formatBytes(selectionStats.reclaimableBytes)
                    )}
                    {selectionStats.skippedGroups > 0 && (
                      <>
                        {" · "}
                        <button
                          type="button"
                          className="dd-inline-link"
                          onClick={onResetSkippedAssets}
                        >
                          {tr("已跳过 {0} 组（恢复）", selectionStats.skippedGroups)}
                        </button>
                      </>
                    )}
                  </span>
                </div>

                <div className="dd-action-controls">
                  <select
                    className="apple-input dd-policy-select"
                    aria-label={tr("批量保留规则")}
                    value={policy}
                    onChange={(e) => handlePolicyChange(e.target.value as KeepPolicyId)}
                    disabled={busy || runningCleanupJobs.length > 0}
                  >
                    <option value="auto">{tr("保留方式：智能默认")}</option>
                    <option value="prefer_source">{tr("保留方式：优先保留指定来源")}</option>
                    <option value="clean_source">{tr("保留方式：优先清理指定来源")}</option>
                    <option value="highest_quality">{tr("保留方式：画质最大优先")}</option>
                    <option value="shortest_path">{tr("保留方式：最浅目录优先")}</option>
                  </select>

                  {(policy === "prefer_source" || policy === "clean_source") &&
                    sources.length > 0 && (
                      <select
                        className="apple-input dd-policy-source-select"
                        aria-label={tr("选择策略目标来源")}
                        value={policySourceId}
                        onChange={(e) => applyPolicy(policy, e.target.value)}
                        disabled={busy || runningCleanupJobs.length > 0}
                      >
                        {sources.map((s) => (
                          <option key={s.id} value={s.id}>
                            {s.name}
                          </option>
                        ))}
                      </select>
                    )}

                  <button
                    type="button"
                    className="apple-btn primary compact-btn"
                    onClick={() => onPreviewExact(filteredExact, skippedAssetIds)}
                    disabled={
                      busy ||
                      Boolean(previewBusy) ||
                      !exactReady ||
                      !coreOnline ||
                      runningCleanupJobs.length > 0 ||
                      selectionStats.activeGroups === 0
                    }
                  >
                    {previewBusy ? tr("正在准备预览…") : tr("预览清理")}
                  </button>
                </div>
              </div>

              <div className="dd-action-sub">
                {tr("每组保留一份。预览时核对路径，确认后才移入废纸篓。清空前可在「回收站」核验后放回。")}
              </div>
              {renderExactGrid(filteredExact, skippedAssetIds, onToggleSkipAsset)}
            </>
          ) : (
            <div className="dd-clean-stack">
              <div className="dd-clean-card">
                <div className="dd-clean-icon">
                  <IconShield />
                </div>
                <div className="dd-clean-title">
                  {sourceId
                    ? tr("「{0}」暂无可清理的完全重复", activeSourceName || tr("当前来源"))
                    : tr("暂无可清理的本地重复文件")}
                </div>
                <p className="dd-clean-desc">
                  {tr("仅检查内容完全相同的本地副本（SHA-256 一致）。相似照片不参与清理。")}
                </p>
                <div className="dd-clean-actions">
                  {sourceId ? (
                    <button
                      type="button"
                      className="apple-btn secondary compact-btn"
                      onClick={() => onSourceIdChange("")}
                    >
                      {tr("查看全部来源")}
                    </button>
                  ) : (
                    <button
                      type="button"
                      className="apple-btn secondary compact-btn"
                      onClick={onNavigatePlan}
                    >
                      {tr("前往归档同步")}
                    </button>
                  )}
                </div>
              </div>

              {overviewError ? (
                <div className="dd-error-banner">
                  <span>{overviewError}</span>
                  <button type="button" className="mini-btn" onClick={onRetryOverview}>
                    {tr("重试")}
                  </button>
                </div>
              ) : overviewLoading && !breakdown ? (
                <div className="dd-list-empty">{tr("正在加载只读索引明细…")}</div>
              ) : nonActionableTotal > 0 && (
                <section className="dd-why-card">
                  <div className="dd-why-header">
                    <strong>{tr("{0} 组多份记录已保留", nonActionableTotal.toLocaleString())}</strong>
                    <button type="button" className="dd-inline-link" onClick={() => openInsightsFor("")}>
                      {tr("查看全部明细")}
                    </button>
                  </div>
                  {protectedCategories.map((key) => {
                    const meta = dedupeCategoryMeta(key);
                    return (
                      <button key={key} type="button" className="dd-why-row" onClick={() => openInsightsFor(key)}>
                        <span className="dd-why-dot" style={{ background: meta.color }} />
                        <span className="dd-why-row-text">
                          <strong>{tr(meta.shortLabel)}</strong>
                          <span>{tr(protectionReason[key])}</span>
                        </span>
                        <span className="dd-why-count">
                          {tr("{0} 组", categoryCountMap.get(key)?.groups.toLocaleString())} ›
                        </span>
                      </button>
                    );
                  })}
                </section>
              )}
            </div>
          )}
        </>
      )}

      {/* ==================== 视图 2：画面相似（并排对比） ==================== */}
      {subView === "similar" && (
        <>
          <div className="dd-action-strip">
            <div className="dd-action-summary">
              <strong>
                {tr("已优选 {0} / {1} 组", similarClusters.filter(group => group.preferred_asset_id).length.toLocaleString(), similarClusters.length.toLocaleString())}
              </strong>
              <span className="dd-action-sub">
                {tr("每组可优选一张，随时改选或取消。所有照片都会保留。")}
              </span>
            </div>
            {similarClusters.length > 0 && (
              <div className="dd-action-controls">
                <button
                  type="button"
                  className="mini-btn"
                  onClick={onRunAdvisor}
                  disabled={aiBusy || runningAIAdviseCount > 0 || ollamaBusy || !coreOnline}
                  title={tr("仅供参考，不会更改保留位置")}
                >
                  {runningAIAdviseCount > 0
                    ? tr("AI 审图中…")
                    : aiBusy
                    ? tr("AI 审图中…")
                    : tr("AI 帮我挑")}
                </button>
              </div>
            )}
          </div>

          {similarError && (
            <div className="dd-error-banner">
              <span>{similarError}</span>
              <button type="button" className="mini-btn" onClick={onRetrySimilar}>
                {tr("重试")}
              </button>
            </div>
          )}

          {!similarReady && similarClusters.length === 0 ? (
            similarPending && (
              <div className="empty-card dd-loading-card">
                <div className="empty-title">{tr("正在分析画面相似照片…")}</div>
              </div>
            )
          ) : similarClusters.length === 0 ? (
            <div className="empty-card">
              <div className="empty-icon">
                <IconCopy />
              </div>
              <div className="empty-title">{tr("没有发现视觉相似照片")}</div>
              <p className="empty-desc">
                {tr("有相似照片时可在这里对比画面、查看文件位置和归档记录。")}
              </p>
            </div>
          ) : (
            renderSimilarGrid()
          )}
        </>
      )}

      {/* ==================== 视图 2.5：待清理队列（仅存在待清理项时显示） ==================== */}
      {subView === "discarded" && (
        <>
          <div className="dd-action-strip">
            <div className="dd-action-summary">
              <strong>
                {tr("已标记 {0} 张待清理照片", discardedCount.toLocaleString())}
              </strong>
              <span className="dd-action-sub">
                {tr("拖选照片可批量取消标记或移入废纸篓。清空前可在「回收站」核验后放回。")}
              </span>
            </div>
            <div className="dd-action-controls">
              <button
                type="button"
                className="apple-btn primary compact-btn"
                onClick={onPreviewAllDiscarded}
                disabled={
                  busy ||
                  !coreOnline ||
                  runningCleanupJobs.length > 0 ||
                  discardedCount === 0
                }
              >
                {tr("全部移入废纸篓…")}
              </button>
            </div>
          </div>

          {discardedLoading && discardedCount === 0 ? (
            <div className="empty-card dd-loading-card">
              <div className="empty-title">{tr("正在加载待清理照片…")}</div>
            </div>
          ) : discardedCount === 0 ? (
            <div className="empty-card">
              <div className="empty-icon">
                <IconShield />
              </div>
              <div className="empty-title">{tr("当前没有待清理照片")}</div>
              <p className="empty-desc">
                {tr("在照片时间轴中拖选照片并标为待清理，即可在此统一移入废纸篓。")}
              </p>
            </div>
          ) : (
            renderDiscardedGrid()
          )}
        </>
      )}

      {/* ==================== 视图 3：按需展开的只读路径明细（下钻页） ==================== */}
      {subView === "insights" && (
        <section className="dd-subpage-card">
          <div className="dd-subpage-head">
            <div className="dd-subpage-title-group">
              <button
                type="button"
                className="mini-btn"
                onClick={() => onSubViewChange("exact")}
              >
                ← {tr("返回")}
              </button>
              <strong>
                {activeSourceName
                  ? tr("{0} · 只读索引明细", activeSourceName)
                  : tr("受保护和云端关联记录")}
              </strong>
            </div>

            <div className="dd-filter-pills" role="group" aria-label={tr("按分类筛选")}>
              <button
                type="button"
                className={`dd-pill-btn ${insightCategory === "" ? "active" : ""}`}
                onClick={() => onInsightCategoryChange("")}
              >
                {tr("全部")}
              </button>
              {INSIGHT_CATEGORIES.map((key) => {
                const cnt = categoryCountMap.get(key)?.groups ?? 0;
                if (cnt === 0 && insightCategory !== key) return null;
                const meta = dedupeCategoryMeta(key);
                return (
                  <button
                    key={key}
                    type="button"
                    className={`dd-pill-btn ${insightCategory === key ? "active" : ""}`}
                    onClick={() => onInsightCategoryChange(key)}
                  >
                    {tr(meta.shortLabel)} ({cnt.toLocaleString()})
                  </button>
                );
              })}
            </div>
          </div>

          <div className="dd-guidance-banner">
            <IconShield />
            <div>
              {page && page.total > 0 && cloudDetails && activeCounts && (
                <div>{tr("额外索引记录 {0} 条 · 估算大小 {1}，不代表可释放空间",
                  activeCounts.extra.toLocaleString(), formatBytes(activeCounts.bytes))}</div>
              )}
              {activeInsightGuidance}
            </div>
          </div>

          {overviewError && (
            <div className="dd-error-banner">
              <span>{overviewError}</span>
              <button type="button" className="mini-btn" onClick={onRetryOverview}>
                {tr("重试")}
              </button>
            </div>
          )}

          {pagination}
          {overviewError ? null : overviewLoading || !scopedOverview ? (
            <div className="dd-list-empty">{tr("正在加载只读索引明细…")}</div>
          ) : (scopedOverview.insights ?? []).length === 0 ? (
            <div className="dd-list-empty">
              {tr("当前筛选条件下暂无受保护或云端关联记录")}
            </div>
          ) : (
            <div className="dd-insight-list">
              {(scopedOverview.insights ?? []).map((item) => {
                const meta = dedupeCategoryMeta(item.category);
                const canonical =
                  item.replicas.find((r) => r.id === item.canonical_replica_id) ??
                  item.replicas[0];
                return (
                  <div className="dd-insight-row" key={`${item.category}:${item.asset_id}`}>
                    <div className="dd-insight-top">
                      <div className="dd-insight-title-group">
                        <span className={`pill ${meta.tone}`}>
                          {tr(meta.shortLabel)}
                        </span>
                        <span className="dd-insight-name" title={item.original_name}>
                          {item.original_name}
                        </span>
                        <span className="dd-insight-meta">
                          {tr("{0} 条记录", item.replica_count)}
                          {item.extra_bytes > 0 && <> · {tr("估算 {0}", formatBytes(item.extra_bytes))}</>}
                        </span>
                      </div>
                      <button
                        type="button"
                        className="mini-btn"
                        disabled={busy || !canonical}
                        onClick={() => onInspectInsight(item)}
                      >
                        {tr("位置与归档")}
                      </button>
                    </div>

                    <div className="dd-insight-replicas">
                      {item.replicas.map((rep) => {
                        const src = sourceById.get(rep.source_id);
                        const iconKind = sourceIconKind(src?.kind, undefined, src?.name);
                        return (
                          <div className="dd-insight-rep" key={rep.id}>
                            <span className="dd-rep-icon" aria-hidden="true">
                              <SourceKindIcon kind={iconKind} size={12} />
                            </span>
                            <span className="dd-rep-source">
                              {src?.name || rep.source_id}
                            </span>
                            {rep.storage_class && rep.storage_class !== "Standard" && (
                              <span className="pill subtle dd-rep-tier">
                                {rep.storage_class}
                              </span>
                            )}
                            <span className="dd-rep-uri mono" title={rep.uri}>
                              {rep.uri}
                            </span>
                          </div>
                        );
                      })}
                    </div>
                  </div>
                );
              })}
            </div>
          )}
          {page && page.last > 0 && page.count > 3 && pagination}
        </section>
      )}

      {/* ==================== 视图 4：回收站（核验后放回原处） ==================== */}
      {subView === "history" && (
        <section className="dd-subpage-card">
          <div className="dd-subpage-head">
            <div className="dd-subpage-title-group">
              <button
                type="button"
                className="mini-btn"
                onClick={() => onSubViewChange("exact")}
              >
                ← {tr("返回")}
              </button>
              <strong>
                {tr("清理历史")}
              </strong>
            </div>
            <span className="dd-subpage-hint">
              {tr("清理默认只移除选中的副本。")}
            </span>
          </div>

          <CleanupBatches logs={cleanupLogs} disabled={busy || runningCleanupJobs.length > 0}
            online={coreOnline} onRestore={onBatchRestore} />
          {cleanupLogs.length === 0 ? (
            <div className="dd-list-empty">
              {tr("暂无清理记录。移入废纸篓的文件会显示在这里，核验后可放回原处。")}
            </div>
          ) : (
            <div className="dd-history-list">
              <strong className="dd-batch-heading">{tr("最近的单项记录（{0}）", cleanupLogs.length)}</strong>
              {cleanupLogs.map((log) => (
                <CleanupHistoryRow key={log.id} log={log} size={formatBytes(log.size_bytes)}
                  disabled={busy || !coreOnline} onRestore={onRestoreCleanup} onMarked={onCleanupMarked} />
              ))}
            </div>
          )}
        </section>
      )}
    </div>
  );
}
