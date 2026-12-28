import { onOptionsCleared, optionGeneration, savedNumber, saveOption } from "./rememberedOptions";
import { useEffect, useRef, useState, type ReactNode } from "react";
import { api } from "./api";
import {
  portraitStyle, type DiscoveryPhoto, type DiscoveryStatus, type IndexEdit, type IndexPreview,
  type IndexEvent, type IndexProgress, type Person, type Results, type Search,
} from "./discovery";
import { statusText, tr } from "./i18n";
import { IconUsers } from "./icons";
import { usePhotoTask } from "./usePhotoTask";
import "./discovery.css";

const message = (error: unknown) => error instanceof Error ? error.message : String(error);
const client = api.discovery;

// Only the background job belongs to App. Names, search text and unconfirmed
// previews are discarded when leaving the AI tab.
export function useIndexBuild(online: boolean) {
  const task = usePhotoTask<IndexEvent>("index", online);
  const [dismissedId, setDismissedId] = useState("");
  const snapshot = task.snapshot?.id !== dismissedId ? task.snapshot : null;
  let progress: IndexProgress | undefined;
  let error = task.error;
  for (const event of snapshot?.events ?? []) {
    if (event.stage === "error") error ||= event.message || tr("建立索引失败");
    else progress = event;
  }
  if (snapshot?.status === "failed") error ||= tr("建立索引失败");
  function reset() {
    setDismissedId(task.snapshot?.id ?? "");
    task.clearError();
  }
  return {
    running: task.pending || snapshot?.status === "running",
    progress,
    canceled: snapshot?.status === "cancelled",
    error,
    start(plan: IndexPreview, onAccepted: () => void) {
      reset();
      return task.start(async signal => {
        const result = await client.startBuild(plan, signal);
        if (!signal.aborted && (result.status === "running" || result.status === "completed")) onAccepted();
        return result;
      });
    },
    reset,
    stop: task.cancel,
    canStop: task.canCancel,
  };
}

type BuildTask = ReturnType<typeof useIndexBuild>;
type EditIntent = { edit: IndexEdit; subject?: DiscoveryPhoto; target?: Person; onApplied?: () => void };
type Preview = { kind: "index"; plan: IndexPreview }
  | ({ kind: "edit"; plan: { preview_id: string; count: number } } & EditIntent);

