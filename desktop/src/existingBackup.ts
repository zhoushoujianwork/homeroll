import type { ExistingBackup, ExistingPreview } from "./api";

const count = (n: number) => Number.isSafeInteger(n) && n >= 0;
const text = (value: string) => typeof value === "string" && value.trim().length > 0;
export function validExistingFile(item: ExistingBackup) {
  return item && text(item.asset_id) && text(item.source_path) && text(item.backup_path)
    && item.source_path !== item.backup_path && count(item.bytes);
}

// Never approve a response for a different selection or an incomplete list.
export function existingPreviewMatches(data: ExistingPreview, source: string, root: string) {
  if (!data || data.source_id !== source || !text(root) || !text(data.root) ||
      data.root.replace(/\/+$/, "") !== root.replace(/\/+$/, "") ||
      ![data.checked, data.unmatched, data.skipped, data.deferred].every(count) ||
      !Array.isArray(data.items) || data.checked !== data.items.length + data.unmatched ||
      !data.items.every(validExistingFile)) return false;
  return new Set(data.items.map(i => i.asset_id)).size === data.items.length &&
    (data.items.length ? text(data.preview_id) : !data.preview_id);
}
