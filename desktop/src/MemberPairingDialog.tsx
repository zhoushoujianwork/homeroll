import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { api, type Member, type MobilePairingSession } from "./api";
import { tr } from "./i18n";
import { copyText, formatCountdown, qrSvgToDataUrl } from "./MobileCompanionPanel";
import { matchesMemberInvitation } from "./mobileReceiver";

// WebKit requires clipboard.write in the original user gesture. Supply the
// PNG promise directly, without waiting for canvas encoding first.
function qrPNG(image: HTMLImageElement): Promise<Blob> {
  const canvas = document.createElement("canvas");
  canvas.width = canvas.height = 1024;
  const context = canvas.getContext("2d");
  if (!context || !image.complete || !image.naturalWidth) throw new Error("QR unavailable");
  context.imageSmoothingEnabled = false;
  context.drawImage(image, 0, 0, canvas.width, canvas.height);
  return new Promise((resolve, reject) =>
    canvas.toBlob(blob => blob ? resolve(blob) : reject(new Error("PNG unavailable")), "image/png"));
}

type Invitation =
  | { state: "loading" | "disabled" | "unsupported" | "failed" }
  | { state: "ready"; session: MobilePairingSession }
  | { state: "paired"; name: string };

interface Props {
  member: Member;
  refresh: () => Promise<void>;
  onClose: () => void;
}

export function MemberPairingDialog({ member, refresh, onClose }: Props) {
  const dialog = useRef<HTMLDialogElement>(null);
  const image = useRef<HTMLImageElement>(null);
  const [request, setRequest] = useState({ enable: false });
  const [invite, setInvite] = useState<Invitation>({ state: "loading" });
  const [copy, setCopy] = useState<{ id: string; ok: boolean }>();
  const [imageCopy, setImageCopy] = useState<{ id: string; ok: boolean }>();
  const [now, setNow] = useState(Date.now);
  const session = invite.state === "ready" ? invite.session : null;
  const qr = useMemo(() => qrSvgToDataUrl(session?.qr_svg || ""), [session]);
  const seconds = session ? Math.max(0, Math.ceil(session.expires_at - now / 1000)) : 0;

  useLayoutEffect(() => {
    const el = dialog.current!;
    el.showModal();
    return () => el.close();
  }, []);

  useEffect(() => {
    let cancelled = false;
    async function start() {
      // Defer the side effect until after StrictMode's mount/cleanup probe.
      await Promise.resolve();
      if (cancelled) return;
      try {
        if (request.enable) await api.setMobileListener(true);
        if (cancelled) return;
        const next = await api.startMobilePairing(member.id);
        if (cancelled) return;
        setNow(Date.now());
        setInvite(matchesMemberInvitation(member.id, next)
          ? { state: "ready", session: next } : { state: "unsupported" });
        void refresh();
      } catch (error) {
        if (cancelled) return;
        const disabled = error instanceof Error && "status" in error && error.status === 409;
        setInvite({ state: disabled ? "disabled" : "failed" });
      }
    }
    void start();
    return () => { cancelled = true; };
  }, [member.id, request, refresh]);

  useEffect(() => {
    if (!session) return;
    let cancelled = false;
    let timeout: number;
    const expires = session.expires_at * 1000;
    const clock = window.setInterval(() => {
      setNow(Date.now());
      if (Date.now() >= expires) clearInterval(clock);
    }, 1000);
    async function poll() {
      if (!session || cancelled) return;
      try {
        const status = await api.getMobileStatus(session.session_id);
        if (cancelled) return;
        if (status.paired_device_name) {
          setInvite({ state: "paired", name: status.paired_device_name });
          void refresh();
          return;
        }
        if (!status.running) {
          setInvite({ state: status.enabled ? "failed" : "disabled" });
          return;
        }
      } catch {
        // A transient status failure doesn't invalidate a code.
      }
      if (!cancelled && Date.now() < expires + 5000) timeout = window.setTimeout(poll, 1800);
    }
    timeout = window.setTimeout(poll, 1500);
    return () => { cancelled = true; clearTimeout(timeout); clearInterval(clock); };
  }, [session, refresh]);

  function generate(enable = false) {
    setInvite({ state: "loading" });
    setRequest({ enable });
  }

  async function copyImage() {
    if (!session || !image.current || session.expires_at * 1000 <= Date.now()) return;
    const id = session.session_id;
    try {
      await navigator.clipboard.write([new ClipboardItem({ "image/png": qrPNG(image.current) })]);
      setImageCopy({ id, ok: true });
    } catch {
      setImageCopy({ id, ok: false });
    }
  }

  async function copyLink() {
    if (!session || !dialog.current || session.expires_at * 1000 <= Date.now()) return;
    setCopy({ id: session.session_id, ok: await copyText(session.uri, dialog.current) });
  }

  return (
    <dialog className="phone-prompt member-pairing" ref={dialog} aria-labelledby="invite-title"
      onCancel={e => { e.preventDefault(); onClose(); }}>
      <header>
        <div>
          <h2 id="invite-title">{tr("邀请「{0}」配对手机", member.name)}</h2>
          <span>{member.role === "viewer" ? tr("只读查看") : member.role === "owner" ? tr("家庭管理员") : tr("家庭成员")}</span>
        </div>
        <button className="apple-btn secondary" onClick={onClose}>{tr("关闭")}</button>
      </header>
      {session && seconds > 0 ? (
        <section className="member-pairing-body">
          {qr && <img ref={image} width="244" height="244" src={qr} alt={tr("手机局域网配对二维码")} />}
          <span className="pill info">{tr("单次有效 · 剩余 {0}", formatCountdown(seconds))}</span>
          <p>{tr("请只分享给这位家人。连接同一 Wi-Fi，复制链接后打开 HomeRoll Mobile，或直接扫码。")}</p>
          <footer>
            {qr && <button className="apple-btn primary" onClick={() => void copyImage()}>
              {imageCopy?.id === session.session_id && imageCopy.ok ? tr("已复制二维码") : tr("复制二维码")}
            </button>}
            <button className="apple-btn secondary" onClick={() => void copyLink()}>
              {copy?.id === session.session_id && copy.ok ? tr("已复制链接") : tr("复制配对链接")}
            </button>
            <button className="apple-btn secondary" onClick={() => generate()}>{tr("刷新二维码")}</button>
          </footer>
          {imageCopy?.id === session.session_id && !imageCopy.ok &&
            <p role="status">{tr("无法复制图片，请改用配对链接。")}</p>}
          {copy?.id === session.session_id && !copy.ok &&
            <input className="apple-input" aria-label={tr("复制配对链接")} readOnly value={session.uri}
              onFocus={e => e.currentTarget.select()} />}
        </section>
      ) : (
        <section className="member-pairing-body" role="status">
          {invite.state === "loading" ? tr("生成中…")
            : invite.state === "paired" ? tr("已配对「{0}」", invite.name)
            : invite.state === "unsupported" ? tr("当前核心服务未返回成员专属配对码，请更新 HomeRoll。")
            : invite.state === "disabled" ? tr("局域网接收已关闭。开启后即可为这位家人生成配对码。")
            : invite.state === "failed" ? tr("暂时无法生成配对码，请检查电脑的局域网连接并重试。")
            : tr("二维码已过期")}
          {invite.state === "disabled" &&
            <button className="apple-btn primary" onClick={() => generate(true)}>{tr("开启接收并生成二维码")}</button>}
          {(invite.state === "failed" || session) &&
            <button className="apple-btn primary" onClick={() => generate()}>{session ? tr("刷新二维码") : tr("重试")}</button>}
        </section>
      )}
    </dialog>
  );
}
