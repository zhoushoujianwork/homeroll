import { useEffect, useRef, useState } from "react";
import { api } from "./api";
import { statusText, tr } from "./i18n";
import { reviewBatch, reviewResults, selectable, visibleSelection, type ReviewDone, type ReviewItem } from "./photoReview";
import "./photoReview.css";

const message = (error: unknown) => error instanceof Error ? error.message : String(error);

// Keep the stream and selections in App when switching sidebar tabs.
export function usePhotoReview() {
  const [range, setRange] = useState("24");
  const [page, setPage] = useState(0);
  const [query, setQuery] = useState("");
  const [expanded, setExpanded] = useState(false);
  const [sceneModel, setSceneModel] = useState("");
  const [total, setTotal] = useState(0);
  const [items, setItems] = useState<ReviewItem[]>([]);
  const [done, setDone] = useState<ReviewDone | null>(null);
  const [selected, setSelected] = useState<string[]>([]);
  const [phase, setPhase] = useState<"idle" | "running" | "canceled" | "saving" | "saved">("idle");
  const [added, setAdded] = useState(0);
  const [error, setError] = useState("");
  const operation = useRef<AbortController | null>(null);
  useEffect(() => () => operation.current?.abort(), []);

  const result = reviewResults(items, done, !!query.trim(), expanded);
  const visible = visibleSelection(result.rows, selected);

  function reset() {
    setPhase("idle");
    setPage(0);
    setExpanded(false);
    setSelected([]);
    setItems([]);
    setDone(null);
    setTotal(0);
    setError("");
  }

  function toggleBatch() {
    if (expanded) setSelected(visibleSelection([...result.matches.values()], selected));
    setExpanded(!expanded);
  }

  async function preview(useOllama: boolean, nextPage = 0, scope = range) {
    if (operation.current || phase === "saving") return;
    const controller = new AbortController();
    operation.current = controller;
    reset();
    setRange(scope);
    setPage(nextPage);
    setPhase("running");
    try {
      const batch = reviewBatch(scope, nextPage);
      const result = await api.reviewPhotos(batch, useOllama, query.trim(), controller.signal, event => {
        if (controller.signal.aborted) return;
        if (event.stage === "start") setTotal(event.total);
        else setItems(rows => [...rows, event.item]);
      });
      if (!controller.signal.aborted) setDone(result);
    } catch (err) {
      if (!controller.signal.aborted) setError(message(err));
    } finally {
      operation.current = null;
      setPhase(controller.signal.aborted ? "canceled" : "idle");
    }
  }

  async function apply() {
    if (!done?.preview_id || phase !== "idle" || !visible.length) return;
    setPhase("saving");
    setError("");
    try {
      const result = await api.applyPhotoReview(done.preview_id, visible);
      setAdded(result.added);
      setPhase("saved");
    } catch (err) {
      setError(message(err));
      setPhase("idle");
    }
  }

  return { range, page, query, sceneModel, setSceneModel, items, total, done, selected: visible, setSelected,
    setRange(value: string) { reset(); setRange(value); },
    setQuery(value: string) { reset(); setQuery(value); },
    result, expanded, toggleBatch,
    phase, added, error, preview, apply, cancel: () => operation.current?.abort() };
}

