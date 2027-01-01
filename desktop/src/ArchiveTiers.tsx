import { useEffect, useRef, useState, type PointerEvent } from "react";
import type { ArchivePane } from "./ArchivePanel";
import { ArchiveResults } from "./ArchiveResults";
import { api, type ArchiveResultsPage } from "./api";
import { archiveMessage, formatBytes } from "./archive";
import { IconApplePhotos, IconCloud, IconDrive } from "./icons";
import { tr } from "./i18n";
import { accepts, editStage, moveTier, setWorkspace, workspaceSelection, tierConfirmation, tierDownloadBytes, type Retention, type TierAction, type TierBatch, type TierLayout, type TierNode, type TierSafety, type TierState } from "./tierLayout";
import "./archiveTiers.css";

interface Props {
  lastJobId?: string;
  pane: ArchivePane;
  onPane: (pane: ArchivePane) => void;
  online: boolean;
  busy: boolean;
  onRefresh?: () => void;
  onOpenTrash?: () => void;
}
type Review = { action: "save"; plan: TierState & { preview_id: string } }
  | { action: TierAction; plan: TierBatch; consent?: boolean; selected?: number[] };

function levelName(i: number, count: number, workspace?: string) {
  return i === 0 ? tr("接入层") : i === count - 1 ? tr("最终归档层") : workspace ? tr("SSD 工作层") : tr("中转层 {0}", i);
}
function retentionLabel(value: Retention = "keep") {
  if (value === "keep") return tr("始终保留");
  if (value === "after") return tr("归档后申请释放");
  return tr("保留 {0} 天", value);
}

