import { useEffect, useState } from "react";
import { api } from "./api";
import { tr } from "./i18n";
import { paperSize, printOutcome, type PrintStatus } from "./printing";

function jobMessage(status: PrintStatus) {
  switch (printOutcome(status)) {
    case "canceled": return tr("任务已取消，原因待确认。请查看打印机屏幕。");
    case "aborted": return tr("打印中止，请检查相纸、色带和设备提示。");
    case "completed": return tr("设备报告任务完成，请确认是否出纸。");
    case "active": return status.job_state === "processing" ? tr("正在打印…")
      : status.job_state === "pending" ? tr("正在排队…") : tr("打印暂停，请查看设备提示。");
    default: return tr("无法确认结果，请先检查打印机，避免重复打印。");
  }
}

export function PrintStatusPanel({ deviceId, expectedJob }: { deviceId?: string; expectedJob?: { id: string; device: string } }) {
  const [status, setStatus] = useState<PrintStatus>();
  const [refresh, setRefresh] = useState(0);
  const [reading, setReading] = useState(false);
  const [failed, setFailed] = useState(false);

  useEffect(() => {
    const abort = new AbortController();
    let timer: ReturnType<typeof setTimeout>;
    const deadline = Date.now() + 3 * 60_000;
    async function read(retried = false) {
      setReading(true);
      try {
        const next = await api.printStatus(deviceId, abort.signal);
        if (abort.signal.aborted) return;
        if (deviceId ? next.device_id !== deviceId : !next.job_id || (expectedJob && (expectedJob.id !== next.job_id || expectedJob.device !== next.device_id))) {
          setFailed(true);
          return;
        }
        setFailed(false);
        setStatus(next);
        if (!deviceId && printOutcome(next) === "active" && Date.now() < deadline) {
          timer = setTimeout(() => read(), 3000);
        }
      } catch (error) {
        if (abort.signal.aborted) return;
        const code = (error as { status?: number })?.status;
        const recent = !deviceId && !expectedJob;
        // A previous status read can still be finishing when the tab reopens.
        // Retry only the read, never discovery, preview or submission.
        if (recent && code === 409 && !retried) {
          timer = setTimeout(() => read(true), 250);
          return;
        }
        const missing = recent && code === 404;
        setFailed(!missing);
        if (missing) setStatus(undefined);
      } finally {
        if (!abort.signal.aborted) setReading(false);
      }
    }
    void read();
    return () => { abort.abort(); clearTimeout(timer); };
  }, [deviceId, expectedJob, refresh]);

  if (!deviceId && !status && !expectedJob && !failed) return null;
  const job = expectedJob?.id || status?.job_id;
  const warnings = [...new Set([...(status?.reasons ?? []), ...(status?.job_reasons ?? [])])].filter(r => r !== "none");
  const printer = status?.printer_state === "idle" ? tr("设备空闲")
    : status?.printer_state === "processing" ? tr("设备忙碌")
    : status?.printer_state === "stopped" ? tr("设备已停止") : tr("设备状态未知");
  return <div className="print-monitor">
    <div className="print-actions">
      <h3>{deviceId ? tr("设备自检") : job ? tr("最近任务 #{0}", job) : tr("最近打印任务")}</h3>
      <button className="apple-btn secondary" disabled={reading} onClick={() => setRefresh(n => n + 1)}>
        {reading ? tr("读取中…") : tr("刷新状态")}
      </button>
    </div>
    {failed ? <p role="alert">{tr("状态读取失败，请查看打印机屏幕后再刷新。")}</p>
      : !deviceId && status ? <p role="status">{jobMessage(status)}</p> : null}
    {!failed && status && <>
      <small>{tr("设备 {0}", status.device_id.slice(-6))} · {new Date(status.updated_at).toLocaleString()}</small>
      <small>{printer}{!status.accepting && tr(" · 暂不接收任务")}{status.queued != null && tr(" · 队列 {0}", status.queued)}</small>
      {deviceId && <small>{status.media_ready?.map(paperSize).join(" · ") || tr("未确认装入的相纸")}</small>}
      {(warnings.length > 0 || status.impressions != null) && <details>
        <summary>{tr("设备原始报告")}</summary>
        {warnings.map(reason => <small key={reason}>{reason}</small>)}
        {status.impressions != null && <small>{tr("设备计数 {0}，无法据此确认出纸。", status.impressions)}</small>}
      </details>}
    </>}
  </div>;
}
