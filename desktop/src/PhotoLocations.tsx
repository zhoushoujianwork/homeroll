import type { AssetCopyLocation, AssetOrigin } from "./api";
import { IconCopy, SourceKindIcon } from "./icons";
import { compactSourceLabel, copySourceGroups, sourceIconKind } from "./provenance";
import { tr } from "./i18n";
import "./photoLocations.css";

function describe(loc: AssetCopyLocation) {
  const kind = sourceIconKind(loc.source_kind, loc.is_mobile, loc.source_name);
  const full = loc.archive
    ? kind === "cloud" ? tr("云端归档") : tr("本地归档")
    : loc.source_name || loc.source_kind;
  const label = !loc.archive && loc.source_kind === "s3-oss" && full.includes("OSS")
    ? "OSS" : compactSourceLabel(full);
  const short = loc.archive ? tr("归档")
    : kind === "apple" ? tr("相册")
    : kind === "mobile" ? tr("手机")
    : label.split(" / ")[0];
  return { kind, full, label, short };
}

interface Props {
  locations: AssetCopyLocation[];
  cover: boolean;
  name: string;
  primary: AssetOrigin | null;
  selectedSourceId: string;
  onSource: (id: string) => void;
  onInspect: () => void;
}

export function PhotoLocations({locations, cover, name, primary, selectedSourceId, onSource, onInspect}: Props) {
  const [first, ...others] = copySourceGroups(locations).map(({ location, count }) => ({
    ...describe(location), count,
  }));
  const count = cover ? tr("封面 · {0} 处", locations.length) : tr("{0} 处", locations.length);
  const labels = [first, ...others].map(item => item.count > 1 ? item.full + " × " + item.count : item.full);
  const details = [count, ...labels, tr("位置与归档")].join(" · ");
  // Keep the existing filter shortcut only for the matching primary source.
  const source = primary?.source_name === first.full ? primary.source_id : "";
  return (
    <div className="tile-origin-row photo-locations" data-compact={cover || others.length > 1 || undefined}>
      <button type="button" className="location-count" onClick={onInspect}
        aria-label={tr("查看「{0}」的存放位置", name) + " · " + details} title={details}>
        <IconCopy />{count}
      </button>
      <button type="button" className={source && source === selectedSourceId ? "location-item active" : "location-item"}
        title={source ? tr("按来源筛选") + " · " + first.full : details}
        onClick={() => source ? onSource(source) : onInspect()}>
        <SourceKindIcon kind={first.kind} size={12} />
        <span className="location-long">{first.label}</span><span className="location-short">{first.short}</span>
      </button>
      {others.length > 0 && <button type="button" className="location-item" title={details} aria-label={details} onClick={onInspect}>
        <SourceKindIcon kind={others[0].kind} size={12} />
        <span className="location-long">{others[0].label}</span><span className="location-short">{others[0].short}</span>
        {others.length > 1 && <SourceKindIcon kind={others[1].kind} size={12} />}
        {others.length > 2 && <b>+{others.length - 2}</b>}
      </button>}
    </div>
  );
}
