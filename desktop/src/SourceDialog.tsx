import { useId, useLayoutEffect, useRef, type ReactNode } from "react";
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

// Keep the initiating button mounted for native focus restoration on Escape.
// Only the explicit action below is allowed to mutate account settings.
export function ConfirmSourceAction({ label, description, confirmLabel, disabled, onConfirm }: {
  label: string; description: string; confirmLabel: string; disabled: boolean; onConfirm: () => void;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  const descriptionID = useId();
  return <>
    <button type="button" className="apple-btn secondary" disabled={disabled}
      onClick={() => ref.current?.showModal()}>{label}</button>
    <dialog ref={ref} className="trace-dialog source-confirm" aria-label={label} aria-describedby={descriptionID}
      onCancel={event => event.stopPropagation()}
      onKeyDown={event => {
        if (!event.nativeEvent.isComposing && event.metaKey && event.key.toLowerCase() === "w") {
          event.preventDefault();
          event.stopPropagation();
          ref.current?.close();
        }
      }}>
      <strong>{label}</strong>
      <p id={descriptionID}>{description}</p>
      <div className="gp-btn-row">
        <button type="button" className="apple-btn secondary" onClick={() => ref.current?.close()}>{tr("取消")}</button>
        <button type="button" className="apple-btn primary" disabled={disabled} onClick={() => {
          ref.current?.close();
          onConfirm();
        }}>{confirmLabel}</button>
      </div>
    </dialog>
  </>;
}
