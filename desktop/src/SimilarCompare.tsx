import { useEffect, useRef, useState, type ReactNode } from "react";
import type { Replica, SimilarCluster } from "./api";
import { tr } from "./i18n";
import { windowDragProps, windowNoDragProps } from "./windowDrag";
import "./similarCompare.css";

interface CompareProps {
  cluster: SimilarCluster;
  preferredId: string;
  onClose: () => void;
  onPick: (assetId: string) => void;
  busy: boolean;
  formatBytes: (bytes: number) => string;
  renderPreview: (r: Replica) => ReactNode;
}

const center = { x: 0, y: 0 };

export function SimilarCompare({ cluster, preferredId, onClose, onPick, busy,
  renderPreview, formatBytes }: CompareProps) {
  const { members } = cluster;
  const dialog = useRef<HTMLDialogElement>(null);
  const [pair, setPair] = useState(() => {
    const preferred = members.findIndex(m => m.asset_id === preferredId);
    return [0, preferred > 0 ? preferred : 1];
  });
  const [zoom, setZoom] = useState(1);
  const [pan, setPan] = useState(center);
  const drag = useRef<{ id: number; x: number; y: number } | null>(null);
  useEffect(() => {
    const el = dialog.current;
    el?.showModal();
    return () => el?.close();
  }, []);

  function scale(value: number) {
    setZoom(value);
    setPan(center);
    drag.current = null;
  }

  function select(side: number, index: number) {
    const next = [...pair];
    if (next[1 - side] === index) next[1 - side] = pair[side];
    next[side] = index;
    setPair(next);
    scale(1);
  }

  // Pan both previews by the same fraction of their equal-sized viewports.
  const bound = (v: number) => Math.max((1 - zoom) / 2, Math.min((zoom - 1) / 2, v));
  if (members.length < 2) return null;
  return (
    <dialog ref={dialog} className="trace-dialog similar-compare" aria-labelledby="compare-title"
      onCancel={onClose} onClick={e => { if (e.target === e.currentTarget) onClose(); }}>
      <div className="apple-sheet">
        <header className="sheet-head" {...windowDragProps}>
          <h2 id="compare-title">{tr("并排比较")} · {tr("{0} 张相似照片", members.length)}</h2>
          <div className="segmented" {...windowNoDragProps} aria-label={tr("同步缩放")}>
            {[1, 2, 4].map(value => (
              <button key={value} type="button" aria-pressed={value === zoom}
                className={value === zoom ? "seg-btn active" : "seg-btn"} onClick={() => scale(value)}>
                {value === 1 ? tr("适应窗口") : value + "×"}
              </button>
            ))}
          </div>
          <button type="button" className="sheet-close" {...windowNoDragProps}
            onClick={onClose} aria-label={tr("关闭 (Esc)")}>✕</button>
        </header>
        <div className="compare-pair">
          {pair.map((index, side) => {
            const member = members[index];
            const r = member.replica;
            const preferred = member.asset_id === preferredId;
            return (
              <section key={side}>
                <select className="apple-input" value={index}
                  aria-label={side ? tr("右侧照片") : tr("左侧照片")}
                  onChange={e => select(side, Number(e.target.value))}>
                  {members.map((item, i) => (
                    <option value={i} key={item.asset_id}>
                      {i + 1} · {item.asset_id === preferredId ? "★ " : ""}{item.replica.original_name}
                    </option>
                  ))}
                </select>
                <div className="compare-frame" data-zoomed={zoom > 1}
                  onPointerDown={e => {
                    if (zoom === 1 || !e.isPrimary || e.button !== 0) return;
                    e.currentTarget.setPointerCapture(e.pointerId);
                    drag.current = { id: e.pointerId, x: e.clientX - pan.x * e.currentTarget.clientWidth,
                      y: e.clientY - pan.y * e.currentTarget.clientHeight };
                  }}
                  onPointerMove={e => {
                    const start = drag.current;
                    if (start?.id !== e.pointerId) return;
                    setPan({ x: bound((e.clientX - start.x) / e.currentTarget.clientWidth),
                      y: bound((e.clientY - start.y) / e.currentTarget.clientHeight) });
                  }}
                  onLostPointerCapture={() => { drag.current = null; }}>
                  <div key={r.id} style={{ transform: `translate(${pan.x * 100}%, ${pan.y * 100}%) scale(${zoom})` }}>
                    {renderPreview(r)}
                  </div>
                </div>
                <div className="compare-meta">
                  <strong>{r.width && r.height ? `${r.width} × ${r.height}` : tr("尺寸未知")}</strong>
                  <span>{formatBytes(r.size_bytes)}</span>
                  {member.relation === "reference" && <span className="pill info">{tr("参考图")}</span>}
                  {member.relation === "possible_compressed" && <span className="pill warn">{tr("疑似压缩")}</span>}
                </div>
                <details>
                  <summary title={r.uri}>{tr("当前路径 · 共 {0} 个位置", member.copy_count)}</summary>
                  <div dir="auto">{r.uri}</div>
                </details>
                <button type="button" disabled={busy} aria-pressed={preferred}
                  className={preferred ? "apple-btn primary" : "apple-btn secondary"}
                  onClick={() => onPick(member.asset_id)}>
                  {preferred ? tr("★ 已优选 · 取消优选") : tr("设为优选")}
                </button>
              </section>
            );
          })}
        </div>
        <div className="compare-note">{zoom > 1
          ? tr("拖动任意一侧可同步查看细节。预览清晰度受图像来源限制。")
          : tr("放大预览比较细节。像素尺寸和文件大小仅供参考，优选不会删除其他照片。")}</div>
      </div>
    </dialog>
  );
}
