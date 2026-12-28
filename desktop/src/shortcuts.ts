export type ShortcutTab =
  | "timeline"
  | "explore"
  | "dedupe"
  | "overview"
  | "plan"
  | "family"
  | "ai"
  | "settings";

export type SettingsShortcutSection =
  | "appearance"
  | "general"
  | "shortcuts"
  | "permissions"
  | "updates";

export type ShortcutCommand =
  | { type: "switch_tab"; tab: ShortcutTab }
  | { type: "history_back" }
  | { type: "history_forward" }
  | { type: "refresh" }
  | { type: "new_source" }
  | { type: "focus_search" }
  | { type: "command_palette" }
  | { type: "zoom_in" }
  | { type: "zoom_out" }
  | { type: "zoom_reset" }
  | { type: "close_or_dismiss" }
  | { type: "minimize" }
  | { type: "toggle_help" }
  | { type: "escape" }
  | { type: "lightbox_prev" }
  | { type: "lightbox_next" }
  | { type: "toggle_lightbox_info" }
  | { type: "cycle_theme" }
  | { type: "open_settings"; section?: SettingsShortcutSection };

export type ShortcutGroup =
  | "导航（Google / Chrome 风格）"
  | "搜索与浏览"
  | "照片灯箱"
  | "窗口与弹窗";

export interface ShortcutDocItem {
  id: string;
  keys: string;
  keycaps: string[];
  chord?: boolean;
  label: string;
  labelEn: string;
  group: ShortcutGroup;
  groupEn: string;
  singleKey?: boolean;
  recommended?: boolean;
  beta?: boolean;
  keywords?: string[];
}

export type SuggestedShortcutActionId =
  | "focus_search"
  | "goto_dedupe"
  | "goto_plan"
  | "goto_explore"
  | "new_source"
  | "cycle_theme"
  | "open_settings";

export interface SuggestedShortcutAction {
  id: string;
  title: string;
  titleEn: string;
  subtitle: string;
  subtitleEn: string;
  keys: string[];
  chord?: boolean;
  singleKey?: boolean;
  actionId: SuggestedShortcutActionId;
  beta?: boolean;
}

export const SINGLE_KEY_SHORTCUTS_STORAGE_KEY = "homeroll_single_key_shortcuts_v1";

export function loadSingleKeyShortcutsEnabled(): boolean {
  try {
    const raw = window.localStorage.getItem(SINGLE_KEY_SHORTCUTS_STORAGE_KEY);
    if (raw === null) return true;
    return raw !== "false";
  } catch {
    return true;
  }
}

export function saveSingleKeyShortcutsEnabled(enabled: boolean): void {
  try {
    window.localStorage.setItem(SINGLE_KEY_SHORTCUTS_STORAGE_KEY, String(enabled));
  } catch {
    // ignore storage errors
  }
}

export function isMacPlatform(): boolean {
  if (typeof navigator === "undefined") return true;
  return /Mac|iPhone|iPad|iPod/i.test(navigator.platform || navigator.userAgent || "");
}

/**
 * Formats macOS key symbols (⌘, ⌥, ⇧, ⌃) for Windows/Linux when isMac is false.
 */
export function formatShortcutForPlatform(keys: string, isMac = isMacPlatform()): string {
  if (isMac) return keys;
  const trimmed = keys.trim();
  if (trimmed === "⌘") return "Ctrl";
  if (trimmed === "⌥") return "Alt";
  if (trimmed === "⇧") return "Shift";
  if (trimmed === "⌃") return "Ctrl";

  return keys
    .replace(/⌥⌘/g, "Alt+Ctrl+")
    .replace(/⌘⇧/g, "Ctrl+Shift+")
    .replace(/⌘\s+/g, "Ctrl+")
    .replace(/⌥\s+/g, "Alt+")
    .replace(/⇧\s+/g, "Shift+")
    .replace(/⌃\s+/g, "Ctrl+")
    .replace(/⌘/g, "Ctrl")
    .replace(/⌥/g, "Alt")
    .replace(/⇧/g, "Shift")
    .replace(/⌃/g, "Ctrl");
}