export function PhotoReviewPanel({ state, online, model, configure }: {
  state: ReturnType<typeof usePhotoReview>;
  online: boolean;
  model: string;
  configure: () => void;
}) {
  const { phase, done, items, total, selected, setSelected, range, sceneModel } = state;
  const running = phase === "running";
  const locked = running || phase === "saving";
  const useOllama = !!model && model === sceneModel;
  const { rows, scored, matches, state: search } = state.result;
  const choices = rows.filter(selectable);
  const canSelect = !!done && phase === "idle";
  const all = selected.length === choices.length;
  const flagged = rows.filter(item => item.quality === "review").length;
  const conflicts = rows.filter(item => item.tag_conflict).length;

  return (
    <form className="group-section photo-review" aria-label={tr("本地照片审阅")}
      onSubmit={event => {
        event.preventDefault();
        if (online && !locked) void state.preview(useOllama);
      }}>
      <div className="group-header-row">
        <div className="group-header-left">
          <span className="group-header">{tr("本地照片审阅")}</span>
          <span className="pill subtle">Apple Vision</span>
        </div>
        <div className="form-row">
          <select className="apple-input" value={range} aria-label={tr("审阅范围")} disabled={locked}
            onChange={e => state.setRange(e.target.value)}>
            {[6, 12, 24, 60].map(n => <option key={n} value={n}>{tr("最近 {0} 张", n)}</option>)}
            <option value="chat">{tr("旧聊天截图标签")}</option>
            <option value="dates">{tr("跨日期抽样 60 张")}</option>
          </select>
          {running ? <button type="button" className="apple-btn secondary" onClick={event => {
            // Aborting can synchronously replace this button with the submit
            // control before the browser dispatches the default click action.
            event.preventDefault();
            state.cancel();
          }}>{tr("取消")}</button>
            : <button type="submit" className="apple-btn primary"
                disabled={!online || locked}>{state.query.trim() ? tr("搜图并预览") : tr("预览标签")}</button>}
        </div>
      </div>
      <div className="inset-list">
        <div className="review-options">
          <div>{tr("在本机检测人脸、截图和画质，确认后才添加标签。不识别姓名，不删除照片。")}</div>
          {range === "chat" && <div className="review-hint">{tr("每批复核 24 张由规则标注、未归为截图的照片。保留原标签。")}</div>}
          {range === "dates" && <div className="review-hint">{tr("按拍摄日期分散抽取有相机信息的本地照片，每批最多 60 张。")}</div>}
          <div className="form-row">
            <input type="search" className="apple-input grow" aria-label={tr("在本批照片中试搜")}
              placeholder={tr("可选 · 描述画面试搜本批照片，例如“海边合影”")}
              maxLength={160} autoComplete="off" disabled={locked} value={state.query}
              onChange={event => state.setQuery(event.target.value)} />
            <span className="review-hint">{tr("无需建索引 · SigLIP 2")}</span>
          </div>
          <div className="form-row">
            <label className="review-check">
              <input type="checkbox" checked={useOllama} disabled={!model || locked}
                onChange={e => state.setSceneModel(e.target.checked ? model : "")} />
              {tr("用本机 Ollama 补充场景标签")}
            </label>
            <span className="review-hint">{tr("仅处理不确定的场景，最多 3 张缩略图")}</span>
            {!model && <button type="button" className="review-link" onClick={configure}>
              {tr("配置本机视觉模型")}
            </button>}
          </div>
          <div role="status" className="review-status">
            {running && <>
              <progress max={total || 1} value={total ? items.length : undefined} />
              {total && items.length === total && state.query.trim() ? tr("正在按相关度排序…")
                : total ? tr("已审阅 {0} / {1} 张", items.length, total) : tr("正在准备照片…")}
            </>}
            {phase === "canceled" && tr("已取消审阅，未添加标签")}
            {done && (!search || state.expanded) && (items.length
              ? tr("已审阅 {0} 张 · 画质待复核 {1} 张 · Ollama 调用 {2} 次", items.length, flagged, done.model_calls)
              : tr("没有可审阅的本地照片"))}
          </div>
          {search && <div className="review-search-summary" role="status">
            <div className="review-search-line">
              <strong>{search === "matched" ? tr("与“{0}”匹配的照片 · {1} 张", state.query.trim(), matches.size)
                : search === "no_match" ? tr("本批未找到与“{0}”匹配的照片", state.query.trim())
                : tr("搜图未完成，请重试")}</strong>
              <span className="review-hint">{tr("本批 {0} 张 · 已评分 {1} 张", total, scored)}</span>
            </div>
            {search === "no_match" && <div className="review-hint">
              {tr("本次仅检查所选批次。要搜更多照片，请在上方「人物与搜图」建立索引。")}
            </div>}
            {!!items.length && state.expanded && <strong>{tr("整批审阅 · 包含未匹配的照片")}</strong>}
            <div className="review-search-line">
              {search === "no_match" && range !== "dates" &&
                <button type="button" className="mini-btn" disabled={locked || !online}
                  onClick={() => state.preview(useOllama, 0, "dates")}>{tr("改搜跨日期抽样的 60 张")}</button>}
              {!!items.length && <button type="button" className="review-link" disabled={locked}
                aria-expanded={state.expanded} onClick={state.toggleBatch}>
                {state.expanded ? tr("收起整批审阅") : tr("查看整批审阅（{0} 张）", items.length)}
              </button>}
            </div>
          </div>}
          {done && conflicts > 0 && <div className="review-warning">
            {tr("有 {0} 张照片的旧聊天截图标签待核对，原标签会保留。", conflicts)}
          </div>}
          {done && (done.has_more || state.page > 0) && <div className="review-status">
            <button type="button" className="mini-btn" disabled={locked || !online || !state.page}
              onClick={() => state.preview(useOllama, state.page - 1)}>{tr("上一批")}</button>
            <span>{tr("第 {0} 批", state.page + 1)}</span>
            <button type="button" className="mini-btn" disabled={locked || !online || !done.has_more}
              onClick={() => state.preview(useOllama, state.page + 1)}>{tr("下一批")}</button>
            {phase === "idle" && selected.length > 0 && <span>{tr("换批会清除当前选择")}</span>}
          </div>}
          {done?.warning && <div className="review-warning">{done.warning.split("\n").map(statusText).join(" ")}</div>}
          {state.error && <div role="alert" className="review-warning">{statusText(state.error)}</div>}
        </div>
        {!!rows.length && <div className="review-results" key={state.expanded ? "batch" : "results"}>
          {rows.map(item => <ReviewRow key={item.asset_id} item={item}
            matched={state.expanded && matches.has(item.asset_id)}
            checked={selected.includes(item.asset_id)} disabled={!canSelect || !selectable(item)}
            toggle={() => setSelected(ids => ids.includes(item.asset_id)
              ? ids.filter(id => id !== item.asset_id) : [...ids, item.asset_id])} />)}
        </div>}
        {done && !!rows.length && <div className="review-footer">
          {phase === "saved" ? <span role="status">{tr("已在 HomeRoll 中新增 {0} 项标签", state.added)}</span>
            : choices.length ? <>
              <button type="button" className="review-link" disabled={locked}
                onClick={() => setSelected(all ? [] : choices.map(item => item.asset_id))}>
                {all ? tr("清除选择") : tr("全选可添加的照片")}
              </button>
              <span className="review-hint">{tr("仅追加标签，保留现有标签")}</span>
              <button type="button" className="apple-btn primary" onClick={state.apply}
                disabled={!online || locked || !selected.length}>
                {phase === "saving" ? tr("正在添加…") : tr("确认添加标签（{0} 张）", selected.length)}
              </button>
            </> : tr("没有可添加的标签")}
        </div>}
      </div>
    </form>
  );
}

