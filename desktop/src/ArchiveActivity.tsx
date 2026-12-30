import { useEffect, useState } from "react";
import type { ArchiveTarget, ScanJob } from "./api";
import { archiveElapsed, archiveMessage, archivePacingLabel, archivePercent, displayDestination, formatBytes } from "./archive";
import { tr } from "./i18n";
import "./archiveActivity.css";

function statusLabel(status: ArchiveTarget["status"]) {
  switch (status) {
    case "pending": return tr("等待中");
    case "running": return tr("归档中");
    case "completed": return tr("已完成");
    case "failed": return tr("失败");
    case "cancelled": return tr("已停止");
  }
}

// Only an unknown total or a queue can spin. All determinate arcs come
// directly from a Core snapshot, including when the last item takes a while.
function ActivityRing({ percent, status, small = false }: {
  percent: number | null;
  status: ScanJob["status"];
  small?: boolean;
}) {
  const pending = percent === null && status === "running";
  return (
    <span className="archive-ring" data-pending={pending} data-small={small} aria-hidden>
      <svg viewBox="0 0 48 48" fill="none" stroke="currentColor" strokeWidth={small ? 5 : 3.5} strokeLinecap="round">
        <circle cx="24" cy="24" r="21" opacity=".16" />
        <circle className="archive-arc" cx="24" cy="24" r="21" pathLength="100"
          strokeDasharray="100" strokeDashoffset={100 - (pending ? 26 : percent ?? 0)} />
        {status === "completed" && <path className="archive-checkmark" pathLength="1" d="m14 24 7 7 13-14" />}
        {status === "failed" && <path d="M24 14v12m0 7v.2" />}
        {status === "cancelled" && <rect x="17" y="17" width="14" height="14" rx="3" fill="currentColor" stroke="none" />}
      </svg>
      {!small && status === "running" && !pending && <strong>{percent}%</strong>}
    </span>
  );
}

export function ArchivePill({ job, online, open }: { job: ScanJob; online: boolean; open: () => void }) {
  const percent = job.queued ? null : archivePercent(job.processed_items ?? 0, job.total_items ?? 0, job.status);
  return (
    <button type="button" className="footer-job-pill archive-pill" onClick={open} title={tr("点击查看后台对齐进度")}>
      {online && <ActivityRing percent={percent} status={job.status} small />}
      {!online ? tr("等待连接") : job.queued ? tr("排队中") : percent === null ? tr("准备中")
        : job.archive_auto ? tr("自动归档 {0}%", percent) : job.archive_trial ? tr("试归档 {0}%", percent) : tr("归档 {0}%", percent)}
    </button>
  );
}

function Elapsed({ job }: { job: ScanJob }) {
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    if (job.status !== "running") return;
    const timer = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, [job.status]);
  const end = job.status === "running" ? now : Date.parse(job.finished_at || job.updated_at);
  if (!Number.isFinite(Date.parse(job.started_at)) || !Number.isFinite(end)) return null;
  return <span>{tr("用时 {0}", archiveElapsed(job.started_at, end))}</span>;
}

