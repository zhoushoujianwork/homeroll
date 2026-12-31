import { useEffect, useState } from "react";
import { api, type AdviceAction, type AdviceTotal, type ArchiveCoverageSource, type BackupAdvice } from "./api";
import { formatDiskBytes } from "./archive";
import { tr } from "./i18n";

const categories = { advice_mobile: "手机直传", advice_panorama: "全景素材", advice_other: "其他文件" };
const breakdown = [["mobile", "手机直传"], ["panorama", "全景素材"], ["other", "其他文件"]] as const;

function total({ count, bytes }: AdviceTotal) {
  return count === 1 ? tr("1 项 · {0}", formatDiskBytes(bytes))
    : tr("{0} 项 · {1}", count.toLocaleString(), formatDiskBytes(bytes));
}

interface Props {
  sources: ArchiveCoverageSource[];
  disabled: boolean;
  setup: string;
  onPreview: (action: AdviceAction, name: string, label: string, opener: HTMLButtonElement) => void;
}

export function BackupAdviceCard({ sources, disabled, setup, onPreview }: Props) {
  const [advice, setAdvice] = useState<BackupAdvice | "loading" | "failed" | null>("loading");
  useEffect(() => {
    const controller = new AbortController();
    api.archiveAdvice(controller.signal).then(result => {
      if (controller.signal.aborted) return;
      // Older Cores may return an empty JSON object for unsupported routes.
      if (!result?.missing) return setAdvice(null);
      const actions = result.actions ?? [];
      const totals = [result.missing, result.mobile, result.panorama, result.other,
        result.cloud_only, result.sequence, result.unavailable];
      if (!Array.isArray(actions) || !totals.every(item => Number.isFinite(item?.count) && Number.isFinite(item?.bytes))) {
        setAdvice("failed");
        return;
      }
      setAdvice({ ...result, actions });
    }).catch(err => {
      if (!controller.signal.aborted) setAdvice(err.status === 404 || err instanceof SyntaxError ? null : "failed");
    });
    return () => controller.abort();
  }, []);

  if (!advice) return null;
  if (typeof advice === "string") return <div role="status" className="archive-count">
    {advice === "loading" ? tr("正在分析备份记录…") : tr("备份建议暂不可用")}
  </div>;

  const { missing, cloud_only, sequence, unavailable, actions } = advice;
  const names = new Map(sources.map(s => [s.source_id, s.name]));
  const suggestions = actions.filter(a => names.has(a.source_id) && Object.hasOwn(categories, a.group));
  function row(action: AdviceAction, index: number) {
    const name = names.get(action.source_id)!;
    const label = categories[action.group];
    // Preserve the device suffix used to distinguish equally named phones.
    const source = action.group === "advice_mobile"
      ? name.replace(/(^| · )手机直传 · /, "$1") || name : name;
    return <div key={action.source_id + action.group} className="advice-row">
      <div><strong>{tr(label)}</strong> · {source}<small>{total(action)}</small></div>
      <button type="button" className={index ? "mini-btn" : "apple-btn primary"}
        disabled={disabled} data-advice-group={action.group}
        aria-label={tr("预览补备份 · {0}", source + " · " + tr(label))}
        onClick={event => onPreview(action, source, label, event.currentTarget)}>{tr("预览补备份")}</button>
    </div>;
  }

  return <section data-backup-advice className="backup-advice" aria-label={tr("备份建议")}>
    <div className="advice-header">
      <strong>{tr("待备份")}</strong><b>{total(missing)}</b>
      <span>{tr("按内容去重")}</span>
    </div>
    {suggestions.length > 0 && row(suggestions[0], 0)}
    {setup && suggestions.length > 0 && <small>{setup}</small>}
    <details>
      <summary>{tr("查看分类与来源")}</summary>
      <dl>
        {breakdown.map(([key, label]) => <div key={key}><dt>{tr(label)}</dt><dd>{total(advice[key])}</dd></div>)}
      </dl>
      {suggestions.slice(1).map((action, i) => row(action, i + 1))}
      {(sequence.count > 0 || unavailable.count > 0) && <>
        <small>{tr("单独统计")}</small>
        <dl>
          {sequence.count > 0 && <div><dt>{tr("序列帧")}</dt><dd>{total(sequence)}</dd></div>}
          {unavailable.count > 0 && <div><dt>{tr("暂无法核实")}</dt><dd>{total(unavailable)}</dd></div>}
        </dl>
      </>}
    </details>
    {cloud_only.count > 0 && <small>{tr("仅云端记录")} · {total(cloud_only)}</small>}
  </section>;
}
