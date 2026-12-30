import { onOptionsCleared, savedNumber, saveOption } from "./rememberedOptions";
import { useEffect, useState } from "react";
import {
  api,
  type ArchiveCloud,
  type CloudPreviewStatus,
  type CloudTierRule,
  type LifecycleStorageClass,
  type S3LifecycleInspectResult,
  type S3LifecyclePreviewResult,
  type ScanJob,
} from "./api";
import { cloudKey, formatBytes, formatBudgetBytes, hasCloud, hasKeys, normalizedCloud } from "./archive";
import type { ArchiveState } from "./useArchive";
import { tr } from "./i18n";
import { IconRefresh } from "./icons";
import {
  budgetBytesToMB,
  CLOUD_PREVIEW_BUDGET_MB_OPTIONS,
  cloudPreviewBudgetPercent,
} from "./cloudPreview";
import {
  archivePrefixForCloud,
  COST_ESTIMATE_GB_PRESETS,
  defaultStorageClassLabel,
  defaultStorageClassShortLabel,
  estimateLifecycleCost,
  extractLifecycleCoverage,
  formatCNY,
  isPresetDays,
  LIFECYCLE_DAY_PRESETS,
  LIFECYCLE_MIN_DAYS,
  LIFECYCLE_PRESETS,
  LIFECYCLE_STORAGE_CLASSES,
  lifecycleDayPresetLabel,
  lifecycleStorageClassOptionLabel,
  nextSuggestedRule,
  rulesMatchPreset,
  s3LifecycleErrorMessage,
  thumbsPrefixForCloud,
  validateLifecycleRules,
} from "./s3Lifecycle";
import "./cloudPreview.css";
import "./storageCards.css";
import { useStorageHint } from "./useStorageHint";

function tierSchedule(rules: CloudTierRule[]) {
  const names = {
    IA: tr("低频"),
    Archive: tr("归档"),
    ColdArchive: tr("冷归档"),
    DeepColdArchive: tr("深度冷归档"),
  };
  return rules.map(({ after_days, storage_class }) => {
    const duration = after_days % 365 === 0 ? tr("{0} 年", after_days / 365) : tr("{0} 天", after_days);
    return tr("{0}转{1}", duration, names[storage_class]);
  }).join("  →  ");
}

interface S3LifecyclePanelProps {
  state: ArchiveState;
  online: boolean;
  disabled: boolean;
  vaultReady?: boolean;
  defaultOpen?: boolean;
  cloudPreviewStatus: CloudPreviewStatus | null;
  warmupJob?: ScanJob | null;
  onRefreshPreviewStatus: () => void | Promise<void>;
  onUpdatePreviewSettings: (payload: {
    enabled: boolean;
    budget_mb?: number;
    access_key_id?: string;
    secret_access_key?: string;
  }) => Promise<CloudPreviewStatus | null>;
  onStartWarmup: (payload: {
    mode: "local_only" | "standard_cloud";
    budget_mb?: number;
  }) => Promise<void>;
  onCancelJob?: (jobId: string) => Promise<boolean>;
  notify?: (message: string) => void;
}

