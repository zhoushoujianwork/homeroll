import { useState } from "react";
import { invoke } from "@tauri-apps/api/core";
import { api, type ScanJob } from "./api";
import { SourceDialog } from "./SourceDialog";
import { tr } from "./i18n";

export function YikeSheet({ nativePicker, online, onClose, onJob, onPickFolder }: {
  nativePicker: boolean; online: boolean; onClose: () => void;
  onJob: (job: ScanJob) => void; onPickFolder: () => Promise<string[]>;
}) {
  // Local state prevents a late native result from updating a different source.
  const [path, setPath] = useState("");
  const [name, setName] = useState("");
  const [error, setError] = useState("");
  const [phase, setPhase] = useState<"login" | "folder" | "scan" | null>(null);

  async function choose(kind: "login" | "folder") {
    if (phase) return;
    setPhase(kind);
    setError("");
    try {
      const selected = kind === "login" ? await invoke<string>("yike_picker") : (await onPickFolder())[0];
      if (selected) setPath(selected);
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setPhase(null);
    }
  }

  async function scan(e: React.FormEvent) {
    e.preventDefault();
    if (!online || phase || !path.trim()) return;
    setPhase("scan");
    setError("");
    try {
      onJob(await api.startLocalScanJob({
        kind: "yike-import", path: path.trim(), source_name: name.trim() || tr("一刻相册"),
      }));
      onClose();
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setPhase(null);
    }
  }

  return (
    <SourceDialog title={tr("一刻相册")} onClose={onClose}>
      <form className="sheet-form gp-sheet-body" onSubmit={scan}>
        {nativePicker && <>
          <button className="apple-btn primary" type="button" disabled={!!phase} onClick={() => void choose("login")}>
            {phase === "login" ? tr("等待一刻相册下载完成…") : tr("登录一刻相册并选图")}
          </button>
          <div className="sheet-note">{tr("在临时窗口登录一刻官网，选择原图下载。下载完成后关闭窗口，回到这里确认入库。不支持全库自动同步或压缩包。")}</div>
        </>}
        <div className="field">
          <span><label htmlFor="yike-path">{tr("下载目录（也可选择已有目录）")}</label></span>
          <div className="path-picker-row">
            <input className="apple-input grow" id="yike-path" value={path} disabled={!!phase}
              required onChange={e => setPath(e.target.value)} placeholder={tr("/Volumes/1TB/一刻导出")} />
            <button className="apple-btn secondary" type="button" disabled={!!phase}
              onClick={() => void choose("folder")}>{tr("选择目录…")}</button>
          </div>
        </div>
        <label className="field">
          <span>{tr("名称（可选）")}</span>
          <input className="apple-input" value={name} onChange={e => setName(e.target.value)}
            placeholder={tr("例如：妈妈的一刻导出")} disabled={!!phase} />
        </label>
        {error && <div role="alert" className="sheet-error">{error}</div>}
        <div className="sheet-actions">
          <button className="apple-btn secondary" type="button" onClick={onClose}>{tr("取消")}</button>
          <button className="apple-btn primary" type="submit" disabled={!online || !!phase || !path.trim()}>
            {phase === "scan" ? tr("正在只读扫描...") : tr("开始只读扫描")}
          </button>
        </div>
      </form>
    </SourceDialog>
  );
}