export const CHROME_SHORTCUT_DOCS: ShortcutDocItem[] = [
  {
    id: "tab-digits",
    keys: "⌘ 1、3–8",
    keycaps: ["⌘", "1 / 3–8"],
    label: "切换页面（照片 / 输入源 / 归档 / 家庭 / AI / 设置 / 探索）",
    labelEn: "Switch views (Photos / Sources / Archive / Family / AI / Settings / Explore)",
    group: "导航（Google / Chrome 风格）",
    groupEn: "Navigation (Google / Chrome)",
    keywords: ["tab", "switch", "nav", "切换", "页面", "导航"],
  },
  {
    id: "go-photos",
    keys: "G → P",
    keycaps: ["G", "→", "P"],
    chord: true,
    singleKey: true,
    recommended: true,
    label: "前往「照片」时间轴",
    labelEn: "Go to Photos timeline",
    group: "导航（Google / Chrome 风格）",
    groupEn: "Navigation (Google / Chrome)",
    keywords: ["photos", "timeline", "照片", "时间轴", "goto"],
  },
  {
    id: "go-explore",
    keys: "G → E",
    keycaps: ["G", "→", "E"],
    chord: true,
    singleKey: true,
    recommended: true,
    label: "前往「探索」相机与目录分类",
    labelEn: "Go to Explore cameras and folders",
    group: "导航（Google / Chrome 风格）",
    groupEn: "Navigation (Google / Chrome)",
    keywords: ["explore", "camera", "folder", "探索", "相机", "目录"],
  },
  {
    id: "go-dedupe",
    keys: "G → D",
    keycaps: ["G", "→", "D"],
    chord: true,
    singleKey: true,
    recommended: true,
    label: "前往「去重清理」",
    labelEn: "Go to Dedupe & Cleanup",
    group: "导航（Google / Chrome 风格）",
    groupEn: "Navigation (Google / Chrome)",
    keywords: ["dedupe", "duplicates", "similar", "重复", "去重", "相似", "清理"],
  },
  {
    id: "tab-dedupe",
    keys: "⌘ 2",
    keycaps: ["⌘", "2"],
    label: "前往「去重清理」",
    labelEn: "Go to Dedupe & Cleanup",
    group: "导航（Google / Chrome 风格）",
    groupEn: "Navigation (Google / Chrome)",
    keywords: ["dedupe", "duplicates", "similar", "重复", "去重", "相似", "清理"],
  },
  {
    id: "go-sources",
    keys: "G → S",
    keycaps: ["G", "→", "S"],
    chord: true,
    singleKey: true,
    label: "前往「输入源」管理磁盘与相册",
    labelEn: "Go to Sources & external drives",
    group: "导航（Google / Chrome 风格）",
    groupEn: "Navigation (Google / Chrome)",
    keywords: ["sources", "drives", "输入源", "磁盘", "相册"],
  },
  {
    id: "go-archive",
    keys: "G → A",
    keycaps: ["G", "→", "A"],
    chord: true,
    singleKey: true,
    recommended: true,
    label: "前往「归档同步」对齐外接盘",
    labelEn: "Go to Archive & Sync plan",
    group: "导航（Google / Chrome 风格）",
    groupEn: "Navigation (Google / Chrome)",
    keywords: ["archive", "sync", "plan", "归档", "同步", "外接盘"],
  },
  {
    id: "go-family",
    keys: "G → F",
    keycaps: ["G", "→", "F"],
    chord: true,
    singleKey: true,
    label: "前往「家庭空间」多端台账",
    labelEn: "Go to Family shared ledger",
    group: "导航（Google / Chrome 风格）",
    groupEn: "Navigation (Google / Chrome)",
    keywords: ["family", "家庭", "成员"],
  },
  {
    id: "go-ai",
    keys: "G → I",
    keycaps: ["G", "→", "I"],
    chord: true,
    singleKey: true,
    label: "前往「AI 助手」智能审图",
    labelEn: "Go to AI Assistant",
    group: "导航（Google / Chrome 风格）",
    groupEn: "Navigation (Google / Chrome)",
    keywords: ["ai", "ollama", "助手", "审图"],
  },
  {
    id: "go-settings",
    keys: "G → ,",
    keycaps: ["G", "→", ","],
    chord: true,
    singleKey: true,
    label: "打开「设置」外观、语言与权限",
    labelEn: "Go to Settings, theme & permissions",
    group: "导航（Google / Chrome 风格）",
    groupEn: "Navigation (Google / Chrome)",
    keywords: ["settings", "preferences", "设置", "权限", "外观"],
  },
  {
    id: "history-nav",
    keys: "⌘ [ / ⌘ ]",
    keycaps: ["⌘", "[", "|", "⌘", "]"],
    label: "返回上一页 / 前进下一页（也支持 ⌥⌘← / ⌥⌘→）",
    labelEn: "Back / Forward (also ⌥⌘← / ⌥⌘→)",
    group: "导航（Google / Chrome 风格）",
    groupEn: "Navigation (Google / Chrome)",
    keywords: ["back", "forward", "history", "返回", "前进"],
  },
  {
    id: "new-source",
    keys: "⌘ T / ⌘ N",
    keycaps: ["⌘", "T", "|", "⌘", "N"],
    recommended: true,
    label: "前往并新增输入源",
    labelEn: "Open Sources and add a new source",
    group: "导航（Google / Chrome 风格）",
    groupEn: "Navigation (Google / Chrome)",
    keywords: ["new", "source", "add", "新增", "输入源"],
  },
  {
    id: "open-settings",
    keys: "⌘ ,",
    keycaps: ["⌘", ","],
    recommended: true,
    label: "打开设置与权限检查（设置内支持 ⌘1–5 切页）",
    labelEn: "Open Settings & Permissions (⌘1–5 switches sections)",
    group: "导航（Google / Chrome 风格）",
    groupEn: "Navigation (Google / Chrome)",
    keywords: ["settings", "permissions", "设置", "权限"],
  },
  {
    id: "quick-search",
    keys: "/",
    keycaps: ["/"],
    singleKey: true,
    recommended: true,
    label: "快速聚焦搜索框（Google Photos / Drive 风格）",
    labelEn: "Focus search bar (Google Photos / Drive style)",
    group: "搜索与浏览",
    groupEn: "Search & Browse",
    keywords: ["search", "find", "filter", "搜索", "查找", "筛选"],
  },
  {
    id: "cmd-search",
    keys: "⌘ K / ⌘ F / ⌘ L",
    keycaps: ["⌘", "K", "|", "⌘", "F"],
    recommended: true,
    label: "聚焦顶部搜索框（按文件名、日期、标签或路径筛选）",
    labelEn: "Focus search to filter by filename, date, tag, or path",
    group: "搜索与浏览",
    groupEn: "Search & Browse",
    keywords: ["search", "find", "command", "搜索", "文件名", "标签"],
  },
  {
    id: "refresh-ledger",
    keys: "⌘ R",
    keycaps: ["⌘", "R"],
    label: "刷新当前照片台账",
    labelEn: "Refresh the photo index",
    group: "搜索与浏览",
    groupEn: "Search & Browse",
    keywords: ["refresh", "reload", "刷新", "台账"],
  },
  {
    id: "command-palette",
    keys: "⌘ ⇧ P",
    keycaps: ["⌘", "⇧", "P"],
    label: "打开命令面板",
    labelEn: "Open command palette",
    group: "搜索与浏览",
    groupEn: "Search & Browse",
    keywords: ["command", "palette", "命令", "操作"],
  },
  {
    id: "font-zoom",
    keys: "⌘ + / ⌘ - / ⌘ 0",
    keycaps: ["⌘", "+", "|", "⌘", "-", "|", "⌘", "0"],
    label: "放大 / 缩小 / 重置界面字号",
    labelEn: "Zoom in / Zoom out / Reset font size",
    group: "搜索与浏览",
    groupEn: "Search & Browse",
    keywords: ["zoom", "font", "size", "放大", "缩小", "字体", "字号"],
  },
  {
    id: "cycle-theme",
    keys: "⌘ ⇧ D",
    keycaps: ["⌘", "⇧", "D"],
    recommended: true,
    label: "快速切换浅色 / 深色 / 跟随系统主题",
    labelEn: "Cycle Light / Dark / System theme",
    group: "搜索与浏览",
    groupEn: "Search & Browse",
    keywords: ["theme", "dark", "light", "appearance", "主题", "深色", "浅色", "外观"],
  },
  {
    id: "lightbox-arrows",
    keys: "← / →",
    keycaps: ["←", "|", "→"],
    label: "大图灯箱中切换上一张 / 下一张",
    labelEn: "Previous / Next photo in lightbox",
    group: "照片灯箱",
    groupEn: "Photo Lightbox",
    keywords: ["lightbox", "prev", "next", "arrow", "灯箱", "上一张", "下一张"],
  },
  {
    id: "lightbox-jk",
    keys: "J / K",
    keycaps: ["J", "|", "K"],
    singleKey: true,
    recommended: true,
    label: "灯箱下一张 (J) / 上一张 (K)（Google Photos 风格）",
    labelEn: "Next (J) / Previous (K) photo in lightbox",
    group: "照片灯箱",
    groupEn: "Photo Lightbox",
    keywords: ["lightbox", "j", "k", "next", "prev", "灯箱", "切换"],
  },
  {
    id: "lightbox-info",
    keys: "I",
    keycaps: ["I"],
    singleKey: true,
    recommended: true,
    label: "展开 / 收起照片拍摄信息与 EXIF 详情",
    labelEn: "Toggle photo capture info & EXIF panel",
    group: "照片灯箱",
    groupEn: "Photo Lightbox",
    keywords: ["info", "exif", "metadata", "details", "信息", "拍摄", "详情"],
  },
  {
    id: "close-dismiss",
    keys: "⌘ W / Esc",
    keycaps: ["⌘", "W", "|", "Esc"],
    label: "关闭弹窗或灯箱；探索页 Esc 逐个撤回筛选标签（无弹窗时 ⌘W 关闭窗口）",
    labelEn: "Close dialog or lightbox; Esc steps back one Explore tag (⌘W closes window otherwise)",
    group: "窗口与弹窗",
    groupEn: "Windows & Dialogs",
    keywords: ["close", "escape", "dismiss", "explore", "back", "undo", "tag", "关闭", "弹窗", "探索", "返回", "撤回", "标签"],
  },
  {
    id: "minimize-window",
    keys: "⌘ M",
    keycaps: ["⌘", "M"],
    label: "最小化窗口",
    labelEn: "Minimize the window",
    group: "窗口与弹窗",
    groupEn: "Windows & Dialogs",
    keywords: ["minimize", "window", "最小化", "窗口"],
  },
  {
    id: "toggle-help",
    keys: "⌘ / 或 ?",
    keycaps: ["⌘", "/", "|", "?"],
    label: "打开 / 关闭快捷键与建议操作速查表",
    labelEn: "Show or hide keyboard shortcuts & suggested actions",
    group: "窗口与弹窗",
    groupEn: "Windows & Dialogs",
    keywords: ["help", "shortcuts", "cheat", "帮助", "快捷键", "速查"],
  },
];

