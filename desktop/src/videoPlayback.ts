export function playbackTime(seconds: number): string {
  if (!Number.isFinite(seconds) || seconds < 0) return "–:––";
  const pad = (n: number) => String(n).padStart(2, "0");
  const minutes = Math.floor(seconds / 60);
  const prefix = minutes >= 60 ? Math.floor(minutes / 60) + ":" + pad(minutes % 60) : String(minutes);
  return prefix + ":" + pad(Math.floor(seconds % 60));
}

export function seekTarget(seconds: number, duration: number): number | null {
  if (!Number.isFinite(duration) || duration <= 0 || !Number.isFinite(seconds)) return null;
  return Math.min(duration, Math.max(0, seconds));
}
