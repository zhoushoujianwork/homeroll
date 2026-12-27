import { useCallback, useEffect, useRef, useState } from "react";
import { api, type MobilePairingSession, type MobileStatus } from "./api";
import { tr } from "./i18n";

export function useMobileReceiver(online: boolean) {
  const [status, setStatus] = useState<MobileStatus | null>(null);
  const [pairing, setPairing] = useState<MobilePairingSession | null>(null);
  const [pairedName, setPairedName] = useState("");
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(false);
  const [action, setAction] = useState<"listener" | "pairing" | null>(null);
  const request = useRef(0);
  const session = useRef<MobilePairingSession | null>(null);

  const showPairing = useCallback((next: MobilePairingSession | null) => {
    session.current = next;
    setPairing(next);
  }, []);

  const completePairing = useCallback((id: string, name: string) => {
    if (!id || session.current?.session_id !== id) return;
    showPairing(null);
    setPairedName(name || tr("移动设备"));
    setError("");
  }, [showPairing]);

  const refresh = useCallback(async (interactive = false) => {
    const id = ++request.current;
    const pendingId = session.current?.session_id;
    if (interactive) setLoading(true);
    try {
      const next = await api.getMobileStatus(pendingId);
      if (pendingId && next.paired_device_name) {
        completePairing(pendingId, next.paired_device_name);
      }
      if (id !== request.current) return;
      setStatus(next);
      if (interactive) setError("");
      if (!next.running && session.current?.session_id === pendingId) showPairing(null);
    } catch (err) {
      if (id !== request.current) return;
      setStatus(null);
      if (interactive) setError(tr("无法读取手机连接状态：{0}", String(err instanceof Error ? err.message : err)));
    } finally {
      if (interactive) setLoading(false);
    }
  }, [completePairing, showPairing]);

  useEffect(() => {
    if (online) void refresh(true);
  }, [online, refresh]);

  useEffect(() => {
    if (!online || !pairing) return;
    const timer = window.setInterval(() => {
      if (Date.now() < pairing.expires_at * 1000 + 5000) void refresh();
    }, 2000);
    return () => window.clearInterval(timer);
  }, [online, pairing, refresh]);

  async function setEnabled(enabled: boolean) {
    if (!online || action) return;
    setAction("listener");
    setError("");
    try {
      await api.setMobileListener(enabled);
      if (!enabled) showPairing(null);
      await refresh(true);
    } catch (err) {
      await refresh();
      setError(tr("无法切换局域网接收：{0}", err instanceof Error ? err.message : String(err)));
    } finally {
      setAction(null);
    }
  }

  async function startPairing() {
    if (!online || action || !status?.running) return;
    setAction("pairing");
    setError("");
    try {
      const next = await api.startMobilePairing();
      setPairedName("");
      showPairing(next);
      void refresh();
    } catch (err) {
      setError(tr("生成配对二维码失败：{0}", err instanceof Error ? err.message : String(err)));
    } finally {
      setAction(null);
    }
  }

  return {
    status, loading, action, error, pairing, pairedName,
    refresh, setEnabled, startPairing, closePairing: () => showPairing(null), completePairing,
  };
}

export type MobileReceiver = ReturnType<typeof useMobileReceiver>;

export function mobileReceiverLabel(online: boolean, status: MobileStatus | null) {
  if (!online || !status) return tr("不可用");
  if (status.running) return tr("接收就绪");
  if (!status.available) return tr("不可用");
  return status.enabled ? tr("未监听") : tr("已关闭");
}
