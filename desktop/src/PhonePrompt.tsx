import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { getCurrentWindow, UserAttentionType } from "@tauri-apps/api/window";
import { api, type PendingMobileRequest } from "./api";
import { tr } from "./i18n";
import { CredentialRequest, SmartphoneIcon, type MobileCompanionPanelProps } from "./MobileCompanionPanel";
import { credentialApproval, nextPhonePrompt } from "./mobileReceiver";

export function PhonePrompt({receiver, online, busy, notify}: MobileCompanionPanelProps) {
  const pending = receiver.status?.pending_requests;
  const [now, setNow] = useState(Date.now);
  const [current, setCurrent] = useState("");
  const [deferred, setDeferred] = useState(new Set<string>());
  const [sending, setSending] = useState(false);
  const dialog = useRef<HTMLDialogElement>(null);
  const request = online && receiver.status?.running
    ? nextPhonePrompt(pending ?? [], current, deferred, Math.max(now, Date.now())) : undefined;
  const id = request?.request_id;
  const refresh = receiver.refresh;
  useEffect(() => {
    if (!pending?.length || !online) return;
    const timer = window.setInterval(() => setNow(Date.now()), 1000);
    const check = window.setInterval(() => void refresh(), 5000);
    return () => { clearInterval(timer); clearInterval(check); };
  }, [!!pending?.length, online, refresh]);

  useLayoutEffect(() => {
    const el = dialog.current;
    if (!el || !id) return;
    setCurrent(id);
    el.showModal();
    el.querySelector("input")?.focus();
    const background = "__TAURI_INTERNALS__" in window && !document.hasFocus();
    if (background) void getCurrentWindow().requestUserAttention(UserAttentionType.Informational).catch(() => {});
    return () => {
      el.close();
      if (background) void getCurrentWindow().requestUserAttention(null).catch(() => {});
    };
  }, [id]);

  if (!request) return null;
  function later(req: PendingMobileRequest) {
    setDeferred(prev => new Set([...Array.from(prev).slice(-31), req.request_id]));
  }
  async function act(req: PendingMobileRequest, approve: boolean, code = "") {
    if (busy || sending || !online || !nextPhonePrompt([req], "", deferred, Date.now())) return;
    setSending(true);
    try {
      if (!approve) {
        await api.rejectMobileDiscovery(req.request_id);
      } else if (req.purpose === "cloud_credentials") {
        const payload = credentialApproval(req, code, Date.now());
        if (!payload) return;
        await api.approveMobileCredentials(payload);
        notify?.(tr("已批准发送，请在手机上确认导入结果。"));
      } else {
        await api.approveMobileDiscovery(req.request_id);
        notify?.(tr("已批准「{0}」加入局域网直传", req.device_name));
      }
      later(req);
    } catch {
      later(req);
      notify?.(tr("申请处理失败，请检查连接后重试。"));
    } finally {
      await refresh();
      setSending(false);
    }
  }
  const credential = request.purpose === "cloud_credentials";
  const disabled = !!busy || sending;
  return (
    <dialog ref={dialog} className="phone-prompt"
      aria-label={credential ? tr("同步云归档凭证") : tr("手机请求配对")}
      onCancel={e => { e.preventDefault(); if (!sending) later(request); }}>
      {credential ? <CredentialRequest key={id} later={() => { if (!sending) later(request); }} request={request} nowMs={now}
        disabled={disabled} approve={code => void act(request, true, code)}
        reject={() => void act(request, false)} /> :
        <section className="mobile-discovery-banner">
          <div className="mobile-discovery-heading"><SmartphoneIcon />
            <strong>{tr("手机请求配对")}</strong>
          </div>
          <div className="mobile-discovery-card">
            <bdi>{request.device_name}</bdi>
            <span>{tr("核对手机端验证码一致后批准")}</span>
            <code className="mobile-sas-code mono">{request.sas_code}</code>
            <div className="mobile-discovery-actions">
              <button className="apple-btn secondary" disabled={sending} onClick={() => later(request)}>{tr("稍后处理")}</button>
              <button className="apple-btn secondary" disabled={disabled}
                onClick={() => void act(request,false)}>{tr("拒绝")}</button>
              <button className="apple-btn primary" disabled={disabled}
                onClick={() => void act(request,true)}>{tr("批准加入")}</button>
            </div>
          </div>
        </section>}
    </dialog>
  );
}
