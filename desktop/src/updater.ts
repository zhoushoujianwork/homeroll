import { tr } from "./i18n.ts";
import type { AppInfo, UpdatePhase, UpdateState } from "./api.ts";

export type BadgeTone = "neutral" | "available" | "progress" | "ready" | "error";

export interface ToolbarBadgeView {
  label: string;
  ariaLabel: string;
  tone: BadgeTone;
  showDot: boolean;
  title: string;
}

export type AppVersionSummary = Pick<
  AppInfo,
  "version" | "build" | "channel" | "prerelease"
>;

export function stripLeadingV(version?: string): string {
  const cleaned = (version ?? "").trim();
  return cleaned.replace(/^v+/i, "");
}

export function formatVersionTag(version?: string): string {
  const core = stripLeadingV(version);
  return core ? `v${core}` : "v0.9.0";
}

export function formatChannelLabel(channel?: string, prerelease?: boolean): "Dev" | "Release" {
  if ((channel ?? "").toLowerCase() === "dev" || prerelease) {
    return "Dev";
  }
  return "Release";
}

export function formatVersionDetail(
  version?: string,
  build?: number,
  _channel?: string
): string {
  const tag = formatVersionTag(version);
  if (typeof build === "number" && Number.isFinite(build) && build > 0) {
    return `${tag} · Build ${Math.round(build)}`;
  }
  return tag;
}

export function formatUpdateBytes(bytes?: number): string {
  if (!bytes || !Number.isFinite(bytes) || bytes <= 0) return "0 B";
  const units = ["B", "KB", "MB", "GB", "TB"];
  let idx = 0;
  let val = bytes;
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024;
    idx++;
  }
  return `${val.toFixed(idx === 0 ? 0 : 1)} ${units[idx]}`;
}

export function formatCheckedAt(iso?: string): string {
  if (!iso) return tr("尚未检查");
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  const diffSec = Math.floor((Date.now() - d.getTime()) / 1000);
  if (diffSec >= 0 && diffSec < 60) return tr("刚刚");
  const pad = (n: number) => String(n).padStart(2, "0");
  const now = new Date();
  const sameDay =
    d.getFullYear() === now.getFullYear() &&
    d.getMonth() === now.getMonth() &&
    d.getDate() === now.getDate();
  if (sameDay) {
    return tr("今天 {0}:{1}", pad(d.getHours()), pad(d.getMinutes()));
  }
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(
    d.getHours()
  )}:${pad(d.getMinutes())}`;
}

export function shouldConfirmBeforeQuit(runningJobsCount: number): boolean {
  return Number.isFinite(runningJobsCount) && runningJobsCount > 0;
}

export function formatToolbarBadge(
  info: AppVersionSummary | null,
  state: UpdateState | null
): ToolbarBadgeView {
  const rawVer = state?.installed_version || info?.version || "0.9.0";
  const build = state?.installed_build || info?.build || 9;
  const channel = state?.channel || info?.channel || "release";
  const isDev =
    channel.toLowerCase() === "dev" ||
    Boolean(info?.prerelease) ||
    rawVer.includes("-");
  const vTag = formatVersionTag(rawVer);
  const installedDetail = formatVersionDetail(rawVer, build, channel);
  const channelLabel = isDev ? "Dev" : "Release";
  const baseLabel =
    isDev && !rawVer.toLowerCase().includes("dev") && !rawVer.includes("-")
      ? `${vTag} Dev`
      : vTag;

  const phase: UpdatePhase = state?.phase ?? "idle";

  switch (phase) {
    case "checking":
      return {
        label: tr("检查中…"),
        ariaLabel: tr("当前版本 {0}（{1}），正在检查更新", installedDetail, channelLabel),
        tone: "progress",
        showDot: false,
        title: tr("HomeRoll {0} · 正在检查更新", installedDetail),
      };
    case "available": {
      const targetCore = stripLeadingV(state?.target_version);
      const targetTag = targetCore ? `v${targetCore}` : tr("新版本");
      return {
        label: targetCore ? `↑ ${targetCore}` : tr("有更新"),
        ariaLabel: tr("当前版本 {0}，发现新版本 {1} 可下载", installedDetail, targetTag),
        tone: "available",
        showDot: true,
        title: tr("当前 {0} · 发现新版本 {1}", installedDetail, targetTag),
      };
    }
    case "downloading": {
      const pct = Math.max(0, Math.min(100, Math.round(state?.progress ?? 0)));
      const targetTag = formatVersionTag(state?.target_version);
      return {
        label: `${pct}%`,
        ariaLabel: tr("当前版本 {0}，正在下载 {1}（{2}%）", installedDetail, targetTag, pct),
        tone: "progress",
        showDot: true,
        title: tr("当前 {0} · 正在下载 {1}（{2}%）", installedDetail, targetTag, pct),
      };
    }
    case "verifying":
      return {
        label: tr("校验中…"),
        ariaLabel: tr("当前版本 {0}，正在校验更新包签名与 SHA-256", installedDetail),
        tone: "progress",
        showDot: true,
        title: tr("当前 {0} · 正在校验签名与 SHA-256", installedDetail),
      };
    case "ready": {
      const armed = Boolean(state?.install_on_quit);
      const targetTag = formatVersionTag(state?.target_version);
      return {
        label: armed ? tr("退出安装") : tr("↑ 就绪"),
        ariaLabel: armed
          ? tr("当前版本 {0}，{1} 已预约退出时安装", installedDetail, targetTag)
          : tr("当前版本 {0}，{1} 已校验就绪，可重启并安装", installedDetail, targetTag),
        tone: "ready",
        showDot: true,
        title: armed
          ? tr("当前 {0} · 已预约退出时安装 {1}", installedDetail, targetTag)
          : tr("当前 {0} · {1} 已校验就绪", installedDetail, targetTag),
      };
    }
    case "error":
      return {
        label: tr("更新失败"),
        ariaLabel: tr("当前版本 {0}，软件更新失败，点击查看详情并重试", installedDetail),
        tone: "error",
        showDot: true,
        title: tr("当前 {0} · 更新失败：{1}", installedDetail, state?.error || tr("点击查看详情与重试")),
      };
    case "idle":
    case "up_to_date":
    case "disabled":
    default:
      return {
        label: baseLabel,
        ariaLabel: tr("HomeRoll {0}（{1}），点击查看版本与软件更新", installedDetail, channelLabel),
        tone: "neutral",
        showDot: false,
        title: `HomeRoll ${installedDetail} · ${channelLabel}`,
      };
  }
}

export function applyUpdatePreview(
  base: UpdateState | null,
  info: AppInfo | null,
  previewPayload: Record<string, unknown> | null
): UpdateState | null {
  if (!previewPayload || previewPayload.clear === true || previewPayload.reset === true) {
    return null;
  }
  const fallbackBase: UpdateState = base ?? {
    phase: "idle",
    installed_version: info?.version ?? "0.9.0",
    installed_build: info?.build ?? 9,
    channel: info?.channel ?? "dev",
    auto_check: true,
    auto_download: false,
  };
  return {
    ...fallbackBase,
    ...(previewPayload as Partial<UpdateState>),
  };
}
