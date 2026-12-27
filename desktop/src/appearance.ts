export type Locale = "zh-CN" | "en";
export type Theme = "system" | "light" | "dark";
export type Appearance = { language: Locale | "system"; theme: Theme };

// Keep presentation preferences independent of photo, sync and credential settings.
export const appearanceKey = "homeroll_appearance_v1";
const defaults: Appearance = { language: "zh-CN", theme: "system" };

export function parseAppearance(raw: string | null): Appearance {
  try {
    const { language, theme } = JSON.parse(raw || "{}");
    return {
      language: language === "en" || language === "system" ? language : defaults.language,
      theme: theme === "dark" || theme === "light" ? theme : defaults.theme,
    };
  } catch {
    return { ...defaults };
  }
}

function read(): Appearance {
  try {
    return parseAppearance(window.localStorage.getItem(appearanceKey));
  } catch {
    return { ...defaults };
  }
}

export function resolveAppearance(value: Appearance, systemLanguage: string, dark: boolean) {
  const locale: Locale = value.language !== "system" ? value.language
    : /^zh(?:-|_|$)/i.test(systemLanguage) ? "zh-CN" : "en";
  const palette = value.theme === "system" ? dark ? "dark" : "light" : value.theme;
  return { ...value, locale, palette };
}

const media = typeof window !== "undefined" ? window.matchMedia("(prefers-color-scheme: dark)") : null;
function resolve(value: Appearance) {
  return resolveAppearance(value, typeof navigator === "undefined" ? "zh-CN" : navigator.language, !!media?.matches);
}

let current = resolve(read());
const listeners = new Set<() => void>();
export const getAppearance = () => current;

function apply() {
  if (typeof document === "undefined") return;
  document.documentElement.lang = current.locale;
  document.documentElement.dataset.theme = current.palette;
}

function refresh(value: Appearance) {
  const next = resolve(value);
  if (next.locale === current.locale && next.theme === current.theme &&
      next.palette === current.palette && next.language === current.language) return;
  current = next;
  apply();
  listeners.forEach(notify => notify());
}

export function setAppearance(patch: Partial<Appearance>): boolean {
  const { language, theme } = { ...current, ...patch };
  refresh({ language, theme });
  try {
    window.localStorage.setItem(appearanceKey, JSON.stringify({ language, theme }));
    return true;
  } catch {
    // Private or restricted storage still allows changes for this session.
    return false;
  }
}

function systemChanged() { refresh(current); }
function storageChanged(event: StorageEvent) {
  if (event.key === appearanceKey || event.key === null) refresh(parseAppearance(event.newValue));
}

export function subscribeAppearance(notify: () => void) {
  listeners.add(notify);
  if (listeners.size === 1) {
    media?.addEventListener("change", systemChanged);
    window.addEventListener("languagechange", systemChanged);
    window.addEventListener("storage", storageChanged);
    systemChanged();
  }
  return () => {
    listeners.delete(notify);
    if (!listeners.size) {
      media?.removeEventListener("change", systemChanged);
      window.removeEventListener("languagechange", systemChanged);
      window.removeEventListener("storage", storageChanged);
    }
  };
}

apply();
