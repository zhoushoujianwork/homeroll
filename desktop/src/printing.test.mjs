import assert from "node:assert/strict";
import {
  blankDesign,
  calibrationKey,
  colorSettings,
  coolTrial,
  filterPlugins,
  formatPluginLimits,
  jpegCandidate,
  lettering,
  mediaLabel,
  mergePluginCatalog,
  offlineMediaOptions,
  paperOptions,
  paperSize,
  photoDetails,
  pluginCapabilities,
  pluginText,
  printOutcome,
  restoreColor,
  transportLabel,
  verifiedPrint,
} from "./printing.ts";

assert(jpegCandidate({ original_name: "photo.JPG" }));
assert(jpegCandidate({ canonical_uri: "/local/photo.jpeg" }));
assert(!jpegCandidate({ media_type: "video", original_name: "photo.jpg" }));
assert(!jpegCandidate({ original_name: "photo.jpg.heic" }));

assert.equal(paperSize("jpn_hagaki_100x148mm"), "100 × 148 mm");
assert.equal(paperSize("om_dsc-photo_89x119mm"), "89 × 119 mm");
assert.equal(paperSize("om_card_54x86mm"), "54 × 86 mm");
assert.equal(paperSize("postcard"), "postcard");

const selected = { asset_id: "photo", device_id: "printer", media: "4x6" };
const preview = { token: "one-use", expires_in: 10 };
for (const key of Object.keys(selected)) {
  const approval = verifiedPrint(selected, preview, 0);
  assert.equal(approval.consume({ ...selected, [key]: "another" }, 1), undefined);
}
assert.equal(verifiedPrint(selected, preview, 0).consume(selected, 10000), undefined);
const approval = verifiedPrint(selected, preview, 0);
assert.deepEqual(approval.consume(selected, 9999), { token: "one-use", confirm: true });
assert.equal(approval.consume(selected, 9999), undefined);
console.log("Print selection, expiry and duplicate submission checks passed");

const poster = { ...blankDesign, ...lettering("poster"), ...coolTrial };
assert.equal(poster.title, "TOUCH");
assert.equal(poster.subtitle, "NES SHOWS\nHAVE A GOOD DAY");
assert.equal(poster.footer, "LOOKING");
assert.equal(poster.credit, "newshows");
assert.equal(lettering("birthday").title, "Happy Birthday");
assert.deepEqual({ ...blankDesign, ...poster, ...lettering("plain") }, { ...blankDesign, ...coolTrial });
assert.equal(blankDesign.fit, "fit");
assert.equal(photoDetails({ width: 3648, height: 5472, size_bytes: 7600000 }), "3648 × 5472 · 7.60 MB");
assert.deepEqual(colorSettings(poster), { temperature: -8, red: -6, brightness: 0, contrast: 0, saturation: 0, profile: "" });

const device = { id: "a", calibration_id: "stable" };
assert.equal(calibrationKey(undefined, "card"), "");
assert.equal(calibrationKey(device, ""), "");
assert.equal(calibrationKey(device, "card"), calibrationKey({ ...device, id: "b" }, "card"));
assert.notEqual(calibrationKey(device, "card"), calibrationKey(device, "postcard"));
assert.notEqual(calibrationKey({ id: "a" }, "card"), calibrationKey({ id: "b" }, "card"));
const saved = JSON.stringify({ ...poster, profile: "profile-id" });
assert.deepEqual(restoreColor(saved, [{ id: "profile-id" }]), { ...coolTrial, profile: "profile-id" });
assert.equal(restoreColor(saved, []), undefined);
for (const raw of ["{", "null", null, "{}", ...[101, -101, "10", 1.3].map(red => JSON.stringify({ ...coolTrial, red }))]) {
  assert.equal(restoreColor(raw, []), undefined);
}
const designed = { ...selected, design: poster };
const checked = verifiedPrint(designed, { ...preview, image: "proof" }, 0);
assert.equal(checked.image, "proof");
for (const change of [{ red: 5 }, { profile: "other" }, { footer: "changed" }, { border: 4 }, { fit: "fill" }]) {
  assert.equal(checked.consume({ ...designed, design: { ...poster, ...change } }, 1), undefined);
}
assert.equal(checked.consume(selected, 1), undefined);
assert.deepEqual(checked.consume(designed, 1), { token: "one-use", confirm: true });
assert.equal(checked.consume(designed, 2), undefined);
console.log("Print design, profiles and approval binding passed");