export function S3LifecyclePanel({
  state,
  online,
  disabled,
  vaultReady = false,
  defaultOpen = false,
  cloudPreviewStatus,
  warmupJob,
  onRefreshPreviewStatus,
  onUpdatePreviewSettings,
  onStartWarmup,
  onCancelJob,
  notify,
}: S3LifecyclePanelProps) {
  const { draft, keys, changeCloud } = state;
  const cloud = draft.cloud;
  const [expanded, setExpanded] = useState(defaultOpen);
  const [phase, setPhase] = useState<"idle" | "inspecting" | "previewing" | "applying" | "preview_settings" | "warmup">("idle");
  const [inspectResult, setInspectResult] = useState<S3LifecycleInspectResult | null>(null);
  const [lifecyclePreview, setLifecyclePreview] = useState<S3LifecyclePreviewResult | null>(null);
  const [error, setError] = useState("");
  const [initialGB] = useState(() => savedNumber("capacity", COST_ESTIMATE_GB_PRESETS));
  const [estimateGB, setEstimateGB] = useState(initialGB ?? 500);
  const [rememberGB, setRememberGB] = useState(initialGB !== undefined);

  useEffect(() => onOptionsCleared(() => { setRememberGB(false); setEstimateGB(500); }), []);

  function rememberCapacity(value?: number) {
    if (saveOption("capacity", value)) setRememberGB(value !== undefined);
    else notify?.(tr("无法保存偏好设置，更改仅在本次使用期间生效。"));
  }
  const [budgetMb, setBudgetMb] = useState<number>(() => budgetBytesToMB(cloudPreviewStatus?.budget_bytes));

  useEffect(() => {
    if (defaultOpen) setExpanded(true);
  }, [defaultOpen]);

  useEffect(() => {
    if (cloudPreviewStatus?.budget_bytes) {
      setBudgetMb(budgetBytesToMB(cloudPreviewStatus.budget_bytes));
    }
  }, [cloudPreviewStatus?.budget_bytes]);

  const destinationKey = cloudKey(cloud);
  useEffect(() => {
    setInspectResult(null);
    setLifecyclePreview(null);
    setError("");
  }, [destinationKey]);

  const rules: CloudTierRule[] = cloud.lifecycle_rules ?? [];
  const requireLocalPreview = cloud.require_local_preview ?? true;
  const uploadStandardThumb = cloud.upload_standard_thumbnail ?? true;
  const defaultStorageClass = cloud.default_storage_class || "Standard";
  const cloudReady = hasCloud(cloud);
  const hasSessionKeys = hasKeys(keys);
  const keysReady = hasSessionKeys || Boolean(vaultReady);
  const validation = validateLifecycleRules(rules, { requireAtLeastOne: false });
  const previewValidation = validateLifecycleRules(rules, { requireAtLeastOne: true });
  const archivePrefix = archivePrefixForCloud(cloud);
  const thumbsPrefix = thumbsPrefixForCloud(cloud);
  const busy = disabled || !online || phase !== "idle";
  const warmupRunning = warmupJob?.status === "running";
  const inspectCoverage = extractLifecycleCoverage(inspectResult);
  const previewCoverage = extractLifecycleCoverage(lifecyclePreview);
  const previewEnabled = Boolean(cloudPreviewStatus?.enabled);
  const previewPct = cloudPreviewBudgetPercent(cloudPreviewStatus);

  function setRules(next: CloudTierRule[]) {
    setLifecyclePreview(null);
    setError("");
    changeCloud({ lifecycle_rules: next });
  }

  function updateRule(index: number, patch: Partial<CloudTierRule>) {
    const next = rules.map((r, idx) => (idx === index ? { ...r, ...patch } : r));
    setRules(next);
  }

  function removeRule(index: number) {
    setRules(rules.filter((_, idx) => idx !== index));
  }

  function addRule() {
    const next = nextSuggestedRule(rules);
    if (next) setRules([...rules, next]);
  }

  async function handleInspect() {
    if (!cloudReady || busy) return;
    setPhase("inspecting");
    setError("");
    try {
      const normalized = normalizedCloud(cloud);
      const res = await api.inspectS3Lifecycle({
        endpoint: normalized.endpoint,
        region: normalized.region,
        bucket: normalized.bucket,
        prefix: normalized.prefix,
        path_style: normalized.path_style,
        ...(hasSessionKeys
          ? {
              access_key_id: keys.access_key_id.trim(),
              secret_access_key: keys.secret_access_key.trim(),
            }
          : {}),
      });
      setInspectResult(res);
    } catch (err) {
      setError(s3LifecycleErrorMessage(err));
    } finally {
      setPhase("idle");
    }
  }

  async function handlePreviewLifecycle() {
    if (!cloudReady || !keysReady || !previewValidation.valid || busy) return;
    setPhase("previewing");
    setError("");
    setLifecyclePreview(null);
    try {
      const normalized = normalizedCloud(cloud);
      const res = await api.previewS3Lifecycle({
        endpoint: normalized.endpoint,
        region: normalized.region,
        bucket: normalized.bucket,
        prefix: normalized.prefix,
        path_style: normalized.path_style,
        access_key_id: hasSessionKeys ? keys.access_key_id.trim() : "",
        secret_access_key: hasSessionKeys ? keys.secret_access_key.trim() : "",
        rules,
        require_local_preview: requireLocalPreview,
      });
      setLifecyclePreview(res);
    } catch (err) {
      setError(s3LifecycleErrorMessage(err));
    } finally {
      setPhase("idle");
    }
  }

  async function handleApplyLifecycle() {
    if (!lifecyclePreview?.preview_id || lifecyclePreview.blocked_by_missing_local_preview || !keysReady || busy) {
      return;
    }
    setPhase("applying");
    setError("");
    try {
      const res = await api.applyS3Lifecycle({
        preview_id: lifecyclePreview.preview_id,
        confirm: true,
        access_key_id: hasSessionKeys ? keys.access_key_id.trim() : "",
        secret_access_key: hasSessionKeys ? keys.secret_access_key.trim() : "",
      });
      setLifecyclePreview(null);
      notify?.(
        tr(
          "已写入 OSS 生命周期规则（共 {0} 个沉降阶段，保留桶内其他规则 {1} 条）",
          res.rules_applied ?? rules.length,
          res.preserved_rule_count ?? 0
        )
      );
      void handleInspect();
    } catch (err) {
      setError(s3LifecycleErrorMessage(err));
    } finally {
      setPhase("idle");
    }
  }

  async function handleWarmup(mode: "local_only" | "standard_cloud") {
    if (busy || warmupRunning) return;
    setPhase("warmup");
    setError("");
    try {
      await onStartWarmup({ mode, budget_mb: budgetMb });
    } catch (err) {
      setError(s3LifecycleErrorMessage(err));
    } finally {
      setPhase("idle");
    }
  }

  async function handleTogglePreview(nextEnabled: boolean, nextBudgetMb = budgetMb) {
    if (busy) return;
    setPhase("preview_settings");
    setError("");
    try {
      await onUpdatePreviewSettings({
        enabled: nextEnabled,
        budget_mb: nextBudgetMb,
        ...(hasSessionKeys
          ? {
              access_key_id: keys.access_key_id.trim(),
              secret_access_key: keys.secret_access_key.trim(),
            }
          : {}),
      });
      await onRefreshPreviewStatus();
    } catch (err) {
      setError(s3LifecycleErrorMessage(err));
    } finally {
      setPhase("idle");
    }
  }

  const { trigger, tooltip } = useStorageHint();
  const estimateNote = tr("按原片全部转入最后一层估算。解冻、取回、流量和缩略图另计。");
  const minimumNote = tr("最低计量时长提示：低频 IA 30 天 · 归档 60 天 · 冷归档与深度冷归档 180 天，提前删除或转存可能产生不足期费用。");
  const ruleScope = tr(
    "规则仅作用于 {0}/ 原片目录，永不影响标准层缩略图目录 {1}/，且自动保留桶内其他非 RollMori 规则。",
    archivePrefix,
    thumbsPrefix
  );
  const est = estimateLifecycleCost(estimateGB, rules, defaultStorageClass, uploadStandardThumb);
  const costBreakdown = (
    <div className="s3-cost-box">
      <div className="s3-cost-head">
        <strong>{tr("费用估算对比（阿里云中国内地按量参考价）")}</strong>
      </div>
      <div className="s3-cost-grid">
        <div className="s3-cost-item">
          <span>{tr("全标准存储参考费")}</span>
          <strong>{tr("约 {0}/月", formatCNY(est.standardMonthlyCNY))}</strong>
          <small>{tr("约 {0}/年", formatCNY(est.standardYearlyCNY))}</small>
        </div>
        <div className="s3-cost-item highlight">
          <span>{tr("按当前策略沉降后（{0}）", defaultStorageClassShortLabel(est.targetClass))}</span>
          <strong>{tr("约 {0}/月", formatCNY(est.steadyMonthlyCNY))}</strong>
          <small>
            {est.savingsPercent > 0
              ? tr("每年省约 {0}（省 {1}%）", formatCNY(est.yearlySavingsCNY), est.savingsPercent)
              : tr("当前保持标准存储")}
          </small>
        </div>
        <div className="s3-cost-item">
          <span>{tr("标准层缩略图额外费")}</span>
          <strong>{uploadStandardThumb ? tr("约 {0}/月", formatCNY(est.thumbMonthlyCNY)) : tr("未开启")}</strong>
          <small>{uploadStandardThumb ? tr("跨设备秒开 · 0 解冻费") : tr("仅本机磁盘缓存预览")}</small>
        </div>
      </div>
      <div className="row-sub">
        {tr("按标准 ¥0.12 / 低频 ¥0.08 / 归档 ¥0.015 / 冷归档 ¥0.008 / 深度冷归档 ¥0.0075 元/GB/月估算，不含偶发解冻取回与外网流量费；后台绝不会自动解冻冷归档文件。")}
      </div>
    </div>
  );
  const selectedPreset = LIFECYCLE_PRESETS.find(preset => rulesMatchPreset(rules, preset));
  const summaryBits = [
    defaultStorageClassShortLabel(cloud.default_storage_class),
    selectedPreset?.title() ?? (rules.length > 0 ? tr("{0} 阶段沉降", rules.length) : tr("未设沉降")),
    previewEnabled ? tr("按需预览已开") : tr("0 流量模式"),
  ].join(" · ");

  const warmupTotal = warmupJob?.total_items ?? 0;
  const warmupDone = warmupJob?.processed_items ?? 0;
  const warmupPct = warmupTotal > 0 ? Math.min(100, Math.round((warmupDone / warmupTotal) * 100)) : 0;

  return (
    <div className="s3-lifecycle-panel">
      {expanded && tooltip}
      <button
        type="button"
        className="archive-disclosure s3-lifecycle-disclosure"
        aria-expanded={expanded}
        onClick={() => setExpanded(!expanded)}
      >
        <span>{tr("云端存储方案")}</span>
        <small>{summaryBits}</small>
        <span aria-hidden>{expanded ? "⌃" : "⌄"}</span>
      </button>

      {expanded && (
        <div className="s3-lifecycle-body">
          <section className="s3-lifecycle-section s3-storage-plans">
            <div className="s3-lifecycle-section-head">
              <div>
                <strong>{tr("估算容量")}</strong>
                <button type="button" className="storage-cost-help" {...trigger("cost", costBreakdown, true)}>
                  {tr("费用明细")}
                </button>
              </div>
              <div className="s3-cost-sizes" role="group" aria-label={tr("估算容量")}>
                {COST_ESTIMATE_GB_PRESETS.map((gb) => (
                  <button
                    key={gb}
                    {...trigger(`capacity-${gb}`, estimateNote)}
                    type="button"
                    className={`s3-cost-size-btn ${estimateGB === gb ? "active" : ""}`}
                    aria-pressed={estimateGB === gb}
                    onClick={() => { setEstimateGB(gb); if (rememberGB) rememberCapacity(gb); }}
                  >
                    {gb >= 1000 ? `${gb / 1000} TB` : `${gb} GB`}
                  </button>
                ))}
                <label className="archive-check">
                  <input type="checkbox" checked={rememberGB}
                    onChange={event => rememberCapacity(event.target.checked ? estimateGB : undefined)} />
                  {tr("记住容量")}
                </label>
              </div>
            </div>
            <div className="s3-preset-grid" role="group" aria-label={tr("云端存储方案")}>
              {LIFECYCLE_PRESETS.map((preset) => {
                const active = selectedPreset === preset;
                const cost = estimateLifecycleCost(estimateGB, preset.rules, defaultStorageClass, uploadStandardThumb);
                return (
                  <button
                    key={preset.id}
                    {...trigger(preset.id, <>
                      <span className="storage-price">
                        <strong>{tr("约 {0}/月", formatCNY(cost.steadyMonthlyCNY))}</strong>
                        <span>{cost.targetClass === "DeepColdArchive" ? tr("取回等待最长") :
                          cost.targetClass === "ColdArchive" ? tr("取回较慢") : tr("取回需解冻")}</span>
                      </span>
                      <div>{estimateNote}</div>
                      <div>{validateLifecycleRules(preset.rules, { requireAtLeastOne: true }).warnings.join(" ")}</div>
                      <div>{tr("选择方案后，需预览并确认才会修改云端规则。")}</div>
                    </>)}
                    type="button"
                    disabled={busy}
                    aria-pressed={active}
                    className={`s3-preset-card ${active ? "active" : ""}`}
                    onClick={() => setRules(preset.rules.map((rule) => ({ ...rule })))}
                  >
                    <span className="s3-preset-card-top">
                      <strong>{preset.title()}</strong>
                      <span className="storage-check" aria-hidden>{active && "✓"}</span>
                    </span>
                    <span className="s3-preset-card-sub">{tierSchedule(preset.rules)}</span>
                  </button>
                );
              })}
            </div>
            <details className="storage-fold">
              <summary {...trigger("tiers", validation.warnings.join(" ") || minimumNote)}>
                {tr("自定义分层")}
                <span>{selectedPreset?.title() ?? (rules.length ? tierSchedule(rules) : tr("未设沉降"))}</span>
              </summary>
              <div className="storage-options">
                <button
                  type="button"
                  className="mini-btn"
                  disabled={busy || !nextSuggestedRule(rules)}
                  onClick={addRule}
                >
                  {tr("+ 添加阶段")}
                </button>
                {rules.length === 0 ? (
                  <div className="s3-empty-rules">
                    {tr("尚未配置自动沉降阶段。可点击上方预设方案或「+ 添加阶段」自定义年限规则。")}
                  </div>
                ) : (
                  <div className="s3-rule-list">
                    {rules.map((rule, idx) => {
                      const minDays = LIFECYCLE_MIN_DAYS[rule.storage_class];
                      const stageNote = tr("第 {0} 阶段目标 {1} 最低计量时长为 {2} 天，提前删除或再次转存可能产生不足期费用。", idx + 1, rule.storage_class, minDays);
                      const presetSelected = isPresetDays(rule.after_days) ? String(rule.after_days) : "custom";
                      return (
                        <div className="s3-rule-row" key={idx}>
                          <span className="s3-rule-index">#{idx + 1}</span>
                          <span className="s3-rule-label">{tr("超过")}</span>
                          <select
                            {...trigger(`days-${idx}`, stageNote)}
                            className="apple-input s3-rule-days-select"
                            aria-label={tr("沉降等待年限")}
                            value={presetSelected}
                            onChange={(e) => {
                              const val = e.target.value;
                              if (val === "custom") {
                                updateRule(idx, { after_days: isPresetDays(rule.after_days) ? rule.after_days + 1 : rule.after_days });
                              } else {
                                updateRule(idx, { after_days: Number(val) });
                              }
                            }}
                          >
                            {LIFECYCLE_DAY_PRESETS.map((d) => (
                              <option key={d} value={String(d)}>
                                {lifecycleDayPresetLabel(d)}
                              </option>
                            ))}
                            <option value="custom">{tr("自定义天数")}</option>
                          </select>
                          {presetSelected === "custom" && (
                            <label className="s3-rule-custom-days">
                              <input
                                type="number"
                                min={1}
                                max={36500}
                                {...trigger(`custom-${idx}`, stageNote)}
                                className="apple-input s3-rule-days-input"
                                aria-label={tr("自定义天数")}
                                value={rule.after_days}
                                onChange={(e) =>
                                  updateRule(idx, {
                                    after_days: Math.max(1, Math.round(Number(e.target.value) || 0)),
                                  })
                                }
                              />
                              <span>{tr("天")}</span>
                            </label>
                          )}
                          <span className="s3-rule-arrow" aria-hidden>→</span>
                          <select
                            {...trigger(`tier-${idx}`, stageNote)}
                            className="apple-input s3-rule-class-select"
                            aria-label={tr("目标存储类型")}
                            value={rule.storage_class}
                            onChange={(e) =>
                              updateRule(idx, {
                                storage_class: e.target.value as LifecycleStorageClass,
                              })
                            }
                          >
                            {LIFECYCLE_STORAGE_CLASSES.map((cls) => (
                              <option key={cls} value={cls}>
                                {lifecycleStorageClassOptionLabel(cls)}
                              </option>
                            ))}
                          </select>
                          <button
                            type="button"
                            className="mini-btn s3-rule-del"
                            aria-label={tr("删除阶段")}
                            title={tr("删除阶段")}
                            onClick={() => removeRule(idx)}
                          >
                            ✕
                          </button>
                        </div>
                      );
                    })}
                  </div>
                )}
              </div>
            </details>
            <details className="storage-fold">
              <summary>
                {tr("上传与本地预览")}
                <span>{defaultStorageClassShortLabel(defaultStorageClass)}</span>
              </summary>
              <div className="storage-options">
                <div className="s3-lifecycle-row">
                  <div className="row-main">
                    <label className="row-title" htmlFor="s3-default-storage-class">
                      {tr("默认写入存储类型")}
                    </label>
                  </div>
                  <select
                    {...trigger("upload", defaultStorageClass === "auto_by_age"
                      ? tr("上传时按照片拍摄年份自动落入所选规则对应的冷热层级。")
                      : tr("新上传原片写入 OSS 时使用的默认存储类型。"))}
                    id="s3-default-storage-class"
                    className="apple-input s3-lifecycle-select"
                    value={defaultStorageClass}
                    onChange={(e) => {
                      const val = e.target.value as ArchiveCloud["default_storage_class"];
                      changeCloud({ default_storage_class: val === "Standard" ? "Standard" : val });
                    }}
                  >
                    <option value="Standard">{defaultStorageClassLabel("Standard")}</option>
                    <option value="auto_by_age">{defaultStorageClassLabel("auto_by_age")}</option>
                    <option value="IA">{defaultStorageClassLabel("IA")}</option>
                    <option value="Archive">{defaultStorageClassLabel("Archive")}</option>
                    <option value="ColdArchive">{defaultStorageClassLabel("ColdArchive")}</option>
                    <option value="DeepColdArchive">{defaultStorageClassLabel("DeepColdArchive")}</option>
                  </select>
                </div>

                <div className="s3-lifecycle-checks">
                  <label className="archive-check">
                    <input
                      type="checkbox"
                      checked={requireLocalPreview}
                      onChange={(e) => {
                        setLifecyclePreview(null);
                        changeCloud({ require_local_preview: e.target.checked });
                      }}
                    />
                    <span>{tr("归档沉降前强制保留本地低清预览（~35 KB/张，避免日后解冻查图）")}</span>
                  </label>
                  <label className="archive-check">
                    <input
                      type="checkbox"
                      checked={uploadStandardThumb}
                      onChange={(e) => changeCloud({ upload_standard_thumbnail: e.target.checked })}
                    />
                    <span>{tr("同时上传标准层云端缩略图（homeroll-thumbs/，跨设备 0 解冻秒开）")}</span>
                  </label>
                </div>

                <div className="s3-lifecycle-warmup-bar">
                  <button
                    type="button"
                    className="apple-btn secondary"
                    disabled={busy || warmupRunning}
                    onClick={() => void handleWarmup("local_only")}
                  >
                    {warmupRunning
                      ? tr("正在预热低清预览…")
                      : tr("为待归档照片生成本地低清预览（0 云端流量）")}
                  </button>
                  {cloudPreviewStatus && (
                    <span className="row-sub">
                      {tr(
                        "已缓存 {0} 张 · 占用 {1}",
                        cloudPreviewStatus.local_cache_count || 0,
                        formatBytes(cloudPreviewStatus.local_cache_bytes || 0)
                      )}
                    </span>
                  )}
                </div>

                {warmupRunning && warmupJob && (
                  <div className="s3-warmup-progress">
                    <div className="group-header-row">
                      <span className="row-sub">
                        {tr("正在生成本地低清预览：{0} / {1}", warmupDone, warmupTotal || "…")}
                      </span>
                      <div className="s3-warmup-progress-right">
                        {warmupTotal > 0 && <span className="pill info">{warmupPct}%</span>}
                        {onCancelJob && (
                          <button
                            type="button"
                            className="mini-btn danger"
                            onClick={() => void onCancelJob(warmupJob.id)}
                          >
                            {tr("停止")}
                          </button>
                        )}
                      </div>
                    </div>
                    <div className="s3-progress-track">
                      <div
                        className={`s3-progress-fill ${warmupTotal === 0 ? "indeterminate" : ""}`}
                        style={{ width: warmupTotal > 0 ? `${warmupPct}%` : "40%" }}
                      />
                    </div>
                  </div>
                )}
              </div>
            </details>
            {validation.errors.length > 0 && (
              <div role="alert" className="archive-warning">
                {validation.errors.join(" ")}
              </div>
            )}
            <div className="s3-lifecycle-actions">
              <button
                type="button"
                className="apple-btn secondary"
                disabled={busy || !cloudReady}
                title={!cloudReady ? tr("请先选择对象存储输入源") : undefined}
                {...(cloudReady && trigger("inspect", ruleScope))}
                onClick={() => void handleInspect()}
              >
                <span className={phase === "inspecting" ? "s3-spin" : undefined} aria-hidden>
                  <IconRefresh />
                </span>
                <span>
                  {phase === "inspecting"
                    ? tr("正在检查桶生命周期…")
                    : tr("检查云端规则与预览")}
                </span>
              </button>
              <button
                type="button"
                className="apple-btn primary"
                disabled={busy || !cloudReady || !keysReady || !previewValidation.valid}
                title={
                  !cloudReady || !keysReady
                    ? tr("请在输入源配置对象存储密钥")
                    : !previewValidation.valid
                    ? previewValidation.errors[0]
                    : undefined
                }
                {...(cloudReady && keysReady && previewValidation.valid && trigger("preview", ruleScope))}
                onClick={() => void handlePreviewLifecycle()}
              >
                {phase === "previewing" ? tr("正在生成变更预览…") : tr("预览生命周期变更")}
              </button>
            </div>

            {error && (
              <div role="alert" className="archive-warning">
                {error}
              </div>
            )}

            {/* Inspect Result */}
            {inspectResult && (
              <div className="s3-lifecycle-card">
                <div className="group-header-row">
                  <strong>{tr("桶生命周期与本地预览覆盖率")}</strong>
                  <span className="pill info">
                    {tr("覆盖率 {0}%", inspectCoverage?.coveragePercent ?? 100)}
                  </span>
                </div>

                {inspectCoverage && (
                  <>
                    <div className="s3-progress-track">
                      <div
                        className="s3-progress-fill"
                        style={{ width: `${inspectCoverage.coveragePercent}%` }}
                      />
                    </div>
                    <div className="s3-coverage-metrics">
                      <span>
                        {tr(
                          "已有本地预览 {0} / 总计 {1}",
                          inspectCoverage.with_local_preview,
                          inspectCoverage.total_cloud_assets
                        )}
                      </span>
                      <span>
                        {tr(
                          "缺少预览（标准层可低流量补齐）{0}",
                          inspectCoverage.missing_preview_standard
                        )}
                      </span>
                      <span>{tr("已处冷归档 {0}", inspectCoverage.cold_archive_count)}</span>
                    </div>
                    {inspectCoverage.missing_preview_standard > 0 && (
                      <div className="s3-lifecycle-actions">
                        <button
                          type="button"
                          className="mini-btn"
                          disabled={busy || warmupRunning || !keysReady}
                          title={!keysReady ? tr("请在输入源配置对象存储密钥") : undefined}
                          onClick={() => void handleWarmup("standard_cloud")}
                        >
                          {tr("先补齐缺失的标准层低清预览")}
                        </button>
                      </div>
                    )}
                  </>
                )}

                {inspectResult.remote_error ? (
                  <div className="row-sub">{tr("远端规则提示：{0}", inspectResult.remote_error)}</div>
                ) : inspectResult.remote_rules?.length ? (
                  <div className="s3-remote-rules">
                    <div className="s3-remote-rules-title">
                      {tr("桶内现有生命周期规则（{0} 条）", inspectResult.remote_rules.length)}
                    </div>
                    {inspectResult.remote_rules.map((r) => (
                      <div className="s3-remote-rule-item" key={r.id || r.prefix}>
                        <span className="mono">{r.id || tr("未命名规则")}</span>
                        <span className="row-sub mono">{r.prefix || "/"}</span>
                        <span className={`pill ${r.managed_by_homeroll ? "info" : "subtle"}`}>
                          {r.managed_by_homeroll ? "RollMori" : r.status || "Enabled"}
                        </span>
                        {r.transitions && r.transitions.length > 0 && (
                          <span className="row-sub">
                            {r.transitions.map((t) => `${t.days}d→${t.storage_class}`).join(" · ")}
                          </span>
                        )}
                      </div>
                    ))}
                  </div>
                ) : (
                  <div className="row-sub">
                    {keysReady
                      ? tr("桶内暂未检测到已有生命周期规则。")
                      : tr("在输入源配置密钥后可读取云端规则。")}
                  </div>
                )}
              </div>
            )}

            {/* Dry-Run Preview Card */}
            {lifecyclePreview && (
              <div className="s3-lifecycle-card preview-card">
                <div className="group-header-row">
                  <strong>{tr("生命周期变更预览 (Dry-Run)")}</strong>
                  <span className="row-sub mono">
                    {lifecyclePreview.bucket}/{lifecyclePreview.archive_prefix}/
                  </span>
                </div>

                <div className="row-sub">
                  {tr(
                    "拟应用 {0} 个沉降阶段 · 保留桶内其他规则 {1} 条",
                    lifecyclePreview.rules.length,
                    lifecyclePreview.preserved_rule_count ?? lifecyclePreview.preserved_rules?.length ?? 0
                  )}
                </div>

                <strong>{tierSchedule(lifecyclePreview.rules)}</strong>

                {previewCoverage && previewCoverage.total_cloud_assets > 0 && (
                  <div className="row-sub">
                    {tr(
                      "已有本地预览 {0} / 总计 {1}",
                      previewCoverage.with_local_preview,
                      previewCoverage.total_cloud_assets
                    )}
                    {" · "}
                    {tr(
                      "缺少预览（标准层可低流量补齐）{0}",
                      previewCoverage.missing_preview_standard
                    )}
                  </div>
                )}

                {lifecyclePreview.warnings && lifecyclePreview.warnings.length > 0 && (
                  <div className="s3-lifecycle-note warn">
                    {lifecyclePreview.warnings.join(" ")}
                  </div>
                )}

                {lifecyclePreview.blocked_by_missing_local_preview && (
                  <div className="s3-cold-banner">
                    <div>
                      {tr(
                        "安全拦截：当前仍有 {0} 项云端标准层照片缺少本地低清预览，已暂停写入沉降规则以防日后解冻产生高额费用。",
                        lifecyclePreview.missing_standard_preview_count ??
                          lifecyclePreview.missing_local_preview_count ??
                          previewCoverage?.missing_preview_standard ??
                          0
                      )}
                    </div>
                    <div className="s3-lifecycle-actions" style={{ marginTop: 8 }}>
                      <button
                        type="button"
                        className="apple-btn primary compact-btn"
                        disabled={busy || warmupRunning || !keysReady}
                        onClick={() => void handleWarmup("standard_cloud")}
                      >
                        {tr("先补齐缺失的标准层低清预览")}
                      </button>
                    </div>
                  </div>
                )}

                {lifecyclePreview.xml_preview && (
                  <details className="s3-xml-details">
                    <summary>{tr("查看 OSS Lifecycle XML 预览")}</summary>
                    {lifecyclePreview.previous_xml && (
                      <>
                        <div className="s3-sample-heading">{tr("变更前 XML")}</div>
                        <pre className="s3-xml-pre">{lifecyclePreview.previous_xml}</pre>
                        <div className="s3-sample-heading">{tr("变更后 XML")}</div>
                      </>
                    )}
                    <pre className="s3-xml-pre">{lifecyclePreview.xml_preview}</pre>
                  </details>
                )}

                <div className="s3-align-actions">
                  <div className="s3-align-buttons">
                    <button
                      type="button"
                      className="apple-btn secondary"
                      disabled={phase !== "idle"}
                      onClick={() => setLifecyclePreview(null)}
                    >
                      {tr("取消")}
                    </button>
                    <button
                      type="button"
                      className="apple-btn primary"
                      disabled={
                        busy ||
                        !keysReady ||
                        lifecyclePreview.blocked_by_missing_local_preview
                      }
                      onClick={() => void handleApplyLifecycle()}
                    >
                      {phase === "applying"
                        ? tr("正在写入 OSS 规则…")
                        : tr("确认写入 OSS 生命周期规则")}
                    </button>
                  </div>
                </div>
              </div>
            )}
          </section>

          <details className="storage-fold">
            <summary>
              {tr("云端预览与流量限制")}
              <span className={`pill ${previewEnabled ? "info" : "ok"}`}>
                {previewEnabled ? tr("按需预览已开启") : tr("已关闭 · 0 流量")}
              </span>
            </summary>
            <div className="storage-options">
              <label className="archive-check">
                <input
                  type="checkbox"
                  checked={previewEnabled}
                  disabled={busy}
                  onChange={(e) => void handleTogglePreview(e.target.checked, budgetMb)}
                />
                <span>
                  {tr(
                    "开启标准/低频云端图片按需缩略预览（仅加载当前视口，走 OSS 服务端缩放 ~30 KB/张，绝不触碰冷归档）"
                  )}
                </span>
              </label>

              <div className="s3-traffic-row">
                <label className="s3-traffic-budget">
                  <span>{tr("本次会话流量上限")}</span>
                  <select
                    className="apple-input"
                    aria-label={tr("本次会话流量上限")}
                    value={budgetMb}
                    disabled={busy}
                    onChange={(e) => {
                      const nextMb = Number(e.target.value);
                      setBudgetMb(nextMb);
                      void handleTogglePreview(previewEnabled, nextMb);
                    }}
                  >
                    {CLOUD_PREVIEW_BUDGET_MB_OPTIONS.map((mb) => (
                      <option key={mb} value={mb}>
                        {mb} MB
                      </option>
                    ))}
                  </select>
                </label>

                <div className="s3-traffic-meter">
                  <div className="row-sub">
                    {tr(
                      "本次已用 {0} / {1} · 本地缓存 {2} 张",
                      formatBudgetBytes(cloudPreviewStatus?.bytes_downloaded ?? 0),
                      formatBudgetBytes(cloudPreviewStatus?.budget_bytes ?? budgetMb * 1024 * 1024),
                      cloudPreviewStatus?.local_cache_count ?? 0
                    )}
                  </div>
                  <div className="s3-progress-track">
                    <div
                      className={`s3-progress-fill ${previewPct >= 90 ? "warn" : ""}`}
                      style={{ width: `${previewPct}%` }}
                    />
                  </div>
                </div>
              </div>

              {!keysReady && !cloudPreviewStatus?.has_session_keys && (
                <div className="row-sub">
                  {tr("请在输入源配置对象存储密钥。查看本地缓存无需密钥。")}
                </div>
              )}
            </div>
          </details>
        </div>
      )}
    </div>
  );
}
