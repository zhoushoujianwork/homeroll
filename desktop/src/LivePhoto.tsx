import { useEffect, useRef, useState } from "react";
import { api } from "./api";
import { tr } from "./i18n";
import { localLiveReplica } from "./mediaKind";
import { scheduleLiveHover } from "./liveHover";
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

    const enter = (event: PointerEvent) => {
      const motion = matchMedia("(prefers-reduced-motion: reduce)");
      if (event.pointerType === "touch" || event.buttons || motion.matches || document.hidden ||
          frame.closest(".selection-active, .is-selected, [inert]")) return;
      const controller = scheduleLiveHover(companionID, api.copies, replica => {
        if (!layer.isConnected || !frame.matches(":hover")) return stop();
        const clip = document.createElement("video");
        clip.className = "live-hover-video";
        clip.muted = true;
        clip.playsInline = true;
        clip.disablePictureInPicture = true;
        clip.addEventListener("playing", () => clip.classList.add("is-playing"), { signal });
        clip.addEventListener("ended", stop, { signal });
        clip.addEventListener("error", stop, { signal });
        signal.addEventListener("abort", () => {
          release(clip);
          clip.remove();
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
    };
  }, [companionID, disabled]);

  return <>
    {companionID && !disabled && <span ref={host} className="live-hover-host" aria-hidden="true" />}
    <span role="img" className="live-photo-badge" aria-label={tr("实况照片")}><LiveIcon /></span>
  </>;
}

function LiveClip({ src, fail, done }: { src: string; fail: () => void; done: () => void }) {
  const player = useRef<HTMLVideoElement>(null);
  useEffect(() => {
    const video = player.current;
    if (!video) return;
    video.src = src;
    return () => release(video);
  }, [src]);
  return <video className="lightbox-video live-photo-video" ref={player} controls autoPlay playsInline aria-label={tr("实况照片")} onError={fail} onEnded={done} />;
}

// Mount one instance per still + companion, so switching photos also cancels any pending lookup.
export function LivePhotoControls({ companionID }: { companionID: string }) {
  const [active, setActive] = useState(false);
  const [src, setSrc] = useState("");
  const [error, setError] = useState("");
  useEffect(() => {
    if (!active) return;
    const controller = new AbortController();
    const { signal } = controller;
    void api.copies(companionID, signal).then(trace => {
      if (signal.aborted) return;
      const replica = localLiveReplica(companionID, trace);
      if (replica) setSrc(api.mediaVideoURL(replica));
      else setError(tr("未找到可播放的本地实况视频。"));
    }).catch(() => {
      if (!signal.aborted) setError(tr("实况视频暂时无法播放。"));
    });
    return () => controller.abort();
  }, [active, companionID]);

  const close = () => {
    setSrc("");
    setError("");
    setActive(false);
  };

  return (
    <>
      {src && !error && <LiveClip src={src} done={close} fail={() => setError(tr("实况视频暂时无法播放。"))} />}
      <button type="button" className="live-photo-toggle" aria-pressed={active}
        onClick={active ? close : () => setActive(true)}>
        <LiveIcon />
        {active ? tr("切回照片") : tr("播放实况")}
      </button>
      {active && (!src || error) && <span className="live-photo-message" role="status">{error || tr("加载中...")}</span>}
    </>
  );
}
