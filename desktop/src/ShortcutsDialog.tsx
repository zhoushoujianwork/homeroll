import { windowDragProps } from "./windowDrag";
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { getAppearance, subscribeAppearance } from "./appearance";
import {
  CHROME_SHORTCUT_DOCS,
  SUGGESTED_SHORTCUT_ACTIONS,
  formatShortcutForPlatform,
  isMacPlatform,
  loadSingleKeyShortcutsEnabled,
  saveSingleKeyShortcutsEnabled,
  type ShortcutDocItem,
  type ShortcutGroup,
  type SuggestedShortcutActionId,
} from "./shortcuts";
import "./settings.css";

export interface ShortcutsDialogProps {
  open: boolean;
  onClose: () => void;
  singleKeyEnabled?: boolean;
  showBetaShortcuts?: boolean;
  onToggleSingleKey?: (next: boolean) => void;
  onRunSuggestedAction?: (actionId: SuggestedShortcutActionId) => void;
  onOpenShortcutSettings?: () => void;
}

const GROUP_ORDER: ShortcutGroup[] = [
  "导航（Google / Chrome 风格）",
  "搜索与浏览",
  "照片灯箱",
  "窗口与弹窗",
];

function useIsEnglish(): boolean {
  const [en, setEn] = useState(() => getAppearance().locale === "en");
  useEffect(() => subscribeAppearance(() => setEn(getAppearance().locale === "en")), []);
  return en;
}

export function KeycapCombo({
  tokens,
  chord = false,
  isMac = isMacPlatform(),
}: {
  tokens: string[];
  chord?: boolean;
  isMac?: boolean;
}) {
  return (
    <span className="kbd-combo">
      {tokens.map((token, idx) => {
        if (token === "→") {
          return (
            <span className="kbd-then" key={`sep-${idx}`} aria-hidden="true">
              →
            </span>
          );
        }
        if (token === "|") {
          return (
            <span className="kbd-or" key={`or-${idx}`} aria-hidden="true">
              /
            </span>
          );
        }
        const rendered = formatShortcutForPlatform(token, isMac);
        return (
          <span className="kbd-unit" key={`${token}-${idx}`}>
            {chord && idx > 0 && tokens[idx - 1] !== "→" && (
              <span className="kbd-then" aria-hidden="true">
                →
              </span>
            )}
            <kbd className="kbd-key">{rendered}</kbd>
          </span>
        );
      })}
    </span>
  );
}