export function DiscoveryPanel({ task, online, searchOnly = false }: {
  task: BuildTask; online: boolean; searchOnly?: boolean;
}) {
  const title = searchOnly ? tr("本地索引") : tr("人物相册");
  const optionKey = searchOnly ? "search" : "people";
  const savedLimit = () => savedNumber(optionKey, [100, 1000, 0]);
  const [limit, setLimit] = useState(() => savedLimit() ?? 100);
  const [remember, setRemember] = useState(false);
  const [status, setStatus] = useState<DiscoveryStatus>();
  const [revision, setRevision] = useState(0);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [preview, setPreview] = useState<Preview>();
  useEffect(() => onOptionsCleared(() => { setLimit(100); setRemember(false); setPreview(undefined); }), []);
  const { running, progress } = task;
  const locked = !online || running || busy || !!preview;
  const refresh = () => setRevision(n => n + 1);

  useEffect(() => {
    setError("");
    setPreview(undefined);
    if (running || !online) {
      setStatus(undefined);
      return;
    }
    const controller = new AbortController();
    void client.status(controller.signal).then(value => {
      if (!controller.signal.aborted) setStatus({ ...value, people: value.people ?? [] });
    }).catch(err => {
      if (!controller.signal.aborted) {
        setStatus(undefined);
        setError(message(err));
      }
    });
    return () => controller.abort();
  }, [running, online, revision]);

  async function prepare(intent?: EditIntent) {
    if (locked) return;
    task.reset();
    setBusy(true);
    setError("");
    try {
      if (intent) setPreview({ kind: "edit", ...intent, plan: await client.edit(intent.edit) });
      else {
        const revision = optionGeneration();
        const plan = await client.preview(limit);
        if (revision !== optionGeneration()) return;
        setRemember(savedLimit() !== undefined);
        setPreview({ kind: "index", plan });
      }
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }

  async function confirm() {
    if (!preview || busy || !online) return;
    setPreview(undefined);
    if (preview.kind === "index") {
      const revision = optionGeneration();
      await task.start(preview.plan, () => {
        if (revision !== optionGeneration() || (!remember && savedLimit() === undefined)) return;
        if (!saveOption(optionKey, remember ? limit : undefined, revision)) {
          setError(tr("无法保存偏好设置，更改仅在本次使用期间生效。"));
        }
      });
      return;
    }
    setBusy(true);
    try {
      await client.apply(preview.plan);
      preview.onApplied?.();
      refresh();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <section className="group-section discovery" aria-label={title}>
      <div className="group-header-row">
        <div className="group-header-left">
          <span className="group-header">{title}</span>
          {status && <span className="pill subtle">{tr("已索引 {0} 张", status.indexed)}</span>}
        </div>
        {running
          ? <button type="button" className="apple-btn secondary" onClick={task.stop} disabled={!task.canStop}>{tr("停止索引")}</button>
          : <div className="form-row">
            <select className="apple-input" value={limit} disabled={locked || !status?.ready}
              aria-label={tr("索引范围")} onChange={e => setLimit(Number(e.target.value))}>
              {[100, 1000].map(n => <option key={n} value={n}>{tr("最近 {0} 张", n)}</option>)}
              <option value="0">{tr("全部本地照片")}</option>
            </select>
            <button type="button" className={status?.indexed ? "apple-btn secondary" : "apple-btn primary"}
              onClick={() => prepare()} disabled={locked || !status?.ready}>{tr("预览索引")}</button>
          </div>}
      </div>
      <div className="inset-panel discovery-body">
        <div role="status" className="discovery-meta">
          {running && (progress
            ? <><progress max={progress.total || 1} value={progress.indexed + progress.skipped} />
              {tr("正在处理 {0} / {1} 张 · 跳过 {2} 张", progress.indexed + progress.skipped, progress.total, progress.skipped)}</>
            : tr("正在准备照片…"))}
          {!running && task.canceled && tr("已停止，本次完成的索引已保留")}
          {!running && progress && (progress.stage === "done" || task.canceled || task.error) &&
            tr("本次已索引 {0} 张 · 跳过 {1} 张", progress.indexed, progress.skipped)}
          {!online && tr("等待连接 HomeRoll 核心服务…")}
          {online && !running && !error && (!status || busy) && tr("正在载入…")}
        </div>
        {(error || task.error) && <div role="alert" className="form-row">
          {statusText(error || task.error)}
          {!status && <button type="button" className="mini-btn" onClick={refresh}>{tr("重试")}</button>}
        </div>}
        {status && <>
          {!status.ready && <div className="form-row discovery-meta">
            {tr("本机模型未就绪。请在项目目录运行")} <code>make setup-photo-index</code>
            <button type="button" className="mini-btn" disabled={locked} onClick={refresh}>{tr("重试")}</button>
          </div>}
          {status.indexed > 0
            ? <Albums status={status} locked={locked} prepare={prepare} searchOnly={searchOnly} />
            : <div className="discovery-welcome">
              <span><IconUsers /></span>
              <div>
                <strong>{searchOnly ? tr("还没有已索引的照片") : tr("按人物浏览本地照片")}</strong>
                <div className="discovery-meta">{searchOnly
                  ? tr("先预览并确认建立索引，之后可以按画面描述搜索。也可以直接使用快速搜图。")
                  : tr("预览并确认建立本地索引后，可以浏览、命名和整理人物相册。")}</div>
              </div>
            </div>}
          <div className="discovery-footer discovery-meta">
            <span>{tr("仅在本机处理，原图只读")} · {searchOnly ? "SigLIP 2" : "YuNet / SFace"}</span>
            {!searchOnly && status.stored > 0 && <button className="discovery-link" type="button" disabled={locked}
              onClick={() => prepare({ edit: { action: "clear" } })}>{tr("清空索引")}</button>}
          </div>
        </>}
      </div>
      {preview && <PreviewDialog preview={preview} cancel={() => setPreview(undefined)} confirm={confirm}>
        <label className="archive-check">
          <input type="checkbox" checked={remember} onChange={event => setRemember(event.target.checked)} />
          {tr("记住本次索引范围")}
        </label>
      </PreviewDialog>}
    </section>
  );
}

function Dialog({ title, close, children }: { title: string; close: () => void; children: ReactNode }) {
  const ref = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    const modal = ref.current!;
    modal.showModal();
    return () => modal.close();
  }, []);
  return <dialog ref={ref} className="discovery-dialog" aria-label={title}
    onClick={e => { if (e.target === e.currentTarget) close(); }}
    onCancel={e => { e.preventDefault(); close(); }}
    onKeyDown={e => {
      e.stopPropagation();
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "w") { e.preventDefault(); close(); }
    }}>
    <div>{children}</div>
  </dialog>;
}

