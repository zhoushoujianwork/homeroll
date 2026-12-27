import assert from "node:assert/strict";
import {
  canConfirmGoogleArchive,
  canSaveGoogleConfig,
  GOOGLE_PHOTOS_DEFAULT_ALBUM,
  GOOGLE_PHOTOS_LIMIT_OPTIONS,
  googleOAuthScopesSummary,
  googlePhotosAccountLabel,
  googlePhotosErrorMessage,
  googlePhotosLimitLabel,
  googlePhotosPermissionBadge,
  googlePickerSummaryText,
  isGooglePhotosWriteEnabled,
} from "./googlePhotos.ts";

// Defaults
assert.equal(GOOGLE_PHOTOS_DEFAULT_ALBUM, "HomeRoll Family Archive");
assert.deepEqual([...GOOGLE_PHOTOS_LIMIT_OPTIONS], [0, 10, 100]);

// Credential validation
assert.equal(canSaveGoogleConfig("", ""), false);
assert.equal(canSaveGoogleConfig("client-id", "  "), false);
assert.equal(canSaveGoogleConfig("client-id", "secret"), true);

// Permission badges: disconnected, read-only default, write-enabled backup destination
assert.equal(googlePhotosPermissionBadge(null).tone, "subtle");
assert.equal(googlePhotosAccountLabel(null), "未连接");
assert.equal(isGooglePhotosWriteEnabled(null), false);

const readOnlyStatus = {
  configured: true,
  connected: true,
  write_enabled: false,
  client_id_hint: "1234...apps.googleusercontent.com",
  account_email: "alice@gmail.com",
  account_name: "Alice",
  scopes: ["https://www.googleapis.com/auth/photospicker.mediaitems.readonly"],
  default_download_dir: "/Users/alice/Pictures/HomeRoll-GooglePhotos",
  indexed_count: 18,
  uploaded_count: 0,
};
assert.equal(googlePhotosAccountLabel(readOnlyStatus), "alice@gmail.com");
assert.equal(isGooglePhotosWriteEnabled(readOnlyStatus), false);
assert.deepEqual(googlePhotosPermissionBadge(readOnlyStatus), { label: "只读", tone: "info" });
assert.deepEqual(googleOAuthScopesSummary(readOnlyStatus.scopes), {
  hasPicker: true,
  hasAppendOnly: false,
});

const writeStatus = {
  ...readOnlyStatus,
  write_enabled: true,
  scopes: [
    "https://www.googleapis.com/auth/photospicker.mediaitems.readonly",
    "https://www.googleapis.com/auth/photoslibrary.appendonly",
  ],
  uploaded_count: 42,
};
assert.equal(isGooglePhotosWriteEnabled(writeStatus), true);
assert.deepEqual(googlePhotosPermissionBadge(writeStatus), { label: "读写备份点", tone: "ok" });
assert.deepEqual(googleOAuthScopesSummary(writeStatus.scopes), {
  hasPicker: true,
  hasAppendOnly: true,
});

// Picker summary text
assert.equal(
  googlePickerSummaryText({ items_count: 14, photo_count: 11, video_count: 3 }),
  "已选择 14 项（照片 11 · 视频 3）"
);
assert.equal(googlePickerSummaryText({ items_count: 5 }), "已选择 5 项");

// Batch limit labels
assert.match(googlePhotosLimitLabel(0), /全量/);
assert.match(googlePhotosLimitLabel(10), /10/);
assert.match(googlePhotosLimitLabel(100), /100/);

// Archive confirmation gating
assert.equal(canConfirmGoogleArchive(null, false), false);
assert.equal(
  canConfirmGoogleArchive(
    { preview_id: "gp_1", album_title: "Album", plan: { copy_count: 0, compress_count: 0 } },
    false
  ),
  false
);
assert.equal(
  canConfirmGoogleArchive(
    { preview_id: "gp_1", album_title: "Album", plan: { copy_count: 12, compress_count: 0 } },
    true
  ),
  false
);
assert.equal(
  canConfirmGoogleArchive(
    { preview_id: "gp_1", album_title: "Album", plan: { copy_count: 12, compress_count: 0 } },
    false
  ),
  true
);

// Error translations
assert.match(googlePhotosErrorMessage(new Error("archive preview expired")), /过期/);
assert.match(googlePhotosErrorMessage(new Error("google photos not connected")), /连接/);
assert.match(googlePhotosErrorMessage(new Error("client_id is required")), /Client ID/);

console.log("Google Photos helpers passed");
