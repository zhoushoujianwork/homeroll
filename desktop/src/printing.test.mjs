import assert from "node:assert/strict";
import { blankDesign, printOutcome, calibrationKey, colorSettings, coolTrial, jpegCandidate, lettering, paperSize, photoDetails, restoreColor, verifiedPrint } from "./printing.ts";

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
