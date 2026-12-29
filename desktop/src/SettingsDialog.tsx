import { changeFont, getFontPercent, minFont, maxFont, subscribeFont } from "./fontZoom";
import { windowDragProps } from "./windowDrag";
import {
  Children,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
  type ReactNode,
} from "react";
import {
  getAppearance,
  setAppearance,
  subscribeAppearance,
  type Appearance,
  type Theme,
} from "./appearance";
import { tr } from "./i18n";
import { IconSettings, IconShield, IconSync } from "./icons";
import {
  CHROME_SHORTCUT_DOCS,
  SUGGESTED_SHORTCUT_ACTIONS,
  isMacPlatform,
  loadSingleKeyShortcutsEnabled,
  saveSingleKeyShortcutsEnabled,
  type ShortcutGroup,
  type SuggestedShortcutActionId,
} from "./shortcuts";
import { KeycapCombo } from "./ShortcutsDialog";
import "./settings.css";

function AppearanceIcon() {
  return (
    <svg width="15" height="15" viewBox="0 0 20 20" aria-hidden="true" fill="none">
      <circle cx="10" cy="10" r="8" stroke="currentColor" strokeWidth="1.6" />
      <path fill="currentColor" d="M10 2a8 8 0 0 1 0 16Z" />
    </svg>
  );
}

function KeyboardIcon() {
  return (
    <svg
      width="15"
      height="15"
      viewBox="0 0 20 20"
      aria-hidden="true"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.6"
      strokeLinecap="round"
      strokeLinejoin="round"
    >
      <rect x="2" y="4.5" width="16" height="11" rx="2.2" />
      <path d="M5.5 8.2h1M9.5 8.2h1M13.5 8.2h1M5.5 11.8h9" />
    </svg>
  );
}

const sections = [
  ["appearance", "外观", "Appearance", AppearanceIcon],
  ["general", "通用", "General", IconSettings],
  ["shortcuts", "快捷键", "Shortcuts", KeyboardIcon],
  ["permissions", "权限", "Permissions", IconShield],
  ["updates", "软件更新", "Updates", IconSync],
] as const;
export type SettingsSection = (typeof sections)[number][0];

const themes = [
  ["light", "浅色"],
  ["dark", "深色"],
  ["system", "跟随系统"],
] as const;

const languageChoices: ReadonlyArray<{
  value: Appearance["language"];
  zh: string;
  en: string;
  lang?: string;
}> = [
  { value: "system", zh: "跟随系统", en: "System" },
  { value: "zh-CN", zh: "简体中文", en: "简体中文", lang: "zh-CN" },
  { value: "en", zh: "English", en: "English", lang: "en" },
];

const SHORTCUT_GROUPS: ShortcutGroup[] = [
  "导航（Google / Chrome 风格）",
  "搜索与浏览",
  "照片灯箱",
  "窗口与弹窗",
];

interface SettingsSearchEntry {
  id: string;
  section: SettingsSection;
  titleZh: string;
  titleEn: string;
  subZh: string;
  subEn: string;
  keywords: string[];
}

