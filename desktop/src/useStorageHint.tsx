import { useEffect, useId, useLayoutEffect, useRef, useState, type ReactNode, type SyntheticEvent } from "react";
import { createPortal } from "react-dom";
import "./storageHint.css";

type Hint = { anchor: HTMLElement; content: ReactNode; key: string };

// The storage editor scrolls inside the archive pane. Keep hints outside its
// clipping boundary and choose the side with enough room in the window.
export function useStorageHint() {
  const id = useId();
  const [hint, setHint] = useState<Hint | null>(null);
  const timer = useRef<number | undefined>(undefined);
  const box = useRef<HTMLDivElement>(null);

  function hide() {
    window.clearTimeout(timer.current);
    setHint(null);
  }

  useEffect(() => () => window.clearTimeout(timer.current), []);
  useLayoutEffect(() => {
    const el = box.current;
    if (!hint || !el) return;
    const rect = hint.anchor.getBoundingClientRect();
    const { offsetWidth: w, offsetHeight: h } = el;
    const left = rect.left + (rect.width - w) / 2;
    const top = rect.bottom + h + 16 <= window.innerHeight ? rect.bottom + 8 : rect.top - h - 8;
    el.style.left = Math.max(8, Math.min(left, window.innerWidth - w - 8)) + "px";
    el.style.top = Math.max(8, Math.min(top, window.innerHeight - h - 8)) + "px";
    function escape(e: KeyboardEvent) {
      if (e.key === "Escape") {
        e.stopPropagation();
        hide();
      }
    }
    window.addEventListener("keydown", escape, true);
    window.addEventListener("resize", hide);
    window.addEventListener("scroll", hide, true);
    return () => {
      window.removeEventListener("keydown", escape, true);
      window.removeEventListener("resize", hide);
      window.removeEventListener("scroll", hide, true);
    };
  }, [hint]);

  function trigger(key: string, content: ReactNode, openOnClick = false) {
    function show(event: SyntheticEvent<HTMLElement>, delay = 0) {
      window.clearTimeout(timer.current);
      const anchor = event.currentTarget;
      const open = () => anchor.isConnected && setHint({ anchor, content, key });
      if (delay) timer.current = window.setTimeout(open, delay);
      else open();
    }
    return {
      "aria-describedby": hint?.key === key ? id : undefined,
      onMouseEnter: (event: SyntheticEvent<HTMLElement>) => show(event, 400),
      onMouseLeave: hide,
      onFocus: (event: SyntheticEvent<HTMLElement>) => {
        if (event.currentTarget.matches(":focus-visible")) show(event);
      },
      onBlur: hide,
      onMouseDown: hide,
      ...(openOnClick ? { onClick: (event: SyntheticEvent<HTMLElement>) => show(event) } : {}),
    };
  }

  const tooltip = hint && createPortal(
    <div ref={box} id={id} role="tooltip" className="storage-hint">{hint.content}</div>,
    document.body
  );
  return { trigger, tooltip };
}
