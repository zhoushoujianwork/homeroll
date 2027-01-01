import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { api, type WorkspaceItem, type WorkspacePage } from "./api";
import { formatBytes } from "./archive";
import { IconDrive } from "./icons";
import { tr } from "./i18n";
import { tierConfirmation, tierDownloadBytes, type TierBatch } from "./tierLayout";
import "./workspaceAlbum.css";

type Props = { busy: boolean; onSetup: () => void; onArchived: () => void };

export function WorkspaceAlbum(props: Props) {
  const [opener, setOpener] = useState<HTMLButtonElement>();
  return <>
    <button type="button" data-workspace-open className="source-filter-chip workspace-open"
      aria-haspopup="dialog" onClick={event => setOpener(event.currentTarget)}>
      <IconDrive />{tr("待处理")}
    </button>
    {opener && createPortal(<AlbumDialog {...props} opener={opener} close={() => setOpener(undefined)} />, document.body)}
  </>;
}

function targetName(path: string) {
  const parts = path.split(/[\\/]/);
  const folder = parts.findIndex(part => /^(RollMori|HomeRoll)-Originals$/i.test(part));
  return parts[folder - 1] || parts[parts.length - 2] || path;
}

function Thumbnail({ item, workspace }: { item: WorkspaceItem; workspace: string }) {
  const [failed, setFailed] = useState(false);
  // The local display endpoint may stream the entire file. Avoid requesting
  // video originals, panoramas, RAWs and oversized files for a list thumbnail.
  const ext = item.source.split(".").pop()?.toLowerCase() ?? "";
  if (!failed && item.replica_id && item.bytes <= 16 * 1024 * 1024 && /^(jpe?g|png|heic|heif|webp|avif)$/.test(ext)) {
    return <img src={api.mediaFileURL(item.replica_id) + "&workspace=" + encodeURIComponent(workspace)} alt="" loading="lazy" decoding="async" onError={() => setFailed(true)} />;
  }
  return <span aria-hidden="true">{ext.length <= 6 ? ext.toUpperCase() : "FILE"}</span>;
}

type Review = { action: "ready" | "workspace_release"; plan: TierBatch };

