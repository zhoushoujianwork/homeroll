import { useEffect, useMemo, useState } from "react";
import { api } from "./api";
import { statusText, tr } from "./i18n";
import { readReviewSnapshot, reviewBatch, selectable, visibleSelection, type ReviewEvent, type ReviewItem } from "./photoReview";
import { usePhotoTask } from "./usePhotoTask";
import "./photoReview.css";

const message = (error: unknown) => error instanceof Error ? error.message : String(error);

export function usePhotoReview(online: boolean) {
  const task = usePhotoTask<ReviewEvent>("review", online);
  const [range, setRange] = useState("24");
  const [page, setPage] = useState(0);
  const [sceneModel, setSceneModel] = useState("");
  const [selected, setSelected] = useState<string[]>([]);
  const [saving, setSaving] = useState(false);
  const [saved, setSaved] = useState<{ id: string; added: number }>();
  const [dismissedId, setDismissedId] = useState("");
  const [applyError, setApplyError] = useState("");
  const snapshot = task.snapshot?.id !== dismissedId ? task.snapshot : null;
  const { start, items, done: finished, error } = useMemo(() => readReviewSnapshot(snapshot?.events ?? []), [snapshot]);
  const jobId = snapshot?.id;
  const done = snapshot?.status === "completed" ? finished : undefined;
  const added = snapshot?.applied ?? (saved?.id === jobId ? saved?.added : undefined);
  const running = task.pending || snapshot?.status === "running";
  const phase = running ? "running" : saving ? "saving" : added !== undefined ? "saved" :
    snapshot?.status === "cancelled" ? "canceled" : "idle";
  const visible = visibleSelection(items, selected);

  // The server echoes the accepted batch, so page navigation is restored
  // even when Desk closed before receiving the start response.
  const limit = start?.limit;
  const offset = start?.offset;
  const checkChat = start?.check_chat;
  const sampleDates = start?.sample_dates;
  useEffect(() => {
    if (!jobId) return;
    setSelected([]);
    if (!limit) return;
    setRange(sampleDates ? "dates" : checkChat ? "chat" : String(limit));
    setPage(Math.floor((offset ?? 0) / limit));
  }, [jobId, limit, offset, checkChat, sampleDates]);

  function reset() {
    setDismissedId(task.snapshot?.id ?? "");
    setSelected([]);
    setApplyError("");
    task.clearError();
  }

  function preview(useOllama: boolean, nextPage = 0) {
    if (running || saving) return;
    reset();
    setPage(nextPage);
    return task.start(signal => api.startPhotoReview(reviewBatch(range, nextPage), useOllama, signal));
  }

  async function apply() {
    if (!jobId || !done?.preview_id || phase !== "idle" || !visible.length) return;
    setSaving(true);
    setApplyError("");
    try {
      const result = await api.applyPhotoReview(done.preview_id, visible);
      setSaved({ id: jobId, added: result.added });
      task.reload();
    } catch (err) {
      setApplyError(message(err));
    } finally {
      setSaving(false);
    }
  }

  const taskError = snapshot?.status === "failed" ? error || tr("照片审阅失败")
    : snapshot?.status === "completed" && !done ? tr("未收到完整的照片预览，请重新审阅") : "";
  return { range, page, sceneModel, setSceneModel, items, total: start?.total ?? 0, done,
    selected: visible, setSelected,
    setRange(value: string) { reset(); setPage(0); setRange(value); },
    phase, added, error: applyError || task.error || taskError,
    preview, apply, cancel: task.cancel, canCancel: task.canCancel };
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
  const choices = items.filter(selectable);
  const canSelect = !!done && phase === "idle";
  const all = selected.length === choices.length;
  const flagged = items.filter(item => item.quality === "review").length;
  const conflicts = items.filter(item => item.tag_conflict).length;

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
          {running ? <button type="button" className="apple-btn secondary" disabled={!state.canCancel}
            onClick={state.cancel}>{tr("取消")}</button>
            : <button type="submit" className="apple-btn primary"
                disabled={!online || locked}>{tr("预览标签")}</button>}
        </div>
      </div>
      <div className="inset-list">
        <div className="review-options">
          <div>{tr("在本机检测人脸、截图和画质，确认后才添加标签。不识别姓名，不删除照片。")}</div>
          {range === "chat" && <div className="review-hint">{tr("每批复核 24 张由规则标注、未归为截图的照片。保留原标签。")}</div>}
          {range === "dates" && <div className="review-hint">{tr("按拍摄日期分散抽取有相机信息的本地照片，每批最多 60 张。")}</div>}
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
              {total ? tr("已审阅 {0} / {1} 张", items.length, total) : tr("正在准备照片…")}
            </>}
            {phase === "canceled" && <>
              {tr("已取消审阅，未添加标签")}
              {total > 0 && <span>{tr("已审阅 {0} / {1} 张", items.length, total)}</span>}
            </>}
            {done && (items.length
              ? tr("已审阅 {0} 张 · 画质待复核 {1} 张 · Ollama 调用 {2} 次", items.length, flagged, done.model_calls)
              : tr("没有可审阅的本地照片"))}
          </div>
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
        {!!items.length && <div className="review-results">
          {items.map(item => <ReviewRow key={item.asset_id} item={item}
            checked={selected.includes(item.asset_id)} disabled={!canSelect || !selectable(item)}
            toggle={() => setSelected(ids => ids.includes(item.asset_id)
              ? ids.filter(id => id !== item.asset_id) : [...ids, item.asset_id])} />)}
        </div>}
        {done && !!items.length && <div className="review-footer">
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

function ReviewRow({ item, checked, disabled, toggle }: {
  item: ReviewItem; checked: boolean; disabled: boolean; toggle: () => void;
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
