import { useEffect, useRef, useState } from "react";
import { api } from "./api";
import { statusText, tr } from "./i18n";
import { reviewBatch, searchMatches, type ReviewItem } from "./photoReview";
import "./quickPhotoSearch.css";

type Results = ReturnType<typeof searchMatches> & {
  total: number;
  page: number;
  more: boolean;
  warning?: string;
};

export function QuickPhotoSearch({ online }: { online: boolean }) {
  const [query, setQuery] = useState("");
  const [range, setRange] = useState("24");
  const [progress, setProgress] = useState<{ count: number; total: number } | null>(null);
  const [results, setResults] = useState<Results | null>(null);
  const [error, setError] = useState("");
  const [canceled, setCanceled] = useState(false);
  const operation = useRef<AbortController | null>(null);
  useEffect(() => () => operation.current?.abort(), []);
  const running = !!progress;
  const examples = [tr("海边"), tr("多人合影"), tr("生日蛋糕"), tr("小狗")];

  function reset() {
    setResults(null);
    setError("");
    setCanceled(false);
  }

  async function search(value: string, scope = range, page = 0) {
    const text = value.trim();
    if (!text || !online || operation.current) return;
    const controller = new AbortController();
    operation.current = controller;
    reset();
    setQuery(text);
    setRange(scope);
    setProgress({ count: 0, total: 0 });
    const items: ReviewItem[] = [];
    let total = 0;
    try {
      const done = await api.reviewPhotos(reviewBatch(scope, page), false, text, controller.signal, event => {
        if (controller.signal.aborted) return;
        if (event.stage === "start") total = event.total;
        else items.push(event.item);
        setProgress({ count: items.length, total });
      });
      if (!controller.signal.aborted) {
        setResults({ ...searchMatches(items, done), total, page, more: !!done.has_more, warning: done.warning });
      }
    } catch (err) {
      if (!controller.signal.aborted) setError(err instanceof Error ? err.message : String(err));
    } finally {
      if (operation.current === controller) {
        operation.current = null;
        setProgress(null);
        setCanceled(controller.signal.aborted);
      }
    }
  }

  return (
    <section className="quick-search">
      <form className="quick-search-bar" role="search" aria-label={tr("描述画面搜图")}
        onSubmit={event => {
          event.preventDefault();
          if (!running) void search(query);
        }}>
        <label className="quick-search-field">
          <svg width="18" height="18" viewBox="0 0 24 24" stroke="currentColor" strokeWidth="2"
            fill="none" strokeLinecap="round" aria-hidden="true">
            <circle cx="10" cy="10" r="7" /><path d="m15.5 15.5 5 5" />
          </svg>
          <input type="search" placeholder={tr("描述照片里的画面，例如“海边合影”")} aria-label={tr("描述画面搜图")}
            value={query} disabled={running} required maxLength={160} autoComplete="off"
            onChange={event => { reset(); setQuery(event.target.value); }} />
        </label>
        <select className="apple-input" aria-label={tr("搜图范围")} disabled={running}
          value={range} onChange={event => { reset(); setRange(event.target.value); }}>
          {[6, 12, 24, 60].map(n => <option key={n} value={n}>{tr("最近 {0} 张", n)}</option>)}
          <option value="dates">{tr("跨日期抽样 60 张")}</option>
          <option value="chat">{tr("旧聊天截图标签")}</option>
        </select>
        {running ? <button type="button" className="apple-btn secondary" onClick={event => {
          event.preventDefault();
          operation.current?.abort();
        }}>{tr("取消")}</button>
          : <button type="submit" className="apple-btn primary" disabled={!online || !query.trim()}>{tr("搜图")}</button>}
      </form>
      <div className="quick-search-examples">
        <span>{tr("试试")}</span>
        {examples.map(example => <button type="button" key={example} disabled={!online || running}
          onClick={() => void search(example)}>{example}</button>)}
        <span>{tr("本机只读 · 无需索引")}</span>
      </div>
      {range === "dates" && <div className="quick-search-note">{tr("按拍摄日期分散抽取有相机信息的本地照片，每批最多 60 张。")}</div>}
      <div className="quick-search-status" role="status">
        {!online && tr("等待连接")}
        {online && progress && <>
          <progress max={progress.total || 1} value={progress.total ? progress.count : undefined} />
          {!progress.total ? tr("正在准备照片…") : progress.count === progress.total
            ? tr("正在按相关度排序…") : tr("已搜索 {0} / {1} 张", progress.count, progress.total)}
        </>}
        {online && canceled && tr("已取消搜图")}
        {results && <>
          <strong>{results.state === "matched" ? tr("与“{0}”匹配的照片 · {1} 张", query, results.rows.length)
            : results.state === "no_match" ? tr("本批未找到与“{0}”匹配的照片", query)
            : tr("搜图未完成，请重试")}</strong>
          <span>{tr("本批 {0} 张 · 已评分 {1} 张", results.total, results.scored)}</span>
        </>}
      </div>
      {error && <div role="alert" className="quick-search-warning">{statusText(error)}</div>}
      {results?.warning && <div className="quick-search-warning">{results.warning.split("\n").map(line =>
        line === "本机搜图模型不可用，已保留审阅结果" ? tr("本机搜图模型暂不可用") : statusText(line)).join(" ")}</div>}
      {results?.state === "matched" && <SearchGallery rows={results.rows} />}
      {results && <div className="quick-search-actions">
        {results.state === "no_match" && range !== "dates" &&
          <button type="button" className="mini-btn" disabled={!online}
            onClick={() => void search(query, "dates")}>{tr("改搜跨日期抽样的 60 张")}</button>}
        {(results.more || results.page > 0) && <>
          <button type="button" className="mini-btn" disabled={!online || !results.page}
            onClick={() => void search(query, range, results.page - 1)}>{tr("上一批")}</button>
          <span>{tr("第 {0} 批", results.page + 1)}</span>
          <button type="button" className="mini-btn" disabled={!online || !results.more}
            onClick={() => void search(query, range, results.page + 1)}>{tr("下一批")}</button>
        </>}
      </div>}
    </section>
  );
}

