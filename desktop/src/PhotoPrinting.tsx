import { useEffect, useRef, useState, useSyncExternalStore, type ReactNode } from "react";
import { api, type Asset } from "./api";
import { getAppearance, subscribeAppearance } from "./appearance";
import { tr } from "./i18n";
import { PrintStatusPanel } from "./PrintStatusPanel";
import { PrintControls } from "./PrintControls";
import { PrintPluginCatalog } from "./PrintPluginCatalog";
import {
  blankDesign,
  calibrationKey,
  jpegCandidate,
  mediaLabel,
  mergePluginCatalog,
  neutral,
  offlineMediaOptions,
  paperOptions,
  paperSize,
  photoDetails,
  pluginCapabilities,
  pluginText,
  verifiedPrint,
  type PrintDesign,
  type PrintDiscovery,
  type PrintPluginSpec,
} from "./printing";
import "./printing.css";

const pageSize = 24;

export function PhotoPrinting({ active, query, thumb }: { active: boolean; query: string; thumb: (asset: Asset) => ReactNode }) {
  const { locale } = useSyncExternalStore(subscribeAppearance, getAppearance);
  const [page, setPage] = useState(0);
  const [photos, setPhotos] = useState<Asset[]>([]);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState("");
  const [reload, setReload] = useState(0);
  const [photo, setPhoto] = useState<Asset>();
  const [catalog, setCatalog] = useState<PrintPluginSpec[]>([]);
  const [selectedPluginId, setSelectedPluginId] = useState("");
  const [discovery, setDiscovery] = useState<PrintDiscovery>();
  const [deviceId, setDeviceId] = useState("");
  const [media, setMedia] = useState(paperOptions[0]);
  const [design, setDesign] = useState(blankDesign);
  const [create, setCreate] = useState(true);
  const [draft, setDraft] = useState("");
  const [compare, setCompare] = useState(false);
  const [seen, setSeen] = useState("");
  const [choosing, setChoosing] = useState(true);
  const [proofError, setProofError] = useState(false);
  const [busy, setBusy] = useState<"discover" | "render" | "preview" | "submit">();
  const [approval, setApproval] = useState<ReturnType<typeof verifiedPrint>>();
  const [error, setError] = useState("");
  const [job, setJob] = useState<{ id: string; device: string }>();
  const controller = useRef<AbortController | null>(null);
  const plugins = mergePluginCatalog(catalog, discovery);
  const device = discovery?.devices.find(d => d.id === deviceId);
  const activePluginId = device?.plugin || selectedPluginId || (plugins.length === 1 ? plugins[0].id : undefined);
  const activeCapabilities = pluginCapabilities(plugins, activePluginId);
  const offlineMedia = offlineMediaOptions(plugins, selectedPluginId);
  const selection = { device_id: deviceId, asset_id: photo?.id || "", media, design: create ? design : undefined };
  const locked = !!busy || !!approval;
  const proof = approval?.image || draft;
  const showProof = !!proof && !compare;
  const storageKey = calibrationKey(device, media);
  const imageReady = !create || (approval?.image && seen === approval.image && !proofError);

  useEffect(() => {
    setPage(0);
    setPhoto(undefined);
    setChoosing(true);
    // Keep the last submission result visible when returning to this tab.
    resetProof();
    if (controller.current && busy !== "submit") controller.current.abort();
  }, [active, query]);

  useEffect(() => {
    if (!active) return;
    const abort = new AbortController();
    api.printPlugins(abort.signal).then(result => {
      if (!abort.signal.aborted) setCatalog(result.plugins ?? []);
    }).catch(() => {
      // Older Core servers may return 404 for /api/printing/plugins.
    });
    return () => abort.abort();
  }, [active]);

  useEffect(() => {
    if (device || !offlineMedia.length) return;
    if (!offlineMedia.some(item => item.id === media)) {
      const preferred = (offlineMedia.find(item => item.default) || offlineMedia[0]).id;
      setMedia(preferred);
    }
  }, [device, offlineMedia, media]);

  useEffect(() => {
    if (create && !activeCapabilities.creative_print && activeCapabilities.direct_print) {
      setCreate(false);
      resetProof();
    } else if (!create && !activeCapabilities.direct_print && activeCapabilities.creative_print) {
      setCreate(true);
      resetProof();
    }
  }, [create, activeCapabilities.creative_print, activeCapabilities.direct_print]);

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
      reset();
      setError(tr("确认已过期，请重新核验。"));
    }, Math.max(0, approval.expires - Date.now()));
    return () => clearTimeout(timer);
  }, [approval]);

  function reset() {
    setError("");
    setJob(undefined);
    resetProof();
  }

  function resetProof() {
    setApproval(undefined);
    setCompare(false);
    setProofError(false);
    setDraft("");
    setSeen("");
  }

  function patch(next: Partial<PrintDesign>) {
    setDesign(prev => ({ ...prev, ...next }));
    reset();
  }

  function target(id: string, paper: string) {
    // An offline design can be taken to a printer. Never carry device corrections to another target.
    if (storageKey && (id !== deviceId || paper !== media)) patch(neutral);
    setDeviceId(id);
    setMedia(paper);
    reset();
  }

  function selectPlugin(id: string) {
    setSelectedPluginId(id);
    if (!device) {
      const nextMedia = offlineMediaOptions(plugins, id);
      if (nextMedia.length && !nextMedia.some(item => item.id === media)) {
        const preferred = (nextMedia.find(item => item.default) || nextMedia[0]).id;
        target("", preferred);
      }
    }
  }

  function selectDevice(id: string) {
    if (id) {
      const nextDevice = discovery?.devices.find(d => d.id === id);
      if (nextDevice?.plugin) setSelectedPluginId(nextDevice.plugin);
      target(id, "");
    } else {
      const preferred = offlineMedia.some(item => item.id === media)
        ? media
        : (offlineMedia.find(item => item.default) || offlineMedia[0])?.id || paperOptions[0];
      target("", preferred);
    }
  }

  async function act(action: "discover" | "render" | "preview" | "submit") {
    if (controller.current || (action === "submit" && !imageReady)) return;
    const abort = new AbortController();
    controller.current = abort;
    setBusy(action);
    reset();
    try {
      if (action === "discover") {
        setDiscovery(undefined);
        const preferred = offlineMedia.some(item => item.id === media)
          ? media
          : (offlineMedia.find(item => item.default) || offlineMedia[0])?.id || paperOptions[0];
        target("", preferred);
        const found = await api.discoverPrinters(abort.signal);
        if (!abort.signal.aborted) setDiscovery(found);
      } else if (action === "render") {
        const result = await api.renderPrint({ asset_id: selection.asset_id, media, design }, abort.signal);
        if (!result.image?.startsWith("data:image/jpeg;base64,")) throw new Error(tr("未能生成效果图。"));
        if (!abort.signal.aborted) { setChoosing(false); setDraft(result.image); }
      } else if (action === "preview") {
        const preview = await api.previewPrint(selection, abort.signal);
        if (create && !preview.image?.startsWith("data:image/jpeg;base64,")) throw new Error(tr("未能生成效果图。"));
        if (!abort.signal.aborted) { setChoosing(false); setApproval(verifiedPrint(selection, preview)); }
      } else {
        const body = approval?.consume(selection);
        if (!body) {
          setError(tr("确认已过期，请重新核验。"));
          return;
        }
        const result = await api.submitPrint(body);
        setJob({ id: result.job_id, device: deviceId });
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
      {error && <p className="print-error" role="alert">{error}</p>}
      {choosing ? <>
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
                  disabled={!selectable || locked}
                  onChange={() => { setPhoto(asset); patch({ date: "" }); }} />
                <span className="print-tile">{thumb(asset)}</span>
                <span>{asset.original_name || asset.id}<small>{selectable ? photoDetails(asset) : tr("非 JPEG 文件")} · {asset.id.slice(-6)}</small></span>
              </label>;
            })}
            {!photos.length && <p>{tr("未找到照片。请更换搜索词或先添加数据源。")}</p>}
          </div>
          <div className="print-pages">
            <button className="apple-btn secondary" disabled={!page || locked} onClick={() => { setPage(page - 1); setPhoto(undefined); reset(); }}>{tr("上一页")}</button>
            <span>{tr("第 {0} 页", page + 1)}</span>
            <button className="apple-btn secondary" disabled={photos.length <= pageSize || locked} onClick={() => { setPage(page + 1); setPhoto(undefined); reset(); }}>{tr("下一页")}</button>
          </div>
        </>}
        {create && media
          ? <button className="apple-btn primary" disabled={!photo || locked} onClick={() => act("render")}>
            {busy === "render" ? tr("正在生成…") : tr("生成纸面预览")}</button>
          : <button className="apple-btn primary" disabled={!photo || locked} onClick={() => setChoosing(false)}>{tr("查看所选照片")}</button>}
      </> : <>
        <div className="print-actions">
          <h2>{approval ? tr("打印前确认") : showProof ? tr("纸面预览") : tr("原图缩略图")}</h2>
          {!approval && <button className="apple-btn secondary" disabled={!!busy} onClick={() => setChoosing(true)}>{tr("更换照片")}</button>}
        </div>
        <div className="print-preview">
          {showProof ? <img alt={tr("纸面预览")} src={proof}
            onLoad={() => setSeen(proof)} onError={() => setProofError(true)} /> : photo && thumb(photo)}
        </div>
        {photo && <div><strong>{photo.original_name || photo.id}</strong><small>{photoDetails(photo)} · {photo.id.slice(-6)}</small></div>}
        {proofError && <p role="alert">{tr("无法显示效果图，请重新生成。")}</p>}
        {!approval && create && <div className="print-actions">
          <button className="apple-btn secondary" disabled={!proof || !!busy} aria-pressed={compare}
            onClick={() => setCompare(!compare)}>{compare ? tr("查看效果图") : tr("对比原图")}</button>
          <button className="apple-btn primary" disabled={!photo || !media || !!busy}
            onClick={() => act("render")}>{busy === "render" ? tr("正在生成…") : tr("生成纸面预览")}</button>
        </div>}
        {create && <small>{tr("可离线预览。屏幕模拟效果与成片的颜色和边缘可能略有差异。")}</small>}
      </>}
    </div>
    <div className="print-settings">
      {busy === "submit" ? <p role="status">{tr("正在提交…")}</p> : approval ? <>
        <h2>{tr("请核对照片、文字和相纸")}</h2>
        <strong>{device?.name} · {mediaLabel(media, plugins, locale, device?.plugin)}</strong>
        <p role="status">{create ? tr("将发送左侧预览对应的成片，消耗 1 张相纸。原件保持不变。")
          : tr("已核验原图。确认后会复查设备，发送可能含位置信息的原图并使用 1 张相纸。实际裁切可能不同。")}</p>
        <div className="print-actions">
          <button className="apple-btn secondary" autoFocus onClick={reset}>{tr("取消")}</button>
          <button className="apple-btn primary" disabled={!imageReady} onClick={() => act("submit")}>{tr("确认打印 1 张")}</button>
        </div>
      </> : <>
        {!busy && (!device || job) && <PrintStatusPanel key={job?.id} expectedJob={job} />}
        <div className="print-modes" role="group" aria-label={tr("打印模式")}>
          <button className="apple-btn secondary" aria-pressed={create}
            disabled={!!busy || !activeCapabilities.creative_print}
            onClick={() => { if (!create) { setCreate(true); reset(); } }}>{tr("创作打印")}</button>
          <button className="apple-btn secondary" aria-pressed={!create}
            disabled={!!busy || !activeCapabilities.direct_print}
            onClick={() => { if (create) { setCreate(false); reset(); } }}>{tr("原件直印")}</button>
        </div>
        <div className="print-actions">
          <h3>{tr("打印机")}</h3>
          <button className="apple-btn secondary" disabled={!!busy} onClick={() => act("discover")}>
            {busy === "discover" ? tr("正在查找…") : tr("查找打印机")}
          </button>
        </div>
        <PrintPluginCatalog
          plugins={plugins}
          discovery={discovery}
          selectedPluginId={selectedPluginId}
          onSelectPlugin={selectPlugin}
          deviceId={deviceId}
          onSelectDevice={selectDevice}
          busy={!!busy}
          locale={locale}
        />
        {(device || create) && <label>{device ? tr("相纸尺寸") : tr("预览纸张")}
          <select disabled={!!busy} value={media} onChange={e => target(deviceId, e.target.value)}>
            {device && <option value="">{tr("选择已装入的相纸")}</option>}
            {device
              ? device.media.map(m => <option key={m} value={m} title={m}>{mediaLabel(m, plugins, locale, device.plugin)}</option>)
              : offlineMedia.map(m => <option key={m.id} value={m.id} title={m.id}>{pluginText(m.name, locale, paperSize(m.id))}</option>)}
          </select>
        </label>}
        {device && !job && !busy && activeCapabilities.status_readback && <PrintStatusPanel key={deviceId} deviceId={deviceId} />}
        {!job &&
          <button className="apple-btn primary" disabled={!photo || !device || !media || !!busy} onClick={() => act("preview")}>
            {busy === "preview" ? tr("正在核验…") : tr("核验照片和设备")}
          </button>}

        {create ? <fieldset disabled={!!busy} className="print-design">
          <PrintControls
            value={design}
            patch={patch}
            storageKey={storageKey}
            captured={photo?.date_reliable ? (photo.metadata?.local_time || photo.capture_time)?.slice(0, 10) : undefined}
            allowColorProfiles={activeCapabilities.color_profiles}
            allowBorderless={activeCapabilities.borderless}
          />
        </fieldset> : <small>{tr("原件直印不应用调色、文字或布局。裁切由打印机决定。")}</small>}
      </>}
    </div>
  </section>;
}
