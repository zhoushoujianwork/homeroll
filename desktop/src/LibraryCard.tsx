import type { LibraryInfo } from "./api";
import { formatBytes } from "./archive";
import { getAppearance } from "./appearance";
import { IconPhotos, IconShield } from "./icons";
import "./libraryCard.css";

export interface LibraryActions {
  library?: LibraryInfo;
  onViewLibrary?: () => void;
  onManageLibrary?: () => void;
}

interface Props extends LibraryActions {
  view: "sources" | "archive" | "settings";
  fallbackPath?: string;
}

export function LibraryCard({ view, library, onViewLibrary, onManageLibrary, fallbackPath }: Props) {
  const en = getAppearance().locale === "en";
  const settings = view === "settings";
  const title = en ? "RollMori Originals" : "RollMori 原片库";
  const path = library?.path || fallbackPath;
  const count = library && library.photos + library.videos;
  const stats = library && (en
    ? `${library.photos.toLocaleString()} ${library.photos === 1 ? "photo" : "photos"} · ${library.videos.toLocaleString()} ${library.videos === 1 ? "video" : "videos"}`
    : `${library.photos.toLocaleString()} 张照片 · ${library.videos.toLocaleString()} 个视频`);
  const capacity = library && library.total_bytes > 0 && library.available_bytes >= 0;
  const used = library && formatBytes(library.bytes);
  const free = capacity && formatBytes(library.available_bytes);
  const disk = capacity && formatBytes(library.total_bytes);
  return (
    <section className="library-card" data-library-view={view} aria-label={title}>
      <div className="library-identity">
        {!settings && <span className="library-emblem" aria-hidden><IconPhotos /></span>}
        <div className="library-copy">
          <div className="library-heading">
            <strong>{title}</strong>
            <span className="library-protected"><IconShield />{en ? "Protected" : "受保护"}</span>
          </div>
          <div className="library-caption">
            {stats || (en ? "On this device" : "本机存储")}
            {view === "archive" && (en ? " · Separate from archive tiers" : " · 独立于归档分层")}
          </div>
        </div>
      </div>
      {library && (
        <div className="library-capacity">
          <div>
            <b>{used}</b> {en ? "in library" : "原片占用"}
            {free && <span>{en ? `${free} free` : `可用 ${free}`}</span>}
          </div>
          {capacity && view !== "archive" && (
            <meter min={0} max={library.total_bytes}
              value={Math.max(0, library.total_bytes - library.available_bytes)}
              aria-label={en ? "Total disk usage" : "所在磁盘总占用"}
              title={en ? `${free} free of ${disk}` : `磁盘容量 ${disk}，可用 ${free}`} />
          )}
        </div>
      )}
      <div className="library-actions">
        {onViewLibrary && <button type="button" className="mini-btn library-view"
          disabled={!count || !library?.source_id} onClick={onViewLibrary}>{en ? "View" : "查看"}</button>}
        {!settings && onManageLibrary && <button type="button" className="mini-btn library-manage"
          onClick={onManageLibrary}>{en ? "Manage" : "管理"}</button>}
      </div>
      {settings && (
        <div className="library-description">
          {en ? "Retrieved originals stay on this device, independently of your archive and external drives."
            : "取回的原片长期保存在本机，独立于归档目录和外接盘。"}
          {path && <div className="mono original-library-path">{path}</div>}
        </div>
      )}
    </section>
  );
}
