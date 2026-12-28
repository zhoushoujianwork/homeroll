import { useEffect, useRef, useState } from "react";
import type { ArchiveMode, MobileStatus, ScanJob } from "./api";
import { tr } from "./i18n";
import { activeRoute, flowPaths, walkthrough, type Route } from "./flowRoutes";
import "./archiveFlow.css";

type Props = {
  mode: ArchiveMode;
  receiver: MobileStatus | null;
  online: boolean;
  job?: ScanJob;
  local?: number;
  cloud?: number;
  both?: number;
  onMode: (mode: ArchiveMode) => void;
};

const links = {
  lan: "M100 76 H300",
  local: "M300 76 H500",
  upload: "M500 69 H700",
  download: "M700 83 H500",
  public: "M100 76 V44 Q100 16 132 16 H668 Q700 16 700 44 V76",
  mark: "M500 76 H700",
};

const descriptions: Record<Route, string> = {
  lan: "在家时，手机通过局域网把新照片传到 Mac 暂存。",
  local: "核对本地索引后，Mac 将缺少的照片写入归档盘。",
  upload: "云端缺少这张照片，从本地归档补传原件。",
  public: "外出时，已授权的手机可通过公网直传云端。",
  download: "本地缺少这张照片，确认费用后从标准存储补回。",
  mark: "两端核对删除标记，已标记的归档不会被补回。",
};

function Device({ index }: { index: number }) {
  return <svg viewBox="0 0 32 32" width="31" height="31" fill="none" stroke="currentColor"
    strokeWidth="1.8" strokeLinejoin="round" strokeLinecap="round" aria-hidden>
    {[
      <g key="phone"><rect x="8" y="2.5" width="16" height="27" rx="4" /><path d="M14 6h4M14 26h4" /></g>,
      <g key="mac"><rect x="3" y="5" width="26" height="18" rx="3" /><path d="M3 19h26M14 23l-1 4m5-4 1 4m-9 0h12" /></g>,
      <g key="disk"><path d="M3 19 7 7a2 2 0 0 1 2-1.5h14A2 2 0 0 1 25 7l4 12" /><rect x="3" y="17" width="26" height="9" rx="3" /><path d="M8 21.5h.2m4 0h.2" /></g>,
      <g key="cloud"><path d="M9 25a6.5 6.5 0 0 1-1.8-12.75A9 9 0 0 1 24.8 14 5.6 5.6 0 0 1 24 25Z" /></g>,
    ][index]}
  </svg>;
}

function items(count?: number) {
  return count == null ? "—" : tr("{0} 项", count.toLocaleString());
}