export function ShortcutsDialog({
  open,
  onClose,
  singleKeyEnabled,
  showBetaShortcuts = false,
  onToggleSingleKey,
  onRunSuggestedAction,
  onOpenShortcutSettings,
}: ShortcutsDialogProps) {
  const isEn = useIsEnglish();
  const isMac = useMemo(() => isMacPlatform(), []);
  const dialogRef = useRef<HTMLDialogElement>(null);
  const searchRef = useRef<HTMLInputElement>(null);
  const pressedBackdrop = useRef(false);
  const [query, setQuery] = useState("");
  const [localSingleKey, setLocalSingleKey] = useState<boolean>(() =>
    loadSingleKeyShortcutsEnabled()
  );

  const effectiveSingleKey = singleKeyEnabled ?? localSingleKey;
  const queryRef = useRef(query);
  queryRef.current = query;

  useLayoutEffect(() => {
    const element = dialogRef.current;
    if (!open || !element) return;
    if (!element.open) {
      element.showModal();
    }
    searchRef.current?.focus({ preventScroll: true });
    return () => {
      if (element.open) element.close();
    };
  }, [open]);

  useEffect(() => {
    if (!open) {
      setQuery("");
    }
  }, [open]);

  useEffect(() => {
    const element = dialogRef.current;
    if (!open || !element) return;
    const onKeyDown = (e: KeyboardEvent) => {
      const target = e.target as HTMLElement | null;
      const inInput = Boolean(
        target &&
          (target.tagName === "INPUT" ||
            target.tagName === "TEXTAREA" ||
            target.tagName === "SELECT")
      );
      const mod = e.metaKey || e.ctrlKey;
      const k = e.key.toLowerCase();
      if (e.key === "Escape") {
        e.preventDefault();
        e.stopPropagation();
        if (queryRef.current.trim()) {
          setQuery("");
          searchRef.current?.focus();
        } else {
          onClose();
        }
        return;
      }
      if (mod && !e.altKey && !e.shiftKey && k === "w") {
        e.preventDefault();
        e.stopPropagation();
        onClose();
        return;
      }
      if ((mod && k === "f") || (!mod && !inInput && e.key === "/")) {
        e.preventDefault();
        e.stopPropagation();
        searchRef.current?.focus();
        searchRef.current?.select();
      }
    };
    element.addEventListener("keydown", onKeyDown);
    return () => element.removeEventListener("keydown", onKeyDown);
  }, [open, onClose]);

  const normalizedQuery = query.trim().toLowerCase();

  const filteredSuggested = useMemo(() => {
    return SUGGESTED_SHORTCUT_ACTIONS.filter((item) => {
      if (item.beta && !showBetaShortcuts) return false;
      if (!normalizedQuery) return true;
      const hay = [
        item.title,
        item.titleEn,
        item.subtitle,
        item.subtitleEn,
        item.keys.join(" "),
        formatShortcutForPlatform(item.keys.join(" "), isMac),
      ]
        .join(" ")
        .toLowerCase();
      return hay.includes(normalizedQuery);
    });
  }, [normalizedQuery, isMac, showBetaShortcuts]);

  const groupedDocs = useMemo(() => {
    const matches = CHROME_SHORTCUT_DOCS.filter((item) => {
      if (item.beta && !showBetaShortcuts) return false;
      if (!normalizedQuery) return true;
      const hay = [
        item.label,
        item.labelEn,
        item.group,
        item.groupEn,
        item.keys,
        formatShortcutForPlatform(item.keys, isMac),
        ...(item.keywords ?? []),
      ]
        .join(" ")
        .toLowerCase();
      return hay.includes(normalizedQuery);
    });

    const result: Array<{ group: ShortcutGroup; groupEn: string; items: ShortcutDocItem[] }> = [];
    for (const group of GROUP_ORDER) {
      const items = matches.filter((m) => m.group === group);
      if (items.length > 0) {
        result.push({ group, groupEn: items[0].groupEn, items });
      }
    }
    return result;
  }, [normalizedQuery, isMac, showBetaShortcuts]);

  if (!open) return null;

  const handleToggleSingleKey = () => {
    const next = !effectiveSingleKey;
    if (singleKeyEnabled === undefined) {
      setLocalSingleKey(next);
      saveSingleKeyShortcutsEnabled(next);
    }
    onToggleSingleKey?.(next);
  };

  const handleRunAction = (actionId: SuggestedShortcutActionId) => {
    onRunSuggestedAction?.(actionId);
    onClose();
  };

  const hasAnyResults = filteredSuggested.length > 0 || groupedDocs.length > 0;

  return (
    <dialog
      ref={dialogRef}
      className="shortcuts-dialog"
      aria-labelledby="shortcuts-dialog-title"
      onCancel={(event) => {
        event.preventDefault();
        if (query.trim()) {
          setQuery("");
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
      <header className="shortcuts-dialog-head" {...windowDragProps}>
        <div className="shortcuts-dialog-title-wrap">
          <h2 id="shortcuts-dialog-title">
            {isEn ? "Keyboard Shortcuts & Suggested Actions" : "快捷键与推荐快捷操作"}
          </h2>
          <span className="shortcuts-platform-badge">
            {isMac ? "macOS" : "Windows / Linux"}
          </span>
        </div>
        <button
          type="button"
          className="sheet-close"
          aria-label={isEn ? "Close keyboard shortcuts" : "关闭快捷键速查表"}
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

      <div className="shortcuts-search-bar">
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
            ref={searchRef}
            type="search"
            className="preferences-search-input"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder={isEn ? "Search shortcuts or actions…" : "搜索快捷键或操作…"}
            aria-label={isEn ? "Search shortcuts or actions" : "搜索快捷键或操作"}
          />
          {query && (
            <button
              type="button"
              className="preferences-search-clear"
              aria-label={isEn ? "Clear search" : "清空搜索"}
              onClick={() => {
                setQuery("");
                searchRef.current?.focus();
              }}
            >
              ×
            </button>
          )}
        </div>
      </div>

      <div className="shortcuts-dialog-body">
        {filteredSuggested.length > 0 && (
          <section className="shortcuts-section-block">
            <div className="shortcuts-section-head">
              <h3>{isEn ? "Suggested Actions" : "推荐快捷操作"}</h3>
              <span className="shortcuts-section-sub">
                {isEn ? "Click to run immediately" : "点击卡片立即执行"}
              </span>
            </div>
            <div className="suggested-actions-grid">
              {filteredSuggested.map((action) => {
                const dimmed = Boolean(action.singleKey && !effectiveSingleKey);
                return (
                  <button
                    type="button"
                    key={action.id}
                    className={`suggested-action-card ${dimmed ? "is-single-off" : ""}`}
                    onClick={() => handleRunAction(action.actionId)}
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
          </section>
        )}

        {groupedDocs.length > 0 && (
          <div className="shortcuts-groups-grid">
            {groupedDocs.map((group) => (
              <section className="shortcuts-group-card" key={group.group}>
                <h3 className="shortcuts-group-title">
                  {isEn ? group.groupEn : group.group}
                </h3>
                <div className="shortcuts-group-list">
                  {group.items.map((item) => {
                    const dimmed = Boolean(item.singleKey && !effectiveSingleKey);
                    return (
                      <div
                        className={`shortcut-row ${dimmed ? "is-dimmed" : ""}`}
                        key={item.id}
                        title={
                          dimmed
                            ? isEn
                              ? "Single-key shortcuts are currently turned off"
                              : "当前已关闭单键快捷操作"
                            : undefined
                        }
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
              </section>
            ))}
          </div>
        )}

        {!hasAnyResults && (
          <div className="shortcuts-empty">
            {isEn
              ? `No shortcuts matching “${query.trim()}”.`
              : `未找到与「${query.trim()}」匹配的快捷键或操作。`}
          </div>
        )}
      </div>

      <footer className="shortcuts-footer">
        <label className="shortcuts-footer-toggle">
          <input
            type="checkbox"
            checked={effectiveSingleKey}
            onChange={handleToggleSingleKey}
          />
          <span className="shortcuts-toggle-track" aria-hidden="true" />
          <span className="shortcuts-toggle-label">
            {isEn
              ? "Single-key shortcuts (/, G+key, J/K, I)"
              : "单键快捷操作（/、G+键、J/K、I）"}
          </span>
        </label>
        {onOpenShortcutSettings && (
          <button
            type="button"
            className="shortcuts-footer-link"
            onClick={() => {
              onClose();
              onOpenShortcutSettings();
            }}
          >
            {isEn ? "Shortcut Settings…" : "快捷键设置…"}
          </button>
        )}
      </footer>
    </dialog>
  );
}