function LayoutEditor({ layout, nodes, disks, selection, onEdit }: {
  selection: ReturnType<typeof workspaceSelection>;
  disks: ArchiveResultsPage["disks"];
  layout: TierLayout;
  nodes: TierNode[];
  onEdit: (layout: TierLayout) => void;
}) {
  const { levels, release } = layout;
  const count = levels.length;
  const [over, setOver] = useState<number>();
  const [moving, setMoving] = useState<string>();
  const pressed = useRef<{ id: number; x: number; y: number } | undefined>(undefined);
  const root = useRef<HTMLDivElement>(null);
  function target(event: PointerEvent, node: TierNode) {
    const hit = document.elementFromPoint(event.clientX, event.clientY)?.closest<HTMLElement>("[data-tier-index]");
    if (!hit || !root.current?.contains(hit)) return;
    const i = Number(hit.dataset.tierIndex);
    if (accepts(node, i, count)) return i;
  }
  function cancel() {
    pressed.current = undefined;
    setMoving(undefined);
    setOver(undefined);
  }
  function card(id: string, i: number) {
    const node = nodes.find(item => item.id === id);
    if (!node) return null;
    const name = node.name || node.location;
    const move = (j: number) => onEdit(moveTier(layout, node, j));
    const movable = levels.some((_, j) => j !== i && accepts(node, j, count));
    const bottom = i === count - 1;
    // An input folder's scan count does not describe managed final copies.
    const archive = bottom && node.kind === "local" && disks.find(d => d.path === node.location && d.count > 0);
    return <div key={id} className="tier-card" data-moving={moving === id}
      data-movable={movable} title={node.location}
      onPointerDown={e => {
        if (e.currentTarget.closest("fieldset:disabled") || !movable || !e.isPrimary || e.button !== 0 || (e.target as HTMLElement).closest("select,label")) return;
        e.currentTarget.setPointerCapture(e.pointerId);
        pressed.current = { id: e.pointerId, x: e.clientX, y: e.clientY };
      }}
      onPointerMove={e => {
        const start = pressed.current;
        if (!start || start.id !== e.pointerId || Math.hypot(e.clientX - start.x, e.clientY - start.y) < 5) return;
        setMoving(id);
        setOver(target(e, node));
      }}
      onPointerUp={e => {
        if (pressed.current?.id !== e.pointerId) return;
        const to = target(e, node);
        if (to != null && to !== i) move(to);
        cancel();
      }}
      onLostPointerCapture={cancel} onPointerCancel={cancel}>
      <div className="tier-line">
        <span aria-hidden className="tier-icon">{node.kind === "s3-oss" ? <IconCloud size={18} /> :
          node.kind === "apple-photos" ? <IconApplePhotos size={18} /> : <IconDrive />}</span>
        <strong>{name}</strong>
        {movable && <label className="tier-menu" title={tr("移动到其他层")}>
          <span aria-hidden>⇅</span>
          <select value={i} aria-label={tr("移动 {0}", name)} onChange={e => move(Number(e.target.value))}>
            {levels.map((_, j) => <option key={j} value={j} disabled={!accepts(node, j, count)}>{levelName(j, count, layout.workspace)}</option>)}
          </select>
        </label>}
      </div>
      <div className="tier-caption">
        {node.kind === "local" && !node.online && <span className="tier-attention">{tr("离线")} · </span>}
        {archive ? tr("{0} 份副本", archive.count.toLocaleString()) + " · " + formatBytes(archive.bytes)
          : node.bytes > 0 ? tr("{0} 项 · {1}", node.count.toLocaleString(), formatBytes(node.bytes)) :
          node.count > 0 ? tr("{0} 项", node.count.toLocaleString()) : node.kind === "local" && node.online ? tr("本地文件夹") : node.location}
      </div>
      {!bottom && (node.can_release && id !== layout.workspace ? <select className="tier-retain" aria-label={tr("{0} 的保留策略", name)}
        value={release?.[id] ?? "keep"} onChange={e => onEdit({ ...layout, release: { ...release, [id]: e.target.value as Retention } })}>
        {(["keep", "after", "30", "90", "365"] as const).map(value =>
          <option key={value} value={value}>{retentionLabel(value)}</option>)}
      </select> : <small>{tr("仅保留")}</small>)}
    </div>;
  }

  const candidates = nodes.filter(node => accepts(node, 1, 3));
  const selected = candidates.find(n => n.id === layout.workspace);
  const complex = count > 3 || (count === 3 && levels[1].length > 1);
  return <div className="tiers-board" ref={root}>
    <label className="tier-line tier-workspace">
      {tr("SSD 工作层")}
      {selection === "auto" && <small data-workspace-auto>{tr("已自动选择")}</small>}
      <select data-tier-workspace title={selected?.location} value={layout.workspace ?? ""} disabled={complex || !candidates.length}
        onChange={e => onEdit(setWorkspace(layout, candidates.find(n => n.id === e.target.value)))}>
        <option value="">{selection === "unmatched" ? tr("暂无匹配") : tr("不启用")}</option>
        {candidates.map(n => <option key={n.id} value={n.id}
          disabled={!layout.workspace && count === 3 && !!levels[1].length && !levels[1].includes(n.id)}>
          {n.name ? n.name + " · " : ""}{n.location}
        </option>)}
      </select>
    </label>
    <small className="tier-help">{complex ? tr("使用工作层前，请先合并中转层，只保留一个中转位置。")
      : layout.workspace ? tr("待处理项先复制到工作层，处理后勾选归档。工作副本不计入备份，常规归档不变。")
      : selection === "off" ? tr("关闭后不会自动选盘。选择文件夹即可重新启用。")
      : tr("Mac 首次设置时会自动识别已接入的外接 SSD，也可手动选择文件夹。")}</small>
    {levels.map((level, i) => <div key={i}>
      {i > 0 && <div className="tier-between">
        <span aria-hidden>↓</span>
        {!layout.workspace && count < 5 && <button type="button" onClick={() => onEdit(editStage(layout, i, false))}>{tr("添加中转层")}</button>}
      </div>}
      <div className="tier-zone" data-tier-index={i} data-workspace-id={i === 1 ? layout.workspace : undefined} data-over={over === i} data-bottom={i === count - 1}>
        <div className="tier-line">
          <b>{levelName(i, count, layout.workspace)}</b>
          {i === count - 1 && <small>{tr("{0} 个对等目标", level.length)}</small>}
          {i > 0 && i < count - 1 && level.length === 0 &&
            <button type="button" className="mini-btn" onClick={() => onEdit(editStage(layout, i, true))}>{tr("移除空层")}</button>}
        </div>
        {level.length ? <div className="tier-grid">{level.map(id => card(id, i))}</div>
          : <div className="tier-empty">{tr("拖入存储，或在卡片菜单中选择此层")}</div>}
      </div>
    </div>)}
  </div>;
}