function AlbumDialog({ busy, onSetup, onArchived, opener, close }: Props & { opener: HTMLButtonElement; close: () => void }) {
  const dialog = useRef<HTMLDialogElement>(null);
  const [ready, setReady] = useState(false);
  const [offset, setOffset] = useState(0);
  const [revision, reload] = useState(0);
  const [page, setPage] = useState<WorkspacePage>();
  const [review, setReview] = useState<Review>();
  const plan = review?.plan;
  const release = review?.action === "workspace_release";
  const [consent, setConsent] = useState(false);
  const [picked, setPicked] = useState<string[]>([]);
  const [poster, setPoster] = useState<number>();
  const [frameState, setFrameState] = useState<"loading" | "ready" | "failed">("loading");
  const frame = poster === undefined ? undefined : page?.items[poster];
  const stop = useRef(false);
  const [marking, setMarking] = useState(false);
  const [selected, setSelected] = useState<number[]>([]);
  const [working, setWorking] = useState("");
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const pendingFocus = useRef("");
  const locked = busy || !!working;

  useLayoutEffect(() => {
    const element = dialog.current!;
    element.showModal();
    return () => {
      element.close();
      opener.focus({ preventScroll: true });
    };
  }, [opener]);

  useEffect(() => {
    const controller = new AbortController();
    api.workspace(ready, offset, controller.signal).then(data => {
      if (controller.signal.aborted) return;
      if (offset && !data.items.length) {
        setOffset(Math.max(offset - 20, 0));
        return;
      }
      setPage(data);
    }).catch(() => {
      if (!controller.signal.aborted) setError(tr("无法读取工作层，请检查磁盘连接并重试。"));
    });
    return () => controller.abort();
  }, [ready, offset, revision]);

  useLayoutEffect(() => {
    if (!pendingFocus.current || (!page && !error)) return;
    const root = dialog.current!;
    (root.querySelector<HTMLElement>(pendingFocus.current) ??
      root.querySelector<HTMLElement>('[aria-pressed="true"], [data-workspace-close]'))?.focus();
    pendingFocus.current = "";
  }, [page, plan, error, working, poster]);

  function refresh(nextReady = ready, nextOffset = offset, message = "") {
    setPage(undefined);
    setReady(nextReady);
    setOffset(nextOffset);
    setError("");
    setNotice(message);
    setReview(undefined);
    setPicked([]);
    reload(n => n + 1);
  }
  function back() {
    if (poster !== undefined) {
      pendingFocus.current = '[data-workspace-poster="' + poster + '"]';
      setPoster(undefined);
      return;
    }
    pendingFocus.current = release ? "[data-workspace-release]" : "[data-workspace-preview]";
    setReview(undefined);
    setError("");
  }

  async function toggle(items: WorkspaceItem[]) {
    if (!page || locked || !items.length) return;
    setError("");
    setNotice("");
    stop.current = false;
    setMarking(items.length > 1);
    let done = 0;
    let failed = false;
    try {
      for (const item of items) {
        if (stop.current) break;
        setWorking(tr("正在更新标记 · {0}/{1}", done + 1, items.length));
        await api.setWorkspaceReady(page.revision, item, !ready);
        done++;
      }
    } catch {
      failed = true;
    } finally {
      pendingFocus.current = '[aria-pressed="true"]';
      refresh(ready, offset, items.length > 1 ? tr("已更新 {0}/{1} 项", done, items.length) : "");
      if (failed) setError(tr("无法更新标记，请重新扫描工作层并重试。"));
      setMarking(false);
      setWorking("");
    }
  }

  async function preview(action: Review["action"], start: number) {
    if (!page || (action === "ready" && !ready) || locked) return;
    setWorking(tr("读取中…"));
    setError("");
    setNotice("");
    setSelected([]);
    setConsent(false);
    try {
      const batch = await api.previewTierBatch(page.revision, action, start);
      if (action === "ready" && (!batch.preview_id || !batch.items?.length)) {
        setError(tr("没有可归档的项目，请刷新。"));
        return;
      }
      pendingFocus.current = batch.items?.length ? "[data-workspace-select]" : "[data-workspace-back]";
      setReview({ action, plan: batch });
    } catch {
      setReview(undefined);
      setError(tr("请检查归档目标并重新预览。"));
    } finally {
      setWorking("");
    }
  }
  const approval = review && tierConfirmation(review.action, review.plan, consent, selected);
  const download = review && tierDownloadBytes(review.action, review.plan);
  async function apply() {
    if (!approval || locked) return;
    setWorking(tr("处理中…"));
    try {
      const result = await api.applyTierBatch(approval);
      const receipt = release ? tr("已移入废纸篓 {0} 项", result.completed)
        : tr("已归档 {0} 项，工作副本已保留。", result.completed);
      pendingFocus.current = '[aria-pressed="true"]';
      refresh(ready, offset, [receipt, ...(result.warnings ?? []).map(w => tr(w))].join(" "));
      onArchived();
    } catch {
      back();
      setError(tr("请检查归档目标并重新预览。"));
    } finally {
      setWorking("");
    }
  }

  return <dialog ref={dialog} className="trace-dialog workspace-album" data-workspace-album
    aria-labelledby="workspace-title" onCancel={event => {
      event.preventDefault();
      if (!working) plan || frame ? back() : close();
    }} onKeyDown={event => {
      if (!event.nativeEvent.isComposing && (event.metaKey || event.ctrlKey) && event.key.toLowerCase() === "w") {
        event.preventDefault();
        if (!working) close();
      }
    }}>
    <header>
      <h2 id="workspace-title">{frame ? tr("画面预览") : release ? tr("回收暂存副本") : plan ? tr("归档预览") : tr("SSD 工作层")}</h2>
      {!plan && !frame && page?.workspace && <button className="mini-btn" data-workspace-release
        disabled={locked} onClick={() => preview("workspace_release", 0)}>{tr("预览回收")}</button>}
      {!plan && !frame && <button className="mini-btn" disabled={!!working || (!page && !error)}
        onClick={() => refresh()}>{tr("刷新")}</button>}
      <button data-workspace-close className="mini-btn" disabled={!!working} onClick={close}>{tr("关闭")}</button>
    </header>
    {working && <div role="status">{working} {marking &&
      <button className="mini-btn" onClick={() => { stop.current = true; setWorking(tr("正在停止")); }}>{tr("停止")}</button>}</div>}
    {error && <div role="alert">{error}</div>}
    {notice && <div role="status">{notice}</div>}
    {!page && !error && <div role="status">{tr("读取中…")}</div>}
    {page && (!page.workspace ? <>
      <p>{page.workspace_disabled ? tr("工作层已关闭。可在分层存储中重新启用。")
        : tr("尚未匹配到工作层。Mac 会自动识别已接入的外接 SSD。")}</p>
      <footer><button className="apple-btn secondary" data-workspace-setup
        onClick={() => { close(); onSetup(); }}>{tr("查看分层存储")}</button></footer>
    </> : frame ? <>
      <p>{frame.original_name || frame.source} · {formatBytes(frame.bytes)}</p>
      {frameState === "loading" && <p role="status">{tr("读取中…")}</p>}
      {frameState === "failed" ? <p role="alert">{tr("无法生成预览。请检查文件和本机解码工具。")}</p> :
        <img data-workspace-frame alt={tr("画面预览")} hidden={frameState !== "ready"}
          src={api.mediaFileURL(frame.replica_id) + "&workspace=" + encodeURIComponent(page.workspace) + "&poster=1"}
          onError={() => setFrameState("failed")} onLoad={() => setFrameState("ready")} />}
      <footer><button className="apple-btn secondary" data-workspace-back onClick={back}>{tr("返回")}</button></footer>
    </> : plan ? <>
      <p>{release ? tr("仅回收已完成的暂存副本。核验通过后移入废纸篓，空间可能不会立即释放。")
        : tr("仅复制勾选项到本地归档盘，保留工作副本。")}</p>
      {!!plan.items?.length && <ul key={plan.preview_id} className="workspace-list">
        {plan.items.map((item, i) => {
          const name = item.original_name || item.source.split(/[\\/]/).pop() || item.source;
          return <li key={item.source}>
            <input type="checkbox" data-workspace-select={i} aria-label={tr("选择 {0}", name)}
              disabled={locked} checked={selected.includes(i)}
              onChange={e => {
                setConsent(false);
                setSelected(e.target.checked ? [...selected, i] : selected.filter(n => n !== i));
              }} />
            <details>
              <summary>{name} · {formatBytes(item.bytes)}
                {release ? " · " + tr("保留副本") + " · " : " → "}{item.targets.map(targetName).join(" · ")}</summary>
              <div>{release ? tr("移入废纸篓") : tr("来源")} · {item.source}</div>
              {item.targets.map(path => <div key={path}>{release ? tr("保留副本") : tr("写入位置")} · {path}</div>)}
              {item.cloud_uri && <div>{tr("云端原件")} · {item.cloud_uri} {item.storage_class}</div>}
            </details>
          </li>;
        })}
      </ul>}
      {plan.warnings?.map((w, i) => <p key={i}>{tr(w)}</p>)}
      {download !== undefined && <label className="workspace-consent">
        <input type="checkbox" data-workspace-consent disabled={locked || !selected.length} checked={consent}
          onChange={e => setConsent(e.target.checked)} />
        {tr("同意下载完整云端原件（预计 {0}）并校验 SHA-256，可能产生流量和取回费用。",
          formatBytes(selected.length ? selected.reduce((sum, i) => sum + (plan.items[i].cloud_uri ? plan.items[i].bytes : 0), 0) : download))}
      </label>}
      <footer>
        <span>{tr("已选 {0} 项 · {1}", selected.length, formatBytes(selected.reduce((sum, i) => sum + plan.items[i].bytes, 0)))}</span>
        <button className="apple-btn secondary" data-workspace-back disabled={!!working} onClick={back}>{tr("返回")}</button>
        {release && !!plan.next_offset && <button className="apple-btn secondary" data-workspace-next
          disabled={locked} onClick={() => preview("workspace_release", plan.next_offset!)}>{tr("查看下一批")}</button>}
        {!!plan.items?.length && <button className={release ? "apple-btn danger" : "apple-btn primary"}
          data-workspace-confirm disabled={!approval || locked} onClick={apply}>
          {release ? tr("确认移入废纸篓") : tr("归档所选项")}</button>}
      </footer>
    </> : <>
      <div className="segmented" role="group" aria-label={tr("SSD 工作层")}>
        {[false, true].map(value => <button key={String(value)} data-workspace-tab={value ? "ready" : "pending"}
          aria-pressed={ready === value} className={ready === value ? "active" : ""} disabled={!!working}
          onClick={() => {
            if (value === ready) return;
            pendingFocus.current = '[aria-pressed="true"]';
            refresh(value, 0);
          }}>{value ? tr("待归档") : tr("待处理")} · {value ? page.ready_count : page.pending_count}</button>)}
      </div>
      {page.items.length > 0 && <div className="workspace-batch">
        <label><input type="checkbox" data-workspace-all checked={picked.length === page.items.length}
          ref={el => { if (el) el.indeterminate = !!picked.length && picked.length !== page.items.length; }}
          disabled={locked} onChange={e => setPicked(e.target.checked ? page.items.map(item => item.replica_id) : [])} />
          {tr("本页全选")}</label>
        {picked.length > 0 && <button className="apple-btn primary" data-workspace-batch disabled={locked}
          onClick={() => toggle(page.items.filter(item => picked.includes(item.replica_id)))}>
          {ready ? tr("撤销完成 · {0}", picked.length) : tr("标记完成 · {0}", picked.length)}</button>}
      </div>}
      {page.items.length ? <ul className="workspace-list">
        {page.items.map((item, index) => {
          const name = item.original_name || item.source.split(/[\\/]/).pop() || item.source;
          const label = ready ? tr("撤销完成") : tr("标记完成");
          return <li key={item.replica_id} data-workspace-item>
            <input type="checkbox" data-workspace-pick={index} aria-label={tr("选择 {0}", name)} disabled={locked}
              checked={picked.includes(item.replica_id)}
              onChange={e => setPicked(e.target.checked ? [...picked, item.replica_id] : picked.filter(id => id !== item.replica_id))} />
            {/\.(insv|mp4|mov|lrv|360|insp)$/i.test(item.source) ?
              <button className="workspace-thumb" data-workspace-poster={index} disabled={locked}
                aria-label={tr("预览画面 · {0}", name)} onClick={() => {
                  setFrameState("loading");
                  setPoster(index);
                  pendingFocus.current = "[data-workspace-back]";
                }}>{item.source.split(".").pop()?.toUpperCase()}<span>{tr("预览")}</span></button> :
              <div className="workspace-thumb"><Thumbnail item={item} workspace={page.workspace} /></div>}
            <details><summary>{name} · {formatBytes(item.bytes)}</summary><div>{item.source}</div></details>
            <button className="apple-btn secondary" data-workspace-toggle aria-label={label + " · " + name}
              disabled={locked || picked.length > 0} onClick={() => toggle([item])}>{label}</button>
          </li>;
        })}
      </ul> : <p>{ready ? tr("标记完成的素材会出现在这里。") : tr("工作层暂无待处理素材。")}</p>}
      {(offset > 0 || !!page.next_offset || (ready && !!page.items.length)) && <footer>
        {(offset > 0 || !!page.next_offset) && <>
          <button className="mini-btn" data-workspace-prev disabled={!offset || !!working}
            onClick={() => refresh(ready, Math.max(offset - 20, 0))}>{tr("上一页")}</button>
          <span>{tr("第 {0} 页", Math.floor(offset / 20) + 1)}</span>
          <button className="mini-btn" data-workspace-next disabled={!page.next_offset || !!working}
            onClick={() => refresh(ready, page.next_offset)}>{tr("下一页")}</button>
        </>}
        {ready && !!page.items.length && <button className="apple-btn primary" data-workspace-preview
          disabled={locked || !!picked.length} onClick={() => preview("ready", offset)}>{tr("预览归档")}</button>}
      </footer>}
    </>)}
  </dialog>;
}