export function ArchiveActivity({ job, online, cancel, retry }: {
  job: ScanJob;
  online: boolean;
  cancel: (id: string) => Promise<boolean>;
  retry?: () => void;
}) {
  const [stopping, setStopping] = useState(false);
  const active = job.status === "running";
  const connected = !active || online;
  const queued = active && job.queued;
  const percent = queued ? null : archivePercent(job.processed_items ?? 0, job.total_items ?? 0, job.status);
  const targets = job.archive_targets?.length ? job.archive_targets : [job];
  const scope = job.archive_repair_source_id ? tr("本地补备份") : job.archive_auto ? tr("自动归档") : job.archive_trial ? tr("本地试归档") : targets.length > 1 ? tr("双备份")
    : job.kind === "google_photos_archive" || job.archive_targets?.[0]?.target_kind === "google-photos" ? tr("Google Photos 归档")
    : job.archive_targets?.[0]?.target_kind === "s3-oss" ? tr("云端归档") : tr("本地归档");
  const state = !connected ? tr("等待连接") : !active ? statusLabel(job.status)
    : stopping ? tr("正在停止") : queued ? tr("排队中") : percent === null ? tr("准备中") : tr("正在写入");
  const canRetry = retry && (job.status === "failed" || job.status === "cancelled");
  const summary = active ? scope : tr("上次任务 · {0}", scope);
  const pacing = active && connected && !queued && job.concurrency && job.concurrency > 0
    ? archivePacingLabel(job.concurrency, job.max_concurrency, job.pacing_reason) : "";
  const caption = !connected ? tr("连接恢复后更新任务状态") : queued ? tr("正在等待其他任务结束")
    : active && job.current_file ? job.current_file
    : active && stopping ? tr("已写入的文件会保留") : active ? tr("可切换页面，归档会在后台继续")
    : job.archive_trial && job.status === "completed" ? tr("试归档已记入台账，完整归档会跳过这些照片。")
    : tr("共写入 {0} 份 · {1}", (job.copied_count ?? 0) + (job.compressed_count ?? 0), formatBytes(job.bytes_written ?? 0));
  return (
    <section className="archive-activity inset-list" data-state={connected ? job.status : "offline"} aria-label={tr("归档进度")}>
      <div className="archive-activity-head">
        {connected && <ActivityRing percent={percent} status={job.status} />}
        <div className="row-main">
          <div className="archive-activity-title">
            <strong role="status">{summary} · {state}</strong>
            {connected && <Elapsed job={job} />}
            {pacing && <span className="archive-pacing">{pacing}</span>}
          </div>
          <div className="archive-filename" title={caption}>{caption}</div>
        </div>
        {canRetry && <button type="button" className="mini-btn" onClick={retry}>
          {job.archive_trial ? tr("重新预览试归档") : tr("重新预览补传")}
        </button>}
        {active && <button type="button" className="mini-btn danger" disabled={stopping || !online}
          title={job.archive_auto ? tr("暂停后需重新预览并确认才能继续。") : undefined}
          onClick={async () => {
            setStopping(true);
            if (!await cancel(job.id)) setStopping(false);
          }}>{stopping ? tr("正在停止") : job.archive_auto ? tr("暂停自动归档") : tr("停止归档")}</button>}
      </div>
      {targets.map((target, i) => {
        const kind = "target_kind" in target ? target.target_kind : undefined;
        const label = kind === "local" ? tr("本地") : kind === "s3-oss" ? tr("云端") : kind === "google-photos" ? "Google Photos" : job.source_name;
        const total = target.total_items ?? 0;
        const done = target.processed_items ?? 0;
        const pct = archivePercent(done, total, target.status);
        const animate = connected && !queued && !stopping && target.status === "running";
        const path = "target_location" in target ? displayDestination(target.target_location) : "";
        return (
          <div key={kind || i} className="archive-target" data-state={target.status}>
            <div className="group-header-row">
              <span className="archive-filename" title={path}>{targets.length > 1 && <b>{label} · {statusLabel(target.status)}　</b>}{path}</span>
              {!!total && <span className="archive-counter">{tr("已处理 {0} / {1} 项", done, total)}</span>}
            </div>
            {active && <div className="archive-track" role="progressbar" aria-label={label} aria-valuemin={0}
              aria-valuenow={pct ?? undefined} aria-valuemax={100} data-moving={animate}>
              <div style={{ width: (pct ?? 0) + "%" }} />
            </div>}
            <div className="row-sub">
              {tr("写入 {0} 项 · {1} · 跳过已有 {2} · 无本地文件 {3}",
                (target.copied_count ?? 0) + (target.compressed_count ?? 0), formatBytes(target.bytes_written ?? 0),
                (target.skipped_archived ?? 0) + (target.skipped_existing ?? 0), target.skipped_non_local ?? 0)}
            </div>
            {target.error && <div className="archive-warning">{archiveMessage(target.error)}</div>}
          </div>
        );
      })}
      {!!job.archive_targets?.length && job.error && !job.archive_targets.some(t => t.error) &&
        <div className="archive-warning archive-target">{archiveMessage(job.error)}</div>}
    </section>
  );
}