function SafetySummary({ safety }: { safety: TierSafety }) {
  const labels = {
    verified: tr("已核验，可申请释放"),
    missing: tr("缺少本地副本或记录"),
    unverified: tr("未通过核验"),
    pending_cloud: tr("待下载核验"),
  };
  const examples = safety.examples ?? [];
  return <section className="tier-summary tier-safety" data-tier-safety aria-label={tr("本批安全检查")}>
    <strong>{tr("释放预览")} · {tr("本批安全检查")}</strong>
    <dl>
      {(["verified", "missing", "unverified", "pending_cloud"] as const).map(kind => {
        const { count, bytes } = safety[kind];
        if (kind === "pending_cloud" && !count) return null;
        return <div key={kind} data-safety-kind={kind}>
          <dt>{labels[kind]}</dt>
          <dd>{tr("{0} 项 · {1}", count.toLocaleString(), formatBytes(bytes))}</dd>
        </div>;
      })}
    </dl>
    {!!examples.length && <details>
      <summary>{tr("查看保留原件的原因")}</summary>
      <ul>
        {examples.map(({source, reason}, i) => <li key={i}>
          <b>{labels[reason]}</b> · {source}
        </li>)}
      </ul>
      <small>{tr("这里只列出部分示例。请检查原件和副本，确认归档盘相互独立后再试。")}</small>
    </details>}
  </section>;
}

function CloudSummary({ cloud }: { cloud: NonNullable<TierBatch["cloud"]> }) {
  return <div className="tier-summary">
    <b>{tr("云端核验 · 已检查 {0} 项", cloud.checked.toLocaleString())}</b>
    <dl className="tier-cloud-counts">
      {([["本地未通过", cloud.local_missing], ["无有效云端记录", cloud.unmapped],
        ["云端未通过", cloud.blocked], ["可尝试取回", cloud.ready]] as const).map(([label, value]) =>
        <div key={label}><dt>{tr(label)}</dt><dd>{value.toLocaleString()}</dd></div>)}
    </dl>
    <small>{tr("预览只检查对象状态，不下载或解冻。可尝试取回的原件仍需完整校验。")}</small>
  </div>;
}

function tierWarning(message: string) {
  const skipped = /^(\d+) 项因路径重叠、文件变化或独立归档副本不足已跳过。$/.exec(message);
  return skipped ? tr("{0} 项因路径重叠、文件变化或独立归档副本不足已跳过。", skipped[1]) : tr(message);
}

