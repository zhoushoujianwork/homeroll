import type { Asset } from "./api";
import { getAppearance } from "./appearance";
import { formatBytes } from "./archive";
import { gallerySources, galleryTags, isFavoriteTag } from "./galleryMeta.ts";
import { IconCopy, SourceKindIcon } from "./icons";
import { formatOriginTooltip, sourceIconKind } from "./provenance";
import "./galleryMeta.css";

export function SourceMark({ kind, mobile, name }: { kind?: string; mobile?: boolean; name?: string }) {
  return <SourceKindIcon kind={sourceIconKind(kind, mobile, name)} size={16} />;
}

interface Props {
  asset: Asset;
  onTag: (tag: string) => void;
  onLocations: () => void;
  burstCount?: number;
  onSource?: (id: string) => void;
  selectedSourceId?: string;
}

export function GalleryMeta({ asset, onTag, onLocations, burstCount, onSource, selectedSourceId }: Props) {
  const en = getAppearance().locale === "en";
  const name = asset.original_name || asset.primary_sha256?.slice(0, 10) || asset.id;
  const tags = burstCount ? [] : galleryTags(asset.tags);
  const { source, sourceId, label, extra, copies, details } = gallerySources(asset, selectedSourceId, en);
  const origins = formatOriginTooltip(asset);
  const filter = sourceId && onSource ? () => onSource(sourceId) : undefined;
  const inspect = en ? "Locations and archive" : "位置与归档";
  const cover = burstCount ? (en ? "Cover · " : "封面 · ") : "";
  const count = copies > 1 ? cover + (en ? copies + " copies" : copies + " 处") : "";
  const sourceCount = extra ? (en ? (extra + 1) + " sources" : (extra + 1) + " 个来源") : "";
  const locationsTitle = [inspect, sourceCount, count, ...details].filter(Boolean).join(" · ");
  const sourceTitle = [filter && (en ? "Filter by source" : "按来源筛选"),
    origins || source?.source_name || label].filter(Boolean).join("\n");
  const sourceContent = label && <>
    <SourceMark kind={source?.source_kind} mobile={source?.is_mobile} name={source?.source_name} />
    <span>{label}</span>
  </>;
  return (
    <div className="gallery-meta" onClick={event => event.stopPropagation()}>
      <div className="gallery-heading">
        <span className="gallery-name" title={[name, asset.size_bytes ? formatBytes(asset.size_bytes) : asset.media_type].filter(Boolean).join(" · ")}>{name}</span>
        {burstCount ? <span className="gallery-burst">{burstCount}{en ? " photos" : " 张"}</span> : null}
        {tags.length > 0 && <div className="gallery-tags" title={tags.join(" · ")}>
          {tags.slice(0, 2).map(tag => (
            <button key={tag} type="button" aria-label={en ? "View tag " + tag : "查看标签「" + tag + "」"}
              onClick={() => onTag(tag)}>
              {isFavoriteTag(tag) ? <svg aria-hidden="true" width="13" height="13" viewBox="0 0 24 24" fill="currentColor">
                <path d="M12 21C9 18 2 13 2 8a5.5 5.5 0 0 1 10-3 5.5 5.5 0 0 1 10 3c0 5-7 10-10 13Z" />
              </svg> : tag}
            </button>
          ))}
        </div>}
      </div>
      <div className="gallery-provenance">
        {filter && sourceContent ? (
          <button type="button" className="gallery-source" title={sourceTitle}
            aria-label={(en ? "Filter by source " : "按来源筛选 · ") + label}
            aria-pressed={sourceId === selectedSourceId} onClick={filter}>{sourceContent}</button>
        ) : sourceContent && <span className="gallery-source" title={sourceTitle}>{sourceContent}</span>}
        <button type="button" className="gallery-locations" onClick={onLocations}
          title={[locationsTitle, origins].filter(Boolean).join("\n")} aria-label={name + " · " + locationsTitle}>
          {extra > 0 && <span className="gallery-extra" aria-hidden="true">+{extra}</span>}
          {count ? <><IconCopy /><span className="gallery-count">{count}</span>
            <span className="gallery-count-short">{burstCount ? (en ? "Cover " : "封面 ") : ""}{copies}</span></> : !label ? inspect :
            <svg aria-hidden="true" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round">
              <circle cx="12" cy="12" r="9" /><path d="M12 11v5M12 7.8v.2" />
            </svg>}
        </button>
      </div>
    </div>
  );
}
