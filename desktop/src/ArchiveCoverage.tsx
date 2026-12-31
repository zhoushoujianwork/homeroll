import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { api, type ArchiveConfig, type ArchiveCoverageSource, type ArchivePreview, type ArchiveRepair, type ScanJob, type SyncPlan } from "./api";
import { archiveMessage, configKey, formatDiskBytes, matchesRepair, previewWrites, repairRequest } from "./archive";
import { tr } from "./i18n";
import { IconArchiveCheck, IconCloud, IconDrive, IconFolder, IconRefresh } from "./icons";
import { BackupAdviceCard } from "./BackupAdviceCard";
import { ExistingBackupDialog } from "./ExistingBackupDialog";
import "./archiveCoverage.css";
import "./coverageSummary.css";

const groups = [
  ["missing", "未归档到目标"], ["cloud_only", "仅云端"], ["local_only", "仅本地"], ["both", "本地和云端"],
] as const;

interface Props {
  visible: boolean;
  chooseExisting: () => Promise<string[]>;
  online: boolean;
  config: ArchiveConfig | null;
  current: boolean;
  busy: boolean;
  activeId?: string;
  lastId?: string;
  tierRevision?: number;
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
  const copiesOnly = plan && !(plan.compress_count || plan.quarantine_count || plan.already_archived_count ||
    plan.skip_count || plan.burst_skipped_count || plan.non_local_count);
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
    onKeyDown={event => {
      if (!event.nativeEvent.isComposing && (event.metaKey || event.ctrlKey) && event.key.toLowerCase() === "w") {
        event.preventDefault();
        if (!starting) close();
      }
    }}
    onCancel={event => { event.preventDefault(); if (!starting) close(); }}>
    <div className="apple-sheet">
      <div className="repair-heading">
        <span className="coverage-symbol" aria-hidden="true"><IconDrive /></span>
        <div>
          <h2 id="repair-title">{tr("预览补备份")}</h2>
          <div className="archive-count">{name} · {tr(label)}</div>
        </div>
      </div>
      {error ? <div role="alert" className="archive-warning">{error}</div> :
        disabled && !starting ? <div role="alert" className="archive-warning">{tr("预览已失效，请重新预览并确认。")}</div> :
        !preview ? <div role="status">{tr("正在计算预览，尚未写入")}</div> :
        <>
          <div className="inset-list" data-copies-only={copiesOnly}>{renderPlan(preview.plans[0], config)}</div>
          {request ? <div className="row-sub">{scope.repair_group === "unregistered"
            ? tr("只补未归档且未登记的文件。保留原件，不访问云端。")
            : tr("从此来源写入本地归档目录，保留源文件。不会上传、下载或解冻云端文件。")}</div>
            : <div role="status">{tr("本次没有需要写入的文件")}</div>}
        </>}
      <div className="repair-actions">
        <button type="button" className="apple-btn secondary" data-repair-cancel disabled={starting} onClick={close}>{tr("取消")}</button>
        {request && plan && <div className="archive-actions">
          <button type="button" className="apple-btn primary" disabled={disabled || insufficient || starting} onClick={() => void confirm()}>
            {starting ? tr("正在启动归档…") : previewWrites(plan) === 1
              ? tr("确认补备份 1 项") : tr("确认补备份 {0} 项", previewWrites(plan).toLocaleString())}
          </button>
        </div>}
      </div>
    </div>
  </dialog>;
}

// Keep the entry point discoverable after a user dismisses a background
// check. The open dialog owns its own live preview and confirmation token.
function ReviewLabel({ source }: { source: string }) {
  const [label, setLabel] = useState("识别已有备份");
  useEffect(() => {
    const controller = new AbortController();
    let timer: number;
    async function read() {
      try {
        const task = await api.existingTask(source, controller.signal);
        if (controller.signal.aborted || task.state === "idle" || task.source_id !== source) return;
        if (task.state === "running") {
          setLabel("查看核验进度");
          timer = window.setTimeout(read, 3000);
        } else if (task.state === "paused") setLabel("核验已暂停");
        else if (task.state === "completed") setLabel("查看核验结果");
        else if (task.state === "failed") setLabel("核验未完成");
      } catch {
        // A temporary status failure must not hide the manual review action.
        if (!controller.signal.aborted) setLabel("识别已有备份");
      }
    }
    void read();
    return () => { controller.abort(); window.clearTimeout(timer); };
  }, [source]);
  return tr(label);
}

