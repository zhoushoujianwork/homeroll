import { useEffect, useId, useRef, useState } from "react";
import type { Locale } from "./appearance";
import { tr } from "./i18n";
import {
  filterPlugins,
  formatPluginLimits,
  paperSize,
  pluginText,
  transportLabel,
  type PrintDiscovery,
  type PrintPluginEntry,
} from "./printing";

export interface PrintPluginCatalogProps {
  plugins: PrintPluginEntry[];
  discovery?: PrintDiscovery;
  selectedPluginId: string;
  onSelectPlugin: (pluginId: string) => void;
  deviceId: string;
  onSelectDevice: (deviceId: string) => void;
  busy?: boolean;
  locale: Locale;
}

function statusBadgeLabel(status: string): string {
  switch (status) {
    case "ready":
      return tr("就绪");
    case "experimental":
      return tr("实验性");
    case "community":
      return tr("社区");
    default:
      return status;
  }
}

function statusBadgeTone(status: string): string {
  switch (status) {
    case "ready":
      return "ok";
    case "experimental":
      return "warn";
    default:
      return "muted";
  }
}

function deviceTransportBadge(deviceTransport?: string, pluginTransport?: string): string {
  const raw = (deviceTransport || "").trim().toLowerCase();
  if (raw === "ipps") return "IPPS";
  if (raw === "ipp") return "IPP";
  if (raw === "usb") return "USB";
  return tr(transportLabel(deviceTransport || pluginTransport));
}

function capabilityLabels(plugin: PrintPluginEntry): string[] {
  const labels: string[] = [];
  if (plugin.capabilities.creative_print) labels.push(tr("创作打印"));
  if (plugin.capabilities.direct_print) labels.push(tr("原件直印"));
  if (plugin.capabilities.status_readback) labels.push(tr("状态回读"));
  if (plugin.capabilities.color_profiles) labels.push(tr("ICC 校色"));
  if (plugin.capabilities.borderless) labels.push(tr("无边距"));
  return labels;
}

