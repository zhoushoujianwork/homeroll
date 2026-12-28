export type FontCommand = "zoom_in" | "zoom_out" | "zoom_reset";
export const minFont = 80;
export const maxFont = 140;
const key = "homeroll_font_percent_v1";

function readPercent(raw: string | null) {
  const value = Number(raw);
  return value >= minFont && value <= maxFont && value % 10 === 0 ? value : 100;
}

function load() {
  try { return readPercent(window.localStorage.getItem(key)); }
  catch { return 100; }
}

let percent = load();
export const getFontPercent = () => percent;
const listeners = new Set<() => void>();

function apply(value: number) {
  percent = value;
  if (typeof document !== "undefined") {
    document.documentElement.style.fontSize = `${16 * value / 100}px`;
  }
  listeners.forEach(notify => notify());
}

function sync(event: StorageEvent) {
  if (event.key === key || event.key === null) apply(load());
}

export function subscribeFont(notify: () => void) {
  listeners.add(notify);
  window.addEventListener("storage", sync);
  return () => {
    listeners.delete(notify);
    if (!listeners.size) window.removeEventListener("storage", sync);
  };
}

export function changeFont(command: FontCommand) {
  const next = command === "zoom_reset" ? 100 : percent + (command === "zoom_in" ? 10 : -10);
  apply(Math.min(maxFont, Math.max(minFont, next)));
  try { window.localStorage.setItem(key, String(percent)); }
  catch { /* Restricted storage still permits session changes. */ }
}

apply(percent);
