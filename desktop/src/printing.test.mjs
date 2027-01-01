import assert from "node:assert/strict";
import { jpegCandidate, paperSize, verifiedPrint } from "./printing.ts";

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
