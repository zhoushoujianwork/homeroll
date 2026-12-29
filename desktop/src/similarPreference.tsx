import { useEffect, useRef, useState, type ReactNode } from "react";
import { api, type SimilarCluster } from "./api";
import { tr } from "./i18n";

export type PreferenceChoice = { cluster: SimilarCluster; assetId: string };

export function SimilarPreferenceDialog({ choice, children, onClose, onSaved }: {
  choice: PreferenceChoice;
  children: ReactNode;
  onClose: () => void;
  onSaved: () => void;
}) {
  const dialog = useRef<HTMLDialogElement>(null);
  const [phase, setPhase] = useState<"loading" | "preview" | "saving" | "error">("loading");
  const [error, setError] = useState("");
  const [attempt, setAttempt] = useState(0);
  const { cluster, assetId } = choice;
  const old = cluster.members.find(m => m.asset_id === cluster.preferred_asset_id);
  const target = cluster.members.find(m => m.asset_id === (assetId || cluster.preferred_asset_id));

  useEffect(() => {
    const el = dialog.current!;
    el.showModal();
    return () => el.close();
  }, []);

  useEffect(() => {
    const controller = new AbortController();
    setPhase("loading");
    void api.similarPreference(cluster, assetId, false, controller.signal).then(() => {
      if (!controller.signal.aborted) setPhase("preview");
    }).catch(err => {
      if (!controller.signal.aborted) {
        setError(String(err?.message || err));
        setPhase("error");
      }
    });
    return () => controller.abort();
  }, [cluster, assetId, attempt]);

  async function save() {
    if (phase !== "preview" || !target) return;
    setPhase("saving");
    try {
      await api.similarPreference(cluster, assetId, true);
      onSaved();
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
      setPhase("error");
    }
  }

  return (
    <dialog ref={dialog} aria-labelledby="pick-title" className="trace-dialog similar-preference"
      onCancel={e => { e.preventDefault(); if (phase !== "saving") onClose(); }}>
      <div className="apple-sheet">
        <div className="sheet-head">
          <h2 id="pick-title">{!assetId ? tr("取消优选") : old ? tr("更改优选") : tr("设为优选")}</h2>
        </div>
        <div className="trace-details">
          <div className="dedupe-thumb">{children}</div>
          <div className="row-main">
            {assetId && old && <div className="row-sub">{tr("原优选：{0}", old.replica.original_name)}</div>}
            <div className="row-title">{target?.replica.original_name}</div>
            <div className="row-sub mono" title={target?.replica.uri}>{target?.replica.uri}</div>
          </div>
        </div>
        <div className="sheet-note">{tr("只更新本机的优选标记。保留全部照片，文件位置和归档不变。")}</div>
        {phase === "loading" && <div role="status">{tr("正在核对相似分组…")}</div>}
        {phase === "error" && <div className="sheet-error" role="alert">
          {error} <button className="mini-btn" onClick={() => setAttempt(n => n + 1)}>{tr("重试")}</button>
        </div>}
        <div className="sheet-actions">
          <button className="apple-btn secondary" disabled={phase === "saving"} onClick={onClose}>{tr("返回")}</button>
          <button className="apple-btn primary" disabled={phase !== "preview" || !target} onClick={() => void save()}>
            {assetId ? tr("确认优选") : tr("确认取消优选")}
          </button>
        </div>
      </div>
    </dialog>
  );
}