export const SUGGESTED_SHORTCUT_ACTIONS: SuggestedShortcutAction[] = [
  {
    id: "suggested-search",
    title: "快速搜索照片",
    titleEn: "Quick Search Photos",
    subtitle: "按文件名、标签、OCR 文字或拍摄日期即时筛选",
    subtitleEn: "Filter by filename, tag, OCR text, or capture date",
    keys: ["/"],
    singleKey: true,
    actionId: "focus_search",
  },
  {
    id: "suggested-dedupe",
    title: "去重清理与多副本巡检",
    titleEn: "Dedupe & Multi-Copy Inspection",
    subtitle: "按保留策略清理本地重复，查看受保护与云端备份明细",
    subtitleEn: "Clean local duplicates by keep policy and inspect protected or cloud copies",
    keys: ["G", "D"],
    chord: true,
    singleKey: true,
    actionId: "goto_dedupe",
  },
  {
    id: "suggested-plan",
    title: "预览外接盘归档对齐",
    titleEn: "Preview External Archive Plan",
    subtitle: "Dry-Run 核对写入原片、压缩截图与节省空间",
    subtitleEn: "Dry-run copies, screenshot compression, and space savings",
    keys: ["G", "A"],
    chord: true,
    singleKey: true,
    actionId: "goto_plan",
  },
  {
    id: "suggested-explore",
    title: "探索拍摄信息与目录",
    titleEn: "Explore Cameras & Folders",
    subtitle: "按相机型号、镜头、年份与来源目录逐层钻取",
    subtitleEn: "Drill down by camera, lens, year, and source folder",
    keys: ["G", "E"],
    chord: true,
    singleKey: true,
    actionId: "goto_explore",
  },
  {
    id: "suggested-theme",
    title: "切换浅色 / 深色主题",
    titleEn: "Switch Light / Dark Theme",
    subtitle: "在浅色、深色与跟随系统外观之间一键切换",
    subtitleEn: "Cycle between Light, Dark, and System appearance",
    keys: ["⌘", "⇧", "D"],
    actionId: "cycle_theme",
  },
  {
    id: "suggested-new-source",
    title: "新增照片输入源",
    titleEn: "Add Photo Source",
    subtitle: "只读接入苹果相册、本地目录、外接盘或云盘",
    subtitleEn: "Connect Apple Photos, folders, external drives, or cloud",
    keys: ["⌘", "T"],
    actionId: "new_source",
  },
  {
    id: "suggested-settings",
    title: "打开设置与权限",
    titleEn: "Open Settings & Permissions",
    subtitle: "管理主题外观、界面语言、权限体检与更新",
    subtitleEn: "Configure theme, language, permissions, and updates",
    keys: ["⌘", ","],
    actionId: "open_settings",
  },
];

