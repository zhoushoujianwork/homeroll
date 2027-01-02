import type { CopyTrace } from "./api";
import { localLiveReplica } from "./mediaKind.ts";

export const hoverDelay = 165;
let current: AbortController | undefined;

// One pending lookup or playing preview across the entire grid, including recycled tiles.
export function scheduleLiveHover(
  companionID: string,
  copies: (id: string, signal: AbortSignal) => Promise<CopyTrace>,
  play: (replicaID: string) => void,
) {
  current?.abort();
  const controller = new AbortController();
  current = controller;
  const { signal } = controller;
  const timer = setTimeout(async () => {
    try {
      const trace = await copies(companionID, signal);
      if (signal.aborted) return;
      const replica = localLiveReplica(companionID, trace);
      if (replica) play(replica);
      else controller.abort();
    } catch {
      // Hover is optional. Keep the still visible and reserve errors for explicit playback.
      controller.abort();
    }
  }, hoverDelay);
  signal.addEventListener("abort", () => {
    clearTimeout(timer);
    if (current === controller) current = undefined;
  }, { once: true });
  return controller;
}

// Keep the still underneath until a decoded frame actually reaches the compositor.
export function reveal(video: HTMLVideoElement, signal: AbortSignal) {
  const show = () => {
    if (!signal.aborted) video.classList.add("is-playing");
  };
  if (typeof video.requestVideoFrameCallback === "function") {
    const id = video.requestVideoFrameCallback(show);
    signal.addEventListener("abort", () => video.cancelVideoFrameCallback(id), { once: true });
  } else {
    video.addEventListener("playing", show, { signal, once: true });
  }
}
