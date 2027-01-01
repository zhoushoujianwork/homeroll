import type { Asset } from "./api";
import { compactOriginDir, compactSourceLabel, copySourceGroups, distinctOrigins, sourceIconKind } from "./provenance";

const priorityTags = new Set(["证件", "票据账单", "重要原片", "家人", "旅行"]);
export const isFavoriteTag = (tag: string) => tag === "收藏" || tag.toLowerCase() === "favorite";

export function galleryTags(tags: string[] = []) {
  const unique = [...new Set(tags.filter(tag => tag.trim()))];
  const rank = (tag: string) => isFavoriteTag(tag) ? 0 : priorityTags.has(tag) ? 1 : 2;
  return unique.sort((a, b) => rank(a) - rank(b));
}

// Origins describe ingestion history. Only Core's copy_locations can count exact copies.
export function gallerySources(asset: Asset, selectedSourceId: string | undefined, en: boolean) {
  const origins = distinctOrigins(asset);
  const primary = origins.find(origin => origin.source_id === selectedSourceId) ?? origins[0];
  const locations = asset.copy_locations ?? [];
  const groups = copySourceGroups(locations).map(({ location, count }) => {
    const cloud = sourceIconKind(location.source_kind, location.is_mobile) === "cloud";
    const archive = cloud ? (en ? "Cloud archive" : "云端归档") : (en ? "Local archive" : "本地归档");
    const label = location.archive ? archive : location.source_name || location.source_kind;
    return { location, label, detail: count > 1 ? label + " × " + count : label };
  });
  const source = primary ?? groups[0]?.location;
  const label = compactSourceLabel(primary) || compactOriginDir(primary?.origin_dir) ||
    (primary ? primary.source_kind : groups[0]?.label);
  return {
    source, label, sourceId: primary?.source_id, extra: Math.max(0, origins.length - 1),
    copies: locations.length, details: groups.map(group => group.detail),
  };
}
