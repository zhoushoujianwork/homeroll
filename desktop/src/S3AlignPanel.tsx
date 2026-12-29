import { onOptionsCleared, alignmentKey, optionGeneration, savedAlignment, saveOption } from "./rememberedOptions";
import { useEffect, useState } from "react";
import { api, type ArchiveCloud, type ArchiveKeys, type S3AlignReport, type S3AlignSample } from "./api";
import { cloudKey, formatBytes, normalizedCloud } from "./archive";
import { tr } from "./i18n";
import { IconRefresh } from "./icons";
import {
  canPreviewS3Align,
  exactMatchedCount,
  s3AlignApplyCount,
  s3AlignErrorMessage,
  s3MatchMethodLabel,
  sortedStorageClasses,
} from "./s3Align";

interface S3AlignPanelProps {
  cloud: ArchiveCloud;
  keys: ArchiveKeys;
  vaultReady?: boolean;
  disabled: boolean;
  onAligned?: () => void | Promise<void>;
  notify?: (message: string) => void;
}

function SampleRow({ sample }: { sample: S3AlignSample }) {
  const method = s3MatchMethodLabel(sample.match_method);
  const storageLabel = sample.storage_class || "Standard";
  return (
    <div className="list-row s3-sample-row">
      <div className="row-main">
        <div className="row-title mono" title={sample.key}>
          {sample.key}
        </div>
        <div className="row-sub">
          {sample.local_path ? (
            <span className="mono" title={sample.local_path}>
              {sample.local_path}
            </span>
          ) : (
            <span>{sample.original_name}</span>
          )}
          {" · "}
          {formatBytes(sample.size_bytes)}
        </div>
      </div>
      <div className="s3-sample-pills">
        <span className="pill subtle">{storageLabel}</span>
        <span className={`pill ${method.tone}`}>{method.label}</span>
      </div>
    </div>
  );
}

