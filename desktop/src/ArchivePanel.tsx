import { useEffect, useRef, useState } from "react";
import type { ArchiveConfig, ArchiveTarget, ScanJob, StorageVolume, SyncPlan, SyncPlanItem } from "./api";
import { archiveMessage, cloudKey, cloudPath, displayDestination, emptyCloud, formatBytes, hasCloud, hasKeys, matchingVolume, previewWrites } from "./archive";
import type { ArchiveState } from "./useArchive";
import { tr } from "./i18n";
import { IconDrive, IconCopy, IconRefresh } from "./icons";
import "./archive.css";

function CloudIcon() {
  return (
    <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8">
      <path d="M6 19a4.5 4.5 0 0 1-.9-8.9A7 7 0 0 1 19 11a4 4 0 0 1 0 8Z" />
    </svg>
  );
}

interface LocalProps {
  state: ArchiveState;
  volumes: StorageVolume[];
  detecting: boolean;
  refresh: () => void;
  choose: () => Promise<string[]>;
}

function LocalFolder({ state, volumes, detecting, refresh, choose }: LocalProps) {
  const location = state.draft.target_location;
  const volume = matchingVolume(location, volumes);
  const saved = state.saved?.target_location === location ? state.saved : null;
  function select(path: string) {
    state.edit({ target_location: path, volume_name: matchingVolume(path, volumes)?.name || "" });
  }
  return (
    <div className="archive-folder">
      <div className="group-header-row">
        <label htmlFor="archive-directory" className="row-title">{tr("本地归档目录")}</label>
        <div className="form-row">
          {saved?.volume_online && !volume && <span className="muted">{tr("剩余")} {formatBytes(saved.free_bytes)}</span>}
          {saved && location && !saved.volume_online && !volume && <span className="pill warn">{tr("请检查目录或磁盘连接")}</span>}
          {volumes.length > 0 && (
            <select className="apple-input" aria-label={tr("本地外接盘")} value={volume?.mount_path ?? ""}
              onChange={e => {
                const drive = volumes.find(v => v.mount_path === e.target.value);
                if (drive) select(drive.suggested_path);
              }}>
              <option value="" disabled>{tr("选择外接盘")}</option>
              {volumes.map(v => <option key={v.mount_path} value={v.mount_path} disabled={!v.writable}>
                {v.name} · {v.writable ? tr("可用 {0}", formatBytes(v.free_bytes)) : tr("只读")}
              </option>)}
            </select>
          )}
          <button className="icon-btn" type="button" title={tr("重新检测外接盘")} aria-label={tr("重新检测外接盘")}
            disabled={detecting} onClick={refresh}><IconRefresh /></button>
        </div>
      </div>
      <div className="form-row">
        <input id="archive-directory" className="apple-input grow" value={location}
          onChange={e => select(e.target.value)} placeholder="/Volumes/Backup/HomeRoll" />
        <button className="apple-btn secondary" type="button" onClick={async () => {
          const [path] = await choose();
          if (path) select(path);
        }}>{tr("选择目录…")}</button>
      </div>
    </div>
  );
}

