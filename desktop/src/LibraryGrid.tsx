import { useLayoutEffect, useMemo, useRef, useState, type ReactNode, type RefObject } from "react";
import { useVirtualizer } from "@tanstack/react-virtual";
import { groupRows, photoGap, photoLayout } from "./libraryRows";

type Scroller = RefObject<HTMLElement | null>;

// The toolbar stays fixed. Loading indicators, filter bars and job banners above
// the grid can change height independently of the scroll viewport.
function useGridBounds(scroll: Scroller) {
  const host = useRef<HTMLDivElement>(null);
  const [bounds, setBounds] = useState({ width: 0, margin: 0 });
  useLayoutEffect(() => {
    const grid = host.current, main = scroll.current;
    if (!main || !grid) return;
    const measure = () => {
      const rect = grid.getBoundingClientRect();
      const margin = Math.round(rect.top - main.getBoundingClientRect().top + main.scrollTop);
      setBounds(prev => prev.width === rect.width && prev.margin === margin ? prev : { width: rect.width, margin });
    };
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(main);
    if (grid.parentElement) observer.observe(grid.parentElement);
    return () => observer.disconnect();
  }, [scroll]);
  return { host, ...bounds };
}

interface GridProps<T> {
  scroll: Scroller;
  initialOffset: number;
  items: T[];
}

export function PhotoGrid<T>({ scroll, initialOffset, items, size, className, children }: GridProps<T> & {
  size: number;
  className?: string;
  children: (item: T) => ReactNode;
}) {
  const { host, width, margin } = useGridBounds(scroll);
  const { columns, rowHeight } = photoLayout(width || size, size);
  const list = useVirtualizer({
    count: Math.ceil(items.length / columns),
    getScrollElement: () => scroll.current,
    initialOffset,
    scrollMargin: margin, gap: photoGap, overscan: 2,
    estimateSize: () => rowHeight,
  });
  useLayoutEffect(() => list.measure(), [list, columns, width]);
  return (
    <div ref={host} className={`virtual-grid${className ? ` ${className}` : ""}`} style={{ height: list.getTotalSize() }}>
      {list.getVirtualItems().map(row => (
        <div key={row.key} className="photo-grid virtual-row"
          data-index={row.index}
          style={{ top: row.start - margin, gridTemplateColumns: `repeat(${columns}, minmax(0, 1fr))` }}>
          {items.slice(row.index * columns, (row.index + 1) * columns).map(children)}
        </div>
      ))}
    </div>
  );
}

// Only split the *display* of large clusters. Selection, totals and previews
// always receive the original group, even when it has thousands of members.
export function ClusterGrid<T>({
  scroll,
  initialOffset,
  items,
  count,
  className,
  getCardSelectId,
  isCardSelected,
  children,
}: GridProps<T> & {
  count: (group: T) => number;
  className?: string;
  getCardSelectId?: (group: T) => string;
  isCardSelected?: (group: T) => boolean;
  children: (group: T, start: number, end: number) => ReactNode;
}) {
  const { host, width, margin } = useGridBounds(scroll);
  const rows = useMemo(() => groupRows(items, count), [items, count]);
  const columns = Math.max(1, Math.floor((width - 34 + 10) / 310));
  const list = useVirtualizer({
    count: rows.length,
    getScrollElement: () => scroll.current,
    initialOffset,
    scrollMargin: margin, overscan: 2,
    estimateSize(index) {
      const { start, end, last } = rows[index];
      return (start ? 0 : 53) + Math.ceil((end - start) / columns) * 100 + (last ? 29 : 0);
    },
  });
  useLayoutEffect(() => list.measure(), [list, width, rows]);
  return (
    <div ref={host} className={`virtual-grid${className ? ` ${className}` : ""}`} style={{ height: list.getTotalSize() }}>
      {list.getVirtualItems().map(row => {
        const { group, start, end, last } = rows[row.index];
        const selectId = getCardSelectId?.(group);
        const selected = isCardSelected?.(group) ?? false;
        return (
          <div key={row.key} data-index={row.index} ref={list.measureElement}
            className="virtual-row" style={{ top: row.start - margin, paddingBottom: last && row.index < rows.length - 1 ? 24 : 0 }}>
            <div
              className={`dedupe-card${start ? " continued" : ""}${last ? "" : " continues"}${selected ? " is-selected" : ""}`}
              data-select-id={selectId}
            >
              {children(group, start, end)}
            </div>
          </div>
        );
      })}
    </div>
  );
}
