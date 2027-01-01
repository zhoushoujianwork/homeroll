import { useEffect, useRef, useState, type ReactNode } from "react";
import { api, type Asset } from "./api";
import { tr } from "./i18n";
import { jpegCandidate, paperSize, verifiedPrint, type PrintDiscovery } from "./printing";
import "./printing.css";

const pageSize = 24;

export function PhotoPrinting({ active, query, thumb }: { active: boolean; query: string; thumb: (asset: Asset) => ReactNode }) {
  const [page, setPage] = useState(0);
  const [photos, setPhotos] = useState<Asset[]>([]);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState("");
  const [reload, setReload] = useState(0);
  const [photo, setPhoto] = useState<Asset>();
  const [discovery, setDiscovery] = useState<PrintDiscovery>();
  const [deviceId, setDeviceId] = useState("");
  const [media, setMedia] = useState("");
  const [busy, setBusy] = useState<"discover" | "preview" | "submit">();
  const [approval, setApproval] = useState<ReturnType<typeof verifiedPrint>>();
  const [error, setError] = useState("");
  const [job, setJob] = useState("");
  const controller = useRef<AbortController | null>(null);
  const device = discovery?.devices.find(d => d.id === deviceId);
  const selection = { device_id: deviceId, asset_id: photo?.id || "", media };

  useEffect(() => {
    setPage(0);
    setPhoto(undefined);
    setApproval(undefined);
    if (controller.current && busy !== "submit") controller.current.abort();
  }, [active, query]);

  useEffect(() => {
    if (!active) return;
    const abort = new AbortController();
    setLoading(true);
    setLoadError("");
    const timer = setTimeout(async () => {
      try {
        const filter = new URLSearchParams({ q: query.trim(), media_type: "photo" });
        const result = await api.exploreAssets(filter.toString(), page * pageSize, pageSize + 1, abort.signal);
        if (!abort.signal.aborted) setPhotos(result.assets ?? []);
      } catch (e) {
        if (!abort.signal.aborted) setLoadError(String(e));
      } finally {
        if (!abort.signal.aborted) setLoading(false);
      }
    }, 200);
    return () => { clearTimeout(timer); abort.abort(); };
  }, [active, query, page, reload]);

  useEffect(() => () => controller.current?.abort(), []);

  useEffect(() => {
    if (!approval) return;
    const timer = setTimeout(() => {
      setApproval(undefined);
      setError(tr("确认已过期，请重新核验。"));
    }, Math.max(0, approval.expires - Date.now()));
    return () => clearTimeout(timer);
  }, [approval]);

  function reset() {
    setApproval(undefined);
    setError("");
    setJob("");
  }

  async function act(action: "discover" | "preview" | "submit") {
    if (controller.current) return;
    const abort = new AbortController();
    controller.current = abort;
    setBusy(action);
    reset();
    try {
      if (action === "discover") {
        setDiscovery(undefined);
        setDeviceId("");
        setMedia("");
        const found = await api.discoverPrinters(abort.signal);
        if (!abort.signal.aborted) setDiscovery(found);
      } else if (action === "preview") {
        const preview = await api.previewPrint(selection, abort.signal);
        if (!abort.signal.aborted) setApproval(verifiedPrint(selection, preview));
      } else {
        const body = approval?.consume(selection);
        if (!body) {
          setError(tr("确认已过期，请重新核验。"));
          return;
        }
        const result = await api.submitPrint(body);
        setJob(result.job_id);
      }
    } catch (e) {
      if (!abort.signal.aborted) setError(action === "submit"
        ? tr("请先查看打印机任务，避免重复打印。{0}", String(e)) : String(e));
    } finally {
      controller.current = null;
      setBusy(undefined);
    }
  }

  if (!active) return null;
  return <section className="photo-print" aria-busy={loading} aria-label={tr("照片打印")}>
    <div className="print-photos">
      <h2>{tr("选择照片")}</h2>
      <p>{tr("选择本机可核验的 JPEG 原件（最大 64 MiB）。")}</p>
      {loading ? <p role="status">{tr("正在读取照片…")}</p> : loadError ? <div role="alert">
        {loadError} <button className="apple-btn secondary" onClick={() => setReload(n => n + 1)}>{tr("重试")}</button>
      </div> : <>
        <div className="print-list" role="radiogroup" aria-label={tr("选择照片")} key={page}>
          {photos.slice(0, pageSize).map(asset => {
            const selectable = jpegCandidate(asset);
            return <label key={asset.id} aria-disabled={!selectable} title={asset.original_name}>
              <input type="radio" name="printing-photo" checked={photo?.id === asset.id}
                disabled={!selectable || !!busy || !!approval}
                onChange={() => { setPhoto(asset); reset(); }} />
              <span className="print-tile">{thumb(asset)}</span>
              <span>{asset.original_name || asset.id}{!selectable && <small>{tr("非 JPEG 文件")}</small>}</span>
            </label>;
          })}
          {!photos.length && <p>{tr("未找到照片。请更换搜索词或先添加数据源。")}</p>}
        </div>
        <div className="print-pages">
          <button className="apple-btn secondary" disabled={!page || !!busy || !!approval} onClick={() => { setPage(page - 1); setPhoto(undefined); reset(); }}>{tr("上一页")}</button>
          <span>{tr("第 {0} 页", page + 1)}</span>
          <button className="apple-btn secondary" disabled={photos.length <= pageSize || !!busy || !!approval} onClick={() => { setPage(page + 1); setPhoto(undefined); reset(); }}>{tr("下一页")}</button>
        </div>
      </>}
    </div>
    <div className="print-settings">
      <div className="print-preview" key={photo?.id}>{photo ? thumb(photo) : tr("选择照片以预览")}</div>
      {photo && <strong>{photo.original_name || photo.id}</strong>}
      <div className="print-actions">
        <h3>{tr("打印机")}</h3>
        <button className="apple-btn secondary" disabled={!!busy || !!approval} onClick={() => act("discover")}>
          {busy === "discover" ? tr("正在查找…") : tr("查找打印机")}
        </button>
      </div>
      {discovery?.plugins.map(p => <small key={p.id}>{tr("设备插件 · {0}", p.name)}{p.error && " · " + p.error}</small>)}
      {discovery?.devices.length ? <>
        <select aria-label={tr("打印机")} disabled={!!busy || !!approval}
          value={deviceId} onChange={e => { setDeviceId(e.target.value); setMedia(""); reset(); }}>
          <option value="">{tr("选择打印机")}</option>
          {discovery.devices.map(d => <option key={d.id} value={d.id}>{d.name} · {d.id.slice(-6)}</option>)}
        </select>
        <select aria-label={tr("相纸尺寸")} disabled={!device || !!busy || !!approval}
          value={media} onChange={e => { setMedia(e.target.value); reset(); }}>
          <option value="">{tr("选择已装入的相纸")}</option>
          {device?.media.map(m => <option key={m} value={m} title={m}>{paperSize(m)}</option>)}
        </select>
      </> : <>
        {discovery && <strong>{tr("未发现兼容的打印机")}</strong>}
        <p>{tr("请将打印机与电脑接入同一局域网。CP1500 请在 Wi-Fi 设置中选择“连接设置 → 其他 → 通过无线路由器”。")}</p>
      </>}
      {approval ? <>
        <strong>{device?.name} · {paperSize(media)}</strong>
        <p role="status">{tr("已核验原图。确认后会复查设备，发送可能含位置信息的原图并使用 1 张相纸。实际裁切可能不同。")}</p>
        <div className="print-actions">
          <button className="apple-btn secondary" autoFocus onClick={reset}>{tr("取消")}</button>
          <button className="apple-btn primary" onClick={() => act("submit")}>{tr("确认打印 1 张")}</button>
        </div>
      </> : job ? <p role="status">{tr("任务 {0} 已提交，请在打印机上查看结果。", job)}</p> :
        <button className="apple-btn primary" disabled={!photo || !device || !media || !!busy} onClick={() => act("preview")}>
          {busy === "preview" ? tr("正在核验…") : busy === "submit" ? tr("正在提交…") : tr("核验照片和设备")}
        </button>}
      {error && <p className="print-error" role="alert">{error}</p>}
    </div>
  </section>;
}