function CloudSettings({ state }: { state: ArchiveState }) {
  const { draft: { cloud, target_kind: mode }, changeCloud, keys, enterKeys } = state;
  const local = mode === "local";
  const ready = hasCloud(cloud);
  const title = local ? tr("家庭台账云端设置") : tr("云端归档目录");
  return (
    <div className="archive-cloud">
      <div className="group-header-row">
        <span className="row-title">{title}</span>
        <label className="archive-check"><input type="checkbox" checked={cloud.path_style}
          onChange={e => changeCloud({ path_style: e.target.checked })} />{tr("路径式寻址（MinIO）")}</label>
      </div>
      <div className="archive-fields">
        <label>{tr("服务地址（Endpoint）")}
          <input className="apple-input" type="url" spellCheck={false} value={cloud.endpoint}
            placeholder="https://oss-cn-hangzhou.aliyuncs.com" onChange={e => changeCloud({ endpoint: e.target.value })} />
        </label>
        <label>{tr("区域（Region）")}
          <input className="apple-input" spellCheck={false} value={cloud.region}
            placeholder="oss-cn-hangzhou" onChange={e => changeCloud({ region: e.target.value })} />
        </label>
        <label>{tr("存储桶（Bucket）")}
          <input className="apple-input" spellCheck={false} value={cloud.bucket}
            placeholder="my-bucket" onChange={e => changeCloud({ bucket: e.target.value })} />
        </label>
        <label>{tr("目录前缀（可选）")}
          <input className="apple-input" spellCheck={false} value={cloud.prefix}
            placeholder="family" onChange={e => changeCloud({ prefix: e.target.value })} />
        </label>
        <label>Access Key ID
          <input className="apple-input" type="password" autoComplete="off" disabled={!ready} value={keys.access_key_id}
            placeholder={tr("执行时需要")} onChange={e => enterKeys({ access_key_id: e.target.value.trim() })} />
        </label>
        <label>Secret Access Key
          <input className="apple-input" type="password" autoComplete="off" disabled={!ready} value={keys.secret_access_key}
            placeholder={tr("执行时需要")} onChange={e => enterKeys({ secret_access_key: e.target.value.trim() })} />
        </label>
      </div>
      <div className="group-header-row">
        <div className="row-sub">
          {local ? tr("仅供家庭台账同步，照片仍归档到本地。") : tr("支持兼容 S3 的 OSS、COS、R2 和 MinIO。")}
          {" "}{tr("密钥仅在本次运行中使用。")}
        </div>
        {local && <button type="button" className="mini-btn" onClick={() => changeCloud(emptyCloud)}>{tr("清空配置")}</button>}
      </div>
    </div>
  );
}

function ArchiveRules({ state }: { state: ArchiveState }) {
  const { draft, edit, saved } = state;
  const compact = draft.target_kind !== "local" || state.showCloud;
  const [expanded, setExpanded] = useState(false);
  const screenshot = draft.screenshot_mode === "compress"
    ? tr("压缩为 JPG") : draft.screenshot_mode === "skip" ? tr("跳过不归档") : tr("原样归档");
  const burst = draft.burst_mode === "best_only" ? tr("只归档最佳张") : tr("归档全部连拍");
  return (
    <section className="group-section">
      {compact ? (
        <button className="archive-disclosure archive-rules" type="button" aria-expanded={expanded}
          onClick={() => setExpanded(!expanded)}>
          <span>{tr("归档规则")}</span>
          <small>{tr("截图")} · {screenshot}　{tr("连拍")} · {burst}</small>
          <span aria-hidden>{expanded ? "⌃" : "⌄"}</span>
        </button>
      ) : <div className="group-header">{tr("归档规则")}</div>}
      <div className="inset-list" hidden={compact && !expanded}>
        <div className="list-row">
          <div className="row-main">
            <label className="row-title" htmlFor="archive-screenshots">{tr("截图")}</label>
            {saved && saved.screenshot_count > 0 && (
              <div className="row-sub">{tr("{0} 张 · {1}", saved.screenshot_count, formatBytes(saved.screenshot_bytes))}</div>
            )}
          </div>
          <div className="form-row archive-rule-inputs">
            <select className="apple-input" id="archive-screenshots" value={draft.screenshot_mode}
              onChange={e => edit({ screenshot_mode: e.target.value as ArchiveConfig["screenshot_mode"] })}>
              <option value="compress">{tr("压缩为 JPG")}</option>
              <option value="original">{tr("原样归档")}</option>
              <option value="skip">{tr("跳过不归档")}</option>
            </select>
            {draft.screenshot_mode === "compress" && <>
              <select className="apple-input" aria-label={tr("压缩画质")} value={draft.screenshot_quality}
                onChange={e => edit({ screenshot_quality: Number(e.target.value) })}>
                {Array.from(new Set([70, 78, 85, draft.screenshot_quality])).sort((a, b) => a - b).map(q =>
                  <option value={q} key={q}>{tr("画质 {0}%", q)}</option>)}
              </select>
              <select className="apple-input" aria-label={tr("长边上限")} value={draft.screenshot_max_edge}
                onChange={e => edit({ screenshot_max_edge: Number(e.target.value) })}>
                {Array.from(new Set([1920, 2560, 0, draft.screenshot_max_edge])).map(n =>
                  <option key={n} value={n}>{n ? n + " px" : tr("保持原尺寸")}</option>)}
              </select>
            </>}
          </div>
        </div>
        <div className="list-row">
          <label className="row-title" htmlFor="archive-bursts">{tr("连拍")}</label>
          <select id="archive-bursts" className="apple-input" value={draft.burst_mode}
            onChange={e => edit({ burst_mode: e.target.value as ArchiveConfig["burst_mode"] })}>
            <option value="best_only">{tr("只归档最佳张")}</option>
            <option value="all">{tr("归档全部连拍")}</option>
          </select>
        </div>
        {draft.target_kind === "local" && (
          <div className="list-row">
            <div className="row-main">
              <label className="row-title" htmlFor="archive-original">{tr("清理时保留一份源文件")}</label>
              <div className="row-sub">{draft.keep_one_source
                ? tr("仅清理多余副本。清理前需再次确认。")
                : tr("清理后可仅保留归档副本。清理前需再次确认。")}</div>
            </div>
            <input id="archive-original" type="checkbox" checked={draft.keep_one_source}
              onChange={e => edit({ keep_one_source: e.target.checked })} />
          </div>
        )}
      </div>
    </section>
  );
}