const canceled = { printer_state: "idle", impressions: 1, job_state: "canceled", job_reasons: ["job-canceled-by-user"] };
assert.equal(printOutcome(canceled), "canceled");
for (const job_state of ["pending", "pending-held", "processing", "processing-stopped"]) {
  assert.equal(printOutcome({ ...canceled, job_state }), "active");
}
for (const job_state of ["aborted", "completed", "unknown"]) {
  assert.equal(printOutcome({ ...canceled, job_state }), job_state);
}
assert.equal(printOutcome({ impressions: 1, printer_state: "idle" }), "unknown");

// --- photoprint/v1 plugin catalog helpers ---

assert.equal(pluginText({ zh: "明信片", en: "Postcard" }, "zh-CN"), "明信片");
assert.equal(pluginText({ zh: "明信片", en: "Postcard" }, "en"), "Postcard");
assert.equal(pluginText({ zh: "仅中文", en: "" }, "en"), "仅中文");
assert.equal(pluginText({ zh: "", en: "English only" }, "zh-CN"), "English only");
assert.equal(pluginText(undefined, "en", "Fallback"), "Fallback");

const sampleCatalog = [
  {
    schema_version: "photoprint/v1",
    id: "canon-selphy-ipp",
    name: "Canon SELPHY IPP",
    vendor: "Canon",
    models: ["CP1500", "CP1300"],
    version: "1.0.0",
    status: "experimental",
    transport: "ipp-bonjour",
    platforms: ["darwin"],
    requirements: ["ippfind", "ipptool"],
    summary: { zh: "佳能炫飞热升华照片打印机", en: "Canon SELPHY dye-sub photo printers" },
    setup_hint: { zh: "通过无线路由器接入同一局域网。", en: "Connect via Wi-Fi router to the same LAN." },
    capabilities: { creative_print: true, direct_print: true, status_readback: true, color_profiles: true, borderless: true },
    limits: { formats: ["image/jpeg"], max_bytes: 64 * 1024 * 1024, max_pixels: 50_000_000 },
    media: [
      { id: "jpn_hagaki_100x148mm", name: { zh: "明信片 (100 × 148 mm)", en: "Postcard (100 × 148 mm)" }, width_mm: 100, height_mm: 148, dpi: 300, default: true },
      { id: "om_card_54x86mm", name: { zh: "卡片 (54 × 86 mm)", en: "Card (54 × 86 mm)" }, width_mm: 54, height_mm: 86, dpi: 300 },
    ],
  },
  {
    schema_version: "photoprint/v1",
    id: "epson-pm-spooler",
    name: "Epson PictureMate",
    vendor: "Epson",
    models: ["PM-400", "PM-520"],
    version: "0.9.0",
    status: "ready",
    transport: "spooler",
    platforms: ["darwin", "windows"],
    summary: { zh: "爱普生喷墨照片打印队列", en: "Epson inkjet photo print queue" },
    setup_hint: { zh: "请先在系统设置中添加打印机。", en: "Add the printer in System Settings first." },
    capabilities: { creative_print: true, direct_print: false, status_readback: false, color_profiles: true, borderless: false },
    limits: { formats: ["image/jpeg", "image/png"], max_bytes: 32 * 1024 * 1024, max_pixels: 40_000_000 },
    media: [
      { id: "na_index-4x6_4x6in", name: { zh: "4×6 英寸", en: "4×6 in" }, width_mm: 101.6, height_mm: 152.4, dpi: 360, default: true },
    ],
  },
  {
    schema_version: "photoprint/v1",
    id: "fuji-instax-bt",
    name: "Fujifilm instax Link",
    vendor: "Fujifilm",
    models: ["Mini Link 3", "Link WIDE"],
    version: "0.3.0",
    status: "community",
    transport: "bluetooth",
    platforms: ["darwin"],
    summary: { zh: "富士拍立得蓝牙打印", en: "Fujifilm instax Bluetooth printing" },
    setup_hint: { zh: "开启打印机电源并配对蓝牙。", en: "Power on the printer and pair via Bluetooth." },
    capabilities: { creative_print: true, direct_print: true, status_readback: false, color_profiles: false, borderless: false },
    limits: { formats: ["image/jpeg"], max_bytes: 16 * 1024 * 1024, max_pixels: 12_000_000 },
    media: [
      { id: "custom_instax-mini_62x46mm", name: { zh: "instax mini 相纸", en: "instax mini film" }, width_mm: 46, height_mm: 62, dpi: 318, default: true },
    ],
  },
  {
    schema_version: "photoprint/v1",
    id: "dnp-ds620-usb",
    name: "DNP DS620A USB",
    vendor: "DNP",
    models: ["DS620A", "RX1HS"],
    version: "1.2.0",
    status: "ready",
    transport: "usb",
    platforms: ["darwin", "windows", "linux"],
    summary: { zh: "DNP 商用高速照片机", en: "DNP commercial dye-sub printer" },
    setup_hint: { zh: "通过 USB 线缆直连电脑。", en: "Connect directly via USB cable." },
    capabilities: { creative_print: false, direct_print: true, status_readback: true, color_profiles: true, borderless: true },
    limits: { formats: ["image/jpeg"], max_bytes: 64 * 1024 * 1024, max_pixels: 60_000_000 },
    media: [
      { id: "na_index-4x6_4x6in", name: { zh: "6 寸相纸", en: "4×6 Photo" }, width_mm: 102, height_mm: 152, dpi: 300 },
      { id: "na_5x7_5x7in", name: { zh: "7 寸相纸", en: "5×7 Photo" }, width_mm: 127, height_mm: 178, dpi: 300 },
    ],
  },
  {
    schema_version: "photoprint/v1",
    id: "brother-vc500-ipp",
    name: "Brother Photo IPP",
    vendor: "Brother",
    models: ["VC-500W"],
    version: "0.5.0",
    status: "community",
    transport: "ipp-bonjour",
    platforms: ["darwin"],
    summary: { zh: "兄弟彩色热敏照片打印", en: "Brother ZINK color printer" },
    setup_hint: { zh: "确保打印机与电脑在同一 Wi-Fi。", en: "Ensure printer and Mac share the same Wi-Fi." },
    capabilities: { creative_print: true, direct_print: true, status_readback: true, color_profiles: false, borderless: true },
    limits: { formats: ["image/jpeg"], max_bytes: 20 * 1024 * 1024, max_pixels: 20_000_000 },
    media: [],
  },
];

