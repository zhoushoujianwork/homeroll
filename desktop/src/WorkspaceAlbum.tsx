import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { api, type WorkspaceItem, type WorkspacePage } from "./api";
import { formatBytes } from "./archive";
import { IconDrive } from "./icons";
import { tr } from "./i18n";
import { tierConfirmation, type TierBatch } from "./tierLayout";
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

function AlbumDialog({ busy, onSetup, onArchived, opener, close }: Props & { opener: HTMLButtonElement; close: () => void }) {
  const dialog = useRef<HTMLDialogElement>(null);
  const [ready, setReady] = useState(false);
  const [offset, setOffset] = useState(0);
  const [revision, reload] = useState(0);
  const [page, setPage] = useState<WorkspacePage>();
  const [plan, setPlan] = useState<TierBatch>();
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
  }, [page, plan, error, working]);

  function refresh(nextReady = ready, nextOffset = offset, message = "") {
    setPage(undefined);
    setReady(nextReady);
    setOffset(nextOffset);
    setError("");
    setNotice(message);
    setPlan(undefined);
    reload(n => n + 1);
  }
  function back() {
    pendingFocus.current = "[data-workspace-preview]";
    setPlan(undefined);
    setError("");
  }
  async function toggle(item: WorkspaceItem) {
    if (!page || locked) return;
    setWorking(tr("正在核对文件…"));
    setError("");
    setNotice("");
    try {
      await api.setWorkspaceReady(page.revision, item, !ready);
      pendingFocus.current = '[aria-pressed="true"]';
      refresh();
    } catch {
      setError(tr("无法更新标记，请重新扫描工作层并重试。"));
    } finally {
      setWorking("");
    }
  }
  async function preview() {
    if (!page || !ready || locked) return;
    setWorking(tr("读取中…"));
    setError("");
    setNotice("");
    try {
      const batch = await api.previewTierBatch(page.revision, "ready", offset);
      if (!batch.preview_id || !batch.items?.length) {
        setError(tr("没有可归档的项目，请刷新。"));
        return;
      }
      setSelected([]);
      pendingFocus.current = "[data-workspace-select]";
      setPlan(batch);
    } catch {
      setError(tr("请检查归档目标并重新预览。"));
    } finally {
      setWorking("");
    }
  }
  const approval = plan && tierConfirmation("ready", plan, false, selected);
  async function archive() {
    if (!approval || locked) return;
    setWorking(tr("处理中…"));
    try {
      const result = await api.applyTierBatch(approval);
      const receipt = tr("已归档 {0} 项，工作副本已保留。", result.completed);
      pendingFocus.current = '[aria-pressed="true"]';
      refresh(true, offset, [receipt, ...(result.warnings ?? []).map(w => tr(w))].join(" "));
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
      if (!working) plan ? back() : close();
    }} onKeyDown={event => {
      if (!event.nativeEvent.isComposing && (event.metaKey || event.ctrlKey) && event.key.toLowerCase() === "w") {
        event.preventDefault();
        if (!working) close();
      }
    }}>
    <header>
      <h2 id="workspace-title">{plan ? tr("归档预览") : tr("SSD 工作层")}</h2>
      {!plan && <button className="mini-btn" disabled={!!working || (!page && !error)}
        onClick={() => refresh()}>{tr("刷新")}</button>}
      <button data-workspace-close className="mini-btn" disabled={!!working} onClick={close}>{tr("关闭")}</button>
    </header>
    {working && <div role="status">{working}</div>}
    {error && <div role="alert">{error}</div>}
    {notice && <div role="status">{notice}</div>}
    {!page && !error && <div role="status">{tr("读取中…")}</div>}
    {page && (!page.workspace ? <>
      <p>{tr("在分层存储中选择 SSD 文件夹，查看待处理素材。")}</p>
      <footer><button className="apple-btn primary" data-workspace-setup
        onClick={() => { close(); onSetup(); }}>{tr("设置工作层")}</button></footer>
    </> : plan ? <>
      <p>{tr("仅复制勾选项到本地归档盘，保留工作副本。")}</p>
      <ul className="workspace-list">
        {plan.items.map((item, i) => {
          const name = item.original_name || item.source.split(/[\\/]/).pop() || item.source;
          return <li key={item.source}>
            <input type="checkbox" data-workspace-select={i} aria-label={tr("选择 {0}", name)}
              disabled={locked} checked={selected.includes(i)}
              onChange={e => setSelected(e.target.checked ? [...selected, i] : selected.filter(n => n !== i))} />
            <details>
              <summary>{name} · {formatBytes(item.bytes)} → {item.targets.map(targetName).join(" · ")}</summary>
              <div>{tr("来源")} · {item.source}</div>
              {item.targets.map(path => <div key={path}>{tr("写入位置")} · {path}</div>)}
            </details>
          </li>;
        })}
      </ul>
      {plan.warnings?.map((w, i) => <p key={i}>{tr(w)}</p>)}
      <footer>
        <span>{tr("已选 {0} 项 · {1}", selected.length, formatBytes(selected.reduce((sum, i) => sum + plan.items[i].bytes, 0)))}</span>
        <button className="apple-btn secondary" data-workspace-back disabled={!!working} onClick={back}>{tr("返回")}</button>
        <button className="apple-btn primary" data-workspace-confirm disabled={!approval || locked}
          onClick={archive}>{tr("归档所选项")}</button>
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
      {!ready && page.items.length > 0 && <p>{tr("标记完成后可在「待归档」中预览和归档。")}</p>}
      {page.items.length ? <ul className="workspace-list">
        {page.items.map(item => {
          const name = item.original_name || item.source.split(/[\\/]/).pop() || item.source;
          const label = ready ? tr("撤销完成") : tr("标记完成");
          return <li key={item.replica_id} data-workspace-item>
            <div className="workspace-thumb"><Thumbnail item={item} workspace={page.workspace} /></div>
            <details><summary>{name} · {formatBytes(item.bytes)}</summary><div>{item.source}</div></details>
            <button className="apple-btn secondary" data-workspace-toggle aria-label={label + " · " + name}
              disabled={locked} onClick={() => toggle(item)}>{label}</button>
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
          disabled={locked} onClick={preview}>{tr("预览归档")}</button>}
      </footer>}
    </>)}
  </dialog>;
}