function PreviewDialog({ preview, cancel, confirm, children }: { preview: Preview; cancel: () => void; confirm: () => void; children: ReactNode }) {
  let title: string, info: string, action: string;
  const build = preview.kind === "index";
  const empty = build && !preview.plan.total;
  const clearing = !build && preview.edit.action === "clear";
  if (build) {
    title = tr("待索引 {0} 张本地照片", preview.plan.total);
    info = empty ? tr("当前范围内没有待索引的本地照片。")
      : tr("仅在本机保存图像和人脸特征。人物由你命名，可移出归错的人脸或清空索引。不会更改原图。");
    action = tr("确认建立索引");
  } else {
    const { edit, plan } = preview;
    if (edit.action === "split") {
      title = tr("将这张脸移出人物相册？");
      info = tr("这张脸会单独成组。保留原图和合影中的其他人物。");
      action = tr("确认移出");
    } else if (edit.action === "merge") {
      title = tr("这是同一个人吗？");
      info = tr("合并后共 {0} 张照片，保留已填写的名称。请仔细核对两组人脸。", plan.count);
      action = tr("确认合并");
    } else if (edit.action === "rename") {
      title = edit.name ? tr("命名为“{0}”？", edit.name) : tr("移除人物名称？");
      info = tr("更改仅用于此设备上的人物相册，共 {0} 张照片。", plan.count);
      action = tr("确认更改");
    } else {
      title = tr("清空本机照片与人物索引？");
      info = tr("将清除 {0} 张照片的图像和人脸特征、人物分组与名称。无法撤销，原图和标签会保留。", plan.count);
      action = tr("确认清空");
    }
  }
  return <Dialog title={title} close={cancel}>
    <div className="discovery-confirm">
      <h3>{title}</h3>
      {build ? <div className="form-row">
        {preview.plan.samples?.map(photo => <img key={photo.asset_id} alt={photo.name}
          src={api.mediaFileURL(photo.replica_id)} />)}
      </div> : preview.subject && <div className="form-row">
        {[preview.subject, preview.target].map((photo, i) => photo && <div className="discovery-pair" key={i}>
          <Portrait photo={photo} />
          {preview.target && <span>{photo.name || tr("未命名")}</span>}
        </div>)}
      </div>}
      <span>{info}</span>
      {build && !empty && children}
      <div className="form-row">
        <button type="button" className="apple-btn secondary" onClick={cancel}>{empty ? tr("返回") : tr("取消")}</button>
        {!empty && <button type="button" className={clearing ? "apple-btn danger" : "apple-btn primary"}
          onClick={confirm}>{action}</button>}
      </div>
    </div>
  </Dialog>;
}

function Portrait({ photo }: { photo: DiscoveryPhoto }) {
  const [size, setSize] = useState<[number, number]>();
  const [failed, setFailed] = useState(false);
  const style = size && photo.box && portraitStyle(photo.box, ...size);
  return <span className="discovery-face" aria-hidden="true">
    {failed || !photo.replica_id ? <IconUsers /> : <img alt="" loading="lazy" decoding="async"
      src={api.mediaFileURL(photo.replica_id)} style={style || { visibility: "hidden" }}
      onLoad={e => setSize([e.currentTarget.naturalWidth, e.currentTarget.naturalHeight])}
      onError={() => setFailed(true)} />}
  </span>;
}

function Pager({ start, size, total, go }: { start: number; size: number; total: number; go: (n: number) => void }) {
  if (total <= size) return null;
  return <span className="discovery-pager">
    <button type="button" className="mini-btn" aria-label={tr("上一页")}
      disabled={start === 0} onClick={() => go(Math.max(0, start - size))}>‹</button>
    {1 + Math.floor(start / size)} / {Math.ceil(total / size)}
    <button type="button" className="mini-btn" aria-label={tr("下一页")}
      disabled={start + size >= total} onClick={() => go(start + size)}>›</button>
  </span>;
}