function ReviewDetails({ review, stores, onSelect }: { review: Review; stores: TierNode[]; onSelect: (selected: number[]) => void }) {
  const byRoot = stores.filter(n => n.location).sort((a, b) => b.location.length - a.location.length);
  function targetLabel(path: string) {
    const node = byRoot.find(n => path.startsWith(n.location + "/") || path.startsWith(n.location + "\\"));
    return node && node.name && stores.filter(n => n.name === node.name).length === 1 ? node.name : path;
  }
  if (review.action === "save") {
    const { layout, nodes } = review.plan;
    return <>
      <strong>{tr("确认分层设置")}</strong>
      <small>{tr("只保存本页布局和策略。不会搬动文件或更改常规归档任务。")}</small>
      {layout.levels.map((level, i) => <div className="tier-summary" key={i}>
        <b>{levelName(i, layout.levels.length, layout.workspace)}</b>
        {level.map(id => {
          const node = nodes.find(n => n.id === id);
          return <details key={id}>
            <summary>{node?.name} · {i === layout.levels.length - 1 ? tr("永久保留") : retentionLabel(layout.release?.[id])}</summary>
            <small>{node?.location}</small>
          </details>;
        })}
      </div>)}
    </>;
  }
  const release = review.action === "release";
  const items = review.plan.items ?? [];
  const selectable = review.action === "stage" || review.action === "finish";
  const selected = review.selected ?? [];
  const safety = release ? review.plan.safety : undefined;
  return <>
    {safety ? <SafetySummary safety={safety} /> :
      <strong>{review.action === "stage" ? tr("暂存待处理项") : review.action === "finish" ? tr("归档已处理项")
        : release ? tr("释放预览") : tr("分层归档预览")} · {tr("{0} 项 · {1}", items.length,
        formatBytes(items.reduce((sum, item) => sum + item.bytes, 0)))}</strong>}
    {release && review.plan.cloud && <CloudSummary cloud={review.plan.cloud} />}
    {items.length ? <>
      <small>{review.action === "stage" ? tr("勾选要复制到 SSD 工作层的文件。保留原件，工作副本不计入备份。")
        : review.action === "finish" ? tr("只勾选已处理的文件。复制到最终归档层后，原件和工作副本均保留。")
        : !release ? tr("仅复制下列文件到本地目标，保留上层原件。")
        : safety?.pending_cloud.count ? tr("确认下载后会逐项核验云端原件，只有通过核验的文件才会移入废纸篓。")
        : tr("仅将下列上层原件移入废纸篓。请核对每份保留副本。")}</small>
      <ol className="tier-paths">
        {items.map((item, i) => {
          const name = item.original_name || item.source.split(/[\\/]/).pop() || item.source;
          return <li key={i} className={selectable ? "tier-choice" : undefined}>
            {selectable && <input type="checkbox" data-tier-select={i} aria-label={tr("选择 {0}", name)}
              checked={selected.includes(i)} onChange={e => onSelect(e.target.checked
                ? [...selected, i] : selected.filter(index => index !== i))} />}
            <details>
              <summary>
                <span className="tier-file">{name}</span>
                <span className="tier-route">{item.targets.map(targetLabel).join(" · ")}</span>
                <span>{formatBytes(item.bytes)}</span>
              </summary>
              <b>{release ? tr("移入废纸篓") : tr("来源")}</b>
              <div>{item.source}</div>
              <b>{release ? tr("保留副本") : tr("写入位置")}</b>
              {item.targets.map(path => <div key={path}>{path}</div>)}
              {release && item.cloud_uri && <>
                <b>{tr("云端原件")}{item.storage_class && " · " + item.storage_class}</b>
                <div>{item.cloud_uri}</div>
                {item.restore_expires_at && <small>{tr("解冻有效期至 {0}", new Date(item.restore_expires_at).toLocaleString())}</small>}
              </>}
            </details>
          </li>;
        })}
      </ol>
      {selectable && <small role="status">{tr("已选 {0} 项 · {1}", selected.length,
        formatBytes(selected.reduce((sum, i) => sum + items[i].bytes, 0)))}
        {!!review.plan.next_offset && " · " + tr("翻页会清空选择")}</small>}
    </> : <small>{tr("本批没有可执行的文件。")}</small>}
  </>;
}

