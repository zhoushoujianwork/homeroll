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
  if (!iso) return "尚未检查";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  const diffSec = Math.floor((Date.now() - d.getTime()) / 1000);
  if (diffSec >= 0 && diffSec < 60) return "刚刚";
  const pad = (n: number) => String(n).padStart(2, "0");
  const now = new Date();
  const sameDay =
    d.getFullYear() === now.getFullYear() &&
    d.getMonth() === now.getMonth() &&
    d.getDate() === now.getDate();
  if (sameDay) {
    return `今天 ${pad(d.getHours())}:${pad(d.getMinutes())}`;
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
        label: "检查中…",
        ariaLabel: `当前版本 ${installedDetail}（${channelLabel}），正在检查更新`,
        tone: "progress",
        showDot: false,
        title: `HomeRoll ${installedDetail} · 正在检查更新`,
      };
    case "available": {
      const targetCore = stripLeadingV(state?.target_version);
      const targetTag = targetCore ? `v${targetCore}` : "新版本";
      return {
        label: targetCore ? `↑ ${targetCore}` : "有更新",
        ariaLabel: `当前版本 ${installedDetail}，发现新版本 ${targetTag} 可下载`,
        tone: "available",
        showDot: true,
        title: `当前 ${installedDetail} · 发现新版本 ${targetTag}`,
      };
    }
    case "downloading": {
      const pct = Math.max(0, Math.min(100, Math.round(state?.progress ?? 0)));
      const targetTag = formatVersionTag(state?.target_version);
      return {
        label: `${pct}%`,
        ariaLabel: `当前版本 ${installedDetail}，正在下载 ${targetTag}（${pct}%）`,
        tone: "progress",
        showDot: true,
        title: `当前 ${installedDetail} · 正在下载 ${targetTag}（${pct}%）`,
      };
    }
    case "verifying":
      return {
        label: "校验中…",
        ariaLabel: `当前版本 ${installedDetail}，正在校验更新包签名与 SHA-256`,
        tone: "progress",
        showDot: true,
        title: `当前 ${installedDetail} · 正在校验签名与 SHA-256`,
      };
    case "ready": {
      const armed = Boolean(state?.install_on_quit);
      const targetTag = formatVersionTag(state?.target_version);
      return {
        label: armed ? "退出安装" : "↑ 就绪",
        ariaLabel: armed
          ? `当前版本 ${installedDetail}，${targetTag} 已预约退出时安装`
          : `当前版本 ${installedDetail}，${targetTag} 已校验就绪，可重启并安装`,
        tone: "ready",
        showDot: true,
        title: armed
          ? `当前 ${installedDetail} · 已预约退出时安装 ${targetTag}`
          : `当前 ${installedDetail} · ${targetTag} 已校验就绪`,
      };
    }
    case "error":
      return {
        label: "更新失败",
        ariaLabel: `当前版本 ${installedDetail}，软件更新失败，点击查看详情并重试`,
        tone: "error",
        showDot: true,
        title: `当前 ${installedDetail} · 更新失败：${state?.error || "点击查看详情与重试"}`,
      };
    case "idle":
    case "up_to_date":
    case "disabled":
    default:
      return {
        label: baseLabel,
        ariaLabel: `HomeRoll ${installedDetail}（${channelLabel}），点击查看版本与软件更新`,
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