function planItemActionMeta(
  action: SyncPlanItem["action"]
): { label: string; tone: "ok" | "info" | "warn" | "subtle" } {
  switch (action) {
    case "archive_copy":
      return { label: tr("归档原片"), tone: "ok" };
    case "archive_compress":
      return { label: tr("压缩截图"), tone: "info" };
    case "skip_burst":
      return { label: tr("跳过连拍"), tone: "subtle" };
    case "skip_duplicate":
      return { label: tr("跳过重复"), tone: "subtle" };
    case "skip_screenshot":
      return { label: tr("跳过截图"), tone: "subtle" };
    case "skip_archived":
      return { label: tr("已归档跳过"), tone: "ok" };
    case "quarantine_nonphoto":
      return { label: tr("隔离杂图"), tone: "warn" };
    default:
      return { label: action, tone: "subtle" };
  }
}

function PlanSummary({ plan, config }: { plan: SyncPlan; config: ArchiveConfig }) {
  const location = plan.target_kind === "local" || !config.cloud
    ? plan.target_location : config.cloud.endpoint + " · " + cloudPath(config.cloud);
  const bytes = plan.estimated_write_bytes ?? plan.total_copy_bytes;
  return (
    <div className="archive-summary">
      <div className="group-header-row">
        <strong>{plan.target_kind === "local" ? tr("本地") : tr("云端")}</strong>
        <strong>{tr("预计写入 {0} 项 · {1}", previewWrites(plan), formatBytes(bytes))}</strong>
      </div>
      <div className="archive-path">{location}</div>
      <div className="row-sub">
        {tr("原片 {0} · 压缩截图 {1} · 杂图 {2}", plan.copy_count, plan.compress_count ?? 0, plan.quarantine_count)}
      </div>
      <div className="row-sub">
        {tr("已归档 {0} · 跳过重复或截图 {1} · 跳过连拍 {2}", plan.already_archived_count ?? 0, plan.skip_count, plan.burst_skipped_count ?? 0)}
        {!!plan.non_local_count && " · " + tr("无本地文件 {0}", plan.non_local_count)}
      </div>
      {plan.target_kind === "local" && config.volume_online && bytes > config.free_bytes &&
        <div className="archive-warning">{tr("本地空间可能不足，可用 {0}", formatBytes(config.free_bytes))}</div>}
      {!!plan.items?.length && (
        <details>
          <summary>{tr("查看计划明细（前 {0} 项）", plan.items.length)}</summary>
          <div className="archive-lines">
            {plan.items.map((item, index) => {
              const badge = item.reason === "no_local_replica"
                ? { label: tr("无本地文件"), tone: "subtle" }
                : planItemActionMeta(item.action);
              return (
                <div className="list-row" key={index}>
                  <div className="row-main">
                    <div className="row-title mono" title={item.target_rel_path}>{item.target_rel_path || badge.label}</div>
                    <div className="row-sub mono" title={item.source_uri}>{item.source_uri}</div>
                  </div>
                  <span className={`pill ${badge.tone}`}>{badge.label}</span>
                </div>
              );
            })}
          </div>
        </details>
      )}
    </div>
  );
}

