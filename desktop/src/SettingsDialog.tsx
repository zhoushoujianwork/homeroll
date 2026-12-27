import { useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { getAppearance, setAppearance, type Appearance } from "./appearance";
import { tr } from "./i18n";
import { IconSettings, IconShield, IconSync } from "./icons";
import "./settings.css";

function AppearanceIcon() {
  return (
    <svg width="16" height="16" viewBox="0 0 20 20" aria-hidden="true" fill="none">
      <circle cx="10" cy="10" r="8" stroke="currentColor" strokeWidth="1.6" />
      <path fill="currentColor" d="M10 2a8 8 0 0 1 0 16Z" />
    </svg>
  );
}

const sections = [
  ["appearance", "外观", AppearanceIcon],
  ["general", "通用", IconSettings],
  ["permissions", "权限", IconShield],
  ["updates", "软件更新", IconSync],
] as const;
export type SettingsSection = (typeof sections)[number][0];

const themes = [["light", "浅色"], ["dark", "深色"], ["system", "跟随系统"]] as const;

function AppearancePane() {
  const { language, theme } = getAppearance();
  const [failed, setFailed] = useState(false);
  function change(patch: Partial<Appearance>) {
    setFailed(!setAppearance(patch));
  }

  return (
    <section className="appearance-pane">
      <label className="language-choice">
        <span>{tr("界面语言")}</span>
        <select
          className="apple-input"
          value={language}
          onChange={e => change({ language: e.target.value as Appearance["language"] })}
        >
          <option value="system">{tr("跟随系统")}</option>
          <option lang="zh-CN" value="zh-CN">简体中文</option>
          <option lang="en" value="en">English</option>
        </select>
      </label>
      <fieldset className="theme-choices">
        <legend>{tr("主题")}</legend>
        <div className="theme-options">
          {themes.map(([value, label]) => (
            <label className="theme-choice" key={value}>
              <input type="radio" name="theme" value={value} checked={theme === value}
                onChange={() => change({ theme: value })} />
              <span className={`theme-sample sample-${value}`} aria-hidden="true">
                <span className="sample-window">
                  <span className="sample-sidebar" />
                  <span className="sample-grid"><i /><i /><i /></span>
                </span>
              </span>
              <span className="theme-name">{tr(label)}</span>
            </label>
          ))}
        </div>
      </fieldset>
      {failed && <div className="sheet-error" role="alert">{tr("无法保存偏好设置，更改仅在本次使用期间生效。")}</div>}
    </section>
  );
}

interface Props {
  section: SettingsSection;
  onSection: (section: SettingsSection) => void;
  onClose: () => void;
  children: ReactNode;
  toast: ReactNode;
}

export function SettingsDialog({ section, onSection, onClose, children, toast }: Props) {
  const dialog = useRef<HTMLDialogElement>(null);
  const pressedBackdrop = useRef(false);

  useLayoutEffect(() => {
    const element = dialog.current!;
    element.showModal();
    element.querySelector<HTMLButtonElement>('[aria-pressed="true"]')?.focus({ preventScroll: true });
    return () => element.close();
  }, []);

  return (
    <dialog
      ref={dialog}
      className="preferences"
      aria-labelledby="settings-title"
      onCancel={event => { event.preventDefault(); onClose(); }}
      onPointerDown={e => { pressedBackdrop.current = e.target === e.currentTarget; }}
      onClick={e => {
        if (pressedBackdrop.current && e.target === e.currentTarget) onClose();
        pressedBackdrop.current = false;
      }}
    >
      <header className="preferences-bar">
        <h2 id="settings-title">{tr("设置")}</h2>
        <nav aria-label={tr("设置")}>
          {sections.map(([id, label, Icon]) => (
            <button type="button" key={id} aria-pressed={section === id} onClick={() => onSection(id)}>
              <Icon />{tr(label)}
            </button>
          ))}
        </nav>
        <button type="button" aria-label={tr("关闭设置")} className="sheet-close" onClick={onClose}>
          <svg width="12" height="12" viewBox="0 0 12 12" stroke="currentColor" strokeWidth="1.4" strokeLinecap="round" aria-hidden="true">
            <path d="m2 2 8 8M10 2l-8 8" />
          </svg>
        </button>
      </header>
      <div className={`preferences-content section-${section}`} key={section}>
        {section === "appearance" ? <AppearancePane /> : children}
      </div>
      {toast}
    </dialog>
  );
}
