import { useEffect, useRef, useState, type ReactNode } from "react";
import { api, type CopyStatus, type CopyTrace } from "./api";
import type { PreviewRow } from "./duplicateReview";
import { tr } from "./i18n";
import { SourceKindIcon } from "./icons";
import { sourceIconKind } from "./provenance";
import { windowDragProps, windowNoDragProps } from "./windowDrag";

export interface TraceSelection {
  assetId: string;
  name: string;
  keepId?: string;
  replicaId?: string;
  uri?: string;
  captureTime?: string;
  details?: string;
}

function Verification({ status }: { status: CopyStatus }) {
  switch (status) {
    case "verified": return <span className="pill ok">{tr("SHA-256 一致")}</span>;
    case "changed": return <span className="pill warn">{tr("内容已变化")}</span>;
    case "unavailable": return <span className="pill warn">{tr("无法访问")}</span>;
    default: return <span className="pill subtle">{tr("未核验")}</span>;
  }
}

type FormatBytes = (n: number) => string;

// Hashing large files must stay off the navigation path. Only the opened
// asset is checked, with cancellation on close or switching assets.
export function CopyTraceDialog({ selection, onClose, onCleanupExact, formatBytes, children }: {
  selection: TraceSelection;
  onClose: () => void;
  onCleanupExact?: () => void;
  formatBytes: FormatBytes;
  children?: ReactNode;
}) {
  const dialog = useRef<HTMLDialogElement>(null);
  const [trace, setTrace] = useState<CopyTrace>();
  const [error, setError] = useState("");
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    const element = dialog.current!;
    element.showModal();
    return () => element.close();
  }, []);
  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    setError("");
    setTrace(undefined);
    void api.copies(selection.assetId, signal).then(res => {
      if (res.asset_id !== selection.assetId) throw new Error(tr("预览内容已变化，请刷新后重试。"));
      if (!signal.aborted) setTrace(res);
    }).catch(err => {
      if (!signal.aborted) setError(String(err?.message || err));
    });
    return () => controller.abort();
  }, [selection.assetId, attempt]);

  return (
    <dialog ref={dialog} className="trace-dialog" aria-labelledby="trace-title"
      onCancel={onClose} onClick={e => { if (e.target === e.currentTarget) onClose(); }}>
      <div className="apple-sheet">
        <div className="sheet-head" {...windowDragProps}>
          <h2 id="trace-title">{tr("文件位置与归档")}</h2>
          <button className="sheet-close" {...windowNoDragProps} onClick={onClose} aria-label={tr("关闭 (Esc)")}>✕</button>
        </div>
        <div className="trace-details">
          {children}
          <div className="row-main">
            <div className="row-title" title={selection.name}>{selection.name}</div>
            {selection.details && <div className="trace-description">{selection.details}</div>}
            {selection.captureTime && <div className="row-sub mono">{selection.captureTime.replace("T", " ")}</div>}
          </div>
        </div>
        {error ? (
          <div className="sheet-error" role="alert">
            {error} <button className="mini-btn" onClick={() => setAttempt(n => n + 1)}>{tr("重试")}</button>
          </div>
        ) : !trace ? (
          <div className="sheet-note" role="status">{tr("正在只读核验文件内容…")}</div>
        ) : (
          <div className="trace-locations">
            <h3>{tr("已索引位置 · {0}", trace.copies.length)}</h3>
            {trace.copies.map(copy => (
              <div className="trace-entry" key={copy.replica_id}>
                <div className="trace-line">
                  <strong>{copy.source_name}</strong>
                  {selection.keepId && (copy.replica_id === selection.keepId || copy.uri === selection.uri) && <span className="pill ok">{tr("将保留")}</span>}
                  <span className="muted">{formatBytes(copy.size_bytes)}</span>
                  <Verification status={copy.status} />
                </div>
                {copy.origin_dir && (
                  <div className="trace-origin-dir">{tr("原设备目录：{0}", copy.origin_dir)}</div>
                )}
                <div className="mono">{copy.uri}</div>
              </div>
            ))}
            {(() => {
              const origins = trace.origins ?? [];
              if (origins.length === 0) return null;
              const copySourceNames = new Set(trace.copies.map((c) => c.source_name));
              const hasExtraOrDir =
                origins.length > trace.copies.length ||
                origins.some(
                  (o) =>
                    !copySourceNames.has(o.source_name) ||
                    Boolean(o.origin_dir) ||
                    Boolean(o.device_model) ||
                    Boolean(o.is_mobile)
                );
              if (!hasExtraOrDir) return null;
              return (
                <>
                  <h3>{tr("设备溯源记录 · {0}", origins.length)}</h3>
                  {origins.map((origin, idx) => {
                    const displayName = origin.source_name || origin.device_name || origin.source_id;
                    const showModelPill = Boolean(
                      origin.device_model && !displayName.includes(origin.device_model)
                    );
                    return (
                      <div className="trace-entry" key={`${origin.source_id || displayName}-${idx}`}>
                        <div className="trace-line">
                          <span className="trace-origin-icon">
                            <SourceKindIcon
                              kind={sourceIconKind(origin.source_kind, origin.is_mobile, origin.source_name)}
                              size={12}
                            />
                          </span>
                          <strong>{displayName}</strong>
                          {showModelPill && <span className="pill subtle">{origin.device_model}</span>}
                        </div>
                        {origin.origin_dir && (
                          <div className="trace-origin-dir">{tr("原设备目录：{0}", origin.origin_dir)}</div>
                        )}
                        {origin.origin_name && origin.origin_name !== selection.name && (
                          <div className="mono">{origin.origin_name}</div>
                        )}
                      </div>
                    );
                  })}
                </>
              );
            })()}
            <h3>{tr("归档记录 · {0}", trace.archives.length)}</h3>
            {trace.archives.length === 0 && <div className="muted">{tr("暂无归档记录")}</div>}
            {trace.archives.map((archive, index) => (
              <div className="trace-entry" key={index}>
                <div className="trace-line">
                  <strong>{archive.compressed ? tr("压缩归档") : tr("原文件归档")}</strong>
                  <Verification status={archive.status} />
                </div>
                <div className="mono">{archive.uri}</div>
              </div>
            ))}
          </div>
        )}
        <div className="trace-description">{tr("仅显示已接入的来源。多个路径可能指向同一文件，位置数量不能证明已有独立备份。")}</div>
        <div className="sheet-actions">
          {onCleanupExact && (
            <button type="button" className="apple-btn secondary" onClick={onCleanupExact}>
              {tr("预览清理本地重复…")}
            </button>
          )}
          <button type="button" className="apple-btn primary" onClick={onClose}>
            {tr("关闭")}
          </button>
        </div>
      </div>
    </dialog>
  );
}

