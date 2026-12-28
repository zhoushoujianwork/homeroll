import { useEffect, useRef, useState, type RefObject } from "react";
import {
  hasDraggedPastThreshold,
  mergeSelectionIds,
  normalizeSelectionRect,
  rectsIntersect,
  type Rect,
  type SelectionMergeMode,
} from "./marqueeSelect";

export interface UseMarqueeSelectOptions {
  enabled: boolean;
  containerRef: RefObject<HTMLElement | null>;
  selectedIds: ReadonlySet<string>;
  onChange: (next: Set<string>) => void;
  selector?: string;
}

export interface UseMarqueeSelectResult {
  marqueeRect: Rect | null;
  isDragging: boolean;
}

const IGNORED_START_SELECTOR = [
  "input",
  "textarea",
  "select",
  "a",
  ".batch-bar",
  ".dd-topbar",
  ".dd-action-strip",
  ".dd-clean-card",
  ".dd-why-card",
  ".source-filter-bar",
  ".mini-btn",
  ".apple-btn",
  ".seg-btn",
  ".tile-badge-btn",
  ".tile-select-check",
  ".dedupe-group-check",
  ".tile-action",
  ".tile-tag-pill",
  ".tile-source-chip",
  ".tag-header-bar",
  ".tag-breadcrumb-bar",
  ".burst-action-bar",
  ".search-result-bar",
].join(",");

const AUTO_SCROLL_EDGE = 44;

function setsEqual(a: ReadonlySet<string>, b: ReadonlySet<string>): boolean {
  if (a.size !== b.size) return false;
  for (const v of a) {
    if (!b.has(v)) return false;
  }
  return true;
}

