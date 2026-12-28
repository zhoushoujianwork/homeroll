import { useCallback, useEffect, useRef, useState } from "react";
import { api, type ArchiveCloud, type MobilePreviewStatus } from "./api";
import { formatBytes } from "./archive";
import { publishablePlan } from "./cloudPreview";
import { tr } from "./i18n";
import { IconCloud } from "./icons";

interface Props {
  cloud: ArchiveCloud;
  saved: boolean;
  vaultReady: boolean;
  online: boolean;
  disabled: boolean;
  configure: () => void;
}

export function MobilePreviewPanel({ cloud, saved, vaultReady, online, disabled, configure }: Props) {
  const [status, setStatus] = useState<MobilePreviewStatus | null>(null);
  const [error, setError] = useState("");
  const [pending, setPending] = useState(false);
  const revision = useRef(0);
  const target = [cloud.bucket.trim(), cloud.prefix?.trim().replace(/^\/+|\/+$/g, "")].filter(Boolean).join("/");
  const plan = publishablePlan(status, target);
  const active = status?.state === "preparing" || status?.state === "publishing";

  const run = useCallback(async (request: () => Promise<MobilePreviewStatus>) => {
    const id = ++revision.current;
    setPending(true);
    try {
      const next = await request();
      if (revision.current !== id) return;
      setStatus(next);
      setError("");
    } catch (err) {
      // A lost response could mean the server has already started. Re-read status before retry.
      if (revision.current === id) setError(err instanceof Error ? err.message : String(err));
    } finally {
      if (revision.current === id) setPending(false);
    }
  }, []);

  useEffect(() => {
    setStatus(null);
    setError("");
    if (online && saved) void run(api.getMobilePreviewStatus);
    return () => { revision.current++; };
  }, [online, saved, run]);

  useEffect(() => {
    if (!online || !saved || !active || pending || error) return;
    const timer = window.setTimeout(() => void run(api.getMobilePreviewStatus), 1500);
    return () => window.clearTimeout(timer);
  }, [online, saved, active, pending, error, run]);

  const publishing = status?.state === "publishing";
  const count = publishing ? status.published + status.failed : (status?.generated ?? 0) + (status?.skipped ?? 0);
  const total = publishing ? status.generated : status?.candidates;
  const outdated = status?.target && status.target !== target;
  const translatableState = !saved ? tr("请先保存云归档设置") : !online ? tr("等待连接")
    : error ? tr("状态待核对") : !status ? tr("读取中…")
    : status.state === "preparing" ? tr("正在本地生成")
    : publishing ? tr("正在同步预览")
    : outdated ? tr("归档目标已变更")
    : status.state === "failed" ? tr("任务失败")
    : status.state === "ready" ? plan ? tr("等待确认") : tr("没有可上传的预览")
    : status.state === "completed" ? status.failed > 0 ? tr("部分同步失败") : tr("预览已同步")
    : tr("尚未开始");

  return (
    <section className="inset-list archive-summary mobile-preview-panel" aria-label={tr("手机云端预览")}>
      <div className="archive-actions">
        <strong><IconCloud size={16} />{tr("手机云端预览")}</strong>
        <span role="status" className="pill subtle">{translatableState}</span>
      </div>
      <div className="row-sub">{tr("用已校验的本地副本生成 JPEG，确认后同步到云端标准存储。不会解冻或更改原片。")}</div>
      <div className="archive-path">{cloud.endpoint} · {target}/homeroll-thumbs/by-key-v1/</div>
      {saved && status && status.state !== "idle" && !outdated && (
        <div className="mobile-preview-stats">
          <span>{tr("候选 {0} 项", status.candidates)}</span>
          <span>{tr("生成 {0} 项 · {1}", status.generated, formatBytes(status.bytes))}</span>
          <span>{tr("跳过 {0} 项", status.skipped)}</span>
          <span>{tr("已同步 {0} 项", status.published)}</span>
          {status.failed > 0 && <span className="archive-warning">{tr("失败 {0} 项", status.failed)}</span>}
        </div>
      )}
      {active && <progress aria-label={translatableState} max={total || 1} value={total ? Math.min(total, count) : undefined} />}
      {(error || status?.error) && <div className="archive-warning" role="alert">{error || status?.error}</div>}
      {status?.state === "ready" && plan && !error && (
        <div className="row-sub">{tr("上传可能产生云端请求和存储费用。拥有读取权限的设备可查看预览。")}</div>
      )}
      <div className="archive-actions">
        <div className="row-sub">{tr("缺少本地原片？在照片详情选择「预览解冻申请」，单独确认费用。")}</div>
        {saved && online && (error ?
          <button type="button" className="mini-btn" disabled={pending || disabled}
            onClick={() => void run(api.getMobilePreviewStatus)}>{tr("重新查询状态")}</button>
        : status && !active && (
          <div className="mobile-preview-buttons">
            <button type="button" className="mini-btn" disabled={pending || disabled}
              onClick={() => void run(api.prepareMobilePreviews)}>
              {status.state === "idle" ? tr("生成本地预览") : tr("重新生成")}
            </button>
            {plan && (vaultReady ?
              <button type="button" className="apple-btn primary" disabled={pending || disabled}
                onClick={() => void run(() => api.publishMobilePreviews(plan))}>{tr("确认同步 {0} 项", status.generated)}</button>
            : <button type="button" className="apple-btn secondary" disabled={pending || disabled}
                onClick={configure}>{tr("配置凭据")}</button>)}
          </div>
        ))}
      </div>
    </section>
  );
}

export function RestoredPreview({ assetID, bytes, disabled, openArchive }: {
  assetID: string;
  bytes?: number;
  disabled: boolean;
  openArchive: () => void;
}) {
  const [step, setStep] = useState<"idle" | "review" | "submitting" | "submitted">("idle");
  const [error, setError] = useState("");

  async function confirmDownload() {
    if (step !== "review" || disabled || !assetID) return;
    setStep("submitting");
    try {
      const status = await api.prepareRestoredPreview(assetID);
      if (status.state === "failed") setError(status.error || tr("任务失败"));
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    }
    setStep("submitted");
  }

  if (step === "idle") return (
    <div>
      <button type="button" className="mini-btn" disabled={disabled || !assetID}
        onClick={() => setStep("review")}>{tr("从已解冻原片生成预览")}</button>
    </div>
  );
  return (
    <div className="lightbox-restore-card">
      {step === "submitted" ? (
        <div className="lightbox-cold-top">
          {error ? <span role="alert" className="archive-warning">{error}</span>
            : <span role="status">{tr("请在「归档同步」的「手机云端预览」中查看进度，生成后单独确认上传。")}</span>}
          <button type="button" className="mini-btn" onClick={openArchive}>{tr("前往归档同步")}</button>
        </div>
      ) : (
        <>
          <span>{tr("仅取回这一张原片（{0}），可能产生请求、取回和流量费用。解冻未完成时会跳过，不会发起新的解冻。",
            bytes ? formatBytes(bytes) : tr("原片大小未知"))}</span>
          <div className="mobile-preview-buttons">
            <button type="button" className="mini-btn" disabled={step === "submitting"}
              onClick={() => setStep("idle")}>{tr("取消")}</button>
            <button type="button" className="apple-btn primary" disabled={disabled || !assetID || step === "submitting"}
              onClick={() => void confirmDownload()}>{tr("确认取回并生成")}</button>
          </div>
        </>
      )}
    </div>
  );
}