function People({ people, selected, merging, select }: {
  people: Person[]; selected?: Person; merging: boolean; select: (person: Person) => void;
}) {
  const [filter, setFilter] = useState("");
  const [start, setStart] = useState(0);
  const size = 6;
  const filtered = people.filter(p => !filter || p.name?.toLowerCase().includes(filter.trim().toLowerCase()));
  const offset = start >= filtered.length ? 0 : start;
  return <>
    <div className="form-row">
      <strong>{merging ? tr("请选择同一人的另一组照片") : tr("人物相册 · {0} 组", people.length)}</strong>
      {(people.length > size || filter) && <input className="apple-input" type="search" value={filter}
        aria-label={tr("按名称筛选")} placeholder={tr("按名称筛选")} autoComplete="off"
        onChange={e => { setFilter(e.target.value); setStart(0); }} />}
      <Pager start={offset} size={size} total={filtered.length} go={setStart} />
    </div>
    <div className="discovery-people">
      {filtered.slice(offset, offset + size).map(person => <button key={person.id} type="button"
        title={person.name} onClick={() => select(person)} aria-pressed={person.id === selected?.id}
        disabled={merging && selected?.id === person.id}>
        <Portrait photo={person} />
        <span>{person.name || tr("未命名")}</span>
        <small>{tr("{0} 张照片", person.count)}</small>
      </button>)}
      {!filtered.length && <span className="discovery-meta">{tr("未找到此名称")}</span>}
    </div>
  </>;
}

const firstSearch: Search = { person_id: "", query: "", offset: 0 };
const pageSize = 12;

