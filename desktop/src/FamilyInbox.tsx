import { useEffect, useRef, useState } from "react";
import { api, type FamilyInboxPreview } from "./api";
import { formatBytes } from "./archive";
import { tr } from "./i18n";
import { familyInboxAction } from "./mobileReceiver";

export function FamilyInbox() {
  const [state, setState] = useState<Awaited<ReturnType<typeof api.familyInboxStatus>>>();
  const [preview, setPreview] = useState<FamilyInboxPreview>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState(false);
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
    let current = true;
    const refresh = () => void api.familyInboxStatus()
      .then(value => { if (current) setState(value); })
      .catch(() => { if (current) setState(undefined); });
    refresh();
    const timer = window.setInterval(refresh, 15000);
    return () => { current = false; window.clearInterval(timer); };
  }, [busy, preview]);
  if (!state || (!state.ready && !state.enabled)) return null;

  const run = async (action: "preview" | "enable" | "disable") => {
    const payload = familyInboxAction(action, preview?.preview_id);
    if (busy || !payload) return;
    setError(false);
    setBusy(true);
    try {
      const result = await api.familyInboxAction(payload);
      if (action === "preview" && result.preview_id) setPreview(result);
      else {
        returnFocus.current = true;
        setPreview(undefined);
      }
    } catch {
      setPreview(undefined);
      returnFocus.current = true;
      setError(true);
    } finally { setBusy(false); }
  };
  const dismiss = () => { returnFocus.current = true; setPreview(undefined); };
  return <section className="list-row family-inbox" aria-label={tr("家庭云归档")}>
    <div className="row-main">
      <div className="row-title">{tr("家庭云归档")}</div>
      <div className="row-sub" role="status">{!state.ready || state.failed ? tr("同步暂停，请检查归档目标和设备范围。")
        : state.running ? tr("正在核对家庭暂存和归档…")
        : state.enabled ? tr("每 5 分钟检查已授权设备的暂存原片。")
        : tr("可自动接收手机上传的原片，按电脑的设置归档。")}</div>
      {state.pending_revocations > 0 && <div role="alert">{tr("有 {0} 台设备等待撤销云端访问权限。", state.pending_revocations)}</div>}
      {error && <div role="alert">{tr("请检查成员授权及归档凭证，重新预览后再试。")}</div>}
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
    {!preview && <button type="button" className="mini-btn" ref={trigger}
      disabled={busy} onClick={() => void run(state.enabled ? "disable" : "preview")}>
      {busy ? tr("处理中…") : state.enabled ? tr("停止自动归档") : tr("预览范围")}
    </button>}
  </section>;
}