function statusLabel(status: ArchiveTarget["status"]) {
  switch (status) {
    case "pending": return tr("等待中");
    case "running": return tr("归档中");
    case "completed": return tr("已完成");
    case "failed": return tr("失败");
    case "cancelled": return tr("已停止");
  }
}

function JobProgress({ job, cancel, retry }: {
  job: ScanJob;
  cancel: (id: string) => void;
  retry?: () => void;
}) {
  const active = job.status === "running";
  const targets = job.archive_targets?.length ? job.archive_targets : [job];
  return (
    <section className="group-section">
      <div className="group-header-row">
        <span className="group-header">{active ? tr("归档进度") : tr("上次归档结果")}</span>
        {retry && (job.status === "failed" || job.status === "cancelled") &&
          <button type="button" className="mini-btn" onClick={retry}>{tr("重新预览补传")}</button>}
        {active && <button className="mini-btn danger" type="button" onClick={() => cancel(job.id)}>{tr("停止对齐")}</button>}
      </div>
      <div className="inset-list">
        {targets.map((target, i) => {
          const kind = "target_kind" in target ? target.target_kind : undefined;
          const total = target.total_items ?? 0;
          const done = target.processed_items ?? 0;
          return (
            <div key={i} className="archive-summary">
              <div className="group-header-row">
                <strong>{kind === "local" ? tr("本地") : kind === "s3-oss" ? tr("云端") : job.source_name}</strong>
                <span className={`pill ${target.status === "completed" ? "ok" : target.status === "failed" ? "warn" : "info"}`}>
                  {statusLabel(target.status)} · {done} / {total}
                </span>
              </div>
              {"target_location" in target && <div className="archive-path">{displayDestination(target.target_location)}</div>}
              {active && <progress value={done} max={total || 1} />}
              <div className="row-sub">
                {tr("写入 {0} 项 · {1} · 跳过已有 {2} · 无本地文件 {3}",
                  (target.copied_count ?? 0) + (target.compressed_count ?? 0), formatBytes(target.bytes_written ?? 0),
                  (target.skipped_archived ?? 0) + (target.skipped_existing ?? 0), target.skipped_non_local ?? 0)}
              </div>
              {target.error && <div className="archive-warning">{archiveMessage(target.error)}</div>}
            </div>
          );
        })}
      </div>
      {!!job.archive_targets?.length && job.error && !job.archive_targets.some(t => t.error) && <div className="archive-warning">{archiveMessage(job.error)}</div>}
      {active && job.current_file && <div className="archive-path">{job.current_file}</div>}
    </section>
  );
}

interface ArchivePanelProps extends LocalProps {
  online: boolean;
  busy: boolean;
  running: ScanJob[];
  last: ScanJob | null;
  cancel: (id: string) => void;
}