function ReviewRow({ item, checked, disabled, toggle, matched }: {
  item: ReviewItem; checked: boolean; disabled: boolean; toggle: () => void; matched: boolean;
}) {
  const [expanded, setExpanded] = useState(false);
  const [failed, setFailed] = useState(false);
  return (
    <div className="review-row">
      <input type="checkbox" aria-label={tr("选择 {0}", item.name)} checked={checked} disabled={disabled} onChange={toggle} />
      {item.quality !== "skipped" && item.replica_id && !failed && (
        <button type="button" className="review-image" aria-expanded={expanded}
          aria-label={expanded ? tr("收起") : tr("查看照片")} onClick={() => setExpanded(!expanded)}>
          <img loading="lazy" alt={item.name} src={api.mediaFileURL(item.replica_id)} onError={() => setFailed(true)} />
        </button>
      )}
      <div className="row-main">
        <div className="row-title" title={item.name}>{item.name}</div>
        <div className="review-tags">
          {matched && <span className="pill ok">{tr("符合搜索")}</span>}
          {item.quality === "review" && <span className="pill warn">{tr("画质待复核")}</span>}
          {item.quality === "protected" && <span className="pill ok">{tr("建议保留")}</span>}
          {item.quality === "skipped" && <span className="pill subtle">{tr("已跳过")}</span>}
          {item.tag_conflict && <span className="pill warn">{tr("旧聊天截图标签待核对")}</span>}
          {item.face_count > 0 && <span>{tr("检出 {0} 张脸", item.face_count)}</span>}
          {item.tags.map(tag => <span key={tag} className="pill info" title={tag}>
            {tr(tag)}{item.scene_tags.includes(tag) && " · Ollama"}
          </span>)}
          {!item.tags.length && item.quality !== "skipped" && <span>{tr("暂无建议标签")}</span>}
        </div>
        {item.reason && <div className="review-hint">{statusText(item.reason)}</div>}
      </div>
    </div>
  );
}