function Albums({ status, locked, prepare, searchOnly }: {
  status: DiscoveryStatus; locked: boolean; prepare: (intent: EditIntent) => void; searchOnly: boolean;
}) {
  const [query, setQuery] = useState("");
  const [person, setPerson] = useState("");
  const [search, setSearch] = useState(firstSearch);
  const [merging, setMerging] = useState(false);
  const [opened, setOpened] = useState<DiscoveryPhoto>();
  const [results, setResults] = useState<Results>();
  const [error, setError] = useState("");
  const selected = status.people.find(p => p.id === search.person_id);
  const active = !!selected || !!search.query;

  useEffect(() => {
    setResults(undefined);
    setError("");
    if (!active || (search.person_id && !selected)) return;
    const controller = new AbortController();
    void client.search(search, pageSize, controller.signal).then(value => {
      if (!controller.signal.aborted) {
        if (search.offset > 0 && search.offset >= value.total) setSearch({ ...search, offset: 0 });
        else setResults({ ...value, items: value.items ?? [] });
      }
    }).catch(err => {
      if (!controller.signal.aborted) setError(message(err));
    });
    return () => controller.abort();
  }, [search, status, active, selected]);

  function openAlbum(person_id: string) {
    setMerging(false);
    setQuery("");
    setSearch({ ...firstSearch, person_id });
  }

  function select(person: Person) {
    if (merging && selected) {
      prepare({
        edit: { action: "merge", person_id: selected.id, target_id: person.id },
        subject: selected, target: person, onApplied: () => openAlbum(person.id),
      });
    } else openAlbum(person.id === selected?.id ? "" : person.id);
  }
  function showAll() {
    setSearch({ ...firstSearch, person_id: searchOnly ? "" : selected?.id ?? "" });
    setQuery("");
  }

  return <>
    <fieldset disabled={locked} className="discovery-controls">
      {searchOnly && status.ready && <form className="form-row" onSubmit={e => {
        e.preventDefault();
        if (query.trim()) {
          setMerging(false);
          setSearch({ person_id: person, query: query.trim(), offset: 0 });
        }
      }}>
        {!!status.people.length && <select className="apple-input discovery-person-filter" value={person}
          aria-label={tr("限定人物")} onChange={e => {
            setPerson(e.target.value);
            setSearch(firstSearch);
          }}>
          <option value="">{tr("不限人物")}</option>
          {status.people.map((p, i) => <option key={p.id} value={p.id}>
            {p.name || tr("未命名人物 {0}", i + 1)}
          </option>)}
        </select>}
        <input className="apple-input grow" type="search" maxLength={160} value={query} autoComplete="off"
          placeholder={person ? tr("在此人物的照片里搜，例如“生日吃蛋糕”") : tr("描述画面，例如“两个宝宝一起玩水”")}
          aria-label={tr("描述画面搜图")} onChange={e => {
            if (!e.target.value && search.query) showAll();
            else setQuery(e.target.value);
          }} />
        <button type="submit" className="apple-btn primary" disabled={!query.trim()}>{tr("搜图")}</button>
      </form>}
      {!searchOnly && !!status.people.length && <People people={status.people} selected={selected} merging={merging} select={select} />}
      {!searchOnly && !status.people.length && <div className="discovery-meta">{tr("已索引的照片中暂未发现人物。")}</div>}
      {!searchOnly && selected && <div className="discovery-selected">
        <Portrait key={`cover-${selected.replica_id}`} photo={selected} />
        <form className="form-row" key={`name-${selected.id}-${selected.name}`} onSubmit={e => {
          e.preventDefault();
          const name = String(new FormData(e.currentTarget).get("name") ?? "").trim();
          if (name !== selected.name) prepare({ edit: { action: "rename", person_id: selected.id, name }, subject: selected });
        }}>
          <input className="apple-input" name="name" autoComplete="off" maxLength={40} defaultValue={selected.name}
            aria-label={tr("人物名称")} placeholder={selected.name ? tr("留空移除名称") : tr("添加名称")} />
          <button type="submit" className="mini-btn">{tr("保存")}</button>
        </form>
        {status.people.length > 1 && <button type="button" className="mini-btn" onClick={() => setMerging(v => !v)}>
          {merging ? tr("取消合并") : tr("合并人物")}
        </button>}
        <button type="button" className="discovery-link" onClick={() => openAlbum("")}>{tr("返回全部")}</button>
      </div>}
      {active && <div className="form-row">
        <strong>{search.query ? tr("按相似度排序 · “{0}”", search.query) : tr("{0} 张照片", selected?.count)}</strong>
        {search.query && <button className="discovery-link" type="button" onClick={showAll}>{tr("清除搜索")}</button>}
        {results && <Pager start={search.offset} size={pageSize} total={results.total}
          go={offset => setSearch({ ...search, offset })} />}
        {!results && !error && <span role="status">{tr("正在载入…")}</span>}
      </div>}
      {error && <div role="alert" className="form-row">
        {statusText(error)}
        <button type="button" className="mini-btn" onClick={() => setSearch({ ...search })}>{tr("重试")}</button>
      </div>}
      {results && (results.items.length ? <div className="discovery-grid">
        {results.items.map(photo => <button key={photo.asset_id} type="button" aria-label={tr("查看大图 · {0}", photo.name)}
          title={photo.name} onClick={() => setOpened(photo)}>
          <img loading="lazy" decoding="async" alt={photo.name} src={api.mediaFileURL(photo.replica_id)} />
          {photo.face_id && photo.box && <Portrait photo={photo} />}
        </button>)}
      </div> : <span>{tr("没有符合条件的照片")}</span>)}
    </fieldset>
    {opened && <Dialog title={opened.name} close={() => setOpened(undefined)}>
      <div className="discovery-viewer">
        <img src={api.mediaFileURL(opened.replica_id)} alt={opened.name} />
        <div className="form-row">
          {selected && opened.box && <Portrait photo={opened} />}
          <div className="row-main">
            <div className="row-title">{opened.name}</div>
            {selected && <div className="row-sub">{selected.name || tr("未命名")}</div>}
          </div>
          {!searchOnly && selected && selected.count > 1 && opened.face_id && opened.box && <button type="button" className="mini-btn"
            onClick={() => {
              setOpened(undefined);
              prepare({ edit: { action: "split", person_id: selected.id, face_id: opened.face_id! }, subject: opened });
            }}>{tr("移出这张脸")}</button>}
          <button type="button" className="apple-btn secondary" onClick={() => setOpened(undefined)}>{tr("返回")}</button>
        </div>
      </div>
    </Dialog>}
  </>;
}
