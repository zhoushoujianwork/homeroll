import type { Source } from "./api";
import { tr } from "./i18n";
import { formatSourceChipTooltip } from "./sourceStats";

const scopes = [
  ["", "全部"], ["@library", "本机原片库"], ["@external", "外部来源"], ["@cloud-only", "仅云端"],
] as const;

export function scopeLabel(value: string) {
  const item = scopes.find(([key]) => key === value);
  return item ? tr(item[1]) : value;
}

export function SourceScope({ value, sources, onChange, bursts, children }: {
  children?: React.ReactNode;
  value: string; sources: Source[]; onChange: (id: string) => void; bursts?: boolean;
}) {
  const current = sources.find(s => s.id === value);
  return (
    <div className="source-filter-bar" role="group" aria-label={tr("按来源筛选")}>
      {scopes.map(([id, name]) => (!bursts || !id) && (
        <button type="button" key={id} aria-pressed={value === id}
          className={value === id ? "source-filter-chip active" : "source-filter-chip"}
          onClick={() => onChange(id)}>{tr(name)}</button>
      ))}
      {sources.length > 0 && (
        <select className={current ? "source-filter-chip active" : "source-filter-chip"}
          value={current?.id ?? ""} aria-label={tr("指定来源")}
          title={current ? formatSourceChipTooltip(current, tr) : tr("指定来源")}
          onChange={e => onChange(e.currentTarget.value)}>
          <option value="">{tr("指定来源")}</option>
          {sources.map(s => <option key={s.id} value={s.id} title={formatSourceChipTooltip(s, tr)}>
            {s.name || s.location}{sources.some(other => other.id !== s.id && other.name === s.name) ? " · " + s.location : ""}
          </option>)}
        </select>
      )}
      {children}
    </div>
  );
}