// Make every planned path inspectable without mounting the entire library.
const pageSize = 12;
export function CleanupPreviewList({ rows, formatBytes }: { rows: PreviewRow[]; formatBytes: FormatBytes }) {
  const [offset, setOffset] = useState(0);
  const end = Math.min(offset + pageSize, rows.length);
  return (
    <>
      <div className="cleanup-preview-list" key={offset}>
        {rows.slice(offset, end).map((item, idx) => (
          <div className="cleanup-preview-row" key={idx}>
            <div className="cleanup-preview-main">
              <div className="cleanup-preview-name" title={item.name}>{item.name}</div>
              <div className="cleanup-preview-path mono">{tr("待移走 · {0}", item.uri)}</div>
              {item.keepSummary && <div className="cleanup-preview-keep mono">{item.keepSummary}</div>}
            </div>
            <span className="cleanup-preview-size">{formatBytes(item.sizeBytes)}</span>
          </div>
        ))}
      </div>
      {rows.length > pageSize && (
        <div className="cleanup-preview-pages">
          <button className="mini-btn" disabled={!offset} onClick={() => setOffset(offset - pageSize)}>{tr("上一页")}</button>
          <span aria-live="polite">{offset + 1}–{end} / {rows.length}</span>
          <button className="mini-btn" disabled={end === rows.length} onClick={() => setOffset(end)}>{tr("下一页")}</button>
        </div>
      )}
    </>
  );
}