const SETTINGS_SEARCH_INDEX: SettingsSearchEntry[] = [
  {
    id: "appearance-font",
    section: "appearance",
    titleZh: "界面字号与照片网格",
    titleEn: "Font size and photo grid",
    subZh: "分别调整文字和缩略图大小",
    subEn: "Adjust text and thumbnail sizes independently",
    keywords: ["字体", "字号", "缩放", "放大", "缩小", "网格", "font", "zoom", "grid"],
  },
  {
    id: "appearance-theme",
    section: "appearance",
    titleZh: "主题外观（浅色 / 深色 / 跟随系统）",
    titleEn: "Theme (Light / Dark / System)",
    subZh: "切换亮色、暗黑或跟随 macOS 系统外观（快捷键 ⌘⇧D）",
    subEn: "Switch Light, Dark, or System appearance (⌘⇧D)",
    keywords: [
      "主题",
      "深色",
      "浅色",
      "暗黑",
      "黑夜",
      "日间",
      "外观",
      "跟随系统",
      "theme",
      "dark",
      "light",
      "system",
      "appearance",
      "color",
    ],
  },
  {
    id: "appearance-language",
    section: "appearance",
    titleZh: "界面语言（简体中文 / English / 跟随系统）",
    titleEn: "Interface Language (System / 简体中文 / English)",
    subZh: "切换中英文显示或自动跟随系统语言",
    subEn: "Switch between Chinese, English, or system language",
    keywords: [
      "语言",
      "语音",
      "中文",
      "简体中文",
      "英文",
      "英语",
      "外观",
      "language",
      "locale",
      "english",
      "chinese",
      "i18n",
      "appearance",
    ],
  },
  {
    id: "appearance-reset",
    section: "appearance",
    titleZh: "恢复默认外观",
    titleEn: "Restore Appearance Defaults",
    subZh: "一键还原为简体中文与跟随系统主题",
    subEn: "Reset language and theme back to defaults",
    keywords: ["恢复默认", "重置", "默认外观", "reset", "default", "appearance"],
  },
  {
    id: "general-options",
    section: "general",
    titleZh: "已记住的选项",
    titleEn: "Remembered options",
    subZh: "清除索引范围、云端对齐选项和估算容量",
    subEn: "Clear index ranges, cloud alignment options and estimated capacity",
    keywords: ["记住", "清除选项", "remember", "reset", "forget"],
  },
  {
    id: "general-original-library",
    section: "general",
    titleZh: "本机原片库",
    titleEn: "Local originals library",
    subZh: "查看取回原片的独立存储位置",
    subEn: "Find where retrieved originals are kept",
    keywords: ["OSS", "解冻", "下载", "取回", "路径", "download", "library", "path"],
  },
  {
    id: "general-restore",
    section: "general",
    titleZh: "解冻后保留天数与解冻优先级",
    titleEn: "Restore retention and tier",
    subZh: "设置云端归档临时副本的保留时间和解冻速度",
    subEn: "Choose how long to keep restored copies and how quickly to retrieve them",
    keywords: ["OSS", "S3", "冷归档", "加急", "标准", "批量", "archive", "days", "expedited", "bulk"],
  },
  {
    id: "general-autoscan",
    section: "general",
    titleZh: "自动增量扫描已接入的本地目录",
    titleEn: "Automatic incremental folder scans",
    subZh: "按周期极速增量检查新增照片，未变动文件跳过哈希",
    subEn: "Scan connected local folders on a schedule without rehashing",
    keywords: ["扫描", "自动扫描", "增量", "定时", "通用", "scan", "auto", "interval", "general"],
  },
  {
    id: "general-discover",
    section: "general",
    titleZh: "启动时自动探测本机与外接盘照片目录",
    titleEn: "Auto-discover local & external drive folders at launch",
    subZh: "只读探测常用照片目录与新挂载的移动硬盘",
    subEn: "Detect common folders and external drives in read-only mode",
    keywords: ["启动", "探测", "外接盘", "硬盘", "保留源", "discover", "launch", "drive", "volumes"],
  },
  {
    id: "general-bursts",
    section: "general",
    titleZh: "照片墙自动折叠连拍组图",
    titleEn: "Stack bursts automatically in Photos",
    subZh: "将连拍自动聚合成叠层卡片并推荐最佳封面",
    subEn: "Group burst shots into stack cards with best-pick covers",
    keywords: ["连拍", "折叠", "叠层", "burst", "stack", "collapse"],
  },
  {
    id: "general-archive",
    section: "general",
    titleZh: "默认本地冷备归档目录与隐藏已归档策略",
    titleEn: "Default archive directory & hide archived photos",
    subZh: "配置冷备归档路径、隐藏已归档项与只读源目录保护",
    subEn: "Configure cold archive path, hide archived items, keep sources read-only",
    keywords: [
      "归档",
      "归档策略",
      "冷备",
      "目录",
      "隐藏",
      "已归档",
      "保留源",
      "archive",
      "folder",
      "hide",
      "archived",
      "strategy",
    ],
  },
  {
    id: "general-trash-safety",
    section: "general",
    titleZh: "废纸篓安全清理与设备同步标识",
    titleEn: "Reversible Trash safety & device name",
    subZh: "只读保护源目录、可撤销废纸篓清理及多设备家庭同步名",
    subEn: "Read-only source safety, undoable Trash, and Family sync device name",
    keywords: [
      "废纸篓",
      "回收站",
      "清理",
      "撤销",
      "保留源",
      "设备",
      "家庭",
      "trash",
      "cleanup",
      "undo",
      "device",
      "family",
    ],
  },
  {
    id: "shortcuts-single-key",
    section: "shortcuts",
    titleZh: "单键快捷操作（/、G+键、J/K、I）",
    titleEn: "Google-style single-key shortcuts (/, G+key, J/K, I)",
    subZh: "开启或关闭单键搜索、G+键跳转与灯箱 J/K/I 快捷控制",
    subEn: "Toggle single-key search, Go-To chords, and lightbox J/K/I controls",
    keywords: [
      "快捷键",
      "单键",
      "键盘",
      "建议操作",
      "灯箱",
      "google",
      "shortcut",
      "shortcuts",
      "keyboard",
      "chord",
      "lightbox",
    ],
  },
  {
    id: "shortcuts-suggested",
    section: "shortcuts",
    titleZh: "推荐快捷操作与全局快捷键速查",
    titleEn: "Suggested quick actions & full shortcut reference",
    subZh: "一键直达搜索、查重、归档预览、探索或切换主题",
    subEn: "Jump directly to search, duplicates, archive preview, explore, or theme",
    keywords: [
      "建议",
      "推荐",
      "快捷操作",
      "快捷键",
      "搜索",
      "suggested",
      "actions",
      "shortcut",
      "shortcuts",
    ],
  },
  {
    id: "permissions-photos",
    section: "permissions",
    titleZh: "Mac 苹果相册权限（PhotoKit 只读）",
    titleEn: "Apple Photos access (PhotoKit read-only)",
    subZh: "检查并补授权系统照片图库只读索引权限",
    subEn: "Inspect and request read-only Apple Photos library permission",
    keywords: [
      "权限",
      "苹果相册",
      "照片",
      "隐私",
      "授权",
      "photokit",
      "permission",
      "permissions",
      "privacy",
      "photos",
    ],
  },
  {
    id: "permissions-files",
    section: "permissions",
    titleZh: "本地目录、外接硬盘与完全磁盘访问权限",
    titleEn: "Folders, external drives & Full Disk Access",
    subZh: "核对 Pictures、Desktop、Downloads 与 /Volumes 可读状态",
    subEn: "Verify read access for Pictures, Desktop, Downloads, and /Volumes",
    keywords: [
      "权限",
      "磁盘",
      "文件夹",
      "完全磁盘访问",
      "外接盘",
      "permission",
      "files",
      "folders",
      "disk",
      "volumes",
    ],
  },
  {
    id: "permissions-ai-mcp",
    section: "permissions",
    titleZh: "本地核心引擎与 AI MCP 桥接状态",
    titleEn: "Local Core Engine & AI MCP Bridge",
    subZh: "检查本地引擎健康状态与 MCP 工具连接",
    subEn: "Check local engine health and MCP tool connectivity",
    keywords: ["ai", "mcp", "核心", "引擎", "自愈", "桥接", "core", "bridge", "health"],
  },
  {
    id: "updates-check",
    section: "updates",
    titleZh: "检查软件更新与自动下载",
    titleEn: "Check for updates & automatic downloads",
    subZh: "查看当前版本、Ed25519 签名校验与自动更新偏好",
    subEn: "View installed version, signature verification, and auto-update settings",
    keywords: [
      "更新",
      "软件更新",
      "版本",
      "升级",
      "下载",
      "签名",
      "feed",
      "update",
      "updates",
      "version",
      "upgrade",
    ],
  },
];