export function useMarqueeSelect({
  enabled,
  containerRef,
  selectedIds,
  onChange,
  selector = "[data-select-id]",
}: UseMarqueeSelectOptions): UseMarqueeSelectResult {
  const [marqueeRect, setMarqueeRect] = useState<Rect | null>(null);
  const [isDragging, setIsDragging] = useState(false);

  const selectedIdsRef = useRef(selectedIds);
  selectedIdsRef.current = selectedIds;
  const onChangeRef = useRef(onChange);
  onChangeRef.current = onChange;

  useEffect(() => {
    const container = containerRef.current;
    if (!enabled || !container) {
      setMarqueeRect(null);
      setIsDragging(false);
      document.body.classList.remove("is-marquee-dragging");
      return;
    }

    let active = false;
    let dragging = false;
    let pointerId = -1;
    let startClientX = 0;
    let startClientY = 0;
    let lastClientX = 0;
    let lastClientY = 0;
    let anchorContentX = 0;
    let anchorContentY = 0;
    let mode: SelectionMergeMode = "replace";
    let baseIds = new Set<string>();
    let lastEmitted: Set<string> | null = null;
    let rafId = 0;
    let suppressTimer = 0;
    const itemBounds = new Map<string, Rect>();

    function collectVisibleItemBounds(el: HTMLElement) {
      const containerRect = el.getBoundingClientRect();
      const nodes = el.querySelectorAll<HTMLElement>(selector);
      for (let i = 0; i < nodes.length; i++) {
        const node = nodes[i];
        const id = node.dataset.selectId;
        if (!id) continue;
        const r = node.getBoundingClientRect();
        if (r.width === 0 && r.height === 0) continue;
        const left = r.left - containerRect.left + el.scrollLeft;
        const top = r.top - containerRect.top + el.scrollTop;
        itemBounds.set(id, {
          left,
          top,
          right: left + r.width,
          bottom: top + r.height,
          width: r.width,
          height: r.height,
        });
      }
    }

    function updateMarquee(el: HTMLElement) {
      const containerRect = el.getBoundingClientRect();
      const clampedX = Math.max(containerRect.left, Math.min(containerRect.right, lastClientX));
      const clampedY = Math.max(containerRect.top, Math.min(containerRect.bottom, lastClientY));
      const currentContentX = clampedX - containerRect.left + el.scrollLeft;
      const currentContentY = clampedY - containerRect.top + el.scrollTop;

      const contentRect = normalizeSelectionRect(
        anchorContentX,
        anchorContentY,
        currentContentX,
        currentContentY
      );

      // Convert back to viewport fixed coordinates, clipped to container viewport
      const visLeft = Math.max(
        containerRect.left,
        Math.min(containerRect.right, contentRect.left - el.scrollLeft + containerRect.left)
      );
      const visRight = Math.max(
        containerRect.left,
        Math.min(containerRect.right, contentRect.right - el.scrollLeft + containerRect.left)
      );
      const visTop = Math.max(
        containerRect.top,
        Math.min(containerRect.bottom, contentRect.top - el.scrollTop + containerRect.top)
      );
      const visBottom = Math.max(
        containerRect.top,
        Math.min(containerRect.bottom, contentRect.bottom - el.scrollTop + containerRect.top)
      );

      setMarqueeRect({
        left: visLeft,
        top: visTop,
        right: visRight,
        bottom: visBottom,
        width: Math.max(0, visRight - visLeft),
        height: Math.max(0, visBottom - visTop),
      });

      collectVisibleItemBounds(el);

      const hitIds: string[] = [];
      for (const [id, bounds] of itemBounds) {
        if (rectsIntersect(contentRect, bounds)) {
          hitIds.push(id);
        }
      }

      const next = mergeSelectionIds(baseIds, hitIds, mode);
      if (!lastEmitted || !setsEqual(lastEmitted, next)) {
        lastEmitted = next;
        onChangeRef.current(next);
      }
    }

    function stopAutoScroll() {
      if (rafId) {
        window.cancelAnimationFrame(rafId);
        rafId = 0;
      }
    }

    function runAutoScroll(el: HTMLElement) {
      if (!dragging) {
        rafId = 0;
        return;
      }
      const rect = el.getBoundingClientRect();
      let dy = 0;
      if (lastClientY < rect.top + AUTO_SCROLL_EDGE) {
        const depth = Math.max(1, rect.top + AUTO_SCROLL_EDGE - lastClientY);
        dy = -Math.min(20, Math.max(3, Math.round(depth * 0.45)));
      } else if (lastClientY > rect.bottom - AUTO_SCROLL_EDGE) {
        const depth = Math.max(1, lastClientY - (rect.bottom - AUTO_SCROLL_EDGE));
        dy = Math.min(20, Math.max(3, Math.round(depth * 0.45)));
      }

      if (dy !== 0) {
        const prevTop = el.scrollTop;
        el.scrollTop = prevTop + dy;
        if (el.scrollTop !== prevTop) {
          updateMarquee(el);
        }
        rafId = window.requestAnimationFrame(() => runAutoScroll(el));
      } else {
        rafId = 0;
      }
    }

    function ensureAutoScroll(el: HTMLElement) {
      if (!dragging || rafId) return;
      const rect = el.getBoundingClientRect();
      if (
        lastClientY < rect.top + AUTO_SCROLL_EDGE ||
        lastClientY > rect.bottom - AUTO_SCROLL_EDGE
      ) {
        rafId = window.requestAnimationFrame(() => runAutoScroll(el));
      }
    }

    function suppressNextClickOnce() {
      const handler = (ev: MouseEvent) => {
        ev.preventDefault();
        ev.stopPropagation();
        window.removeEventListener("click", handler, true);
        if (suppressTimer) {
          window.clearTimeout(suppressTimer);
          suppressTimer = 0;
        }
      };
      window.addEventListener("click", handler, true);
      suppressTimer = window.setTimeout(() => {
        window.removeEventListener("click", handler, true);
        suppressTimer = 0;
      }, 60);
    }

    function handleScroll() {
      if (!dragging || !container) return;
      updateMarquee(container);
    }

    function finishDrag() {
      if (!active) return;
      const wasDragging = dragging;
      active = false;
      dragging = false;
      pointerId = -1;
      stopAutoScroll();
      itemBounds.clear();
      lastEmitted = null;
      document.body.classList.remove("is-marquee-dragging");
      setMarqueeRect(null);
      setIsDragging(false);

      window.removeEventListener("pointermove", handlePointerMove);
      window.removeEventListener("pointerup", handlePointerUp);
      window.removeEventListener("pointercancel", handlePointerUp);
      container?.removeEventListener("scroll", handleScroll);

      if (wasDragging) {
        suppressNextClickOnce();
      }
    }

    function handlePointerMove(e: PointerEvent) {
      if (!active || !container || (pointerId !== -1 && e.pointerId !== pointerId)) return;
      lastClientX = e.clientX;
      lastClientY = e.clientY;

      if (!dragging) {
        if (!hasDraggedPastThreshold(e.clientX - startClientX, e.clientY - startClientY, 6)) {
          return;
        }
        dragging = true;
        setIsDragging(true);
        document.body.classList.add("is-marquee-dragging");
        container.addEventListener("scroll", handleScroll, { passive: true });
        collectVisibleItemBounds(container);
      }

      updateMarquee(container);
      ensureAutoScroll(container);
    }

    function handlePointerUp(e: PointerEvent) {
      if (!active || (pointerId !== -1 && e.pointerId !== pointerId)) return;
      finishDrag();
    }

    function handlePointerDown(e: PointerEvent) {
      if (e.button !== 0 || !container) return;
      const target = e.target as HTMLElement | null;
      if (!target) return;

      // Never start marquee when clicking on native scrollbars
      const containerRect = container.getBoundingClientRect();
      if (
        e.clientX > containerRect.left + container.clientWidth ||
        e.clientY > containerRect.top + container.clientHeight
      ) {
        return;
      }

      // Allow starting drag on blank space inside container OR directly on a [data-select-id] tile,
      // while ignoring interactive non-tile controls.
      if (target.closest(IGNORED_START_SELECTOR)) {
        return;
      }

      active = true;
      dragging = false;
      pointerId = e.pointerId;
      startClientX = e.clientX;
      startClientY = e.clientY;
      lastClientX = e.clientX;
      lastClientY = e.clientY;
      anchorContentX = e.clientX - containerRect.left + container.scrollLeft;
      anchorContentY = e.clientY - containerRect.top + container.scrollTop;
      mode = e.metaKey || e.ctrlKey ? "toggle" : e.shiftKey ? "add" : "replace";
      baseIds = new Set(selectedIdsRef.current);
      lastEmitted = null;
      itemBounds.clear();

      window.addEventListener("pointermove", handlePointerMove);
      window.addEventListener("pointerup", handlePointerUp);
      window.addEventListener("pointercancel", handlePointerUp);
    }

    container.addEventListener("pointerdown", handlePointerDown);

    return () => {
      container.removeEventListener("pointerdown", handlePointerDown);
      window.removeEventListener("pointermove", handlePointerMove);
      window.removeEventListener("pointerup", handlePointerUp);
      window.removeEventListener("pointercancel", handlePointerUp);
      container.removeEventListener("scroll", handleScroll);
      stopAutoScroll();
      if (suppressTimer) {
        window.clearTimeout(suppressTimer);
        suppressTimer = 0;
      }
      document.body.classList.remove("is-marquee-dragging");
      setMarqueeRect(null);
      setIsDragging(false);
    };
  }, [enabled, containerRef, selector]);

  return { marqueeRect, isDragging };
}