function SearchGallery({ rows }: { rows: ReviewItem[] }) {
  const dialog = useRef<HTMLDialogElement>(null);
  const [index, setIndex] = useState<number | null>(null);
  const current = index === null ? null : rows[index];
  function move(delta: number) {
    setIndex(i => i === null ? null : (i + delta + rows.length) % rows.length);
  }
  return <>
    <div className="quick-search-grid">
      {rows.map((item, i) => <button key={item.asset_id} type="button" aria-haspopup="dialog" title={item.name}
        onClick={() => { setIndex(i); dialog.current?.showModal(); }}>
        <SearchImage item={item} />
      </button>)}
    </div>
    <dialog ref={dialog} className="quick-search-viewer" aria-label={tr("查看照片")} onClose={() => setIndex(null)}
      onClick={event => { if (event.target === event.currentTarget) dialog.current?.close(); }}
      onKeyDown={event => {
        event.stopPropagation();
        if (event.key === "ArrowLeft") move(-1);
        if (event.key === "ArrowRight") move(1);
        if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === "w") {
          event.preventDefault();
          dialog.current?.close();
        }
      }}>
      <button className="quick-search-close" type="button" aria-label={tr("关闭 (Esc)")} onClick={() => dialog.current?.close()}>×</button>
      {current && <SearchImage item={current} key={current.asset_id} />}
      {rows.length > 1 && <>
        <button className="quick-search-prev" type="button" aria-label={tr("上一张")} onClick={() => move(-1)}>‹</button>
        <button className="quick-search-next" type="button" aria-label={tr("下一张")} onClick={() => move(1)}>›</button>
      </>}
    </dialog>
  </>;
}

function SearchImage({ item }: { item: ReviewItem }) {
  const [failed, setFailed] = useState(false);
  return failed || !item.replica_id ? <span>{tr("无法读取图片")}</span>
    : <img alt={item.name} src={api.mediaFileURL(item.replica_id)} loading="lazy" onError={() => setFailed(true)} />;
}