export function ArchivePanel({ state, online, busy, running, last, cancel, ...localProps }: ArchivePanelProps) {
  const { draft, saved, phase, preview, current, error, keys, edit, save, confirm } = state;
  const mode = draft.target_kind;
  const showCloud = mode !== "local" || state.showCloud;
  const waiting = busy || !online || !saved || phase !== "idle" || running.length > 0;
  const needsKeys = mode !== "local" && !hasKeys(keys);
  const writable = !!preview?.preview_id && preview.plans.some(plan => previewWrites(plan) > 0);
  const review = useRef<HTMLDivElement>(null);
  const progress = useRef<HTMLDivElement>(null);
  const activeId = running[0]?.id;
  const alert = useRef<HTMLDivElement>(null);
  const counts = mode === "both"
    ? tr("本地 {0} · 云端 {1} · 两端都有 {2}", saved?.local_archived_count ?? 0, saved?.cloud_archived_count ?? 0, saved?.both_archived_count ?? 0)
    : tr("已归档 {0} 项", mode === "local" ? saved?.local_archived_count ?? 0 : saved?.cloud_archived_count ?? 0);
  const modes = [
    { id: "local", name: tr("本地"), note: tr("文件夹或外接盘"), icon: <IconDrive /> },
    { id: "s3-oss", name: tr("云端"), note: tr("S3 兼容存储"), icon: <CloudIcon /> },
    { id: "both", name: tr("双备份"), note: tr("本地和云端各一份"), icon: <IconCopy /> },
  ] as const;

  useEffect(() => {
    if (error) alert.current?.scrollIntoView({ block: "nearest" });
  }, [error]);
  useEffect(() => {
    if (preview) review.current?.scrollIntoView({ block: "nearest", behavior: "smooth" });
  }, [preview]);
  useEffect(() => {
    if (activeId) progress.current?.scrollIntoView({ block: "nearest" });
  }, [activeId]);

  return (
    <>
      <fieldset className="archive-editor" disabled={waiting}>
        <section className="group-section">
          <div className="group-header-row">
            <span className="group-header">{tr("照片存到哪里")}</span>
            <span className="archive-count">{!saved ? tr("读取中…") : current ? (saved.configured ? counts : tr("请选择归档位置")) : tr("未保存")}</span>
          </div>
          <div className="archive-modes" role="group" aria-label={tr("照片存到哪里")}>
            {modes.map(m => (
              <button type="button" key={m.id} aria-pressed={mode === m.id}
                onClick={() => {
                  if (mode === m.id) return;
                  state.setShowCloud(m.id === "local" && !!(draft.cloud.endpoint || draft.cloud.bucket) && !hasCloud(draft.cloud));
                  edit({ target_kind: m.id });
                }}>
                <span className="archive-mode-icon" aria-hidden>{m.icon}</span>
                <span><strong>{m.name}</strong><small>{m.note}</small></span>
                <span className="archive-tick" aria-hidden>{mode === m.id && "✓"}</span>
              </button>
            ))}
          </div>
          <div className="inset-list">
            {mode !== "s3-oss" && <LocalFolder {...localProps} state={state} />}
            {mode === "local" && (
              <button className="archive-disclosure" type="button" aria-expanded={state.showCloud}
                onClick={() => state.setShowCloud(!state.showCloud)}>
                <CloudIcon />
                <span>{tr("家庭台账云端设置")}</span>
                <small>{hasCloud(draft.cloud) ? draft.cloud.bucket : tr("可选")}</small>
                <span aria-hidden>{state.showCloud ? "⌃" : "⌄"}</span>
              </button>
            )}
            {showCloud && <CloudSettings state={state} />}
          </div>
        </section>

        <ArchiveRules state={state} />
        <div className="archive-actions">
          <div className="row-main">
            <div className="row-sub">{tr("只归档可读取的本地文件，保留源文件。")}</div>
            {current && saved?.last_aligned_at && <div className="row-sub">{tr("上次归档 {0}", new Date(saved.last_aligned_at).toLocaleString())}</div>}
          </div>
          <button className="apple-btn secondary" type="button" onClick={() => void save(false)}>
            {phase === "saving" ? tr("保存中...") : tr("保存设置")}
          </button>
          <button className="apple-btn primary" type="button" onClick={() => void save(true)}>
            {phase === "preview" ? tr("计算中...") : current ? tr("预览归档") : tr("保存并预览")}
          </button>
        </div>
      </fieldset>

      {error && <div ref={alert} role="alert" className="archive-warning">{error}</div>}
      {preview && saved && (
        <div className="group-section" ref={review}>
          <div className="group-header">{tr("归档预览")}</div>
          <div className="inset-list">
            {preview.plans.map(plan => <PlanSummary plan={plan} config={saved} key={plan.id} />)}
          </div>
          <div className="archive-actions">
            <div className="row-sub">{!writable ? tr("本次没有需要写入的文件") :
              needsKeys ? tr("请先填写本次会话的云端密钥") : tr("确认后开始后台归档，源文件保持不变。")}</div>
            <button type="button" className="apple-btn primary" disabled={waiting || !writable || needsKeys}
              onClick={() => void confirm()}>
              {mode === "both" ? tr("确认双备份") : mode === "s3-oss" ? tr("确认上传云端") : tr("确认写入本地")}
            </button>
          </div>
        </div>
      )}
      {(running.length > 0 || last) && (
        <div ref={progress}>
          {running.length ? running.map(job => <JobProgress job={job} cancel={cancel} key={job.id} />)
            : last && <JobProgress job={last} cancel={cancel}
                retry={!waiting && current && !preview ? () => void save(true) : undefined} />}
        </div>
      )}
    </>
  );
}

