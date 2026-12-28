import type { ShortcutCommand, ShortcutTab } from "./shortcuts";

interface Entry {
  command: ShortcutCommand;
  zh: string;
  en: string;
  keys: string;
}

function tab(tab: ShortcutTab, zh: string, en: string, digit: number): Entry {
  return { command: { type: "switch_tab", tab }, zh, en, keys: "⌘ " + digit };
}

const entries: Entry[] = [
  { command: { type: "focus_search" }, zh: "搜索照片", en: "Search photos", keys: "⌘ K" },
  { command: { type: "zoom_in" }, zh: "放大字体", en: "Increase font size", keys: "⌘ +" },
  { command: { type: "zoom_out" }, zh: "缩小字体", en: "Decrease font size", keys: "⌘ -" },
  { command: { type: "zoom_reset" }, zh: "重置字体大小", en: "Reset font size", keys: "⌘ 0" },
  { command: { type: "toggle_help" }, zh: "查看快捷键", en: "Keyboard shortcuts", keys: "⌘ /" },
  tab("timeline", "照片", "Photos", 1),
  tab("dedupe", "去重清理", "Dedupe & cleanup", 2),
  tab("overview", "输入源", "Sources", 3),
  tab("plan", "归档同步", "Archive & sync", 4),
  tab("family", "家庭空间", "Family", 5),
  tab("ai", "AI 助手", "AI assistant", 6),
  tab("settings", "设置", "Settings", 7),
  tab("explore", "探索", "Explore", 8),
  { command: { type: "new_source" }, zh: "新增输入源", en: "Add source", keys: "⌘ N" },
  { command: { type: "refresh" }, zh: "刷新照片台账", en: "Refresh photo index", keys: "⌘ R" },
  { command: { type: "cycle_theme" }, zh: "切换主题", en: "Cycle theme", keys: "⌘ ⇧ D" },
];

const items = entries.map(entry => ({
  ...entry,
  id: entry.command.type === "switch_tab" ? entry.command.tab : entry.command.type,
}));

const storageKey = "homeroll_last_palette_command_v1";

export function loadLastCommand() {
  try {
    return window.localStorage.getItem(storageKey);
  } catch {
    return null;
  }
}

export function rememberCommand(id: string) {
  try {
    window.localStorage.setItem(storageKey, id);
  } catch {
    // A disabled preference store should not prevent command execution.
  }
}

export function paletteResults(query: string, last: string | null, showAI = true) {
  const available = showAI ? items : items.filter(item => item.id !== "ai");
  const q = query.trim().toLowerCase();
  if (!q) {
    const recent = available.find(item => item.id === last);
    return recent ? [recent, ...available.filter(item => item !== recent)] : available;
  }

  const rank = (item: typeof items[number]) => {
    const labels = [item.zh.toLowerCase(), item.en.toLowerCase(), item.id];
    if (labels.includes(q)) return 0;
    if (labels.some(label => label.startsWith(q))) return 1;
    if (q.split(/\s+/).every(term => labels.some(label => label.includes(term)))) return 2;
    return 3;
  };
  return available.filter(item => rank(item) < 3).sort((a, b) => rank(a) - rank(b));
}
