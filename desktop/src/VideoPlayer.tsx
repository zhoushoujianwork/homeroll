import { useEffect, useRef, useState } from "react";
import { getAppearance } from "./appearance";
import { playbackTime, seekTarget } from "./videoPlayback";
import "./videoPlayer.css";

type Props = { src: string; poster?: string; onError: () => void };

export function VideoPlayer(props: Props) {
  return <Playback key={props.src} {...props} />;
}

function SkipIcon({ forward }: { forward?: boolean }) {
  return (
    <svg viewBox="0 0 24 24" aria-hidden="true">
      <path transform={forward ? "translate(24 0) scale(-1 1)" : undefined}
        d="M8 2 4.5 5.5 8 9M5 5.5A9.2 9.2 0 1 1 3 14" />
      <path d="M7 12l1.7-1v5.5M13.8 11a1.7 1.7 0 0 1 1.7 1.7v2.1a1.7 1.7 0 0 1-3.4 0v-2.1a1.7 1.7 0 0 1 1.7-1.7Z" />
    </svg>
  );
}

function Playback({ src, poster, onError }: Props) {
  const video = useRef<HTMLVideoElement>(null);
  const timer = useRef<number | undefined>(undefined);
  const [ready, setReady] = useState(false);
  const [playing, setPlaying] = useState(false);
  const [idle, setIdle] = useState(false);
  const [duration, setDuration] = useState(NaN);
  const [elapsed, setElapsed] = useState(0);
  const [volume, setVolume] = useState(1);
  const [muted, setMuted] = useState(false);
  const [speed, setSpeed] = useState(1);
  const en = getAppearance().locale === "en";
  const silent = muted || volume === 0;
  const sound = silent ? (en ? "Unmute" : "取消静音") : (en ? "Mute" : "静音");
  const action = playing ? (en ? "Pause" : "暂停") : (en ? "Play" : "播放");
  const limit = seekTarget(duration, duration);
  const progress = limit ? elapsed / limit : 0;

  function wake() {
    setIdle(false);
    window.clearTimeout(timer.current);
    timer.current = window.setTimeout(() => setIdle(true), 2400);
  }

  function toggle() {
    const media = video.current;
    if (!media) return;
    if (media.paused) void media.play().catch(() => setPlaying(!media.paused));
    else media.pause();
    wake();
  }

  function seek(seconds: number) {
    const media = video.current;
    if (!media) return;
    const next = seekTarget(seconds, media.duration);
    if (next === null) return;
    media.currentTime = next;
    setElapsed(next);
  }

  useEffect(() => {
    const media = video.current!;
    media.src = src;
    setReady(CSS.supports("appearance", "none") && CSS.supports("selector(:has(*))"));
    function keydown(e: KeyboardEvent) {
      if (media.controls || e.defaultPrevented || e.isComposing || e.metaKey || e.ctrlKey || e.altKey ||
          (e.code !== "Space" && e.key !== " ")) return;
      if (e.target instanceof HTMLElement && (e.target.isContentEditable ||
          e.target.closest("input, textarea, select, button, summary, a, [role=button]"))) return;
      const modal = document.querySelector("dialog[open], [aria-modal=true]");
      if (media.closest("[inert]") || (modal && !modal.contains(media))) return;
      e.preventDefault();
      if (!e.repeat) toggle();
    }
    window.addEventListener("keydown", keydown);
    return () => {
      window.removeEventListener("keydown", keydown);
      window.clearTimeout(timer.current);
      media.pause();
      media.removeAttribute("src");
      media.load();
    };
  }, [src]);

  return (
    <div className="lightbox-video-wrap" onPointerMove={wake} onPointerDown={wake}>
      <video className="lightbox-video" ref={video} poster={poster} controls={!ready}
        autoPlay playsInline preload="metadata" disablePictureInPicture
        onError={onError} onClick={ready ? toggle : undefined}
        onPlay={() => { setPlaying(true); wake(); }}
        onPause={() => setPlaying(false)}
        onEnded={() => setPlaying(false)}
        onDurationChange={e => setDuration(e.currentTarget.duration)}
        onTimeUpdate={e => setElapsed(e.currentTarget.currentTime)}
        onRateChange={e => setSpeed(e.currentTarget.playbackRate)}
        onVolumeChange={e => {
          setVolume(e.currentTarget.volume);
          setMuted(e.currentTarget.muted);
        }} />
      {ready && <div className="movie-controls" data-hidden={idle && playing}
        role="group" aria-label={en ? "Playback controls" : "播放控制"}>
        <div className="movie-time">
          <span>{playbackTime(elapsed)}</span>
          <input type="range" min="0" max={limit ?? 1} step="any" disabled={!limit}
            aria-label={en ? "Position" : "播放进度"} aria-valuetext={playbackTime(elapsed)}
            value={elapsed} style={{ backgroundSize: Math.min(progress * 100, 100) + "% 3px, 100% 3px" }}
            onChange={e => seek(e.currentTarget.valueAsNumber)} />
          <span>{playbackTime(duration)}</span>
        </div>
        <div className="movie-buttons">
          <div>
            <button type="button" title={sound} aria-label={sound} onClick={() => {
              const media = video.current!;
              if (!media.volume) media.volume = 1;
              media.muted = !silent;
            }}>
              <svg viewBox="0 0 24 24" aria-hidden="true">
                <path d="M3 9h4l5-4v14l-5-4H3Z" />
                <path d={silent ? "m16 10 5 5m0-5-5 5" : "M16 9a5 5 0 0 1 0 6m3-9a9 9 0 0 1 0 12"} />
              </svg>
            </button>
            <input type="range" min="0" max="1" step="0.01" value={silent ? 0 : volume}
              aria-label={en ? "Volume" : "音量"} style={{ backgroundSize: (silent ? 0 : volume * 100) + "% 3px, 100% 3px" }}
              onChange={e => {
                const media = video.current!;
                media.volume = e.currentTarget.valueAsNumber;
                media.muted = false;
              }} />
          </div>
          <div>
            <button type="button" disabled={!limit} aria-label={en ? "Back 10 seconds" : "快退 10 秒"}
              onClick={() => seek(video.current!.currentTime - 10)}><SkipIcon /></button>
            <button type="button" className="movie-play" title={action} aria-label={action} onClick={toggle}>
              <svg viewBox="0 0 24 24" aria-hidden="true">
                <path fill="currentColor" d={playing ? "M6 4h4v16H6ZM14 4h4v16h-4Z" : "M6 4v16l13-8Z"} />
              </svg>
            </button>
            <button type="button" disabled={!limit} aria-label={en ? "Forward 10 seconds" : "快进 10 秒"}
              onClick={() => seek(video.current!.currentTime + 10)}><SkipIcon forward /></button>
          </div>
          <select aria-label={en ? "Playback speed" : "播放速度"} value={speed}
            onChange={e => { video.current!.playbackRate = Number(e.target.value); }}>
            {[0.5, 0.75, 1, 1.25, 1.5, 2].map(rate => <option key={rate} value={rate}>{rate}×</option>)}
          </select>
        </div>
      </div>}
    </div>
  );
}
