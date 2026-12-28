import "./dedupe.css";
import { useEffect, useMemo, useState, type ReactNode } from "react";
import type {
  CleanupLog,
  DedupeBreakdown,
  DedupeCategorySummary,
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
  buildPolicyKeepOverrides,
  computeControlledSelectionStats,
  dedupeCategoryMeta,
  filterExactClustersBySource,
  type KeepPolicyId,
} from "./dedupePolicy";
import { tr } from "./i18n";
import { IconCopy, IconShield, SourceKindIcon } from "./icons";
import { sourceIconKind } from "./provenance";

export type DedupeSubView = "exact" | "insights" | "similar" | "history";

export interface DedupeWorkspaceProps {
  subView: DedupeSubView;
  onSubViewChange: (next: DedupeSubView) => void;
  sourceId: string;
  onSourceIdChange: (sourceId: string) => void;
  insightCategory: string;
  onInsightCategoryChange: (category: string) => void;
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
  keepOverrides: Record<string, string>;
  onApplyKeepOverrides: (next: Record<string, string>) => void;
  skippedAssetIds: ReadonlySet<string>;
  onToggleSkipAsset: (assetId: string) => void;
  onResetSkippedAssets: () => void;
  cleanupLogs: CleanupLog[];
  onRestoreCleanup: (id: string, name: string) => void;
  runningCleanupJobs: ScanJob[];
  onCancelJob: (jobId: string) => void;
  advisorJobs: ScanJob[];
  stoppingAdvice: ReadonlySet<string>;
  onCancelAdvisor: (id: string) => Promise<boolean>;
  onDismissAdvisor: (id: string) => void;
  aiBusy: boolean;
  runningAIAdviseCount: number;
  ollamaBusy: boolean;
  onRunAdvisor: () => void;
  onPreviewExact: (
    filteredClusters: DedupeCluster[],
    skippedAssetIds: ReadonlySet<string>
  ) => void;
  previewBusy: boolean;
  busy: boolean;
  coreOnline: boolean;
  onNavigatePlan: () => void;
  onInspectInsight: (item: DedupeInsightItem) => void;
  formatBytes: (n: number) => string;
  renderExactGrid: (
    filteredClusters: DedupeCluster[],
    skippedAssetIds: ReadonlySet<string>,
    onToggleSkip: (assetId: string) => void
  ) => ReactNode;
  renderSimilarGrid: () => ReactNode;
}

const INSIGHT_CATEGORY_TABS = [
  { key: "", label: "全部" },
  { key: "cloud_backed_up", label: "跨端备份" },
  { key: "photos_library", label: "苹果图库包" },
  { key: "cloud_intra_dup", label: "云端桶内" },
  { key: "sequence_frames", label: "序列帧" },
  { key: "same_path_overlap", label: "同路径重叠" },
] as const;

const KEEP_POLICY_OPTIONS: Array<{ id: KeepPolicyId; label: string }> = [
  { id: "auto", label: "智能默认" },
  { id: "prefer_source", label: "优先保留某源" },
  { id: "clean_source", label: "优先清理某源" },
  { id: "highest_quality", label: "画质最大优先" },
  { id: "shortest_path", label: "最浅目录优先" },
];

function formatShortTime(iso?: string): string {
  if (!iso) return "";
  return iso.length >= 16 ? iso.slice(5, 16).replace("T", " ") : iso;
}

