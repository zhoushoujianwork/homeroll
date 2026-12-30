import { useEffect, useRef, useState } from "react";
import { invoke } from "@tauri-apps/api/core";
import { api, type ScanJob } from "./api";
import { ConfirmSourceAction, SourceDialog } from "./SourceDialog";
import { tr } from "./i18n";
import { pickYike, type YikeProgress, sessionStatus, type YikeSession } from "./yikeSession";

export function YikeSheet({ nativePicker, online, onClose, onJob, onPickFolder }: {
  nativePicker: boolean; online: boolean; onClose: () => void;
  onJob: (job: ScanJob) => void; onPickFolder: () => Promise<string[]>;
}) {
  // Local state prevents a late native result from updating a different source.
  const [path, setPath] = useState("");
  const [progress, setProgress] = useState<YikeProgress | null>(null);
  const [ready, setReady] = useState(false);
  const confirm = useRef<HTMLButtonElement>(null);
  const [name, setName] = useState("");
  const [error, setError] = useState("");
  const [phase, setPhase] = useState<"login" | "folder" | "scan" | "forget" | null>(null);
  const [session, setSession] = useState<YikeSession | null>(null);
  const [remember, setRemember] = useState(false);
  const [cleared, setCleared] = useState(false);
  useEffect(() => {
    if (ready && !phase) confirm.current?.focus();
  }, [ready, phase]);
  useEffect(() => {
    if (!nativePicker) return;
    let active = true;
    void sessionStatus(invoke).then(next => {
      if (!active) return;
      setSession(next);
      setRemember(next.remember);
    });
    return () => { active = false; };
  }, [nativePicker]);

  async function forget() {
    if (phase || !session?.remember) return;
    setPhase("forget");
    setError("");
    try {
      await invoke("yike_forget_session", { confirm: true });
      setSession({ supported: true, remember: false });
      setRemember(false);
      setCleared(true);
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setPhase(null);
    }
  }

  async function choose(kind: "login" | "folder") {
    if (phase) return;
    setPhase(kind);
    setError("");
    try {
      setCleared(false);
      if (kind === "login") {
        setReady(false);
        setProgress(null);
        setPath("");
        const selected = await pickYike(
          () => invoke<string>("yike_picker", { remember: session?.supported === true && remember }),
          () => invoke<YikeProgress>("yike_picker_progress"),
          setProgress, api.reportYikePicker,
        );
        if (selected) {
          setPath(selected);
          setReady(true);
        } else {
          setError(tr("本次没有保存照片。请在一刻官网选择单张照片并点击下载。"));
        }
      } else {
        const selected = (await onPickFolder())[0];
        if (selected) {
          setReady(false);
          setProgress(null);
          setPath(selected);
        }
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      if (kind === "login" && session?.supported && remember) {
        const next = await sessionStatus(invoke);
        setSession(next);
        setRemember(next.remember);
      }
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
          <button className={ready ? "apple-btn secondary" : "apple-btn primary"} type="button" disabled={!!phase || !session} onClick={() => void choose("login")}>
            {phase === "login" ? tr("等待一刻相册下载完成…") : session?.remember && remember ? tr("打开一刻相册选图") : tr("登录一刻相册并选图")}
          </button>
          {session?.supported && <div className="yike-session">
            <label>
              <input type="checkbox" checked={remember} disabled={!!phase}
                onChange={event => { setRemember(event.target.checked); setCleared(false); }} />
              {tr("在此 Mac 上记住一刻登录")}
            </label>
            {session.remember && <ConfirmSourceAction
              label={tr("清除登录资料…")} confirmLabel={tr("确认清除")}
              description={tr("将清除此 Mac 上 RollMori 专用窗口保存的一刻网站数据。下次需要重新登录，已下载的照片和视频会保留。")}
              disabled={!!phase} onConfirm={() => void forget()} />}
          </div>}
          {cleared && <div role="status" className="row-sub">{tr("已清除此 Mac 上的一刻登录资料。")}</div>}
          <div className="sheet-note">
            {session && !remember && (session.remember
              ? tr("本次使用临时窗口，保留之前的登录资料。")
              : tr("本次使用临时窗口，关闭后不保留登录资料。"))}
            {session && remember && tr("登录资料仅保存在此 Mac 的独立窗口中，网站可能要求重新登录。")}
            {" "}{tr("登录后选中单张照片，点击下载，再点「完成并返回」。不支持全库自动同步或压缩包。")}
          </div>
        </>}
        {progress && <div role="status" className="sheet-note">
          {tr("已保存")} {progress.saved} · {tr("下载中")} {progress.pending} · {tr("失败")} {progress.failed}
          {ready && <> · {tr("请核对目录并确认入库。")}</>}
        </div>}
        <div className="field">
          <span><label htmlFor="yike-path">{tr("下载目录（也可选择已有目录）")}</label></span>
          <div className="path-picker-row">
            <input className="apple-input grow" id="yike-path" value={path} disabled={!!phase}
              required onChange={e => { setReady(false); setProgress(null); setPath(e.target.value); }} placeholder={tr("/Volumes/1TB/一刻导出")} />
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
          <button ref={confirm} className="apple-btn primary" type="submit" disabled={!online || !!phase || !path.trim()}>
            {phase === "scan" ? tr("正在只读扫描...") : ready ? tr("确认入库（只读扫描）") : tr("开始只读扫描")}
          </button>
        </div>
      </form>
    </SourceDialog>
  );
}
