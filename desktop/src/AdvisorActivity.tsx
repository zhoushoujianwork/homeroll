import type { ScanJob } from "./api";
import { statusText, tr } from "./i18n";

export function AdvisorActivity({ jobs, online, stopping, cancel, dismiss, showResult, showDuplicateResult = true }: {
  jobs: ScanJob[];
  online: boolean;
  stopping: ReadonlySet<string>;
  cancel: (id: string) => Promise<boolean>;
  dismiss: (id: string) => void;
  showResult?: (job: ScanJob) => void;
  showDuplicateResult?: boolean;
}) {
  if (!jobs.length) return null;
  return (
    <section className="group-section advisor-activity" aria-label={tr("AI 参谋审图")}>
      {jobs.map(job => {
        const running = job.status === "running";
        const pendingStop = running && stopping.has(job.id);
        const label = !running
          ? job.status === "completed" ? tr("已完成") : job.status === "cancelled" ? tr("已停止") : tr("失败")
          : !online ? tr("等待连接") : pendingStop ? tr("正在停止") : job.queued ? tr("排队中") : tr("后台审图中");
        const detail = running
          ? online && !pendingStop ? statusText(job.current_file) : ""
          : job.error || job.advice_result?.summary;
        return (
          <div className="align-job-card" key={job.id}>
            <div className="align-job-top">
              <div className="job-title-row">
                {running && online && !pendingStop && <span className="status-dot scanning" />}
                <span className="row-title">{job.location === "bursts" ? tr("AI 选连拍最佳") : tr("AI 参谋审图")}</span>
                <span className={`pill ${running ? "info" : job.status === "completed" ? "ok" : job.status === "failed" ? "warn" : "subtle"}`}
                  role="status">{label}</span>
              </div>
              <div className="row-meta">
                {running ? (
                  <button className="mini-btn danger" type="button" disabled={pendingStop || !online}
                    onClick={() => void cancel(job.id)}>{tr("停止审图")}</button>
                ) : (
                  <>
                    {showResult && job.advice_result && (job.location === "bursts" || showDuplicateResult) && (
                      <button className="mini-btn primary-lite" type="button" onClick={() => showResult(job)}>
                        {job.location === "bursts" ? tr("前往照片连拍查看精选") : tr("前往重复项目查看与清理")}
                      </button>
                    )}
                    <button className="mini-btn" type="button" onClick={() => dismiss(job.id)}>{tr("收起")}</button>
                  </>
                )}
              </div>
            </div>
            {running && online && !pendingStop && !job.queued && (
              <div className="align-progress-track" role="progressbar" aria-label={tr("AI 参谋审图")}>
                <div className="align-progress-fill indeterminate" style={{ width: "38%" }} />
              </div>
            )}
            {detail && <div className="row-sub">{detail}</div>}
          </div>
        );
      })}
    </section>
  );
}
