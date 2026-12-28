import "./batchSelection.css";
import { tr } from "./i18n";

export interface BatchSelectionAction {
  id: string;
  label: string;
  tone?: "primary" | "danger" | "default";
  disabled?: boolean;
  onClick: () => void;
}

export interface BatchSelectionBarProps {
  count: number;
  totalBytes?: number;
  itemUnit?: string;
  onSelectAll?: () => void;
  canSelectAll?: boolean;
  onClear: () => void;
  actions: BatchSelectionAction[];
  formatBytes: (n: number) => string;
}

export function BatchSelectionBar({
  count,
  totalBytes,
  itemUnit,
  onSelectAll,
  canSelectAll,
  onClear,
  actions,
  formatBytes,
}: BatchSelectionBarProps) {
  if (count <= 0) return null;

  const unit = itemUnit ?? tr("张");

  return (
    <div
      className="batch-bar"
      role="region"
      aria-label={tr("批量选择操作栏")}
    >
      <div className="batch-bar-meta">
        <span className="batch-bar-count">
          {tr("已选 {0} {1}", count.toLocaleString(), unit)}
        </span>
        {typeof totalBytes === "number" && totalBytes > 0 && (
          <span className="batch-bar-bytes">· {formatBytes(totalBytes)}</span>
        )}
        {onSelectAll && canSelectAll && (
          <button
            type="button"
            className="batch-btn subtle"
            onClick={onSelectAll}
          >
            {tr("全选")}
          </button>
        )}
      </div>

      <span className="batch-bar-divider" aria-hidden="true" />

      <div className="batch-bar-actions">
        {actions.map((act) => (
          <button
            key={act.id}
            type="button"
            className={`batch-btn${act.tone && act.tone !== "default" ? ` ${act.tone}` : ""}`}
            disabled={act.disabled}
            onClick={act.onClick}
          >
            {act.label}
          </button>
        ))}
        <button
          type="button"
          className="batch-btn subtle"
          onClick={onClear}
          title={tr("取消选择 (Esc)")}
        >
          {tr("取消")}
        </button>
      </div>
    </div>
  );
}