// Merge catalog without discovery
const staticEntries = mergePluginCatalog(sampleCatalog);
assert.equal(staticEntries.length, 5);
assert.equal(staticEntries[0].discovered, false);
assert.equal(staticEntries[0].device_count, 0);
assert.equal(staticEntries[0].error, undefined);

// Merge catalog with discovery, error, and legacy discovery-only plugin
const liveEntries = mergePluginCatalog(sampleCatalog, {
  schema_version: "photoprint/v1",
  plugins: [
    { id: "canon-selphy-ipp", name: "Canon SELPHY IPP", device_count: 1 },
    { id: "epson-pm-spooler", name: "Epson PictureMate", error: "spooler offline" },
    { id: "legacy-usb", name: "Legacy USB Printer" },
  ],
  devices: [
    { id: "dev-1", plugin: "canon-selphy-ipp", name: "SELPHY CP1500", media: ["jpn_hagaki_100x148mm"] },
    { id: "dev-legacy", plugin: "legacy-usb", name: "Old USB", media: ["om_card_54x86mm"] },
  ],
});
assert.equal(liveEntries.length, 6);
assert.equal(liveEntries[0].discovered, true);
assert.equal(liveEntries[0].device_count, 1);
assert.equal(liveEntries[1].error, "spooler offline");
assert.equal(liveEntries[1].device_count, 0);
const legacy = liveEntries.find(p => p.id === "legacy-usb");
assert(legacy);
assert.equal(legacy.device_count, 1);
assert.equal(legacy.transport, "other");
assert.deepEqual(legacy.capabilities, {
  creative_print: true, direct_print: true, status_readback: true, color_profiles: true, borderless: true,
});

