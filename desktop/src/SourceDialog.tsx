import { useLayoutEffect, useRef, type ReactNode } from "react";
import { tr } from "./i18n";

export function SourceDialog({ title, badge, children, onClose }: {
  title: string; badge?: ReactNode; children: ReactNode; onClose: () => void;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  useLayoutEffect(() => {
    const dialog = ref.current!;
    dialog.showModal();
    return () => dialog.close();
  }, []);
  return (
    <dialog ref={ref} className="source-dialog trace-dialog" aria-labelledby="source-dialog-title"
      onCancel={event => { event.preventDefault(); onClose(); }}
      onKeyDown={event => {
        if (!event.nativeEvent.isComposing && event.metaKey && event.key.toLowerCase() === "w") {
          event.preventDefault();
          onClose();
        }
      }}>
      <div className="apple-sheet gp-sheet">
        <div className="sheet-head">
          <div className="gp-sheet-title">
            <h2 id="source-dialog-title">{tr("接入 ·")} {title}</h2>
            {badge}
          </div>
          <button type="button" className="sheet-close" onClick={onClose} aria-label={tr("关闭")}>✕</button>
        </div>
        {children}
      </div>
    </dialog>
  );
}