export function S3AlignPanel({ cloud, keys, vaultReady = false, disabled, onAligned, notify }: S3AlignPanelProps) {
  const [phase, setPhase] = useState<"idle" | "previewing" | "applying">("idle");
  const [report, setReport] = useState<S3AlignReport | null>(null);
  const [error, setError] = useState("");
  const [includeMultipart, setIncludeMultipart] = useState(true);
  const [indexCloudOnly, setIndexCloudOnly] = useState(true);

  const [optionKey, setOptionKey] = useState<Awaited<ReturnType<typeof alignmentKey>>>(null);
  const [remember, setRemember] = useState(false);
  const destinationKey = cloudKey(cloud);
  useEffect(() => onOptionsCleared(() => setRemember(false)), []);
  const ready = canPreviewS3Align(cloud, keys, vaultReady);

  useEffect(() => {
    setReport(null);
    setError("");
  }, [destinationKey]);

  async function handlePreview() {
    if (!ready || disabled || phase !== "idle") return;
    setPhase("previewing");
    setError("");
    setReport(null);
    try {
      const normalized = normalizedCloud(cloud);
      const res = await api.previewS3Align({
        endpoint: normalized.endpoint,
        region: normalized.region,
        bucket: normalized.bucket,
        prefix: normalized.prefix,
        path_style: normalized.path_style,
        access_key_id: keys.access_key_id.trim(),
        secret_access_key: keys.secret_access_key.trim(),
      });
      const key = await alignmentKey(destinationKey);
      const saved = savedAlignment(key);
      setOptionKey(key);
      setRemember(!!saved);
      setReport(res);
      setIncludeMultipart(saved?.includeMultipart ?? true);
      setIndexCloudOnly(saved?.indexCloudOnly ?? true);
    } catch (err) {
      setError(s3AlignErrorMessage(err));
    } finally {
      setPhase("idle");
    }
  }

  async function handleApply() {
    if (!report?.preview_id || disabled || phase !== "idle") return;
    const revision = optionGeneration();
    setPhase("applying");
    setError("");
    try {
      const applied = await api.applyS3Align({
        preview_id: report.preview_id,
        confirm: true,
        include_multipart_name_size: includeMultipart,
        index_cloud_only: indexCloudOnly,
      });
      setReport(null);
      if (optionKey && (remember || savedAlignment(optionKey))) {
        const choices = remember ? {
          indexCloudOnly,
          includeMultipart: report.matched_multipart_name_size > 0
            ? includeMultipart : savedAlignment(optionKey)?.includeMultipart,
        } : undefined;
        if (!saveOption(optionKey, choices, revision) && revision === optionGeneration()) {
          setError(tr("无法保存偏好设置，更改仅在本次使用期间生效。"));
          setRemember(false);
        }
      }
      await onAligned?.();
      if (applied.replicas_indexed > 0) {
        notify?.(
          tr(
            "已对齐 {0} 项到云端归档索引，并收录 {1} 项仅云端照片，下次预览归档将自动跳过已归档照片",
            applied.archived_records_added,
            applied.replicas_indexed
          )
        );
      } else {
        notify?.(
          tr(
            "已对齐 {0} 项到云端归档索引，下次预览归档将自动跳过这些照片",
            applied.archived_records_added
          )
        );
      }
    } catch (err) {
      setError(s3AlignErrorMessage(err));
    } finally {
      setPhase("idle");
    }
  }

  const storageBadges = sortedStorageClasses(report?.storage_classes);
  const exactCount = report ? exactMatchedCount(report) : 0;
  const applyStats = report
    ? s3AlignApplyCount(report, { includeMultipart, indexCloudOnly })
    : null;
  const matchedSamples = report?.samples_matched ?? [];
  const cloudOnlySamples = report?.samples_cloud_only ?? [];

  return (
    <div className="s3-align-panel">
      <div className="s3-align-bar">
        <div className="row-main">
          <div className="row-title">{tr("对齐桶内已有归档")}</div>
          <div className="row-sub">
            {tr("只读扫描桶内对象元数据与单分片 ETag/MD5，识别已上传照片并写入归档索引，不触发下载或解冻费用。")}
          </div>
        </div>
        <button
          type="button"
          className="apple-btn secondary s3-align-trigger"
          disabled={disabled || !ready || phase !== "idle"}
          title={!ready ? tr("请在输入源配置凭据") : undefined}
          onClick={() => void handlePreview()}
        >
          <span className={phase === "previewing" ? "s3-spin" : undefined} aria-hidden>
            <IconRefresh />
          </span>
          <span>
            {phase === "previewing"
              ? tr("正在只读扫描存储桶对象…")
              : tr("扫描并对齐桶内已有归档（零解冻费）")}
          </span>
        </button>
      </div>

      {error && (
        <div role="alert" className="archive-warning s3-align-error">
          {error}
        </div>
      )}

      {report && (
        <div className="s3-align-card">
          <div className="group-header-row">
            <strong>{tr("桶内归档对齐预览")}</strong>
            <span className="row-sub">
              {tr("共扫描 {0} 个对象 · 媒体 {1} 项", report.total_objects, report.media_objects)}
              {report.skipped_non_media > 0
                ? ` · ${tr("已跳过非媒体 {0} 项", report.skipped_non_media)}`
                : ""}
            </span>
          </div>
          <div className="archive-path">
            {report.endpoint} · {[report.bucket, report.prefix].filter(Boolean).join("/")}/
          </div>

          {storageBadges.length > 0 && (
            <div className="s3-storage-pills">
              {storageBadges.map((item) => (
                <span key={item.storageClass} className={`pill ${item.tone}`}>
                  {item.label} · {item.count.toLocaleString()}
                </span>
              ))}
            </div>
          )}

          {report.cold_archive_objects > 0 && (
            <div className="s3-cold-banner">
              {tr(
                "检测到冷/归档存储对象：本次仅通过元数据与单分片 ETag/MD5 核对，绝不触发下载或解冻取回费用。"
              )}
            </div>
          )}

          <div className="s3-align-grid">
            <div className="s3-metric">
              <span className="s3-metric-label">
                {tr("已精确匹配本地（MD5/ETag + RollMori 归档键）")}
              </span>
              <strong className="s3-metric-value">{exactCount.toLocaleString()}</strong>
              <span className="s3-metric-sub">{formatBytes(report.total_matched_bytes)}</span>
            </div>
            <div className="s3-metric">
              <span className="s3-metric-label">{tr("分片同名同大小候选")}</span>
              <strong className="s3-metric-value">
                {(report.matched_multipart_name_size || 0).toLocaleString()}
              </strong>
            </div>
            <div className="s3-metric">
              <span className="s3-metric-label">{tr("仅存在于 OSS 云端")}</span>
              <strong className="s3-metric-value">
                {(report.cloud_only_count || 0).toLocaleString()}
              </strong>
              <span className="s3-metric-sub">{formatBytes(report.cloud_only_bytes)}</span>
            </div>
            <div className="s3-metric">
              <span className="s3-metric-label">{tr("本地尚未上云（待增量补传）")}</span>
              <strong className="s3-metric-value">
                {(report.local_not_in_cloud_count || 0).toLocaleString()}
              </strong>
            </div>
          </div>

          <div className="s3-align-options">
            <label className="archive-check">
              <input
                type="checkbox"
                checked={indexCloudOnly}
                disabled={phase !== "idle"}
                onChange={(e) => setIndexCloudOnly(e.target.checked)}
              />
              <span>{tr("将仅在云端的历史照片也记入台账以便检索")}</span>
            </label>
            {report.matched_multipart_name_size > 0 && (
              <label className="archive-check">
                <input
                  type="checkbox"
                  checked={includeMultipart}
                  disabled={phase !== "idle"}
                  onChange={(e) => setIncludeMultipart(e.target.checked)}
                />
                <span>{tr("包含分片上传大文件（按文件名+大小匹配）")}</span>
              </label>
            )}
            {optionKey && <label className="archive-check">
              <input type="checkbox" checked={remember} disabled={phase !== "idle"}
                onChange={event => setRemember(event.target.checked)} />
              {tr("记住此目标的对齐选项")}
            </label>}
          </div>

          {(matchedSamples.length > 0 || cloudOnlySamples.length > 0) && (
            <details className="s3-align-samples">
              <summary>
                {tr(
                  "查看对齐样本（匹配 {0} · 仅云端 {1}）",
                  matchedSamples.length,
                  cloudOnlySamples.length
                )}
              </summary>
              <div className="archive-lines">
                {matchedSamples.length > 0 && (
                  <>
                    <div className="s3-sample-heading">{tr("已匹配本地样本")}</div>
                    {matchedSamples.map((s) => (
                      <SampleRow key={`m:${s.key}`} sample={s} />
                    ))}
                  </>
                )}
                {cloudOnlySamples.length > 0 && (
                  <>
                    <div className="s3-sample-heading">{tr("仅存在于云端样本")}</div>
                    {cloudOnlySamples.map((s) => (
                      <SampleRow key={`c:${s.key}`} sample={s} />
                    ))}
                  </>
                )}
              </div>
            </details>
          )}

          <div className="s3-align-actions">
            {applyStats && applyStats.totalWrites === 0 && (
              <span className="row-sub">{tr("未发现可写入索引的新匹配项或云端照片")}</span>
            )}
            <div className="s3-align-buttons">
              <button
                type="button"
                className="apple-btn secondary"
                disabled={phase !== "idle"}
                onClick={() => {
                  setReport(null);
                  setError("");
                }}
              >
                {tr("取消")}
              </button>
              <button
                type="button"
                className="apple-btn primary"
                disabled={
                  disabled ||
                  phase !== "idle" ||
                  !report.preview_id ||
                  !applyStats ||
                  applyStats.totalWrites === 0
                }
                onClick={() => void handleApply()}
              >
                {phase === "applying" ? tr("写入索引中…") : tr("确认写入归档索引")}
              </button>
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