export interface KeyEventLike {
  key: string;
  metaKey: boolean;
  ctrlKey: boolean;
  altKey: boolean;
  shiftKey: boolean;
  isTypingTarget: boolean;
  lightboxOpen: boolean;
  pendingChord?: string | null;
  singleKeyEnabled?: boolean;
}

/**
 * Google-standard "g + <key>" Go-To navigation chord resolver.
 */
export function resolveGoChord(key: string): ShortcutCommand | null {
  switch (key.toLowerCase()) {
    case "p":
      return { type: "switch_tab", tab: "timeline" };
    case "e":
      return { type: "switch_tab", tab: "explore" };
    case "d":
      return { type: "switch_tab", tab: "dedupe" };
    case "s":
      return { type: "switch_tab", tab: "overview" };
    case "a":
      return { type: "switch_tab", tab: "plan" };
    case "f":
      return { type: "switch_tab", tab: "family" };
    case "i":
      return { type: "switch_tab", tab: "ai" };
    case ",":
      return { type: "switch_tab", tab: "settings" };
    default:
      return null;
  }
}

export function globalCommand(ev: Pick<KeyEventLike, "key" | "metaKey" | "ctrlKey" | "altKey" | "shiftKey">) {
  if (ev.metaKey === ev.ctrlKey || ev.altKey) return null;
  if (ev.key === "+" || ev.key === "=") return "zoom_in";
  if (!ev.shiftKey && ev.key === "-") return "zoom_out";
  if (!ev.shiftKey && ev.key === "0") return "zoom_reset";
  if (ev.shiftKey && ev.key.toLowerCase() === "p") return "command_palette";
  return null;
}

