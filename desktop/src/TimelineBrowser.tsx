import { useMemo, useRef, useState, type ReactNode } from "react";
import { drillInto, groupDates, type TimeFrame, type TimeView } from "./timelineDates";
import type { Asset } from "./api";
import "./timelineBrowser.css";

const views: TimeView[] = ["year", "month", "day", "all"];

export function TimelineBrowser({ frame, entries, english, thumb, change, back, prefer }: {
  frame: TimeFrame;
  entries: { asset: Asset }[];
  english: boolean;
  thumb: (a: Asset) => ReactNode;
  change: (path: TimeFrame[], key?: string) => void;
  back: () => void;
  prefer: (a: Asset) => boolean;
}) {
  const buckets = useMemo(() => groupDates(entries, frame, prefer), [entries, frame, prefer]);
  const [cursor, setCursor] = useState("");
  const grid = useRef<HTMLDivElement>(null);
  const current = buckets.some(b => b.key === cursor) ? cursor : buckets[0]?.key;
  const labels = english ? ["Years", "Months", "Days", "All"] : ["年", "月", "日", "全部"];
  const months = useMemo(() => new Intl.DateTimeFormat("en", { month: "short" }), []);
  function label(key: string) {
    if (key === "unknown") return english ? "Unknown date" : "未知日期";
    const [y,m,d] = key.split("-").map(Number);
    if (!english) return y + "年" + (m ? m + "月" : "") + (d ? d + "日" : "");
    return m ? months.format(new Date(2000, m - 1)) + (d ? " " + d + "," : "") + " " + y : String(y);
  }
  const active = frame.prefix && frame.view === "all" ? "day" : frame.view;
  function select(view: TimeView) {
    change(view === "all" ? [] : [{ view }]);
  }
  return <section className="timeline-browser">
    <div className="time-toolbar">
      {frame.prefix && <button type="button" data-time-back onClick={back}
        aria-label={english ? "Back" : "返回"}><svg aria-hidden="true" width="16" height="16" viewBox="0 0 16 16">
        <path d="M10 3 5 8l5 5" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" />
      </svg></button>}
      <strong aria-live="polite">{frame.prefix ? label(frame.prefix) : english ? "Library" : "图库"}</strong>
      {frame.view !== "all" && <small>{english ? "Loaded items" : "按已载入项目分组"}</small>}
      <div className="time-switch" role="group" aria-label={english ? "Browse by date" : "按日期浏览"}>
        {views.map((view,i) => <button key={view} type="button" data-time-view={view}
          aria-pressed={active === view} tabIndex={active === view ? 0 : -1}
          onClick={() => select(view)} onKeyDown={e => {
            const delta = e.key === "ArrowLeft" ? -1 : e.key === "ArrowRight" ? 1 : 0;
            if (!delta) return;
            e.preventDefault(); e.stopPropagation();
            const next = (i + delta + views.length) % views.length;
            (e.currentTarget.parentElement!.children[next] as HTMLElement).focus();
            select(views[next]);
          }}>{labels[i]}</button>)}
      </div>
    </div>
    {frame.view !== "all" && <div ref={grid} className="time-grid">
      {buckets.map(({ key, count, cover, companions },i) => <button key={key} type="button" data-time-bucket={key}
        tabIndex={key === current ? 0 : -1} onFocus={() => setCursor(key)}
        onClick={() => change([drillInto(key)], key)} onKeyDown={e => {
          const host = grid.current!;
          const cols = getComputedStyle(host).gridTemplateColumns.split(" ").length;
          const delta = { ArrowLeft: -1, ArrowRight: 1, ArrowDown: cols, ArrowUp: -cols }[e.key];
          if (!delta) return;
          e.preventDefault(); e.stopPropagation();
          (host.children[i + delta] as HTMLElement | undefined)?.focus();
        }}>
        <span className="time-cover" aria-hidden="true">
          {[cover, ...companions].map(asset => <span key={asset.id}>{thumb(asset)}</span>)}
        </span>
        <span className="time-caption"><b>{label(key)}</b>
          <span>{count.toLocaleString()} {english ? count === 1 ? "item" : "items" : "项"}</span>
        </span>
      </button>)}
      {!buckets.length && <p>{english ? "No items for this date" : "这个日期暂无项目"}</p>}
    </div>}
  </section>;
}