export function DedupeWorkspace(props: DedupeWorkspaceProps) {
  const {
    subView,
    onSubViewChange,
    sourceId,
    onSourceIdChange,
    insightCategory,
    onInsightCategoryChange,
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
    keepOverrides,
    onApplyKeepOverrides,
    skippedAssetIds,
    onToggleSkipAsset,
    onResetSkippedAssets,
    cleanupLogs,
    onRestoreCleanup,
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
    busy,
    coreOnline,
    onNavigatePlan,
    onInspectInsight,
    formatBytes,
    renderExactGrid,
    renderSimilarGrid,
  } = props;

  const [policy, setPolicy] = useState<KeepPolicyId>("auto");
  const [policySourceId, setPolicySourceId] = useState<string>("");

  const sourceMap = useMemo(() => {
    const map = new Map<string, Source>();
    for (const src of sources) map.set(src.id, src);
    return map;
  }, [sources]);

  const filteredExactClusters = useMemo(
    () => filterExactClustersBySource(exactClusters, sourceId),
    [exactClusters, sourceId]
  );

  // Keep inline policy source valid whenever sources or top source filter changes.
  const effectivePolicySourceId = useMemo(() => {
    if (policySourceId && sourceMap.has(policySourceId)) return policySourceId;
    if (sourceId && sourceMap.has(sourceId)) return sourceId;
    return sources[0]?.id || "";
  }, [policySourceId, sourceId, sourceMap, sources]);

  useEffect(() => {
    if (sourceId && (policy === "prefer_source" || policy === "clean_source")) {
      setPolicySourceId(sourceId);
    }
  }, [sourceId, policy]);

  const effectiveBreakdown: DedupeBreakdown = useMemo(() => {
    if (overview?.breakdown) return overview.breakdown;
    if (!sourceId && summary?.dedupe_breakdown) return summary.dedupe_breakdown;
    const fallbackGroups = exactReady
      ? filteredExactClusters.length
      : summary?.local_duplicate_groups ?? 0;
    const fallbackBytes = exactReady
      ? filteredExactClusters.reduce((acc, c) => acc + (c.reclaimable_bytes || 0), 0)
      : summary?.reclaimable_bytes ?? 0;
    const fallbackCopies = exactReady
      ? filteredExactClusters.reduce((acc, c) => acc + Math.max(0, c.replica_count - 1), 0)
      : 0;
    return {
      total_multi_assets: fallbackGroups,
      total_extra_replicas: fallbackCopies,
      reclaimable_groups: fallbackGroups,
      reclaimable_copies: fallbackCopies,
      reclaimable_bytes: fallbackBytes,
      cloud_backed_groups: 0,
      protected_groups: 0,
      protected_replicas: 0,
      protected_bytes: 0,
      overlap_groups: 0,
      overlap_replicas: 0,
      categories:
        fallbackGroups > 0
          ? [
              {
                key: "reclaimable_local",
                groups: fallbackGroups,
                extra_replicas: fallbackCopies,
                bytes: fallbackBytes,
                actionable: true,
              },
            ]
          : [],
    };
  }, [overview, sourceId, summary, exactReady, filteredExactClusters]);

  const reclaimableGroups = exactReady
    ? filteredExactClusters.length
    : effectiveBreakdown.reclaimable_groups;
  const reclaimableBytes = exactReady && filteredExactClusters.length > 0
    ? filteredExactClusters.reduce((sum, c) => sum + (c.reclaimable_bytes || 0), 0)
    : effectiveBreakdown.reclaimable_bytes;
  const cloudBackedGroups = effectiveBreakdown.cloud_backed_groups;
  const protectedAndOverlapGroups =
    effectiveBreakdown.protected_groups + effectiveBreakdown.overlap_groups;
  const insightsTotalGroups = cloudBackedGroups + protectedAndOverlapGroups;

  const categoryMap = useMemo(() => {
    const map = new Map<string, DedupeCategorySummary>();
    for (const cat of effectiveBreakdown.categories ?? []) {
      map.set(cat.key, cat);
    }
    return map;
  }, [effectiveBreakdown.categories]);

  const nonZeroCategories = useMemo(
    () =>
      (effectiveBreakdown.categories ?? []).filter(
        (cat) => cat.groups > 0 || cat.extra_replicas > 0
      ),
    [effectiveBreakdown.categories]
  );

  const selectionStats = useMemo(
    () =>
      computeControlledSelectionStats(
        filteredExactClusters,
        keepOverrides,
        skippedAssetIds
      ),
    [filteredExactClusters, keepOverrides, skippedAssetIds]
  );

  const visibleInsights = useMemo(
    () =>
      (overview?.insights ?? []).filter(
        (item) => item.category !== "reclaimable_local"
      ),
    [overview?.insights]
  );

  function applyPolicy(nextPolicy: KeepPolicyId, nextTargetSourceId: string) {
    setPolicy(nextPolicy);
    if (nextTargetSourceId) setPolicySourceId(nextTargetSourceId);
    const nextOverrides = buildPolicyKeepOverrides(
      filteredExactClusters,
      nextPolicy,
      nextTargetSourceId
    );
    onApplyKeepOverrides({ ...keepOverrides, ...nextOverrides });
  }

  function handleSelectCategory(key: string) {
    if (key === "reclaimable_local") {
      onSubViewChange("exact");
      return;
    }
    onInsightCategoryChange(key);
    onSubViewChange("insights");
  }

  const showAdvisorButton =
    (subView === "exact" && filteredExactClusters.length > 0) ||
    (subView === "similar" && similarClusters.length > 0);

  const activeGuidanceMeta = insightCategory
    ? dedupeCategoryMeta(insightCategory)
    : null;

  const selectedSourceName = sourceId ? sourceMap.get(sourceId)?.name || "" : "";

  return (
    <div className="page-stack dd-workspace">
      {/* 顶部模式切换与来源筛选栏 */}
      <div className="dd-mode-bar">
        <div
          className="segmented dd-mode-segmented"
          role="tablist"
          aria-label={tr("去重清理视图切换")}
        >
          <button
            type="button"
            role="tab"
            aria-selected={subView === "exact"}
            className={`seg-btn ${subView === "exact" ? "active" : ""}`}
            onClick={() => onSubViewChange("exact")}
          >
            <span>{tr("可清理重复")}</span>
            {reclaimableGroups > 0 && (
              <span className="dd-seg-count warn">{reclaimableGroups}</span>
            )}
          </button>

          <button
            type="button"
            role="tab"
            aria-selected={subView === "insights"}
            className={`seg-btn ${subView === "insights" ? "active" : ""}`}
            onClick={() => onSubViewChange("insights")}
          >
            <span>{tr("受保护与云端")}</span>
            {insightsTotalGroups > 0 && (
              <span className="dd-seg-count">{insightsTotalGroups}</span>
            )}
          </button>

          <button
            type="button"
            role="tab"
            aria-selected={subView === "similar"}
            className={`seg-btn ${subView === "similar" ? "active" : ""}`}
            onClick={() => onSubViewChange("similar")}
          >
            <span>{tr("视觉相似")}</span>
            {similarClusters.length > 0 && (
              <span className="dd-seg-count">{similarClusters.length}</span>
            )}
          </button>

          <button
            type="button"
            role="tab"
            aria-selected={subView === "history"}
            className={`seg-btn ${subView === "history" ? "active" : ""}`}
            onClick={() => onSubViewChange("history")}
          >
            <span>{tr("回收记录")}</span>
            {cleanupLogs.length > 0 && (
              <span className="dd-seg-count">{cleanupLogs.length}</span>
            )}
          </button>
        </div>

        <div className="dd-mode-actions">
          <select
            className="apple-input compact-select dd-source-select"
            aria-label={tr("按来源筛选重复")}
            value={sourceId}
            onChange={(e) => onSourceIdChange(e.target.value)}
          >
            <option value="">{tr("全部来源")}</option>
            {sources.map((src) => (
              <option key={src.id} value={src.id}>
                {src.name}
              </option>
            ))}
          </select>

          {showAdvisorButton && (
            <button
              type="button"
              className="mini-btn"
              onClick={onRunAdvisor}
              disabled={
                aiBusy || runningAIAdviseCount > 0 || ollamaBusy || !coreOnline
              }
              title={tr("仅供参考，不会更改保留位置")}
            >
              {runningAIAdviseCount > 0
                ? tr("AI 后台审图中...")
                : aiBusy
                ? tr("AI 审图中...")
                : tr("AI 参谋审图")}
            </button>
          )}
        </div>
      </div>

      {/* 英雄去重台账总览卡：4 KPI + 多副本构成堆叠条 */}
      <section className="dd-hero-card" aria-label={tr("去重台账总览")}>
        <div className="dd-hero-kpis">
          <button
            type="button"
            className={`dd-kpi ${subView === "exact" ? "active" : ""}`}
            onClick={() => onSubViewChange("exact")}
          >
            <div className="dd-kpi-label">{tr("可清理本地重复")}</div>
            <div
              className={`dd-kpi-value ${reclaimableGroups > 0 ? "accent-warn" : ""}`}
            >
              {reclaimableGroups.toLocaleString()}
              <span className="dd-kpi-unit">{tr("组")}</span>
            </div>
            <div className="dd-kpi-sub">
              {reclaimableBytes > 0
                ? tr("预计释放 {0}", formatBytes(reclaimableBytes))
                : tr("当前本地无待清理副本")}
            </div>
          </button>

          <div className="dd-kpi-divider" />

          <button
            type="button"
            className={`dd-kpi ${
              subView === "insights" && insightCategory === "cloud_backed_up"
                ? "active"
                : ""
            }`}
            onClick={() => {
              onInsightCategoryChange("cloud_backed_up");
              onSubViewChange("insights");
            }}
          >
            <div className="dd-kpi-label">{tr("跨端安全备份")}</div>
            <div
              className={`dd-kpi-value ${cloudBackedGroups > 0 ? "accent-ok" : ""}`}
            >
              {cloudBackedGroups.toLocaleString()}
              <span className="dd-kpi-unit">{tr("组")}</span>
            </div>
            <div className="dd-kpi-sub">{tr("本地与云端双份保护")}</div>
          </button>

          <div className="dd-kpi-divider" />

          <button
            type="button"
            className={`dd-kpi ${
              subView === "insights" && insightCategory !== "cloud_backed_up"
                ? "active"
                : ""
            }`}
            onClick={() => {
              onInsightCategoryChange("");
              onSubViewChange("insights");
            }}
          >
            <div className="dd-kpi-label">{tr("受保护 / 只读重复")}</div>
            <div className="dd-kpi-value">
              {protectedAndOverlapGroups.toLocaleString()}
              <span className="dd-kpi-unit">{tr("组")}</span>
            </div>
            <div className="dd-kpi-sub">{tr("图库包 · 云桶内 · 序列帧")}</div>
          </button>

          <div className="dd-kpi-divider" />

          <button
            type="button"
            className={`dd-kpi ${subView === "history" ? "active" : ""}`}
            onClick={() => onSubViewChange("history")}
          >
            <div className="dd-kpi-label">{tr("可撤回废纸篓")}</div>
            <div className="dd-kpi-value">
              {cleanupLogs.length.toLocaleString()}
              <span className="dd-kpi-unit">{tr("份")}</span>
            </div>
            <div className="dd-kpi-sub">{tr("支持随时一键还原")}</div>
          </button>
        </div>

        {effectiveBreakdown.total_extra_replicas > 0 && nonZeroCategories.length > 0 && (
          <div className="dd-comp-section">
            <div className="dd-comp-head">
              <span className="dd-comp-title">
                {selectedSourceName
                  ? tr("「{0}」多副本构成 · 共 {1} 份冗余", selectedSourceName, effectiveBreakdown.total_extra_replicas.toLocaleString())
                  : tr("全库多副本构成 · 共 {0} 份冗余", effectiveBreakdown.total_extra_replicas.toLocaleString())}
              </span>
              <span className="dd-comp-hint">
                {tr("点击任意分类快速定位明细")}
              </span>
            </div>

            <div className="dd-comp-bar" role="list" aria-label={tr("多副本分类占比")}>
              {nonZeroCategories.map((cat) => {
                const meta = dedupeCategoryMeta(cat.key);
                const isSelected =
                  (cat.key === "reclaimable_local" && subView === "exact") ||
                  (subView === "insights" && insightCategory === cat.key);
                return (
                  <button
                    key={cat.key}
                    type="button"
                    className={`dd-comp-seg ${isSelected ? "active" : ""}`}
                    style={{
                      flexGrow: Math.max(cat.extra_replicas || cat.groups, 1),
                      background: meta.color,
                    }}
                    title={`${tr(meta.label)} · ${tr("{0} 组 · {1} 份", cat.groups.toLocaleString(), cat.extra_replicas.toLocaleString())}${cat.bytes > 0 ? ` · ${formatBytes(cat.bytes)}` : ""}`}
                    onClick={() => handleSelectCategory(cat.key)}
                  />
                );
              })}
            </div>

            <div className="dd-comp-legend">
              {nonZeroCategories.map((cat) => {
                const meta = dedupeCategoryMeta(cat.key);
                const isSelected =
                  (cat.key === "reclaimable_local" && subView === "exact") ||
                  (subView === "insights" && insightCategory === cat.key);
                return (
                  <button
                    key={cat.key}
                    type="button"
                    className={`dd-legend-chip ${isSelected ? "active" : ""}`}
                    onClick={() => handleSelectCategory(cat.key)}
                    title={tr(meta.guidance)}
                  >
                    <span
                      className="dd-legend-dot"
                      style={{ background: meta.color }}
                    />
                    <span className="dd-legend-name">{tr(meta.shortLabel)}</span>
                    <span className="dd-legend-count">
                      {cat.groups.toLocaleString()}
                    </span>
                  </button>
                );
              })}
            </div>
          </div>
        )}
      </section>

      {/* ==================== 视图 1：可清理重复 ==================== */}
      {subView === "exact" && (
        <>
          {runningCleanupJobs.length > 0 && (
            <div className="group-section">
              {runningCleanupJobs.map((job) => {
                const total = job.total_items ?? 0;
                const done = job.processed_items ?? 0;
                const pct =
                  total > 0 ? Math.min(100, Math.round((done / total) * 100)) : 0;
                return (
                  <div className="align-job-card" key={job.id}>
                    <div className="align-job-top">
                      <div className="job-title-row">
                        <span className="status-dot scanning" />
                        <span className="row-title">
                          {tr("后台清理 ·")} {job.source_name || tr("低占用移入废纸篓")}
                        </span>
                        <span className={`pill ${job.queued ? "warn" : "info"}`}>
                          {job.queued
                            ? tr("排队中")
                            : total > 0
                            ? `${pct}%`
                            : tr("准备中")}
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
                        className={`align-progress-fill ${
                          job.queued || total === 0 ? "indeterminate" : ""
                        }`}
                        style={{
                          width: !job.queued && total > 0 ? `${pct}%` : "38%",
                        }}
                      />
                    </div>
                    <div className="row-sub mono">
                      {tr(
                        "已处理 {0} / {1} · 已移入废纸篓 {2} 份（释放 {3}）",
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

          <AdvisorActivity
            jobs={advisorJobs}
            online={coreOnline}
            stopping={stoppingAdvice}
            cancel={onCancelAdvisor}
            dismiss={onDismissAdvisor}
          />

          {exactError && (
            <div className="empty-card dd-state-card">
              <div className="empty-title">{tr("加载重复列表失败")}</div>
              <p className="empty-desc">{exactError}</p>
              <button type="button" className="apple-btn secondary" onClick={onRetryExact}>
                {tr("重试")}
              </button>
            </div>
          )}

          {!exactError && !exactReady && !exactClusters.length ? (
            exactPending && (
              <div className="dd-loading-card" role="status">
                {tr("正在读取可清理重复列表…")}
              </div>
            )
          ) : filteredExactClusters.length > 0 ? (
            <>
              {/* 保留策略与可控批量清理控制条 */}
              <div className="dd-policy-bar">
                <div className="dd-policy-left">
                  <span className="dd-policy-label">{tr("保留策略")}</span>
                  <div
                    className="dd-policy-pills"
                    role="group"
                    aria-label={tr("批量保留策略")}
                  >
                    {KEEP_POLICY_OPTIONS.map((opt) => (
                      <button
                        key={opt.id}
                        type="button"
                        className={`dd-pill-btn ${policy === opt.id ? "active" : ""}`}
                        onClick={() => applyPolicy(opt.id, effectivePolicySourceId)}
                        disabled={busy || runningCleanupJobs.length > 0}
                      >
                        {tr(opt.label)}
                      </button>
                    ))}
                  </div>
                  {(policy === "prefer_source" || policy === "clean_source") &&
                    sources.length > 0 && (
                      <select
                        className="apple-input compact-select dd-policy-source-select"
                        aria-label={tr("选择策略目标来源")}
                        value={effectivePolicySourceId}
                        onChange={(e) => applyPolicy(policy, e.target.value)}
                        disabled={busy || runningCleanupJobs.length > 0}
                      >
                        {sources.map((src) => (
                          <option key={src.id} value={src.id}>
                            {src.name}
                          </option>
                        ))}
                      </select>
                    )}
                </div>

                <div className="dd-policy-right">
                  <div className="dd-selection-summary">
                    <span>
                      {tr(
                        "已选 {0} 组 · 待移走 {1} 份 · 释放 {2}",
                        selectionStats.activeGroups,
                        selectionStats.trashableCopies,
                        formatBytes(selectionStats.reclaimableBytes)
                      )}
                    </span>
                    {selectionStats.skippedGroups > 0 && (
                      <button
                        type="button"
                        className="dd-inline-link"
                        onClick={onResetSkippedAssets}
                      >
                        {tr("已跳过 {0} 组（恢复全部）", selectionStats.skippedGroups)}
                      </button>
                    )}
                  </div>
                  <button
                    type="button"
                    className="apple-btn primary compact-btn"
                    onClick={() =>
                      onPreviewExact(filteredExactClusters, skippedAssetIds)
                    }
                    disabled={
                      busy ||
                      !exactReady ||
                      !coreOnline ||
                      runningCleanupJobs.length > 0 ||
                      selectionStats.activeGroups === 0
                    }
                  >
                    {previewBusy ? tr("正在准备预览…") : tr("预览清理清单")}
                  </button>
                </div>
              </div>

              {renderExactGrid(
                filteredExactClusters,
                skippedAssetIds,
                onToggleSkipAsset
              )}
            </>
          ) : (
            <div className="empty-card dd-empty-card">
              <div className="empty-icon">
                <IconShield />
              </div>
              <div className="empty-title">
                {sourceId
                  ? tr("当前来源下没有可清理的本地重复")
                  : tr("暂无需要清理的本地重复")}
              </div>
              <p className="empty-desc">
                {effectiveBreakdown.total_extra_replicas > 0
                  ? tr(
                      "当前全部 {0} 组多副本均为安全备份或受保护项（跨端备份 {1} 组 · 受保护图库/云端/序列帧 {2} 组），无需清理本地磁盘文件。",
                      effectiveBreakdown.total_multi_assets.toLocaleString(),
                      cloudBackedGroups.toLocaleString(),
                      protectedAndOverlapGroups.toLocaleString()
                    )
                  : tr(
                      "仅列扫描时 SHA-256 一致的本地文件。Apple 照片图库和已识别的序列帧受保护。"
                    )}
              </p>
              <div className="dd-empty-actions">
                {insightsTotalGroups > 0 && (
                  <button
                    type="button"
                    className="apple-btn primary compact-btn"
                    onClick={() => {
                      onInsightCategoryChange("");
                      onSubViewChange("insights");
                    }}
                  >
                    {tr("查看受保护与云端明细")}
                  </button>
                )}
                <button
                  type="button"
                  className="apple-btn secondary compact-btn"
                  onClick={onNavigatePlan}
                >
                  {tr("前往归档同步释放已归档源")}
                </button>
                {sourceId && (
                  <button
                    type="button"
                    className="apple-btn secondary compact-btn"
                    onClick={() => onSourceIdChange("")}
                  >
                    {tr("查看全部来源")}
                  </button>
                )}
              </div>
            </div>
          )}
        </>
      )}

      {/* ==================== 视图 2：受保护与云端 ==================== */}
      {subView === "insights" && (
        <section className="dd-insights-section" aria-label={tr("受保护与云端明细")}>
          <div className="dd-filter-bar">
            <div className="dd-filter-pills" role="group" aria-label={tr("按分类筛选只读明细")}>
              {INSIGHT_CATEGORY_TABS.map((item) => {
                const count =
                  item.key === ""
                    ? insightsTotalGroups
                    : categoryMap.get(item.key)?.groups ?? 0;
                const active = insightCategory === item.key;
                return (
                  <button
                    key={item.key || "all"}
                    type="button"
                    className={`dd-pill-btn ${active ? "active" : ""}`}
                    onClick={() => onInsightCategoryChange(item.key)}
                  >
                    <span>{tr(item.label)}</span>
                    {count > 0 && (
                      <span className="dd-pill-count">{count.toLocaleString()}</span>
                    )}
                  </button>
                );
              })}
            </div>
          </div>

          <div className="dd-guidance-banner">
            <span className="dd-guidance-icon" aria-hidden="true">
              <IconShield />
            </span>
            <div className="dd-guidance-body">
              <div className="dd-guidance-title">
                {activeGuidanceMeta
                  ? tr(activeGuidanceMeta.label)
                  : tr("受保护与云端只读明细")}
              </div>
              <div className="dd-guidance-text">
                {activeGuidanceMeta
                  ? tr(activeGuidanceMeta.guidance)
                  : tr(
                      "这些多副本属于跨端安全备份、苹果相册图库包、云端对象存储或受保护序列帧，默认保持严格只读，不会进入废纸篓清理清单。"
                    )}
              </div>
            </div>
          </div>

          {overviewError ? (
            <div className="empty-card dd-state-card">
              <div className="empty-title">{tr("加载受保护明细失败")}</div>
              <p className="empty-desc">{overviewError}</p>
              <button
                type="button"
                className="apple-btn secondary compact-btn"
                onClick={onRetryOverview}
              >
                {tr("重试")}
              </button>
            </div>
          ) : overviewLoading && visibleInsights.length === 0 ? (
            <div className="dd-loading-card" role="status">
              {tr("正在读取受保护与云端多副本明细…")}
            </div>
          ) : visibleInsights.length === 0 ? (
            <div className="empty-card dd-empty-card">
              <div className="empty-icon">
                <IconCopy />
              </div>
              <div className="empty-title">{tr("当前分类暂无受保护或云端重复")}</div>
              <p className="empty-desc">
                {tr("可切换其他分类或清除来源筛选，查看全库跨端备份与只读重复详情。")}
              </p>
              {(insightCategory || sourceId) && (
                <div className="dd-empty-actions">
                  {insightCategory && (
                    <button
                      type="button"
                      className="apple-btn secondary compact-btn"
                      onClick={() => onInsightCategoryChange("")}
                    >
                      {tr("查看全部受保护分类")}
                    </button>
                  )}
                  {sourceId && (
                    <button
                      type="button"
                      className="apple-btn secondary compact-btn"
                      onClick={() => onSourceIdChange("")}
                    >
                      {tr("查看全部来源")}
                    </button>
                  )}
                </div>
              )}
            </div>
          ) : (
            <div className="dd-insight-list">
              {visibleInsights.map((item) => {
                const meta = dedupeCategoryMeta(item.category);
                const shownReplicas = (item.replicas ?? []).slice(0, 4);
                const hiddenCount = Math.max(0, (item.replicas?.length ?? 0) - shownReplicas.length);
                return (
                  <div className="dd-insight-row" key={`${item.asset_id}-${item.category}`}>
                    <div className="dd-insight-head">
                      <div className="dd-insight-title-wrap">
                        <span
                          className="dd-insight-dot"
                          style={{ background: meta.color }}
                          aria-hidden="true"
                        />
                        <span className="dd-insight-name" title={item.original_name}>
                          {item.original_name}
                        </span>
                        <span className={`pill ${meta.tone}`}>{tr(meta.shortLabel)}</span>
                        <span className="dd-insight-meta">
                          {tr("{0} 份", item.replica_count)}
                          {" · "}
                          {item.extra_bytes > 0
                            ? formatBytes(item.extra_bytes)
                            : tr("不占额外空间")}
                        </span>
                      </div>
                      <button
                        type="button"
                        className="mini-btn"
                        onClick={() => onInspectInsight(item)}
                      >
                        {tr("位置与归档")}
                      </button>
                    </div>

                    {item.reason && (
                      <div className="dd-insight-reason">{item.reason}</div>
                    )}

                    <div className="dd-insight-replicas">
                      {shownReplicas.map((rep) => {
                        const src = sourceMap.get(rep.source_id);
                        const srcName = src?.name || rep.source_id;
                        const iconKind = sourceIconKind(src?.kind, undefined, srcName);
                        return (
                          <div className="dd-insight-replica" key={rep.id}>
                            <span className="dd-replica-source" title={srcName}>
                              <SourceKindIcon kind={iconKind} size={11} />
                              <span className="dd-replica-source-name">{srcName}</span>
                            </span>
                            {rep.storage_class && (
                              <span className="pill subtle dd-storage-pill">
                                {rep.storage_class}
                              </span>
                            )}
                            <span className="dd-insight-uri mono" title={rep.uri}>
                              {rep.uri}
                            </span>
                          </div>
                        );
                      })}
                      {hiddenCount > 0 && (
                        <div className="dd-insight-more">
                          {tr("另有 {0} 份副本，点「位置与归档」查看全部", hiddenCount)}
                        </div>
                      )}
                    </div>
                  </div>
                );
              })}
            </div>
          )}
        </section>
      )}

      {/* ==================== 视图 3：视觉相似 ==================== */}
      {subView === "similar" && (
        <>
          <div className="dd-similar-banner">
            <div className="dd-similar-banner-left">
              <strong>{tr("{0} 组视觉相似", similarClusters.length)}</strong>
              <span className="pill info">{tr("只读对比 · 人工核对位置与归档")}</span>
              <span className="muted">
                {tr("与参考图的距离为 0–64，越小越像。即使为 0，也可能是不同照片。")}
              </span>
            </div>
          </div>

          <AdvisorActivity
            jobs={advisorJobs}
            online={coreOnline}
            stopping={stoppingAdvice}
            cancel={onCancelAdvisor}
            dismiss={onDismissAdvisor}
          />

          {similarError ? (
            <div className="empty-card dd-state-card">
              <div className="empty-title">{tr("加载视觉相似列表失败")}</div>
              <p className="empty-desc">{similarError}</p>
              <button
                type="button"
                className="apple-btn secondary compact-btn"
                onClick={onRetrySimilar}
              >
                {tr("重试")}
              </button>
            </div>
          ) : !similarReady && !similarClusters.length ? (
            similarPending && (
              <div className="dd-loading-card" role="status">
                {tr("正在计算视觉相似照片组…")}
              </div>
            )
          ) : (
            renderSimilarGrid()
          )}
        </>
      )}

      {/* ==================== 视图 4：回收记录 ==================== */}
      {subView === "history" && (
        <section className="dd-history-section" aria-label={tr("回收记录与一键还原")}>
          {cleanupLogs.length === 0 ? (
            <div className="empty-card dd-empty-card">
              <div className="empty-icon">
                <IconShield />
              </div>
              <div className="empty-title">{tr("废纸篓暂无可恢复记录")}</div>
              <p className="empty-desc">
                {tr(
                  "通过「去重清理」或「归档同步」安全移入废纸篓的文件都会记录在这里，清空废纸篓前可随时一键还原到原位置。"
                )}
              </p>
            </div>
          ) : (
            <div className="dd-history-card">
              <div className="dd-history-head">
                <span className="dd-history-title">
                  {tr("最近移入废纸篓 ({0}) · 支持随时一键还原", cleanupLogs.length)}
                </span>
                <span className="dd-history-note">
                  {tr("可逆废纸篓保护 · 绝不直接永久删除")}
                </span>
              </div>
              <div className="dd-history-list">
                {cleanupLogs.map((log) => (
                  <div className="dd-history-row" key={log.id}>
                    <div className="dd-history-main">
                      <div className="dd-history-top">
                        <span className="dd-history-name" title={log.original_name}>
                          {log.original_name}
                        </span>
                        <span className="dd-history-size mono">
                          {formatBytes(log.size_bytes)}
                        </span>
                        {log.reason && (
                          <span className="pill subtle">{log.reason}</span>
                        )}
                        {log.created_at && (
                          <span className="dd-history-time mono">
                            {formatShortTime(log.created_at)}
                          </span>
                        )}
                      </div>
                      <div className="dd-history-path mono" title={log.original_uri}>
                        {tr("原路径：")}
                        {log.original_uri}
                      </div>
                    </div>
                    <button
                      type="button"
                      className="mini-btn primary-lite"
                      onClick={() => onRestoreCleanup(log.id, log.original_name)}
                      disabled={busy || !coreOnline}
                    >
                      {tr("恢复原处")}
                    </button>
                  </div>
                ))}
              </div>
            </div>
          )}
        </section>
      )}
    </div>
  );
}
