import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { api, type ArchiveConfig, type ArchiveCoverageSource, type ArchivePreview, type ArchiveRepair, type ScanJob, type SyncPlan } from "./api";
import { archiveMessage, configKey, formatDiskBytes, matchesRepair, previewWrites, repairRequest } from "./archive";
import { tr } from "./i18n";
import { IconRefresh } from "./icons";
import { ExistingBackupDialog } from "./ExistingBackupDialog";
import "./archiveCoverage.css";

const groups = [
  ["missing", "无归档记录"], ["cloud_only", "仅云端"], ["local_only", "仅本地"], ["both", "本地和云端"],
] as const;

interface Props {
  chooseExisting: () => Promise<string[]>;
  online: boolean;
  config: ArchiveConfig | null;
  current: boolean;
  busy: boolean;
  activeId?: string;
  lastId?: string;
  onRefresh: () => void;
  onJob?: (job: ScanJob) => void;
  renderPlan: (plan: SyncPlan, config: ArchiveConfig) => ReactNode;
}

type Review = {
  scope: ArchiveRepair;
  name: string;
  label: string;
  config: ArchiveConfig;
  opener: HTMLButtonElement;
};

function RepairDialog({ review, disabled, close, onJob, renderPlan }: {
  review: Review;
  disabled: boolean;
  close: () => void;
  onJob: NonNullable<Props["onJob"]>;
  renderPlan: Props["renderPlan"];
}) {
  const { scope, name, label, config, opener } = review;
  const dialog = useRef<HTMLDialogElement>(null);
  const [preview, setPreview] = useState<ArchivePreview | null>(null);
  const [error, setError] = useState("");
  const [starting, setStarting] = useState(false);
  const submitted = useRef(false);

  useLayoutEffect(() => {
    const element = dialog.current!;
    element.showModal();
    return () => {
      element.close();
      opener.focus({ preventScroll: true });
    };
  }, [opener]);

  useEffect(() => {
    let current = true;
    // StrictMode replays effects. Only the live dialog should acquire a preview token.
    const timer = window.setTimeout(async () => {
      try {
        const result = await api.previewRepair(config, scope);
        if (!current) return;
        if (!matchesRepair(result, scope, config.target_location)) throw new Error(tr("预览范围不一致，请重新预览。"));
        setPreview(result);
      } catch (err) {
        if (current) setError(archiveMessage(err));
      }
    }, 0);
    return () => { current = false; window.clearTimeout(timer); };
  }, [config, scope]);

  const request = preview && repairRequest(preview, scope, config.target_location);
  const plan = preview?.plans[0];
  const insufficient = plan && (plan.estimated_write_bytes ?? plan.total_copy_bytes) > config.free_bytes;
  async function confirm() {
    if (disabled || insufficient || submitted.current || !request) return;
    submitted.current = true;
    setStarting(true);
    try {
      const job = await api.startArchiveJob(request);
      onJob(job);
      close();
    } catch (err) {
      setPreview(null);
      setStarting(false);
      setError(archiveMessage(err));
    }
  }

  return <dialog ref={dialog} className="trace-dialog archive-repair" aria-labelledby="repair-title"
    onCancel={event => { event.preventDefault(); if (!starting) close(); }}>
    <div className="apple-sheet">
      <div className="sheet-head">
        <h2 id="repair-title">{tr("预览补备份")}</h2>
        <button type="button" className="mini-btn" data-repair-cancel disabled={starting} onClick={close}>{tr("取消预览")}</button>
      </div>
      <strong>{name} · {tr(label)}</strong>
      <div className="row-sub">{tr("从此来源写入本地归档目录，保留源文件。不会上传、下载或解冻云端文件。")}</div>
      {error ? <div role="alert" className="archive-warning">{error}</div> :
        disabled && !starting ? <div role="alert" className="archive-warning">{tr("预览已失效，请重新预览并确认。")}</div> :
        !preview ? <div role="status">{tr("正在计算预览，尚未写入")}</div> :
        <>
          <div className="inset-list">{renderPlan(preview.plans[0], config)}</div>
          {!request ? <div role="status">{tr("本次没有需要写入的文件")}</div> :
            <div className="archive-actions">
              <button type="button" className="apple-btn primary" disabled={disabled || insufficient || starting} onClick={() => void confirm()}>
                {starting ? tr("正在启动归档…") : previewWrites(preview.plans[0]) === 1
                  ? tr("确认补备份 1 项") : tr("确认补备份 {0} 项", previewWrites(preview.plans[0]).toLocaleString())}
              </button>
            </div>}
        </>}
    </div>
  </dialog>;
}