export function ArchiveFlow({ mode, receiver, online, job, local, cloud, both, onMode }: Props) {
  const [step, setStep] = useState<number | null>(null);
  const [paused, setPaused] = useState(false);
  const [received, setReceived] = useState(false);
  const total = online ? receiver?.total_ingested : undefined;
  const previous = useRef(total);
  useEffect(() => {
    const changed = total != null && previous.current != null && total > previous.current;
    previous.current = total;
    setReceived(changed);
    if (!changed) return;
    const timer = window.setTimeout(() => setReceived(false), 2400);
    return () => window.clearTimeout(timer);
  }, [total]);
  const demo = step !== null && !job;
  useEffect(() => {
    if (job || step === null) {
      setStep(null);
      return;
    }
    if (paused) return;
    const timer = window.setTimeout(() => setStep(step + 1 === walkthrough.length ? null : step + 1), 3500);
    return () => window.clearTimeout(timer);
  }, [step, paused, job]);
  const current = demo ? walkthrough[step] : online ? activeRoute(job) ?? (received ? "lan" : undefined) : undefined;
  const targets = job?.archive_targets ?? [];
  const hasLocal = targets.some(t => t.target_kind === "local");
  const hasCloud = targets.some(t => t.target_kind === "s3-oss");
  const pathMode = demo || current === "download" || (hasLocal && hasCloud) ? "both"
    : hasCloud ? "s3-oss" : hasLocal ? "local" : mode;
  const routes = flowPaths(pathMode);
  const count = receiver?.online_count ?? 0;
  const nodes = [
    [tr("手机"), !online || !receiver ? "—" : count ? tr("{0} 台在线", count) : tr("未连接")],
    ["Mac", tr("暂存 {0}", items(receiver?.inbox_staging_count))],
    [tr("本地归档"), items(local)],
    [tr("云端归档"), items(cloud)],
  ];
  const routeLabel = current === "lan" ? tr("刚收到手机文件") : current === "download" ? tr("云端补回本地")
    : current === "upload" ? tr("正在写入云端") : current === "local" ? tr("正在写入本地") : null;
  return <section className="af" data-demo={demo} data-paused={demo && paused} aria-label={tr("同步路径")}>
    <header className="af-header">
      {demo ? <strong>{tr("双备份演示")}</strong> : <div className="af-modes" role="group" aria-label={tr("照片存到哪里")}>
        {(["local", "s3-oss", "both"] as const).map((key, i) =>
          <button type="button" key={key} aria-pressed={mode === key}
            onClick={() => { setStep(null); onMode(key); }}>
            {[tr("本地"), tr("云端"), tr("双备份")][i]}
          </button>)}
      </div>}
      {demo ? <div className="af-controls">
        <span>{tr("演示")} {step + 1}/{walkthrough.length}</span>
        <button type="button" onClick={() => setPaused(!paused)}>{paused ? tr("继续") : tr("暂停")}</button>
        <button type="button" onClick={() => setStep((step + 1) % walkthrough.length)}>{tr("下一步")}</button>
        <button type="button" onClick={() => setStep(null)}>{tr("退出")}</button>
      </div> : <button type="button" className="af-play" disabled={!!job}
        onClick={() => { setPaused(false); setStep(0); }}>
        <svg width="14" height="14" viewBox="0 0 16 16" fill="none" aria-hidden><circle cx="8" cy="8" r="7" stroke="currentColor" strokeWidth="1.3"/><path d="M6 4.6 11.5 8 6 11.4Z" fill="currentColor"/></svg>
        {tr("演示流转")}
      </button>}
    </header>
    <div className="af-canvas">
      <svg className="af-paths" viewBox="0 0 800 160" preserveAspectRatio="none" fill="none" aria-hidden>
        {routes.map(key => {
          const d = key === "upload" && pathMode === "s3-oss" ? "M300 76 H700" : links[key];
          const active = current === key || (current === "mark" && (key === "upload" || key === "download"));
          return <g key={key} data-hot={active} data-public={key === "public"}>
            <path d={d} className="af-line"/>
            {active && current !== "mark" && <path key={step} d={d} pathLength="100" className="af-packet" />}
          </g>;
        })}
      </svg>
      {routes.includes("public") && <span className="af-label af-wan">{tr("公网直传 · 可选")}</span>}
      <span className="af-label af-lan">{tr("局域网")}</span>
      {pathMode !== "s3-oss" && <span className="af-label af-copy">{tr("归档")}</span>}
      {pathMode !== "local" && <span className="af-label af-sync">{pathMode === "both" ? tr("双向核对") : tr("上传")}</span>}
      {current === "mark" && <span className="af-block" aria-hidden>−</span>}
      {nodes.map(([name, detail], i) => {
        const off = (i === 3 && pathMode === "local") || (i === 2 && pathMode === "s3-oss");
        const hot = current && ({
          lan: [0, 1], local: [1, 2], upload: [pathMode === "both" ? 2 : 1, 3],
          public: [0, 3], download: [3, 2], mark: [2, 3],
        }[current].includes(i));
        return <div className="af-node" key={i} data-off={off} data-hot={!!hot} data-index={i}>
          <span className="af-icon"><Device index={i}/></span>
          <strong>{name}</strong><span>{off ? tr("未选用") : detail}</span>
        </div>;
      })}
    </div>
    <footer aria-live="polite">
      {demo && current ? <><b>{tr("仅演示")}</b>{tr(descriptions[current])}</>
        : <>{routeLabel && <b>{routeLabel}</b>}{pathMode === "both" ? tr("两端都有 {0} 项", both?.toLocaleString() ?? "—") : tr("单端归档")}
        {!routeLabel && <span>{tr("方向表示同步路径，传输时亮起")}</span>}</>}
    </footer>
  </section>;
}
