import { useCallback, useEffect, useRef, useState } from "react";
import { api } from "./api";
import { getAppearance } from "./appearance";
import { tr } from "./i18n";
import { localLiveReplica } from "./mediaKind";
import { reveal, scheduleLiveHover } from "./liveHover";
import "./livePhoto.css";

function LiveIcon() {
  return (
    <svg viewBox="0 0 20 20" width="20" height="20" fill="none" stroke="currentColor" strokeWidth="1.4" strokeLinecap="round" aria-hidden>
      <circle cx="10" cy="10" r="8.7" strokeDasharray="0.35 2.69" />
      <circle cx="10" cy="10" r="6" />
      <circle cx="10" cy="10" r="2.9" />
    </svg>
  );
}

function release(video: HTMLVideoElement) {
  video.pause();
  video.removeAttribute("src");
  video.load();
}

export function LivePhotoBadge({ companionID, disabled }: { companionID?: string; disabled?: boolean }) {
  const host = useRef<HTMLSpanElement>(null);
  useEffect(() => {
    const layer = host.current;
    const frame = layer?.closest<HTMLElement>(".photo-frame");
    if (!layer || !frame || disabled || !companionID) return;
    let pending: AbortController | undefined;

    let clearFade: (() => void) | undefined;
    const enter = (event: PointerEvent) => {
      const motion = matchMedia("(prefers-reduced-motion: reduce)");
      if (event.pointerType === "touch" || event.buttons || motion.matches || document.hidden ||
          frame.closest(".selection-active, .is-selected, [inert]")) return;
      const controller = scheduleLiveHover(companionID, api.liveCopy, replica => {
        if (!layer.isConnected || !frame.matches(":hover")) return stop();
        const clip = document.createElement("video");
        clip.className = "live-hover-video";
        clip.muted = true;
        clip.playsInline = true;
        clip.disablePictureInPicture = true;
        reveal(clip, signal);
        clip.addEventListener("ended", stop, { signal });
        clip.addEventListener("error", stop, { signal });
        signal.addEventListener("abort", () => {
          clip.pause();
          const visible = clip.classList.contains("is-playing");
          clip.classList.remove("is-playing");
          const remove = () => {
            release(clip);
            clip.remove();
            clearFade = undefined;
          };
          if (!visible || motion.matches || document.hidden || !layer.isConnected) return remove();
          const fade = window.setTimeout(remove, 105);
          clearFade = () => { window.clearTimeout(fade); remove(); };
        }, { once: true });
        layer.append(clip);
        clip.src = api.mediaVideoURL(replica);
        void clip.play().catch(stop);
      });
      pending = controller;
      const { signal } = controller;
      const stop = () => controller.abort();
      frame.addEventListener("pointerleave", stop, { signal });
      frame.addEventListener("pointercancel", stop, { signal });
      window.addEventListener("pointerdown", stop, { signal, capture: true });
      window.addEventListener("keydown", stop, { signal, capture: true });
      window.addEventListener("scroll", stop, { signal, capture: true, passive: true });
      window.addEventListener("blur", stop, { signal });
      document.addEventListener("visibilitychange", stop, { signal });
      motion.addEventListener("change", stop, { signal });
    };

    frame.addEventListener("pointerenter", enter);
    return () => {
      frame.removeEventListener("pointerenter", enter);
      pending?.abort();
      clearFade?.();
    };
  }, [companionID, disabled]);

  return <>
    {companionID && !disabled && <span ref={host} className="live-hover-host" aria-hidden="true" />}
    <span role="img" className="live-photo-badge" aria-label={tr("实况照片")}><LiveIcon /></span>
  </>;
}

function LiveClip({ src, held, fail, done }: {
  src: string; held: boolean; fail: () => void; done: () => void;
}) {
  const player = useRef<HTMLVideoElement>(null);
  useEffect(() => {
    const video = player.current!;
    const controller = new AbortController();
    reveal(video, controller.signal);
    video.src = src;
    void video.play().catch(() => {
      if (controller.signal.aborted) return;
      // WebKit can reject audible playback after the asynchronous verification.
      video.muted = true;
      void video.play().catch(() => { if (!controller.signal.aborted) fail(); });
    });
    return () => {
      controller.abort();
      release(video);
    };
  }, [src, fail]);
  return <video className="lightbox-video live-photo-video" ref={player} controls={!held}
    muted={held} playsInline aria-label={tr("实况照片")} onError={fail} onEnded={done} />;
}

// Mount one instance per still + companion so a change cancels pending verification.
export function LivePhotoControls({ companionID }: { companionID: string }) {
  const [mode, setMode] = useState<"still" | "hold" | "play" | "ending">("still");
  const [src, setSrc] = useState("");
  const [error, setError] = useState("");
  const [waiting, setWaiting] = useState(false);
  const toggle = useRef<HTMLButtonElement>(null);
  const active = mode === "play" || mode === "hold";
  const close = useCallback(() => {
    setMode("still");
    setSrc("");
    setError("");
    setWaiting(false);
  }, []);
  const fail = useCallback(() => setError(tr("实况视频暂时无法播放。")), []);

  useEffect(() => {
    if (mode !== "ending") return;
    const timer = window.setTimeout(close, 115);
    return () => window.clearTimeout(timer);
  }, [mode, close]);

  useEffect(() => {
    if (!active) return;
    const controller = new AbortController();
    const { signal } = controller;
    const timer = window.setTimeout(() => setWaiting(true), 250);
    void api.liveCopy(companionID, signal).then(trace => {
      if (signal.aborted) return;
      const replica = localLiveReplica(companionID, trace);
      if (replica) setSrc(api.mediaVideoURL(replica));
      else setError(tr("未找到可播放的本地实况视频。"));
    }).catch(() => {
      if (!signal.aborted) fail();
    });
    return () => { controller.abort(); window.clearTimeout(timer); };
  }, [active, companionID, fail]);

  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    let holding = false;
    window.addEventListener("keydown", e => {
      const viewer = toggle.current?.closest(".photo-viewer");
      if (e.code !== "Space" || e.defaultPrevented || e.isComposing || e.metaKey || e.altKey ||
          e.ctrlKey || e.shiftKey || !viewer || !(e.target instanceof Element) || !viewer.contains(e.target) ||
          e.target.closest("input, textarea, select, button, summary, a, video, [contenteditable]")) return;
      e.preventDefault();
      if (!e.repeat && toggle.current?.getAttribute("aria-pressed") === "false") {
        holding = true;
        close();
        setMode("hold");
      }
    }, { signal });
    window.addEventListener("keyup", e => {
      if (e.code === "Space" && holding) {
        holding = false;
        close();
      }
    }, { signal, capture: true });
    window.addEventListener("blur", close, { signal });
    document.addEventListener("visibilitychange", close, { signal });
    return () => controller.abort();
  }, [close]);

  const en = getAppearance().locale === "en";
  const label = active ? tr("切回照片") : tr("播放实况");
  return <>
    {src && !error && <LiveClip src={src} held={mode !== "play"} done={() => setMode("ending")} fail={fail} />}
    <button type="button" className="live-photo-toggle" ref={toggle} aria-pressed={active}
      title={en ? "Hold Space for a silent preview" : "按住空格静音预览"}
      onClick={() => { if (active) close(); else { close(); setMode("play"); } }}>
      <LiveIcon />{label}
    </button>
    {active && (error || (!src && waiting)) && <span className="live-photo-message" role="status">
      {error || tr("加载中...")}
    </span>}
  </>;
}