function cycleThemeValue(theme: Theme): Theme {
  if (theme === "light") return "dark";
  if (theme === "dark") return "system";
  return "light";
}

function sectionDisplayName(id: SettingsSection, isEn: boolean): string {
  const found = sections.find(([sid]) => sid === id);
  if (!found) return id;
  if (isEn) return found[2];
  return found[1];
}

function AppearancePane({ isMac, gridControl }: { isMac: boolean; gridControl: ReactNode }) {
  const percent = useSyncExternalStore(subscribeFont, getFontPercent);
  const [appearance, setCurrentAppearance] = useState(() => getAppearance());
  const [failed, setFailed] = useState(false);

  useEffect(() => subscribeAppearance(() => setCurrentAppearance(getAppearance())), []);

  const { language, theme, locale, palette } = appearance;
  const isEn = locale === "en";
  const isNonDefault = language !== "zh-CN" || theme !== "system";

  function change(patch: Partial<Appearance>) {
    setFailed(!setAppearance(patch));
  }

  const resolvedLanguageLabel = locale === "en" ? "English" : "简体中文";
  const resolvedThemeLabel =
    palette === "dark" ? (isEn ? "Dark" : "深色") : isEn ? "Light" : "浅色";

  return (
    <section className="appearance-pane">
      <div className="language-choice">
        <div className="appearance-choice-copy">
          <div className="appearance-choice-title-row">
            <span>{tr("界面语言")}</span>
            {language === "system" && (
              <span className="appearance-live-badge">
                {isEn
                  ? `Active: ${resolvedLanguageLabel}`
                  : `当前生效：${resolvedLanguageLabel}`}
              </span>
            )}
          </div>
          <span className="appearance-choice-sub">
            {isEn
              ? "Applies immediately to navigation, dialogs, and shortcuts."
              : "立即作用于导航、设置弹窗与快捷键说明，无需重启。"}
          </span>
        </div>
        <div
          className="language-segmented"
          role="radiogroup"
          aria-label={tr("界面语言")}
        >
          {languageChoices.map((choice) => {
            const active = language === choice.value;
            return (
              <button
                type="button"
                role="radio"
                aria-checked={active}
                lang={choice.lang}
                key={choice.value}
                className={active ? "active" : ""}
                onClick={() => change({ language: choice.value })}
              >
                {choice.value === "system"
                  ? tr("跟随系统")
                  : isEn
                    ? choice.en
                    : choice.zh}
              </button>
            );
          })}
        </div>
      </div>

      <div className="language-choice">
        <div className="appearance-choice-copy">
          <div className="appearance-choice-title-row">
            {isEn ? "Font size" : "界面字号"}
            <output className="appearance-live-badge">{percent}%</output>
          </div>
          <span className="appearance-choice-sub">
            {isMac ? "⌘−  /  ⌘+  /  ⌘0" : "Ctrl+−  /  Ctrl++  /  Ctrl+0"}
          </span>
        </div>
        <div className="font-controls">
          <button type="button" className="mini-btn" disabled={percent <= minFont}
            aria-label={isEn ? "Decrease font size" : "缩小字体"} onClick={() => changeFont("zoom_out")}>A−</button>
          <button type="button" className="mini-btn" disabled={percent === 100}
            onClick={() => changeFont("zoom_reset")}>{isEn ? "Reset" : "重置"}</button>
          <button type="button" className="mini-btn" disabled={percent >= maxFont}
            aria-label={isEn ? "Increase font size" : "放大字体"} onClick={() => changeFont("zoom_in")}>A+</button>
        </div>
      </div>
      {gridControl}

      <fieldset className="theme-choices">
        <div className="appearance-card-head">
          <div className="appearance-choice-title-row">
            <legend>{tr("主题")}</legend>
            <span className="appearance-live-badge">
              {theme === "system"
                ? isEn
                  ? `System · Active: ${resolvedThemeLabel}`
                  : `跟随系统 · 当前生效：${resolvedThemeLabel}`
                : isEn
                  ? `Active: ${resolvedThemeLabel}`
                  : `当前生效：${resolvedThemeLabel}`}
            </span>
          </div>
          <span
            className="appearance-shortcut-hint"
            title={isEn ? "Cycle Light / Dark / System theme" : "快速切换浅色 / 深色 / 跟随系统"}
          >
            <span>{isEn ? "Quick toggle" : "快捷切换"}</span>
            <KeycapCombo tokens={["⌘", "⇧", "D"]} isMac={isMac} />
          </span>
        </div>
        <div className="theme-options">
          {themes.map(([value, label]) => (
            <label className="theme-choice" key={value}>
              <input
                type="radio"
                name="theme"
                value={value}
                checked={theme === value}
                onChange={() => change({ theme: value })}
              />
              <span className={`theme-sample sample-${value}`} aria-hidden="true">
                <span className="sample-window">
                  <span className="sample-sidebar" />
                  <span className="sample-grid">
                    <i />
                    <i />
                    <i />
                  </span>
                </span>
              </span>
              <span className="theme-name">{tr(label)}</span>
            </label>
          ))}
        </div>
      </fieldset>

      {isNonDefault && (
        <div className="appearance-reset-bar">
          <span className="appearance-reset-hint">
            {isEn
              ? "Default appearance uses Simplified Chinese and System theme."
              : "默认外观为简体中文与跟随系统主题。"}
          </span>
          <button
            type="button"
            className="appearance-reset-btn"
            onClick={() => change({ language: "zh-CN", theme: "system" })}
          >
            {isEn
              ? "Restore Appearance Defaults"
              : "恢复默认外观（简体中文 · 跟随系统）"}
          </button>
        </div>
      )}

      {failed && (
        <div className="sheet-error" role="alert">
          {tr("无法保存偏好设置，更改仅在本次使用期间生效。")}
        </div>
      )}
    </section>
  );
}

