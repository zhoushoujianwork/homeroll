import { getAppearance, type Locale } from "./appearance.ts";
import { general } from "./locales/general.ts";
import { library } from "./locales/library.ts";
import { preferences } from "./locales/preferences.ts";
import { controls } from "./locales/controls.ts";
import { explore } from "./locales/explore.ts";
import { photoReview } from "./locales/photoReview.ts";
import { discovery } from "./locales/discovery.ts";
import { archiveResults } from "./locales/archiveResults.ts";
import { archive } from "./locales/archive.ts";
import { mobile } from "./locales/mobile.ts";
import { cloud } from "./locales/cloud.ts";

const en: Record<string, string> = { ...general, ...library, ...preferences, ...controls, ...explore, ...photoReview, ...discovery, ...archive, ...archiveResults, ...mobile, ...cloud };

// Only UI copy is looked up. Substitutions (file names, paths, etc.) are opaque.
export function translate(locale: Locale, source: string, ...values: unknown[]): string {
  const message = locale === "en" && Object.hasOwn(en, source) ? en[source] : source;
  if (!values.length) return message;
  return message.replace(/\{(\d+)\}/g, (token, i) => i < values.length ? String(values[i]) : token);
}

export function tr(source: string, ...values: unknown[]): string {
  return translate(getAppearance().locale, source, ...values);
}

// These fixed status messages come from the Go service. Leave other diagnostics intact.
export function statusText(source?: string): string {
  if (!source) return "";
  // Older Core installations may still report these exact built-in messages.
  if (source === "插件已安装，等待 HomeRoll 核心引擎桥接启动" ||
      source === "已检测到本机环境，可一键安装 HomeRoll MCP 插件") {
    source = source.replace("HomeRoll", "RollMori");
  }
  if (getAppearance().locale !== "en") return source;
  return tr(source)
    .replace(/^(Codex CLI|Claude Code) 已识别 · /, "$1 detected · ")
    .replace(/运行正常 · 已识别 (\d+) 个 MCP 工具（实时桥接已连接）$/, "$1 MCP tools · Connected")
    .replace(/插件已安装，等待 RollMori 核心引擎桥接启动$/, "Installed · Waiting for the RollMori bridge")
    .replace(/^正在下载 (.+)$/, "Downloading $1")
    .replace(/^正在加载并测试 (.+)…$/, "Loading and testing $1…");
}

// Translate only prefixes and built-in labels used by DiscoverLocalCandidates.
export function candidateLabel(name: string): string {
  if (getAppearance().locale !== "en") return name;
  switch (name) {
    case "Mac 苹果相册（系统图库）":
    case "本机图片目录 (Pictures)":
    case "桌面 (Desktop)":
    case "下载 (Downloads)":
      return tr(name);
    default:
      return name.replace(/^图片 \/ /, "Pictures / ").replace(/^外接盘 /, "External drive ");
  }
}