/**
 * Pure Google / Chrome-style shortcut resolver (macOS Cmd + Windows/Linux Ctrl).
 */
export function resolveShortcut(ev: KeyEventLike): ShortcutCommand | null {
  const mod = ev.metaKey || ev.ctrlKey;
  const k = ev.key.toLowerCase();
  const singleKeyEnabled = ev.singleKeyEnabled !== false;

  if (ev.key === "Escape") {
    return { type: "escape" };
  }

  if (ev.lightboxOpen && !mod && !ev.altKey && !ev.isTypingTarget) {
    if (ev.key === "ArrowLeft") return { type: "lightbox_prev" };
    if (ev.key === "ArrowRight") return { type: "lightbox_next" };
    if (singleKeyEnabled && !ev.shiftKey) {
      if (k === "j") return { type: "lightbox_next" };
      if (k === "k") return { type: "lightbox_prev" };
      if (k === "i") return { type: "toggle_lightbox_info" };
    }
  }

  if (!mod) {
    if (!ev.isTypingTarget && !ev.altKey && singleKeyEnabled) {
      if (ev.pendingChord?.toLowerCase() === "g") {
        return resolveGoChord(ev.key);
      }
      if (ev.key === "?") {
        return { type: "toggle_help" };
      }
      if (ev.key === "/" && !ev.shiftKey) {
        return { type: "focus_search" };
      }
    }
    return null;
  }

  if (ev.metaKey && ev.ctrlKey) return null;
  const global = globalCommand(ev);
  if (global) return { type: global };

  // Theme cycle (Cmd/Ctrl + Shift + D)
  if (ev.shiftKey && !ev.altKey && k === "d") {
    return { type: "cycle_theme" };
  }

  // Tab switching (Chrome Cmd/Ctrl + 1..8)
  if (!ev.altKey && !ev.shiftKey) {
    if (k === "1") return { type: "switch_tab", tab: "timeline" };
    if (k === "2") return { type: "switch_tab", tab: "dedupe" };
    if (k === "3") return { type: "switch_tab", tab: "overview" };
    if (k === "4") return { type: "switch_tab", tab: "plan" };
    if (k === "5") return { type: "switch_tab", tab: "family" };
    if (k === "6") return { type: "switch_tab", tab: "ai" };
    if (k === "7") return { type: "switch_tab", tab: "settings" };
    if (k === "8") return { type: "switch_tab", tab: "explore" };
  }

  // History back / forward (Chrome Cmd+[ / Cmd+] or Option+Cmd+Arrow)
  if (ev.key === "[" || (ev.altKey && ev.key === "ArrowLeft")) {
    return { type: "history_back" };
  }
  if (ev.key === "]" || (ev.altKey && ev.key === "ArrowRight")) {
    return { type: "history_forward" };
  }

  // Chrome / Google reload, new source, search, settings, zoom, close, minimize, help
  if (k === "r") return { type: "refresh" };
  if (k === "t" || k === "n") return { type: "new_source" };
  if (k === "f" || k === "l" || k === "k") return { type: "focus_search" };
  if (k === ",") return { type: "switch_tab", tab: "settings" };
  if (k === "w") return { type: "close_or_dismiss" };
  if (k === "m") return { type: "minimize" };
  if (ev.key === "/") return { type: "toggle_help" };

  return null;
}