function ShortcutsPane({
  isEn,
  isMac,
  singleKeyEnabled,
  showBetaShortcuts,
  onToggleSingleKey,
  onRunSuggestedAction,
  onSection,
  onClose,
}: {
  isEn: boolean;
  isMac: boolean;
  singleKeyEnabled: boolean;
  showBetaShortcuts: boolean;
  onToggleSingleKey: () => void;
  onRunSuggestedAction?: (actionId: SuggestedShortcutActionId) => void;
  onSection: (section: SettingsSection) => void;
  onClose: () => void;
}) {
  const handleSuggestedClick = (actionId: SuggestedShortcutActionId) => {
    if (actionId === "cycle_theme") {
      if (onRunSuggestedAction) {
        onRunSuggestedAction(actionId);
      } else {
        const cur = getAppearance();
        setAppearance({ theme: cycleThemeValue(cur.theme) });
      }
      return;
    }
    if (actionId === "open_settings") {
      onSection("permissions");
      return;
    }
    if (onRunSuggestedAction) {
      onRunSuggestedAction(actionId);
      onClose();
    }
  };

  return (
    <section className="shortcuts-pane">
      <div className="shortcuts-toggle-card">
        <div className="shortcuts-toggle-copy">
          <div className="shortcuts-toggle-title">
            {isEn
              ? "Google-style single-key shortcuts"
              : "启用 Google 风格单键快捷操作"}
          </div>
          <div className="shortcuts-toggle-sub">
            {isEn
              ? "Supports / to search, G+key Go-To navigation, lightbox J/K and I, and ? help (automatically paused while typing)."
              : "支持 / 快速搜索、G+键跳转页面、灯箱 J/K 切图与 I 查看拍摄信息，以及 ? 打开速查表（输入框内自动暂停）。"}
          </div>
        </div>
        <button
          type="button"
          className={`mini-btn ${singleKeyEnabled ? "active-toggle" : ""}`}
          aria-pressed={singleKeyEnabled}
          onClick={onToggleSingleKey}
        >
          {singleKeyEnabled
            ? isEn
              ? "On"
              : "已开启"
            : isEn
              ? "Off"
              : "已关闭"}
        </button>
      </div>

      <div className="shortcuts-section-block">
        <div className="shortcuts-section-head">
          <h3>{isEn ? "Suggested Quick Actions" : "建议快捷操作"}</h3>
          <span className="shortcuts-section-sub">
            {isEn ? "High-frequency workflows" : "高频操作一键直达"}
          </span>
        </div>
        <div className="suggested-actions-grid">
          {SUGGESTED_SHORTCUT_ACTIONS.filter(action => showBetaShortcuts || !action.beta).map((action) => {
            const dimmed = Boolean(action.singleKey && !singleKeyEnabled);
            return (
              <button
                type="button"
                key={action.id}
                className={`suggested-action-card ${dimmed ? "is-single-off" : ""}`}
                onClick={() => handleSuggestedClick(action.actionId)}
              >
                <div className="suggested-action-copy">
                  <span className="suggested-action-title">
                    {isEn ? action.titleEn : action.title}
                  </span>
                  <span className="suggested-action-sub">
                    {isEn ? action.subtitleEn : action.subtitle}
                  </span>
                </div>
                <KeycapCombo tokens={action.keys} chord={action.chord} isMac={isMac} />
              </button>
            );
          })}
        </div>
      </div>

      <div className="shortcuts-groups-grid">
        {SHORTCUT_GROUPS.map((group) => {
          const items = CHROME_SHORTCUT_DOCS.filter(doc => doc.group === group && (showBetaShortcuts || !doc.beta));
          if (items.length === 0) return null;
          return (
            <div className="shortcuts-group-card" key={group}>
              <h3 className="shortcuts-group-title">
                {isEn ? items[0].groupEn : group}
              </h3>
              <div className="shortcuts-group-list">
                {items.map((item) => {
                  const dimmed = Boolean(item.singleKey && !singleKeyEnabled);
                  return (
                    <div
                      className={`shortcut-row ${dimmed ? "is-dimmed" : ""}`}
                      key={item.id}
                    >
                      <span className="shortcut-row-label">
                        {isEn ? item.labelEn : item.label}
                      </span>
                      <KeycapCombo
                        tokens={item.keycaps}
                        chord={item.chord}
                        isMac={isMac}
                      />
                    </div>
                  );
                })}
              </div>
            </div>
          );
        })}
      </div>
    </section>
  );
}