export type LedgerAction = "push" | "pull" | "both";

export function FamilyCloud({ state, device, setDevice, configure, sync, disabled }: {
  state: ArchiveState;
  device: string;
  setDevice: (name: string) => void;
  configure: () => void;
  sync: (action: LedgerAction) => void;
  disabled: boolean;
}) {
  const [action, setAction] = useState<LedgerAction>("both");
  const cloud = state.saved?.cloud;
  const connected = cloud && hasCloud(cloud);
  const ready = connected && hasKeys(state.familyKeys) && cloudKey(state.draft.cloud) === cloudKey(cloud);
  return (
    <section className="group-section family-cloud">
      <div className="group-header">{tr("跨设备同步")}</div>
      <div className="inset-list">
        <div className="list-row">
          <span className="archive-mode-icon"><CloudIcon /></span>
          <div className="row-main">
            <div className="row-title">{tr("只同步家庭台账，不传照片原片")}</div>
            <div className="row-sub">{tr("台账包含成员、照片信息和文件位置。")}</div>
            {connected
              ? <div className="archive-path">{cloud.endpoint} · {cloudPath(cloud, true)}</div>
              : <div className="row-sub">{tr("在「归档同步」设置云端存储，照片仍可只保存在本地。")}</div>}
            {connected && !ready && <div className="row-sub">{tr("请在「归档同步」填写本次会话的密钥。")}</div>}
          </div>
          <button className={`apple-btn ${ready ? "secondary" : "primary"}`} type="button" onClick={configure}>
            {connected ? tr("管理云端设置") : tr("设置云端存储")}
          </button>
        </div>
        {connected && (
          <form className="list-row" onSubmit={e => { e.preventDefault(); if (!disabled && ready && device.trim()) sync(action); }}>
            <label className="row-title" htmlFor="family-device">{tr("本机名称")}</label>
            <input id="family-device" className="apple-input grow" value={device} onChange={e => setDevice(e.target.value)} />
            <select className="apple-input" aria-label={tr("同步方向")} value={action}
              onChange={e => setAction(e.target.value as LedgerAction)}>
              <option value="both">{tr("双向同步台账")}</option>
              <option value="push">{tr("推送本机台账")}</option>
              <option value="pull">{tr("拉取并合并台账")}</option>
            </select>
            <button type="submit" className="apple-btn primary" disabled={disabled || !ready || !device.trim()}>
              {tr("确认同步")}
            </button>
          </form>
        )}
      </div>
    </section>
  );
}