export function ArchiveTiers({ lastJobId, pane, onPane, online, busy, onRefresh, onOpenTrash }: Props) {
  const [disks, setDisks] = useState<ArchiveResultsPage["disks"]>([]);
  const [released, setReleased] = useState(false);
  const [state, setState] = useState<TierState>();
  const [draft, setDraft] = useState<TierLayout>();
  const [review, setReview] = useState<Review>();
  const [error, setError] = useState("");
  const [result, setResult] = useState<string[]>([]);
  const [working, setWorking] = useState(false);
  const [reload, setReload] = useState(0);
  const [copied, setCopied] = useState(false);
  useEffect(() => {
    // Returning to a review requires a new preview and fresh cloud consent.
    if (pane !== "tiers" && review) setReview(undefined);
  }, [pane, review]);
  const panel = useRef<HTMLDivElement>(null);

  useEffect(() => {
    setState(undefined);
    setDraft(undefined);
    setError("");
    setReview(undefined);
    if (!online) return;
    const controller = new AbortController();
    api.archiveTiers(controller.signal).then(s => {
      if (!controller.signal.aborted) setState(s);
    }).catch(err => {
      if (!controller.signal.aborted) setError(err instanceof SyntaxError
        ? tr("分层存储不可用，请更新 RollMori 核心。") : tr(archiveMessage(err)));
    });
    return () => controller.abort();
  }, [online, reload]);

  useEffect(() => {
    if (review || error || result.length) panel.current?.scrollIntoView({ block: "nearest" });
  }, [review?.plan.preview_id, error, result]);

  function edit(next?: TierLayout) {
    setDraft(next);
    setReview(undefined);
    setResult([]);
    setError("");
  }

  async function preview(action: Review["action"], offset?: number) {
    if (!state || working || busy || !online) return;
    setReview(undefined);
    setError("");
    setResult([]);
    setWorking(true);
    try {
      if (action === "save" && draft) {
        const plan = await api.previewTiers(state.revision, draft);
        if ((plan.layout.workspace || "") !== (draft.workspace || "")) {
          setError(tr("分层存储不可用，请更新 RollMori 核心。"));
          return;
        }
        setReview({ action, plan });
      } else if (action !== "save" && !draft) {
        setReview({ action, plan: await api.previewTierBatch(state.revision, action, offset) });
      }
    } catch (err) {
      setError(tr(archiveMessage(err)));
    } finally {
      setWorking(false);
    }
  }

  async function apply() {
    if (!review?.plan.preview_id || working || busy || !online) return;
    setWorking(true);
    setError("");
    try {
      if (review.action === "save") {
        setReleased(false);
        setCopied(false);
        setState(await api.applyTiers(review.plan.preview_id));
        setDraft(undefined);
        setReload(n => n + 1);
        setResult([tr("分层设置已保存，未移动文件。")]);
      } else {
        if (!confirmation) return;
        const run = await api.applyTierBatch(confirmation);
        setCopied((review.action === "copy" || review.action === "finish") && run.completed > 0);
        setReleased(review.action === "release" && run.completed > 0);
        setResult([review.action === "release" ? tr("已移入废纸篓 {0} 项", run.completed) :
          review.action === "stage" ? tr("已复制到工作层 {0} 项", run.completed) :
          tr("已完成分层归档 {0} 项", run.completed), ...(run.warnings ?? []).map(w => tr(w))]);
        setReload(n => n + 1);
        onRefresh?.();
      }
    } catch (err) {
      setError(tr(archiveMessage(err)));
    } finally {
      setReview(undefined);
      setWorking(false);
    }
  }
  const layout = draft ?? state?.layout;
  const warnings = review ? review.plan.warnings : draft ? [] : state?.warnings;
  const batch = review && review.action !== "save" ? review : undefined;
  const download = batch && tierDownloadBytes(batch.action, batch.plan);
  const confirmation = batch && tierConfirmation(batch.action, batch.plan, !!batch.consent, batch.selected);
  const canConfirm = review?.action === "save" || !!confirmation;
  const runReady = review?.action === "save" || review?.plan.items?.length;
  return <>
    <div className="archive-pane" hidden={pane !== "overview"}>
    <ArchiveResults onConfigure={() => onPane("tiers")} onDisks={setDisks} online={online} refreshKey={`${reload}:${lastJobId ?? ""}`}
      releaseDisabled={busy || working || !state || !!draft}
      onRelease={() => { onPane("tiers"); void preview("release"); }} />
    </div>
    <div className="archive-pane" hidden={pane !== "tiers"}>
    <section className="group-section archive-tiers" data-ready={!!state} data-tauri-drag-region="false">
    <div className="tier-line">
      <strong className="tier-heading">{tr("分层存储")}</strong>
      {draft && <small>{tr("未保存")}</small>}
      {online && !review && (draft ?
        <button type="button" disabled={working} className="mini-btn" onClick={() => edit()}>{tr("撤销更改")}</button> :
        <button type="button" disabled={working} className="mini-btn" onClick={() => { edit(); setReload(n => n + 1); }}>{tr("刷新")}</button>)}
    </div>
      <div className="tier-info" ref={panel}>
        {error && <div role="alert" className="tier-notice">{error}</div>}
        {result.length > 0 && <div className="tier-receipt" role="status">
          <div>{result.map((s, i) => <div key={i}>{s}</div>)}</div>
          {copied && <button type="button" className="mini-btn" data-tier-results onClick={() => onPane("overview")}>{tr("查看归档成果")}</button>}
          {released && onOpenTrash && <button type="button" className="mini-btn" data-tier-trash onClick={onOpenTrash}>{tr("前往回收站")}</button>}
        </div>}
        {!online ? tr("等待连接") : !state && !error ? tr("读取中…") : working ? tr("处理中…") : null}
      </div>
      {state && layout && <fieldset disabled={working || busy || !online}>
        {review ? <ReviewDetails key={review.plan.preview_id} review={review} stores={state.nodes}
          onSelect={selected => batch && setReview({ ...batch, selected })} /> : <>
          {!layout.workspace && <small>{tr("拖动存储卡片调整层级。底层各保留一份原件。")}</small>}
          <LayoutEditor disks={disks} layout={layout} nodes={state.nodes ?? []}
            selection={workspaceSelection(state, layout)} onEdit={edit} />
          {Object.values(layout.release ?? {}).some(value => value !== "keep") &&
            <small>{tr("保留期从文件修改日算起。每次释放前都需要确认。")}</small>}
          {state.nodes.some(n => n.kind === "s3-oss") &&
            <small>{tr("云端写入请用常规归档。深度冷归档不会自动解冻。")}</small>}
        </>}
        {warnings && warnings.length > 0 && <div className="tier-notice">{warnings.map((w, i) => <div key={i}>{tierWarning(w)}</div>)}</div>}
        {batch && download !== undefined &&
          <label className="tier-notice tier-download">
            <input type="checkbox" checked={!!batch.consent}
              onChange={e => setReview({ ...batch, consent: e.target.checked })} />
            <span>{tr("同意下载完整云端原件（预计 {0}）并校验 SHA-256，可能产生流量和取回费用。", formatBytes(download))}
              <small>{tr("每项校验通过后才移入废纸篓。校验失败的原件继续保留。")}</small>
            </span>
          </label>}
        <div className="tier-actions">
          {review ? <>
            <button type="button" className="apple-btn secondary" data-tier-back onClick={() => setReview(undefined)}>{tr("返回")}</button>
            {batch && (batch.plan.next_offset ?? 0) > 0 && <button type="button" className="apple-btn secondary"
              data-tier-next onClick={() => void preview(batch.action, batch.plan.next_offset)}>{tr("查看下一批")}</button>}
            {!!runReady && review.plan.preview_id && <button type="button" data-tier-confirm disabled={!canConfirm} className={"apple-btn " +
              (review.action === "release" ? "danger" : "primary")} onClick={() => void apply()}>
              {review.action === "save" ? tr("确认保存布局") : review.action === "release" ?
                tr("确认移入废纸篓") : review.action === "stage" ? tr("复制到工作层") :
                review.action === "finish" ? tr("归档所选项") : tr("确认复制")}</button>}
          </> : draft ?
            <button type="button" className="apple-btn primary" data-tier-preview="save" onClick={() => void preview("save")}>{tr("预览分层设置")}</button> :
            <>
              <button type="button" className="apple-btn secondary" data-tier-preview="release" onClick={() => void preview("release")}>{tr("预览释放")}</button>
              {layout.workspace ? <>
                <button type="button" className="apple-btn secondary" data-tier-preview="finish" onClick={() => void preview("finish")}>{tr("归档已处理项")}</button>
                <button type="button" className="apple-btn primary" data-tier-preview="stage" onClick={() => void preview("stage")}>{tr("暂存待处理项")}</button>
              </> : <button type="button" className="apple-btn primary" onClick={() => void preview("copy")}>{tr("预览分层归档")}</button>}
            </>}
        </div>
      </fieldset>}
  </section>
    </div>
  </>;
}