export function PrintPluginCatalog({
  plugins,
  discovery,
  selectedPluginId,
  onSelectPlugin,
  deviceId,
  onSelectDevice,
  busy = false,
  locale,
}: PrintPluginCatalogProps) {
  const panelId = useId();
  const [expanded, setExpanded] = useState(() => plugins.length <= 2 && !deviceId);
  const [search, setSearch] = useState("");
  const [vendor, setVendor] = useState("");
  const initializedCount = useRef(plugins.length > 0);
  const prevDeviceId = useRef(deviceId);

  useEffect(() => {
    if (!initializedCount.current && plugins.length > 0) {
      initializedCount.current = true;
      if (!deviceId) setExpanded(plugins.length <= 2);
    }
  }, [plugins.length, deviceId]);

  useEffect(() => {
    if (deviceId && deviceId !== prevDeviceId.current) {
      setExpanded(false);
    }
    prevDeviceId.current = deviceId;
  }, [deviceId]);

  useEffect(() => {
    if (discovery && discovery.devices.length === 0) {
      setExpanded(true);
    }
  }, [discovery]);

  const vendors = [...new Set(plugins.map(p => p.vendor.trim()).filter(Boolean))];
  const vendorKey = vendors.join("\0");
  useEffect(() => {
    if (vendor && !vendors.includes(vendor)) setVendor("");
  }, [vendor, vendorKey]);

  const showTools = plugins.length > 3;
  const visiblePlugins = showTools ? filterPlugins(plugins, search, vendor) : plugins;
  const activePluginId = selectedPluginId || (plugins.length === 1 ? plugins[0].id : "");

  return <>
    {plugins.length > 0 ? <section className="print-plugins" aria-label={tr("兼容打印机插件")}>
      <button type="button" className="print-plugins-head" aria-expanded={expanded} aria-controls={panelId}
        onClick={() => setExpanded(open => !open)}>
        <span className="print-plugins-title">
          <span className="print-plugins-label">{tr("兼容打印机插件")}</span>
          <span className="print-badge">{plugins.length === 1 ? tr("1 个插件") : tr("{0} 个插件", plugins.length)}</span>
          {discovery && (
            <span className={discovery.devices.length > 0 ? "print-badge ok" : "print-badge muted"}>
              {discovery.devices.length > 0 ? tr("已发现 {0} 台", discovery.devices.length) : tr("未发现")}
            </span>
          )}
        </span>
        <span className="print-plugins-toggle" aria-hidden="true">{expanded ? tr("收起") : tr("展开")}</span>
      </button>

      {expanded && <div id={panelId} className="print-plugins-body">
        {showTools && <div className="print-plugins-tools">
          <input type="search" value={search} aria-label={tr("搜索打印机插件")}
            placeholder={tr("搜索品牌、型号或协议…")}
            onChange={e => setSearch(e.target.value)}
            onKeyDown={e => { if (e.key === "Escape" && search) { e.stopPropagation(); setSearch(""); } }} />
          {vendors.length > 0 && <div className="print-vendor-pills" role="group" aria-label={tr("按品牌筛选")}>
            <button type="button" className="print-vendor-pill" aria-pressed={vendor === ""}
              onClick={() => setVendor("")}>{tr("全部")}</button>
            {vendors.map(item => <button type="button" key={item} className="print-vendor-pill"
              aria-pressed={vendor === item} onClick={() => setVendor(item)}>{item}</button>)}
          </div>}
        </div>}

        <div className="print-plugin-list">
          {!visiblePlugins.length ? <div className="print-plugin-empty">
            <small>{tr("没有匹配的打印机插件")}</small>
            <button type="button" className="apple-btn secondary" onClick={() => { setSearch(""); setVendor(""); }}>
              {tr("清除筛选")}
            </button>
          </div> : visiblePlugins.map(plugin => {
            const selected = activePluginId === plugin.id;
            const caps = capabilityLabels(plugin);
            const mediaSummary = plugin.media.map(m => pluginText(m.name, locale, paperSize(m.id))).join(" · ");
            const limitsText = formatPluginLimits(plugin.limits);
            const setupHint = pluginText(plugin.setup_hint, locale) || pluginText(plugin.summary, locale);
            return <article key={plugin.id} className="print-plugin-card" data-selected={selected ? "true" : undefined}
              onClick={e => {
                if (busy) return;
                const el = e.target as HTMLElement;
                if (el.closest("button, a, input")) return;
                if (window.getSelection()?.toString()) return;
                onSelectPlugin(plugin.id);
              }}>
              <button type="button" className="print-plugin-card-head" aria-pressed={selected} disabled={busy}
                onClick={() => onSelectPlugin(plugin.id)}>
                {plugin.vendor && <span className="print-badge vendor">{plugin.vendor}</span>}
                <strong className="print-plugin-name">{plugin.name}</strong>
                {plugin.status && <span className={`print-badge ${statusBadgeTone(plugin.status)}`}>{statusBadgeLabel(plugin.status)}</span>}
                {plugin.discovered && (
                  plugin.error ? <span className="print-badge warn">{tr("探测异常")}</span>
                    : plugin.device_count > 0 ? <span className="print-badge ok">{tr("已发现 {0} 台", plugin.device_count)}</span>
                      : <span className="print-badge muted">{tr("未发现")}</span>
                )}
              </button>

              <div className="print-plugin-meta">
                <span className="print-badge transport">{tr(transportLabel(plugin.transport))}</span>
                {plugin.models.length > 0 && <span>{plugin.models.join(" · ")}</span>}
                {plugin.version && <span>v{plugin.version.replace(/^v/i, "")}</span>}
              </div>

              {caps.length > 0 && <div className="print-badges">
                {caps.map(label => <span key={label} className="print-badge cap">{label}</span>)}
              </div>}

              {(mediaSummary || limitsText) && <div className="print-plugin-spec">
                {[mediaSummary, limitsText].filter(Boolean).join(" · ")}
              </div>}

              {setupHint && <p className="print-plugin-hint">{setupHint}</p>}

              {plugin.requirements && plugin.requirements.length > 0 && <div className="print-badges">
                <span className="print-badge muted">{tr("需本机工具：{0}", plugin.requirements.join(", "))}</span>
              </div>}

              {plugin.error && <p className="print-error" role="alert">{plugin.error}</p>}
            </article>;
          })}
        </div>
      </div>}
    </section> : !discovery?.devices.length && (
      <small>{tr("请先连接兼容的打印机，再点击“查找打印机”。")}</small>
    )}

    {discovery && (discovery.devices.length > 0 ? <div className="print-devices">
      <div className="print-actions">
        <span className="print-plugins-label">{tr("已发现设备")}</span>
        {deviceId && <button type="button" className="apple-btn secondary" disabled={busy}
          onClick={() => onSelectDevice("")}>{tr("返回离线预览")}</button>}
      </div>
      <div className="print-device-list" role="radiogroup" aria-label={tr("已发现设备")}>
        {discovery.devices.map(d => {
          const owner = plugins.find(p => p.id === d.plugin);
          const ownerLabel = owner ? (owner.vendor ? `${owner.vendor} · ${owner.name}` : owner.name) : d.plugin;
          const transport = deviceTransportBadge(d.transport, owner?.transport);
          const mediaCount = d.media.length;
          return <label key={d.id} className="print-device-card">
            <input type="radio" name="printing-device" checked={deviceId === d.id}
              disabled={busy} onChange={() => onSelectDevice(d.id)} />
            <span className="print-device-body">
              <span className="print-device-name">{d.name}</span>
              <span className="print-badges">
                {ownerLabel && <span className="print-badge vendor">{ownerLabel}</span>}
                {transport && <span className="print-badge transport">{transport}</span>}
                <span className="print-badge muted">{d.id.slice(-6)}</span>
                <span className="print-badge">{mediaCount === 1 ? tr("1 种相纸") : tr("{0} 种相纸", mediaCount)}</span>
              </span>
            </span>
          </label>;
        })}
      </div>
    </div> : <strong className="print-empty-devices" role="status">{tr("未发现兼容的打印机")}</strong>)}
  </>;
}
