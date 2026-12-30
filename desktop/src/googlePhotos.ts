import type {
  GooglePhotosArchivePreviewResult,
  GooglePhotosStatus,
  GooglePickerSessionStatus,
} from "./api";
import { tr } from "./i18n.ts";

export const GOOGLE_PHOTOS_DEFAULT_ALBUM = "RollMori Family Archive";
export const GOOGLE_PHOTOS_LIMIT_OPTIONS = [0, 10, 100] as const;

export function canRestoreGoogleClient(status: GooglePhotosStatus | null): boolean {
  return !!status && !status.connected && status.client_source === "custom" && status.app_client_available === true;
}

export function canSaveGoogleConfig(clientId: string, clientSecret: string): boolean {
  return Boolean(clientId.trim() && clientSecret.trim());
}

// A partially edited pair must never silently start OAuth with an older client.
export function canStartGoogleOAuth(configured: boolean, id: string, secret: string): boolean {
  return id.trim() || secret.trim() ? canSaveGoogleConfig(id, secret) : configured;
}

export function googleDesktopClient(json: string) {
  try {
    const client = JSON.parse(json)?.installed;
    if (typeof client?.client_id === "string" && typeof client.client_secret === "string" &&
        canSaveGoogleConfig(client.client_id, client.client_secret)) {
      return { id: client.client_id.trim(), secret: client.client_secret.trim() };
    }
  } catch { /* Never echo secrets or JSON parse errors. */ }
  return null;
}

export function googlePickerDeadline(session: GooglePickerSessionStatus, now: number) {
  const expiry = Date.parse(session.expire_time ?? "");
  return Math.min(Number.isFinite(expiry) ? expiry : Infinity,
    now + ((session.timeout_in_ms ?? 0) > 0 ? session.timeout_in_ms! : 600_000));
}

export function canImportGoogleSelection(session: GooglePickerSessionStatus | null, now: number) {
  if (!session?.media_items_set || !(session.items_count && session.items_count > 0)) return false;
  const expiry = Date.parse(session.expire_time ?? "");
  return !Number.isFinite(expiry) || expiry > now;
}

export function googlePhotosAccountLabel(status: GooglePhotosStatus | null): string {
  if (!status?.connected) return tr("未连接");
  return status.account_email?.trim() || status.account_name?.trim() || tr("已连接 Google 账号");
}

export function isGooglePhotosWriteEnabled(status: GooglePhotosStatus | null): boolean {
  return Boolean(status?.connected && status.write_enabled);
}

export function googlePhotosPermissionBadge(
  status: GooglePhotosStatus | null
): { label: string; tone: "ok" | "info" | "subtle" } {
  if (!status?.connected) {
    return { label: tr("未连接"), tone: "subtle" };
  }
  if (status.write_enabled) {
    return { label: tr("读写备份点"), tone: "ok" };
  }
  return { label: tr("只读"), tone: "info" };
}

export function googlePickerSummaryText(session: Pick<GooglePickerSessionStatus, "items_count" | "photo_count" | "video_count">): string {
  const total = session.items_count ?? ((session.photo_count ?? 0) + (session.video_count ?? 0));
  const photos = session.photo_count ?? 0;
  const videos = session.video_count ?? 0;
  if (photos > 0 || videos > 0) {
    return tr("已选择 {0} 项（照片 {1} · 视频 {2}）", total, photos, videos);
  }
  return tr("已选择 {0} 项", total);
}

export function googlePhotosLimitLabel(limit: number): string {
  if (limit === 10) return tr("试传 10 张");
  if (limit === 100) return tr("前 100 张");
  return tr("全量备份全部未归档");
}

export function canConfirmGoogleArchive(
  preview: GooglePhotosArchivePreviewResult | null,
  busy: boolean
): boolean {
  if (busy || !preview?.preview_id?.trim() || !preview.plan) return false;
  const writes = preview.plan.copy_count + (preview.plan.compress_count ?? 0);
  return writes > 0;
}

export function googleOAuthScopesSummary(scopes?: string[]): { hasPicker: boolean; hasAppendOnly: boolean } {
  const list = scopes ?? [];
  return {
    hasPicker: list.some((s) => s === "https://www.googleapis.com/auth/photospicker.mediaitems.readonly"),
    hasAppendOnly: list.some((s) => s === "https://www.googleapis.com/auth/photoslibrary.appendonly"),
  };
}

export function googlePhotosErrorMessage(error: unknown): string {
  const text = error instanceof Error ? error.message : String(error);
  const lower = text.toLowerCase();
  if (lower.includes("preview") && (lower.includes("expired") || lower.includes("not found"))) {
    return tr("Google Photos 预览已过期，请重新预览。");
  }
  if (lower.includes("not connected") || lower.includes("oauth token")) {
    return tr("请先连接 Google Photos 账号。");
  }
  if (lower.includes("client_id") && lower.includes("required")) {
    return tr("请填写完整的 Client ID 与 Client Secret");
  }
  return text;
}
