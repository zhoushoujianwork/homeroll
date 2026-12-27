export type ShortcutCommand =
  | { type: "switch_tab"; tab: "timeline" | "dedupe" | "overview" | "plan" | "family" | "ai" | "settings" }
  | { type: "history_back" }
  | { type: "history_forward" }
  | { type: "refresh" }
  | { type: "new_source" }
  | { type: "focus_search" }
  | { type: "zoom_in" }
  | { type: "zoom_out" }
  | { type: "zoom_reset" }
  | { type: "close_or_dismiss" }
  | { type: "minimize" }
  | { type: "toggle_help" }
  | { type: "escape" }
  | { type: "lightbox_prev" }
  | { type: "lightbox_next" };

export interface ShortcutDocItem {
  keys: string;
  label: string;
  group: "导航（Chrome 风格）" | "浏览与搜索" | "窗口与弹窗";
}

export const CHROME_SHORTCUT_DOCS: ShortcutDocItem[] = [
  { keys: "⌘ 1 – 7", label: "切换页面（照片 / 重复 / 输入源 / 归档 / 家庭 / AI / 设置）", group: "导航（Chrome 风格）" },
  { keys: "⌘ [ / ⌘ ]", label: "返回上一页 / 前进下一页（也支持 ⌥⌘← / ⌥⌘→）", group: "导航（Chrome 风格）" },
  { keys: "⌘ T / ⌘ N", label: "前往并新增输入源", group: "导航（Chrome 风格）" },
  { keys: "⌘ ,", label: "打开设置与权限检查（全局配置）", group: "导航（Chrome 风格）" },
  { keys: "⌘ R", label: "刷新当前照片台账", group: "浏览与搜索" },
  { keys: "⌘ F / ⌘ L", label: "聚焦顶部搜索框（按文件名、日期或路径筛选）", group: "浏览与搜索" },
  { keys: "⌘ + / ⌘ - / ⌘ 0", label: "放大 / 缩小 / 重置照片网格密度", group: "浏览与搜索" },
  { keys: "← / →", label: "大图灯箱中切换上一张 / 下一张", group: "浏览与搜索" },
  { keys: "⌘ W / Esc", label: "关闭弹窗或灯箱（无弹窗时 ⌘W 关闭窗口）", group: "窗口与弹窗" },
  { keys: "⌘ M", label: "最小化窗口", group: "窗口与弹窗" },
  { keys: "⌘ / 或 ?", label: "打开 / 关闭快捷键速查表", group: "窗口与弹窗" },
];

export interface KeyEventLike {
  key: string;
  metaKey: boolean;
  ctrlKey: boolean;
  altKey: boolean;
  shiftKey: boolean;
  isTypingTarget: boolean;
  lightboxOpen: boolean;
}

/**
 * Pure Chrome-style shortcut resolver (macOS Cmd + Windows/Linux Ctrl).
 */
export function resolveShortcut(ev: KeyEventLike): ShortcutCommand | null {
  const mod = ev.metaKey || ev.ctrlKey;
  const k = ev.key.toLowerCase();

  if (ev.key === "Escape") {
    return { type: "escape" };
  }

  if (ev.lightboxOpen && !mod && !ev.isTypingTarget) {
    if (ev.key === "ArrowLeft") return { type: "lightbox_prev" };
    if (ev.key === "ArrowRight") return { type: "lightbox_next" };
  }

  if (!mod) {
    if (!ev.isTypingTarget && ev.key === "?") {
      return { type: "toggle_help" };
    }
    return null;
  }

  // Tab switching (Chrome Cmd/Ctrl + 1..7)
  if (!ev.altKey && !ev.shiftKey) {
    if (k === "1") return { type: "switch_tab", tab: "timeline" };
    if (k === "2") return { type: "switch_tab", tab: "dedupe" };
    if (k === "3") return { type: "switch_tab", tab: "overview" };
    if (k === "4") return { type: "switch_tab", tab: "plan" };
    if (k === "5") return { type: "switch_tab", tab: "family" };
    if (k === "6") return { type: "switch_tab", tab: "ai" };
    if (k === "7") return { type: "switch_tab", tab: "settings" };
  }

  // History back / forward (Chrome Cmd+[ / Cmd+] or Option+Cmd+Arrow)
  if (ev.key === "[" || (ev.altKey && ev.key === "ArrowLeft")) {
    return { type: "history_back" };
  }
  if (ev.key === "]" || (ev.altKey && ev.key === "ArrowRight")) {
    return { type: "history_forward" };
  }

  // Chrome reload, new tab, find/address bar, settings, zoom, close, help
  if (k === "r") return { type: "refresh" };
  if (k === "t" || k === "n") return { type: "new_source" };
  if (k === "f" || k === "l") return { type: "focus_search" };
  if (k === ",") return { type: "switch_tab", tab: "settings" };
  if (ev.key === "+" || ev.key === "=") return { type: "zoom_in" };
  if (ev.key === "-") return { type: "zoom_out" };
  if (k === "0") return { type: "zoom_reset" };
  if (k === "w") return { type: "close_or_dismiss" };
  if (k === "m") return { type: "minimize" };
  if (ev.key === "/") return { type: "toggle_help" };

  return null;
}