export function ArchiveCoverage({ chooseExisting, online, config, current, busy, activeId, lastId, onJob, onRefresh, renderPlan }: Props) {
  const [sources, setSources] = useState<ArchiveCoverageSource[]>([]);
  const [selected, setSelected] = useState("");
  const [revision, setRevision] = useState(0);
  const [status, setStatus] = useState<"loading" | "ready" | "failed">("loading");
  const [review, setReview] = useState<Review | null>(null);
  const [existing, setExisting] = useState<{ source: ArchiveCoverageSource; opener: HTMLButtonElement } | null>(null);
  const key = configKey(config);
  useEffect(() => {
    if (!online || activeId) return;
    let live = true;
    setStatus("loading");
    api.archiveCoverage().then(result => {
      if (!live) return;
      if (!Array.isArray(result.sources)) throw new Error();
      setSources(result.sources);
      setStatus("ready");
    }).catch(() => { if (live) setStatus("failed"); });
    return () => { live = false; };
  }, [online, activeId, lastId, revision, key]);

  const source = sources.find(item => item.source_id === selected) ?? sources[0];
  const hint = !online ? tr("等待连接") : activeId ? tr("归档结束后更新记录")
    : status === "loading" ? tr("读取中…") : status === "failed" ? tr("无法读取归档记录，请刷新重试。")
    : !source ? tr("接入本地来源后可查看归档记录。") : "";
  const setup = !current || !config?.configured || !config.target_location || config.target_kind === "s3-oss"
    ? tr("请先保存本地归档目录。") : !config.volume_online ? tr("请检查目录或磁盘连接") : "";
  const blocked = busy || !!hint || !!setup || !onJob;

  return <section className="group-section archive-coverage" aria-labelledby="coverage-title">
    <div className="group-header-row">
      <strong id="coverage-title">{tr("归档覆盖")}</strong>
      {source && <select className="apple-input" aria-label={tr("接入来源")} value={source.source_id}
        title={source.name} onChange={e => setSelected(e.currentTarget.value)}>
        {sources.map(item => <option key={item.source_id} value={item.source_id}>{item.name}</option>)}
      </select>}
      <button type="button" className="icon-btn" title={tr("刷新")} aria-label={tr("刷新归档记录")}
        disabled={!online || !!activeId || status === "loading"} onClick={() => { onRefresh(); setRevision(n => n + 1); }}><IconRefresh /></button>
    </div>
    {hint ? <div role="status" className="archive-count">{hint}</div> : source && <>
      <div className="inset-list">
        {groups.map(([group, label]) => {
          const { count, bytes } = source.coverage[group];
          return <div className="list-row" key={group}>
            <div className="row-main">
              <strong>{tr(label)}</strong>
              <span>{count === 1 ? tr("1 项 · {0}", formatDiskBytes(bytes)) : tr("{0} 项 · {1}", count.toLocaleString(), formatDiskBytes(bytes))}</span>
            </div>
            {(group === "missing" || group === "cloud_only") && count > 0 &&
              <button type="button" className="mini-btn" disabled={blocked}
                aria-label={tr("预览补备份 · {0}", tr(label))} data-repair-group={group}
                onClick={event => config && setReview({
                  scope: { repair_source_id: source.source_id, repair_group: group },
                  config, label, name: source.name, opener: event.currentTarget,
                })}>{tr("预览补备份")}</button>}
          </div>;
        })}
      </div>
      <div className="existing-footer">
        <span className="archive-count">{tr("按来源文件统计。归档记录不代表原件已核验。")} {setup}</span>
        <button type="button" className="mini-btn" data-existing-open disabled={busy}
          onClick={event => setExisting({ source, opener: event.currentTarget })}>{tr("识别已有备份")}</button>
      </div>
    </>}
    {existing && <ExistingBackupDialog {...existing} choose={chooseExisting}
      disabled={busy || !!hint || source?.source_id !== existing.source.source_id}
      close={() => setExisting(null)} />}
    {review && onJob && <RepairDialog review={review} renderPlan={renderPlan} onJob={onJob}
      disabled={blocked || key !== configKey(review.config) || source?.source_id !== review.scope.repair_source_id}
      close={() => setReview(null)} />}
  </section>;
}