// Filter plugins across 5+ vendors, models, transport, and summary
assert.equal(filterPlugins(staticEntries, "", "").length, 5);
assert.deepEqual(filterPlugins(staticEntries, "cp1500", "").map(p => p.id), ["canon-selphy-ipp"]);
assert.deepEqual(filterPlugins(staticEntries, "bluetooth", "").map(p => p.id), ["fuji-instax-bt"]);
assert.deepEqual(filterPlugins(staticEntries, "ds620a", "").map(p => p.id), ["dnp-ds620-usb"]);
assert.deepEqual(filterPlugins(staticEntries, "热敏", "").map(p => p.id), ["brother-vc500-ipp"]);
assert.deepEqual(filterPlugins(staticEntries, "", "Epson").map(p => p.id), ["epson-pm-spooler"]);
assert.deepEqual(filterPlugins(staticEntries, "ipp", "Canon").map(p => p.id), ["canon-selphy-ipp"]);
assert.deepEqual(filterPlugins(staticEntries, "usb", "Canon"), []);

// offlineMediaOptions: per-plugin, union fallback, and default fallback
assert.deepEqual(
  offlineMediaOptions(staticEntries, "canon-selphy-ipp").map(m => m.id),
  ["jpn_hagaki_100x148mm", "om_card_54x86mm"],
);
assert.deepEqual(
  offlineMediaOptions(staticEntries, "fuji-instax-bt").map(m => m.id),
  ["custom_instax-mini_62x46mm"],
);
// Plugin with empty media falls back to deduplicated union across plugins
assert.deepEqual(
  offlineMediaOptions(staticEntries, "brother-vc500-ipp").map(m => m.id),
  ["jpn_hagaki_100x148mm", "om_card_54x86mm", "na_index-4x6_4x6in", "custom_instax-mini_62x46mm", "na_5x7_5x7in"],
);
// No plugins or no declared media falls back to the 3 default CP1500 paperOptions specs
assert.deepEqual(offlineMediaOptions([]).map(m => m.id), paperOptions);

// mediaLabel: plugin-specific localized name -> cross-plugin -> PWG paperSize fallback
assert.equal(mediaLabel("na_index-4x6_4x6in", staticEntries, "zh-CN", "dnp-ds620-usb"), "6 寸相纸");
assert.equal(mediaLabel("na_index-4x6_4x6in", staticEntries, "en", "dnp-ds620-usb"), "4×6 Photo");
assert.equal(mediaLabel("na_index-4x6_4x6in", staticEntries, "zh-CN", "epson-pm-spooler"), "4×6 英寸");
assert.equal(mediaLabel("om_dsc-photo_89x119mm", staticEntries, "en"), "89 × 119 mm");

// pluginCapabilities: honors explicit false flags and defaults true for unknown/legacy plugins
assert.deepEqual(pluginCapabilities(staticEntries, "epson-pm-spooler"), {
  creative_print: true, direct_print: false, status_readback: false, color_profiles: true, borderless: false,
});
assert.deepEqual(pluginCapabilities(staticEntries, "dnp-ds620-usb"), {
  creative_print: false, direct_print: true, status_readback: true, color_profiles: true, borderless: true,
});
assert.deepEqual(pluginCapabilities(liveEntries, "legacy-usb"), {
  creative_print: true, direct_print: true, status_readback: true, color_profiles: true, borderless: true,
});
assert.deepEqual(pluginCapabilities(staticEntries, undefined), {
  creative_print: true, direct_print: true, status_readback: true, color_profiles: true, borderless: true,
});

// transportLabel & formatPluginLimits
assert.equal(transportLabel("ipp-bonjour"), "局域网 IPP");
assert.equal(transportLabel("usb"), "USB");
assert.equal(transportLabel("spooler"), "系统队列");
assert.equal(transportLabel("bluetooth"), "蓝牙");
assert.equal(transportLabel("other"), "其他连接");
assert.equal(transportLabel(undefined), "其他连接");
assert.equal(formatPluginLimits(sampleCatalog[0].limits), "JPEG · ≤ 64 MiB");
assert.equal(formatPluginLimits(sampleCatalog[1].limits), "JPEG / PNG · ≤ 32 MiB");

console.log("Print plugin catalog, filtering, media and capability checks passed");