interface Props {
  gridControl: ReactNode;
  section: SettingsSection;
  onSection: (section: SettingsSection) => void;
  onClose: () => void;
  children?: ReactNode;
  toast?: ReactNode;
  singleKeyEnabled?: boolean;
  showBetaShortcuts?: boolean;
  onToggleSingleKey?: (next: boolean) => void;
  onRunSuggestedAction?: (actionId: SuggestedShortcutActionId) => void;
}

export function SettingsDialog({
  gridControl,
  section,
  onSection,
  onClose,
  children,
  toast,
  singleKeyEnabled,
  showBetaShortcuts = false,
  onToggleSingleKey,
  onRunSuggestedAction,
}: Props) {
  const dialog = useRef<HTMLDialogElement>(null);
  const searchInputRef = useRef<HTMLInputElement>(null);
  const pressedBackdrop = useRef(false);
  const isMac = useMemo(() => isMacPlatform(), []);
  const [isEn, setIsEn] = useState(() => getAppearance().locale === "en");
  const [searchQuery, setSearchQuery] = useState("");
  const [activeHitIndex, setActiveHitIndex] = useState(0);
  const [localSingleKey, setLocalSingleKey] = useState<boolean>(() =>
    loadSingleKeyShortcutsEnabled()
  );

  const effectiveSingleKey = singleKeyEnabled ?? localSingleKey;
  const searchQueryRef = useRef(searchQuery);
  searchQueryRef.current = searchQuery;

  useEffect(() => subscribeAppearance(() => setIsEn(getAppearance().locale === "en")), []);

  useLayoutEffect(() => {
    const element = dialog.current!;
    element.showModal();
    element
      .querySelector<HTMLButtonElement>('[aria-pressed="true"]')
      ?.focus({ preventScroll: true });
    return () => element.close();
  }, []);

  const searchHits = useMemo(() => {
    const q = searchQuery.trim().toLowerCase();
    if (!q) return [];
    const tokens = q.split(/\s+/).filter(Boolean);
    return SETTINGS_SEARCH_INDEX.filter((entry) => {
      const hay = [
        entry.titleZh,
        entry.titleEn,
        entry.subZh,
        entry.subEn,
        entry.section,
        sectionDisplayName(entry.section, false),
        sectionDisplayName(entry.section, true),
        ...entry.keywords,
      ]
        .join(" ")
        .toLowerCase();
      return tokens.every((tok) => hay.includes(tok));
    });
  }, [searchQuery]);

  useEffect(() => {
    setActiveHitIndex(0);
  }, [searchQuery]);

  const jumpToHit = (hit: SettingsSearchEntry) => {
    onSection(hit.section);
    setSearchQuery("");
    if (hit.id === "general-restore" || hit.id === "general-original-library") {
      requestAnimationFrame(() => dialog.current?.querySelector("#restore-days")?.scrollIntoView({ block: "center" }));
    }
  };

  useEffect(() => {
    const element = dialog.current;
    if (!element) return;

    const onKeyDown = (e: KeyboardEvent) => {
      const target = e.target as HTMLElement | null;
      const inInput = Boolean(
        target &&
          (target.tagName === "INPUT" ||
            target.tagName === "TEXTAREA" ||
            target.tagName === "SELECT" ||
            target.isContentEditable)
      );
      const mod = e.metaKey || e.ctrlKey;
      const k = e.key.toLowerCase();

      if (e.key === "Escape") {
        e.preventDefault();
        e.stopPropagation();
        if (searchQueryRef.current.trim()) {
          setSearchQuery("");
          searchInputRef.current?.focus();
        } else {
          onClose();
        }
        return;
      }

      // Close frontmost Settings dialog with Cmd/Ctrl + W (even when typing inside an input)
      if (mod && !e.altKey && !e.shiftKey && k === "w") {
        e.preventDefault();
        e.stopPropagation();
        onClose();
        return;
      }

      // Focus Settings search bar with '/' or Cmd/Ctrl+F
      if ((mod && k === "f") || (!mod && !inInput && e.key === "/")) {
        e.preventDefault();
        e.stopPropagation();
        searchInputRef.current?.focus();
        searchInputRef.current?.select();
        return;
      }

      // Switch between the 5 Settings tabs directly via Cmd/Ctrl + 1..5
      if (mod && !e.altKey && !e.shiftKey && k >= "1" && k <= "5") {
        const idx = Number(k) - 1;
        const targetSection = sections[idx]?.[0];
        if (targetSection) {
          e.preventDefault();
          e.stopPropagation();
          onSection(targetSection);
        }
        return;
      }

      // Cycle Light / Dark / System theme directly via Cmd/Ctrl + Shift + D
      if (mod && e.shiftKey && !e.altKey && k === "d") {
        e.preventDefault();
        e.stopPropagation();
        const cur = getAppearance();
        setAppearance({ theme: cycleThemeValue(cur.theme) });
      }
    };

    element.addEventListener("keydown", onKeyDown);
    return () => element.removeEventListener("keydown", onKeyDown);
  }, [onSection, onClose]);

  const handleToggleSingleKey = () => {
    const next = !effectiveSingleKey;
    if (singleKeyEnabled === undefined) {
      setLocalSingleKey(next);
      saveSingleKeyShortcutsEnabled(next);
    }
    onToggleSingleKey?.(next);
  };

  const hasCustomChildren = Children.toArray(children).length > 0;

  return (
    <dialog
      ref={dialog}
      className="preferences"
      aria-labelledby="settings-title"
      onCancel={(event) => {
        event.preventDefault();
        if (searchQuery.trim()) {
          setSearchQuery("");
        } else {
          onClose();
        }
      }}
      onPointerDown={(e) => {
        pressedBackdrop.current = e.target === e.currentTarget;
      }}
      onClick={(e) => {
        if (pressedBackdrop.current && e.target === e.currentTarget) onClose();
        pressedBackdrop.current = false;
      }}
    >
      <header className="preferences-bar" {...windowDragProps}>
        <h2 id="settings-title">{tr("设置")}</h2>
        <nav aria-label={tr("设置")}>
          {sections.map(([id, zhLabel, enLabel, Icon], idx) => (
            <button
              type="button"
              key={id}
              aria-pressed={section === id}
              title={
                isEn
                  ? `${enLabel} (${isMac ? "⌘" : "Ctrl+"}${idx + 1})`
                  : `${zhLabel}（${isMac ? "⌘" : "Ctrl+"}${idx + 1}）`
              }
              onClick={() => onSection(id)}
            >
              <Icon />
              <span>{id === "shortcuts" ? (isEn ? enLabel : zhLabel) : tr(zhLabel)}</span>
            </button>
          ))}
        </nav>
        <button
          type="button"
          aria-label={tr("关闭设置")}
          className="sheet-close"
          onClick={onClose}
        >
          <svg
            width="12"
            height="12"
            viewBox="0 0 12 12"
            stroke="currentColor"
            strokeWidth="1.4"
            strokeLinecap="round"
            aria-hidden="true"
          >
            <path d="m2 2 8 8M10 2l-8 8" />
          </svg>
        </button>
      </header>

      <div className="preferences-search-bar">
        <div className="preferences-search-field">
          <svg
            className="preferences-search-icon"
            width="14"
            height="14"
            viewBox="0 0 20 20"
            fill="none"
            stroke="currentColor"
            strokeWidth="1.8"
            strokeLinecap="round"
            aria-hidden="true"
          >
            <circle cx="9" cy="9" r="6" />
            <path d="m13.5 13.5 4 4" />
          </svg>
          <input
            ref={searchInputRef}
            type="search"
            className="preferences-search-input"
            value={searchQuery}
            onChange={(e) => setSearchQuery(e.target.value)}
            onKeyDown={(e) => {
              if (!searchHits.length) return;
              if (e.key === "ArrowDown") {
                e.preventDefault();
                setActiveHitIndex((i) => (i + 1) % searchHits.length);
              } else if (e.key === "ArrowUp") {
                e.preventDefault();
                setActiveHitIndex((i) => (i - 1 + searchHits.length) % searchHits.length);
              } else if (e.key === "Enter") {
                e.preventDefault();
                const hit = searchHits[activeHitIndex] ?? searchHits[0];
                if (hit) jumpToHit(hit);
              }
            }}
            placeholder={
              isEn
                ? "Search settings, permissions, shortcuts, or archive… (/)"
                : "搜索设置项、权限、快捷键或归档策略… (/)"
            }
            aria-label={isEn ? "Search settings" : "搜索设置项"}
          />
          {searchQuery ? (
            <button
              type="button"
              className="preferences-search-clear"
              aria-label={isEn ? "Clear search" : "清空搜索"}
              onClick={() => {
                setSearchQuery("");
                searchInputRef.current?.focus();
              }}
            >
              ×
            </button>
          ) : (
            <kbd className="preferences-search-hint" aria-hidden="true">
              /
            </kbd>
          )}
        </div>

        {searchQuery.trim() && (
          <div
            className="preferences-search-results"
            role="listbox"
            aria-label={isEn ? "Settings search results" : "设置搜索结果"}
          >
            {searchHits.length > 0 ? (
              searchHits.map((hit, idx) => (
                <button
                  type="button"
                  role="option"
                  aria-selected={idx === activeHitIndex}
                  key={hit.id}
                  className={`preferences-search-hit ${idx === activeHitIndex ? "active" : ""}`}
                  onMouseEnter={() => setActiveHitIndex(idx)}
                  onClick={() => jumpToHit(hit)}
                >
                  <div className="preferences-hit-copy">
                    <span className="preferences-hit-title">
                      {isEn ? hit.titleEn : hit.titleZh}
                    </span>
                    <span className="preferences-hit-sub">
                      {isEn ? hit.subEn : hit.subZh}
                    </span>
                  </div>
                  <span className="preferences-hit-badge">
                    {sectionDisplayName(hit.section, isEn)}
                  </span>
                </button>
              ))
            ) : (
              <div className="preferences-search-empty">
                {isEn
                  ? `No settings found for “${searchQuery.trim()}”.`
                  : `未找到与「${searchQuery.trim()}」相关的设置项。`}
              </div>
            )}
          </div>
        )}
      </div>

      <div className={`preferences-content section-${section}`} key={section}>
        {section === "appearance" ? (
          <AppearancePane isMac={isMac} gridControl={gridControl} />
        ) : section === "shortcuts" && !hasCustomChildren ? (
          <ShortcutsPane
            isEn={isEn}
            isMac={isMac}
            singleKeyEnabled={effectiveSingleKey}
            showBetaShortcuts={showBetaShortcuts}
            onToggleSingleKey={handleToggleSingleKey}
            onRunSuggestedAction={onRunSuggestedAction}
            onSection={onSection}
            onClose={onClose}
          />
        ) : (
          children
        )}
      </div>
      {toast}
    </dialog>
  );
}
