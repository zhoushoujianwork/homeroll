import { useEffect, useRef, useState, type ReactNode } from "react";
import { getAppearance } from "./appearance";
import "./photoViewer.css";

const paths = {
  close: "M6 6l12 12M18 6 6 18",
  prev: "M15 5l-7 7 7 7",
  next: "M9 5l7 7-7 7",
  heart: "M12 21C9 18 2 13 2 8a5.5 5.5 0 0 1 10-3 5.5 5.5 0 0 1 10 3c0 5-7 10-10 13Z",
  info: "M21.5 12a9.5 9.5 0 1 1-19 0 9.5 9.5 0 0 1 19 0M12 11v6M12 7v.4",
  minus: "M5 12h14",
  plus: "M5 12h14M12 5v14",
};

export function ViewerAction({ icon, label, active, disabled, onClick }: {
  icon: keyof typeof paths; label: string; active?: boolean; disabled?: boolean; onClick: () => void;
}) {
  return <button type="button" className={"viewer-action viewer-" + icon} aria-label={label}
    title={label} disabled={disabled} aria-pressed={active} onClick={onClick}>
    <svg width="19" height="19" viewBox="0 0 24 24" aria-hidden="true" fill={icon === "heart" && active ? "currentColor" : "none"}
      stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round"><path d={paths[icon]} /></svg>
  </button>;
}

export function ViewerDialog({ name, children }: { name: string; children: ReactNode }) {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const previous = document.activeElement;
    ref.current?.focus({ preventScroll: true });
    return () => { if (previous instanceof HTMLElement && previous.isConnected) previous.focus({ preventScroll: true }); };
  }, []);
  return <div className="lightbox-card capture-card photo-viewer" role="dialog" aria-modal="true" aria-label={name}
    ref={ref} tabIndex={-1} onClick={e => e.stopPropagation()} onKeyDown={e => {
      if (e.key !== "Tab") return;
      const controls = Array.from(e.currentTarget.querySelectorAll<HTMLElement>(
        "button:enabled,input:enabled,select:enabled,summary,[controls],a[href],[tabindex='0']"
      )).filter(node => node.tabIndex >= 0 && node.getClientRects().length);
      if (!controls.length) return;
      const idx = controls.indexOf(document.activeElement as HTMLElement);
      if (idx < 0 || (e.shiftKey ? idx === 0 : idx === controls.length - 1)) {
        e.preventDefault();
        controls[e.shiftKey ? controls.length - 1 : 0].focus();
      }
    }}>{children}</div>;
}

const steps = [1, 1.5, 2, 3, 4];
export function PhotoCanvas({ children, enabled }: { children: ReactNode; enabled: boolean }) {
  const en = getAppearance().locale === "en";
  const canvas = useRef<HTMLDivElement>(null);
  const drag = useRef<{ x: number; y: number; pointer: number } | null>(null);
  const [step, setStep] = useState(0);
  const [offset, move] = useState({ x: 0, y: 0 });
  const [ready, setReady] = useState(false);
  const scale = steps[step];
  function zoom(index: number) {
    setStep(Math.max(0, Math.min(index, steps.length - 1)));
    move({ x: 0, y: 0 });
  }
  useEffect(() => {
    const el = canvas.current!;
    const observer = new ResizeObserver(() => move({ x: 0, y: 0 }));
    observer.observe(el);
    return () => observer.disconnect();
  }, []);
  return <div className="photo-canvas" ref={canvas} data-zoom={scale}
    onLoadCapture={e => { if (e.target instanceof HTMLImageElement) setReady(true); }}
    onErrorCapture={() => setReady(false)}>
    <div className="canvas-image" style={{ transform: `translate(${offset.x}px,${offset.y}px) scale(${scale})` }}
      onDoubleClick={() => { if (enabled && ready) zoom(step ? 0 : 2); }}
      onPointerDown={e => {
        if (!step || e.button !== 0) return;
        e.currentTarget.setPointerCapture(e.pointerId);
        drag.current = { x: e.clientX - offset.x, y: e.clientY - offset.y, pointer: e.pointerId };
      }}
      onLostPointerCapture={() => { drag.current = null; }}
      onPointerMove={e => {
        const start = drag.current;
        const img = canvas.current?.querySelector("img");
        if (!start || start.pointer !== e.pointerId || !img?.naturalWidth) return;
        const { clientWidth: w, clientHeight: h, naturalWidth: iw, naturalHeight: ih } = img;
        const fit = Math.min(w / iw, h / ih) * scale;
        function bound(value: number, space: number) {
          const limit = Math.max(0, space / 2);
          return Math.max(-limit, Math.min(limit, value));
        }
        move({ x: bound(e.clientX - start.x, iw * fit - w), y: bound(e.clientY - start.y, ih * fit - h) });
      }}>{children}</div>
    {enabled && ready && <div className="canvas-tools">
      <ViewerAction icon="minus" label={en ? "Zoom out" : "缩小"} disabled={!step} onClick={() => zoom(step - 1)} />
      <button type="button" title={en ? "Fit to window" : "适应窗口"} onClick={() => zoom(0)}>
        {step ? scale + "×" : en ? "Fit" : "适应"}
      </button>
      <ViewerAction icon="plus" label={en ? "Zoom in" : "放大"} disabled={step === steps.length - 1} onClick={() => zoom(step + 1)} />
    </div>}
  </div>;
}
