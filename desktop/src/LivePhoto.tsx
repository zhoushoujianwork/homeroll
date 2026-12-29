import { useEffect, useRef, useState } from "react";
import { api } from "./api";
import { tr } from "./i18n";
import { localLiveReplica } from "./mediaKind";

function LiveIcon() {
  return (
    <svg viewBox="0 0 20 20" width="17" height="17" fill="none" stroke="currentColor" strokeWidth="1.4" aria-hidden>
      <circle cx="10" cy="10" r="8.7" strokeDasharray="1 2.04" />
      <circle cx="10" cy="10" r="6" />
      <circle cx="10" cy="10" r="2.9" />
    </svg>
  );
}

export function LivePhotoBadge() {
  return <span role="img" className="live-photo-badge" aria-label={tr("实况照片")}><LiveIcon /></span>;
}

function LiveClip({ src, fail }: { src: string; fail: () => void }) {
  const player = useRef<HTMLVideoElement>(null);
  useEffect(() => {
    const video = player.current;
    if (!video) return;
    video.src = src;
    return () => {
      video.pause();
      video.removeAttribute("src");
      video.load();
    };
  }, [src]);
  return <video className="lightbox-video live-photo-video" ref={player} controls autoPlay playsInline onError={fail} />;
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

  return (
    <>
      {src && !error && <LiveClip src={src} fail={() => setError(tr("实况视频暂时无法播放。"))} />}
      <button type="button" className="live-photo-toggle" onClick={() => {
        setSrc("");
        setError("");
        setActive(!active);
      }}>
        <LiveIcon />
        {active ? tr("切回照片") : tr("播放实况")}
      </button>
      {active && (!src || error) && <span className="live-photo-message" role="status">{error || tr("加载中...")}</span>}
    </>
  );
}