export function ArchiveCoverage({ visible, chooseExisting, online, config, current, busy, activeId, lastId, tierRevision, onJob, onRefresh, renderPlan }: Props) {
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
  }, [online, activeId, lastId, revision, tierRevision, key]);

  const source = sources.find(item => item.source_id === selected) ?? sources[0];
  const hint = !online ? tr("等待连接") : activeId ? tr("归档结束后更新记录")
    : status === "loading" ? tr("读取中…") : status === "failed" ? tr("无法读取归档记录，请刷新重试。")
    : !source ? tr("接入本地来源后可查看归档记录。") : "";
  const setup = !current || !config?.configured || !config.target_location || config.target_kind === "s3-oss"
    ? tr("请先保存本地归档目录。") : !config.volume_online ? tr("请检查目录或磁盘连接") : "";
  const blocked = busy || !!hint || !!setup || !onJob;

  const local = source ? source.coverage.local_only.count + source.coverage.both.count : 0;
  const pending = source && (source.coverage.missing.count > 0 || source.coverage.cloud_only.count > 0);
  function row([group, label]: typeof groups[number]) {
    if (!source) return null;
    const { count, bytes } = source.coverage[group];
    const repairable = group === "missing" || group === "cloud_only";
    return <div className="list-row" key={group} hidden={!count && repairable}>
      <span className="coverage-symbol" aria-hidden="true">
        {group === "missing" ? <IconFolder size={17} /> : group === "cloud_only" ? <IconCloud size={17} /> :
          group === "local_only" ? <IconDrive /> : <IconArchiveCheck />}
      </span>
      <div className="row-main">
        <strong>{tr(label)}</strong>
        <span>{count === 1 ? tr("1 项 · {0}", formatDiskBytes(bytes)) : tr("{0} 项 · {1}", count.toLocaleString(), formatDiskBytes(bytes))}</span>
      </div>
      {repairable && count > 0 &&
        <button type="button" className="mini-btn" disabled={blocked}
          aria-label={tr("按来源预览 · {0}", tr(label))} data-repair-group={group}
          onClick={event => config && setReview({
            scope: { repair_source_id: source.source_id, repair_group: group },
            config, label, name: source.name, opener: event.currentTarget,
          })}>{tr("按来源预览")}</button>}
    </div>;
  }

  return <>
    {visible && !hint && <BackupAdviceCard key={JSON.stringify([key, lastId, revision, tierRevision])}
      sources={sources} disabled={blocked} setup={setup}
      onPreview={(action, name, label, opener) => {
        if (blocked || !config) return;
        setSelected(action.source_id);
        setReview({ scope: { repair_source_id: action.source_id, repair_group: action.group },
          config, name, label, opener });
      }} />}
    <section className="group-section archive-coverage" aria-labelledby="coverage-title">
    <div className="group-header-row">
      <strong id="coverage-title">{tr("来源明细 · 按文件统计")}</strong>
      {source && <select className="apple-input" aria-label={tr("接入来源")} value={source.source_id}
        title={source.name} onChange={e => setSelected(e.currentTarget.value)}>
        {sources.map(item => <option key={item.source_id} value={item.source_id}>{item.name}</option>)}
      </select>}
      <button type="button" className="icon-btn" title={tr("刷新")} aria-label={tr("刷新归档记录")}
        disabled={!online || !!activeId || status === "loading"} onClick={() => { onRefresh(); setRevision(n => n + 1); }}><IconRefresh /></button>
    </div>
    {hint ? <div role="status" className="archive-count">{hint}</div> : source && <>
      <div className="inset-list coverage-card">
        {groups.slice(0, 2).map(row)}
        <div className="coverage-footer">
          <details className="coverage-records" key={source.source_id}>
            <summary>{tr("本地归档")} · {local.toLocaleString()}</summary>
            {groups.slice(2).map(row)}
            <span className="archive-count">{tr("按来源文件统计。归档记录不代表原件已核验。")}</span>
          </details>
          <button type="button" className="apple-btn" data-existing-open disabled={busy}
            onClick={event => setExisting({ source, opener: event.currentTarget })}>
            <IconArchiveCheck />{existing ? tr("识别已有备份") : <ReviewLabel key={source.source_id} source={source.source_id} />}
          </button>
        </div>
      </div>
      {pending && setup && <div className="archive-count">{setup}</div>}
    </>}
    {existing && <ExistingBackupDialog {...existing} choose={chooseExisting}
      disabled={busy || !!hint || source?.source_id !== existing.source.source_id}
      onRepair={!blocked && pending && config && source.source_id === existing.source.source_id ? () => {
        setExisting(null);
        setReview({
          scope: { repair_source_id: source.source_id, repair_group: "unregistered" },
          config, label: "未登记项", name: source.name, opener: existing.opener,
        });
      } : undefined}
      close={() => setExisting(null)} />}
    {review && onJob && <RepairDialog review={review} renderPlan={renderPlan} onJob={onJob}
      disabled={blocked || key !== configKey(review.config) || source?.source_id !== review.scope.repair_source_id}
      close={() => setReview(null)} />}
  </section></>;
}
