import { useEffect, useRef, useState } from "react";
import { api, type FamilyInboxPreview } from "./api";
import { formatBytes } from "./archive";
import { getAppearance } from "./appearance";
import { tr } from "./i18n";
import { familyInboxAction } from "./mobileReceiver";

export function FamilyInbox() {
  const [state, setState] = useState<Awaited<ReturnType<typeof api.familyInboxStatus>>>();
  const [preview, setPreview] = useState<FamilyInboxPreview>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<"action" | "conflict">();
  const [queued, setQueued] = useState(false);
  const trigger = useRef<HTMLButtonElement>(null);
  const cancel = useRef<HTMLButtonElement>(null);
  const returnFocus = useRef(false);
  useEffect(() => {
    if (busy) return;
    if (preview) cancel.current?.focus();
    else if (returnFocus.current) {
      trigger.current?.focus();
      returnFocus.current = false;
    }
  }, [busy, preview]);
  useEffect(() => {
    if (busy) return;
    let current = true;
    let timer: number;
    async function refresh() {
      const value = await api.familyInboxStatus().catch(() => undefined);
      if (!current) return;
      setState(value);
      timer = window.setTimeout(refresh, value?.running ? 2500 : 15000);
    }
    void refresh();
    return () => { current = false; window.clearTimeout(timer); };
  }, [busy, queued]);
  useEffect(() => {
    if (!queued) return;
    const timer = window.setTimeout(() => setQueued(false), 2500);
    return () => window.clearTimeout(timer);
  }, [queued]);
  if (!state || (!state.ready && !state.enabled)) return null;

  const last = state.last_success_at && new Date(state.last_success_at);
  const canCheck = state.enabled && state.ready && !state.running && !queued;
  const run = async (action: "preview" | "enable" | "disable" | "check") => {
    const payload = familyInboxAction(action, preview?.preview_id);
    if (busy || !payload || (action === "check" && !canCheck)) return;
    setError(undefined);
    setQueued(false);
    setBusy(true);
    try {
      const result = await api.familyInboxAction(payload);
      if (action === "check") {
        if ("queued" in result && result.queued) setQueued(true);
        else setError("action");
      } else if (action === "preview" && result.preview_id) setPreview(result);
      else {
        returnFocus.current = true;
        setPreview(undefined);
      }
    } catch (err) {
      setPreview(undefined);
      returnFocus.current = action !== "check";
      setError(action === "check" && err instanceof Error && "status" in err && err.status === 409 ? "conflict" : "action");
    } finally { setBusy(false); }
  };
  const dismiss = () => { returnFocus.current = true; setPreview(undefined); };
  return <section className="list-row family-inbox" aria-label={tr("家庭云归档")}>
    <div className="row-main">
      <div className="row-title">{tr("家庭云归档")}</div>
      <div className="row-sub" role="status">{queued ? tr("已安排检查授权范围内的暂存原片。")
        : !state.ready || state.failed ? tr("同步暂停，请检查归档目标和设备范围。")
        : state.running ? tr("正在核对家庭暂存和归档…")
        : state.enabled ? tr("每 5 分钟检查已授权设备的暂存原片。")
        : tr("可自动接收手机上传的原片，按电脑的设置归档。")}</div>
      {last && Number.isFinite(last.getTime()) && <div className="row-sub">
        {tr("上次检查成功：{0}", last.toLocaleString(getAppearance().locale, { year: "numeric", month: "numeric", day: "numeric", hour: "2-digit", minute: "2-digit", hour12: false }))}
      </div>}
      {state.pending_revocations > 0 && <div role="alert">{tr("有 {0} 台设备等待撤销云端访问权限。", state.pending_revocations)}</div>}
      {error && <div role="alert">{error === "conflict"
        ? tr("检查未启动。请稍后重试，若授权范围有变，请停止自动归档后重新预览。")
        : tr("请检查成员授权及归档凭证，重新预览后再试。")}</div>}
      {preview && <div className="family-offer" onKeyDown={e => {
        if (e.key === "Escape" && !busy) { e.stopPropagation(); dismiss(); }
      }}>
        <strong>{tr("{0} 台设备 · 当前暂存 {1} 项 · {2}", preview.devices, preview.count, formatBytes(preview.bytes))}</strong>
        {!!preview.shared_devices && <div>{tr("其中 {0} 台设备还会扫描云端暂存目录，并取回新上传的原片。", preview.shared_devices)}</div>}
        <div>{preview.target}</div>
        {preview.local && <div>{preview.local}</div>}
        <p>{tr("包括这些设备今后的上传。家庭索引会显示成员及设备名称。取回和归档可能产生费用，保留暂存文件。")}</p>
        <button type="button" className="mini-btn" ref={cancel} disabled={busy} onClick={dismiss}>{tr("取消")}</button>
        <button type="button" className="mini-btn" disabled={busy} onClick={() => void run("enable")}>{tr("确认自动归档")}</button>
      </div>}
    </div>
    {!preview && <div className="family-inbox-actions">
      {state.enabled && <button type="button" className="mini-btn" aria-disabled={busy || !canCheck}
        onClick={() => void run("check")}>{tr("立即检查")}</button>}
      <button type="button" className="mini-btn" ref={trigger}
        disabled={busy} onClick={() => void run(state.enabled ? "disable" : "preview")}>
        {state.enabled ? tr("停止自动归档") : tr("预览范围")}
      </button>
    </div>}
  </section>;
}
