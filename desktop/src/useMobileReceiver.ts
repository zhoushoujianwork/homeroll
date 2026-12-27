import { useCallback, useEffect, useRef, useState } from "react";
import {
  api,
  type CleanupPlan,
  type CleanupResult,
  type MobilePairingSession,
  type MobileStatus,
} from "./api";
import { tr } from "./i18n";

export function useMobileReceiver(online: boolean) {
  const [status, setStatus] = useState<MobileStatus | null>(null);
  const [pairing, setPairing] = useState<MobilePairingSession | null>(null);
  const [pairedName, setPairedName] = useState("");
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(false);
  const [action, setAction] = useState<"listener" | "pairing" | null>(null);
  const [releasePreview, setReleasePreview] = useState<CleanupPlan | null>(null);
  const [releaseResult, setReleaseResult] = useState<CleanupResult | null>(null);
  const [releaseBusy, setReleaseBusy] = useState<"preview" | "apply" | null>(null);
  const [releaseError, setReleaseError] = useState("");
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
    if (online) {
      void refresh(true);
    } else {
      setReleasePreview(null);
      setReleaseError("");
    }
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

  async function previewInboxRelease(deviceId?: string): Promise<CleanupPlan | null> {
    if (!online || releaseBusy) return null;
    setReleaseBusy("preview");
    setReleaseError("");
    setReleaseResult(null);
    try {
      const plan = await api.previewMobileInboxRelease(deviceId);
      setReleasePreview(plan);
      return plan;
    } catch (err) {
      setReleasePreview(null);
      setReleaseError(
        tr("预览释放已归档暂存失败：{0}", err instanceof Error ? err.message : String(err))
      );
      return null;
    } finally {
      setReleaseBusy(null);
    }
  }

  async function applyInboxRelease(confirm: true, deviceId?: string): Promise<CleanupResult | null> {
    if (!online || releaseBusy || !confirm || !releasePreview) return null;
    setReleaseBusy("apply");
    setReleaseError("");
    try {
      const result = await api.applyMobileInboxRelease(true, deviceId);
      setReleasePreview(null);
      setReleaseResult(result);
      await refresh();
      return result;
    } catch (err) {
      setReleaseError(
        tr("释放已归档暂存失败：{0}", err instanceof Error ? err.message : String(err))
      );
      await refresh();
      return null;
    } finally {
      setReleaseBusy(null);
    }
  }

  const clearReleasePreview = useCallback(() => {
    setReleasePreview(null);
    setReleaseError("");
  }, []);

  const clearReleaseResult = useCallback(() => {
    setReleaseResult(null);
  }, []);

  return {
    status,
    loading,
    action,
    error,
    pairing,
    pairedName,
    releasePreview,
    releaseResult,
    releaseBusy,
    releaseError,
    refresh,
    setEnabled,
    startPairing,
    closePairing: () => showPairing(null),
    completePairing,
    previewInboxRelease,
    applyInboxRelease,
    clearReleasePreview,
    clearReleaseResult,
  };
}

export type MobileReceiver = ReturnType<typeof useMobileReceiver>;

export {
  isMobileListenerStalled,
  mobileArchiveStagePill,
  mobileInboxSummary,
  mobileReceiverLabel,
  mobileReceiverNotice,
  mobileReceiverTone,
  partitionMobileDevices,
  type MobileArchiveStagePill,
  type MobileInboxSummary,
  type MobilePipelineStatus,
  type MobileReceiverNotice,
  type MobileReceiverStatus,
  type MobileReceiverTone,
  type PartitionedMobileDevices,
} from "./mobileReceiver.ts";
