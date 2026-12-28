import { useEffect, useState } from "react";
import type { CloudPreviewStatus, ScanJob } from "./api";
import { tr } from "./i18n";
import {
  budgetBytesToMB,
  cloudPreviewBudgetPercent,
  formatCloudPreviewSummary,
} from "./cloudPreview";
import "./cloudPreview.css";

interface CloudPreviewBarProps {
  status: CloudPreviewStatus | null;
  hasSessionKeys: boolean;
  online: boolean;
  warmupJob?: ScanJob | null;
  onTogglePreview: (enabled: boolean, budgetMb: number) => Promise<void>;
  onWarmupLocal: () => Promise<void>;
  onOpenSettings: () => void;
}

const QUICK_BUDGET_MB = [20, 50, 100] as const;

export function CloudPreviewBar({
  status,
  hasSessionKeys,
  online,
  warmupJob,
  onTogglePreview,
  onWarmupLocal,
  onOpenSettings,
}: CloudPreviewBarProps) {
  const [busy, setBusy] = useState(false);
  const [budgetMb, setBudgetMb] = useState<number>(() => budgetBytesToMB(status?.budget_bytes));

  useEffect(() => {
    if (status?.budget_bytes) {
      setBudgetMb(budgetBytesToMB(status.budget_bytes));
    }
  }, [status?.budget_bytes]);

  const enabled = Boolean(status?.enabled);
  const keysAvailable = Boolean(status?.has_session_keys || hasSessionKeys);
  const pct = cloudPreviewBudgetPercent(status);
  const warmupRunning = warmupJob?.status === "running";
  const warmupTotal = warmupJob?.total_items ?? 0;
  const warmupDone = warmupJob?.processed_items ?? 0;

  async function runToggle(nextEnabled: boolean, nextMb = budgetMb) {
    if (busy || !online) return;
    setBusy(true);
    try {
      await onTogglePreview(nextEnabled, nextMb);
    } finally {
      setBusy(false);
    }
  }

  async function runWarmup() {
    if (busy || warmupRunning || !online) return;
    setBusy(true);
    try {
      await onWarmupLocal();
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className={`cloud-preview-bar ${enabled ? "active" : ""}`} role="region" aria-label={tr("云端按需预览流量保护")}>
      <div className="cloud-preview-bar-status">
        <span className={`cloud-preview-dot ${enabled ? "on" : "off"}`} aria-hidden />
        <span className="cloud-preview-summary">{formatCloudPreviewSummary(status)}</span>
        {enabled && (
          <span className="cloud-preview-mini-track" aria-hidden>
            <span
              className={`cloud-preview-mini-fill ${pct >= 90 ? "warn" : ""}`}
              style={{ width: `${pct}%` }}
            />
          </span>
        )}
        {warmupRunning && (
          <span className="pill info">
            {tr("本地预热 {0}/{1}", warmupDone, warmupTotal || "…")}
          </span>
        )}
      </div>

      <div className="cloud-preview-bar-actions">
        {(enabled || keysAvailable) && (
          <>
            <select
              className="apple-input cloud-preview-budget-select"
              aria-label={tr("流量上限")}
              disabled={busy || !online}
              value={QUICK_BUDGET_MB.includes(budgetMb as 20 | 50 | 100) ? budgetMb : 50}
              onChange={(e) => {
                const nextMb = Number(e.target.value);
                setBudgetMb(nextMb);
                if (enabled) void runToggle(true, nextMb);
              }}
            >
              {QUICK_BUDGET_MB.map((mb) => (
                <option key={mb} value={mb}>
                  {mb} MB
                </option>
              ))}
            </select>
            <button
              type="button"
              className={`mini-btn ${enabled ? "" : "primary"}`}
              disabled={busy || !online}
              onClick={() => void runToggle(!enabled, budgetMb)}
            >
              {enabled ? tr("关闭按需预览") : tr("开启按需预览")}
            </button>
          </>
        )}

        <button
          type="button"
          className="mini-btn"
          disabled={busy || warmupRunning || !online}
          onClick={() => void runWarmup()}
        >
          {warmupRunning ? tr("预热中…") : tr("本地预热低清缩略图（0 云端流量）")}
        </button>

        <button
          type="button"
          className="mini-btn"
          onClick={onOpenSettings}
        >
          {tr("流量设置 / 补齐本地预览")}
        </button>
      </div>
    </div>
  );
}
