import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { api, type Member, type MobilePairingSession } from "./api";
import { tr } from "./i18n";
import { copyText, formatCountdown, qrSvgToDataUrl } from "./MobileCompanionPanel";
import { matchesMemberInvitation, pairingCloudFeedback } from "./mobileReceiver";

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
  | { state: "loading" | "disabled" | "unsupported" | "failed" | "unavailable" }
  | { state: "ready"; session: MobilePairingSession }
  | { state: "paired"; name: string; shared?: boolean };

interface Props {
  member: Member;
  refresh: () => Promise<void>;
  onClose: () => void;
}

export function MemberPairingDialog({ member, refresh, onClose }: Props) {
  const dialog = useRef<HTMLDialogElement>(null);
  const image = useRef<HTMLImageElement>(null);
  const [request, setRequest] = useState({ enable: false, shareCloud: false });
  const [review, setReview] = useState(false);
  const reviewButton = useRef<HTMLButtonElement>(null);
  const cancelButton = useRef<HTMLButtonElement>(null);
  const canShare = member.role === "member" || member.role === "owner";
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

  useLayoutEffect(() => {
    if (review) cancelButton.current?.focus();
    else reviewButton.current?.focus();
  }, [review]);

  useEffect(() => {
    let cancelled = false;
    async function start() {
      // Defer the side effect until after StrictMode's mount/cleanup probe.
      await Promise.resolve();
      if (cancelled) return;
      try {
        if (request.enable) await api.setMobileListener(true);
        if (cancelled) return;
        const next = await api.startMobilePairing(member.id, request.shareCloud);
        if (cancelled) return;
        setNow(Date.now());
        setInvite(matchesMemberInvitation(member.id, next, request.shareCloud)
          ? { state: "ready", session: next } : { state: "unsupported" });
        void refresh();
      } catch (error) {
        if (cancelled) return;
        const status = error instanceof Error && "status" in error ? error.status : undefined;
        setInvite({ state: status === 409 ? "disabled" : status === 422 ? "unavailable" : "failed" });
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
          setInvite({ state: "paired", name: status.paired_device_name, shared: status.paired_shared_cloud });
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

  function generate(enable = false, shareCloud = false) {
    setReview(false);
    setInvite({ state: "loading" });
    setRequest({ enable, shareCloud });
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
      onCancel={e => { e.preventDefault(); if (review) setReview(false); else onClose(); }}>
      <header>
        <div>
          <h2 id="invite-title">{tr("邀请「{0}」配对手机", member.name)}</h2>
          <span>{member.role === "viewer" ? tr("只读查看") : member.role === "owner" ? tr("家庭管理员") : tr("家庭成员")}</span>
        </div>
        <button className="apple-btn secondary" onClick={onClose}>{tr("关闭")}</button>
      </header>
      {session && review && canShare && !session.share_cloud ? (
        <section className="member-pairing-body">
          <strong>{tr("与「{0}」共享云端密钥？", member.name)}</strong>
          <p>{tr("任何拿到本次邀请并完成配对的人都能获得同一套 AK/SK。请只发给信任的家人。")}</p>
          <p>{tr("手机 App 不提供删除操作，但持有密钥的人可以在其他工具中使用它的全部云端权限。")}</p>
          <p>{tr("解除配对无法撤销密钥。要停止访问，需在云服务商处轮换密钥并更新其他设备。")}</p>
          <footer>
            <button ref={cancelButton} className="apple-btn secondary" onClick={() => setReview(false)}>{tr("取消")}</button>
            <button className="apple-btn primary" onClick={() => generate(false, true)}>{tr("生成共享密钥邀请")}</button>
          </footer>
        </section>
      ) : session && seconds > 0 ? (
        <section className="member-pairing-body">
          {qr && <img ref={image} width="244" height="244" src={qr} alt={session.share_cloud ? tr("共享云端密钥配对二维码") : tr("手机局域网配对二维码")} />}
          <span className={session.share_cloud ? "pill warn" : "pill info"}>
            {session.share_cloud ? tr("共享云端密钥 · 单次有效 · 剩余 {0}", formatCountdown(seconds))
              : tr("仅局域网 · 单次有效 · 剩余 {0}", formatCountdown(seconds))}
          </span>
          <p>{tr("请只分享给这位家人。连接同一 Wi-Fi，复制链接后打开 RollMori Mobile，或直接扫码。")}</p>
          <footer>
            {qr && <button className="apple-btn primary" onClick={() => void copyImage()}>
              {imageCopy?.id === session.session_id && imageCopy.ok ? tr("已复制二维码") : tr("复制二维码")}
            </button>}
            <button className="apple-btn secondary" onClick={() => void copyLink()}>
              {copy?.id === session.session_id && copy.ok ? tr("已复制链接") : tr("复制配对链接")}
            </button>
            <button className="apple-btn secondary" onClick={() => generate()}>
              {session.share_cloud ? tr("改为仅局域网") : tr("刷新二维码")}
            </button>
          </footer>
          {canShare && !session.share_cloud &&
            <button className="mini-btn" ref={reviewButton} onClick={() => setReview(true)}>{tr("同时共享云端密钥…")}</button>}
          {imageCopy?.id === session.session_id && !imageCopy.ok &&
            <p role="status">{tr("无法复制图片，请改用配对链接。")}</p>}
          {copy?.id === session.session_id && !copy.ok &&
            <input className="apple-input" aria-label={tr("复制配对链接")} readOnly value={session.uri}
              onFocus={e => e.currentTarget.select()} />}
        </section>
      ) : (
        <section className="member-pairing-body" role="status">
          {invite.state === "loading" ? tr("生成中…")
            : invite.state === "paired" ? <>
              <strong>{tr("已配对「{0}」", invite.name)}</strong>
              <p>{pairingCloudFeedback(request.shareCloud, invite.shared)}</p>
            </>
            : invite.state === "unavailable" ? tr("无法共享密钥。请检查成员是否有写入权限，并在电脑保存当前 HTTPS 云归档目标的密钥。")
            : invite.state === "unsupported" ? tr("当前核心服务未返回成员专属配对码，请更新 RollMori。")
            : invite.state === "disabled" ? tr("局域网接收已关闭。开启后即可为这位家人生成配对码。")
            : invite.state === "failed" ? tr("暂时无法生成配对码，请检查电脑的局域网连接并重试。")
            : tr("二维码已过期")}
          {invite.state === "disabled" &&
            <button className="apple-btn primary" onClick={() => generate(true)}>{tr("开启接收并生成二维码")}</button>}
          {request.shareCloud && (invite.state === "unavailable" || invite.state === "failed" || invite.state === "unsupported" || session) &&
            <button className="apple-btn secondary" onClick={() => generate()}>{tr("改为仅局域网")}</button>}
          {!request.shareCloud && (invite.state === "failed" || session) &&
            <button className="apple-btn primary" onClick={() => generate()}>{session ? tr("刷新二维码") : tr("重试")}</button>}
        </section>
      )}
    </dialog>
  );
}
