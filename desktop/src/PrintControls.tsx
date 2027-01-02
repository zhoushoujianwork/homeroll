import { useEffect, useState } from "react";
import { api } from "./api";
import { tr } from "./i18n";
import { colorSettings, coolTrial, lettering, neutral, restoreColor, toneKeys, type PrintDesign, type PrintProfile } from "./printing";

interface Props {
  value: PrintDesign;
  patch: (next: Partial<PrintDesign>) => void;
  storageKey: string;
  captured?: string;
  allowColorProfiles?: boolean;
  allowBorderless?: boolean;
}

export function PrintControls({
  value,
  patch,
  storageKey,
  captured,
  allowColorProfiles = true,
  allowBorderless = true,
}: Props) {
  const [profiles, setProfiles] = useState<PrintProfile[]>([]);
  const [failed, setFailed] = useState(false);
  const [notice, setNotice] = useState("");
  const tones = {
    temperature: tr("色温"), red: tr("红色"), brightness: tr("亮度"),
    contrast: tr("对比度"), saturation: tr("饱和度"),
  };
  useEffect(() => {
    if (!allowColorProfiles) return;
    const abort = new AbortController();
    api.printProfiles(abort.signal).then(({ profiles }) => {
      if (!abort.signal.aborted) setProfiles(profiles ?? []);
    }).catch(() => { if (!abort.signal.aborted) setFailed(true); });
    return () => abort.abort();
  }, [allowColorProfiles]);
  useEffect(() => setNotice(""), [storageKey]);
  useEffect(() => {
    if (!allowBorderless && value.border < 2) patch({ border: 2 });
  }, [allowBorderless, value.border]);
  useEffect(() => {
    if (!allowColorProfiles && value.profile) patch({ profile: "" });
  }, [allowColorProfiles, value.profile]);

  function remember(save: boolean) {
    if (!storageKey) return;
    try {
      if (save) {
        localStorage.setItem(storageKey, JSON.stringify(colorSettings(value)));
        setNotice(tr("已保存到本机。"));
      } else {
        const restored = restoreColor(localStorage.getItem(storageKey), allowColorProfiles ? profiles : []);
        if (restored) patch(allowColorProfiles ? restored : { ...restored, profile: "" });
        setNotice(restored ? tr("已恢复调色。") : tr("未保存调色或对应的 ICC 文件不可用。"));
      }
    } catch { setNotice(tr("无法访问本机偏好设置。")); }
  }

  return <>
    <div className="print-pair">
      <label>{tr("画面布局")}
        <select value={value.fit} onChange={e => patch({ fit: e.target.value as PrintDesign["fit"] })}>
          <option value="fit">{tr("完整适配")}</option>
          <option value="fill">{tr("居中裁切铺满")}</option>
        </select>
      </label>
      <label>{tr("白边 · {0} mm", value.border)}
        <input type="range" min={allowBorderless ? 0 : 2} max={10} step={1} value={allowBorderless ? value.border : Math.max(2, value.border)}
          onChange={e => patch({ border: e.target.valueAsNumber })} />
      </label>
    </div>
    {!allowBorderless && <small>{tr("当前打印机插件不支持无边距，至少保留白边。")}</small>}
    <label>{tr("艺术字模板")}
      <select value={value.template} onChange={e => patch(lettering(e.target.value as PrintDesign["template"]))}>
        <option value="plain">{tr("简约 · 默认无字")}</option>
        <option value="poster">{tr("海报 · 上下艺术字")}</option>
        <option value="birthday">{tr("生日 · Happy Birthday")}</option>
      </select>
    </label>
    <small>{tr("切换模板会替换文字。已有艺术字的照片建议完整适配并留空文字。")}</small>
    <label>{value.template === "poster" ? tr("右上标题") : tr("照片标题")}
      <input type="text" maxLength={40} value={value.title} onChange={e => patch({ title: e.target.value })} />
    </label>
    {value.template === "poster" && <>
      <label>{tr("右上副标题 · 最多两行")}
        <textarea rows={2} maxLength={60} value={value.subtitle}
          onChange={e => patch({ subtitle: e.target.value.split("\n").slice(0, 2).join("\n") })} />
      </label>
      <div className="print-pair">
        <label>{tr("底部大字")}<input type="text" maxLength={40} value={value.footer} onChange={e => patch({ footer: e.target.value })} /></label>
        <label>{tr("底部署名")}<input type="text" maxLength={30} value={value.credit} onChange={e => patch({ credit: e.target.value })} /></label>
      </div>
    </>}
    <div className="print-pair">
      <label>{tr("印制日期文字")}<input type="text" maxLength={20} value={value.date} onChange={e => patch({ date: e.target.value })} /></label>
      <button className="apple-btn secondary" disabled={!captured} onClick={() => patch({ date: captured })}>{tr("使用拍摄日期")}</button>
    </div>
    <section className="print-tones">
      <h3>{tr("照片调色")}</h3>
      <div className="print-actions">
        <button className="apple-btn secondary" onClick={() => { setNotice(""); patch(coolTrial); }}>{tr("试调 · 减暖减红")}</button>
        <button className="apple-btn secondary" onClick={() => { setNotice(""); patch(neutral); }}>{tr("调色归零")}</button>
      </div>
      <small>{tr("试调将色温设为 −8、红色设为 −6，其余归零并使用 sRGB。请按实际出纸效果微调。")}</small>
      {toneKeys.map(key => <label className="print-tone" key={key}>
        <span>{tones[key]}</span>
        <input type="range" min={-100} max={100} step={1} value={value[key]}
          onChange={e => { setNotice(""); patch({ [key]: e.target.valueAsNumber }); }} />
        <span>{value[key] > 0 ? "+" : ""}{value[key]}</span>
      </label>)}
      {allowColorProfiles ? <>
        <label>{tr("输出色彩配置")}
          <select value={value.profile} onChange={e => { setNotice(""); patch({ profile: e.target.value }); }}>
            <option value="">sRGB</option>
            {profiles.map(p => <option key={p.id} value={p.id}>{p.name}</option>)}
            {value.profile && !profiles.some(p => p.id === value.profile) && <option disabled value={value.profile}>{tr("请核对 ICC 文件")}</option>}
          </select>
        </label>
        <small>{failed ? tr("无法读取 ICC 列表，请使用 sRGB。") : value.profile
          ? tr("仅使用匹配打印机与相纸的 RGB ICC。设备再次校色可能产生偏色。")
          : tr("macOS 可选已安装的打印机 RGB ICC 文件。")}</small>
      </> : <small>{tr("当前打印机插件使用默认 sRGB 色彩，无需选择 ICC 文件。")}</small>}
      <div className="print-actions">
        <button className="apple-btn secondary" disabled={!storageKey} onClick={() => remember(true)}>{tr("保存调色")}</button>
        <button className="apple-btn secondary" disabled={!storageKey} onClick={() => remember(false)}>{tr("恢复调色")}</button>
      </div>
      <small role="status">{notice || tr("按打印机和相纸分别保存调色及 ICC，不保存照片和文字。")}</small>
    </section>
  </>;
}
