import assert from "node:assert/strict";
import { pickYike, sessionStatus } from "./yikeSession.ts";
import {
  canConfirmGoogleArchive,
  canRestoreGoogleClient,
  canImportGoogleSelection,
  canStartGoogleOAuth,
  googleDesktopClient,
  googlePickerDeadline,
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
assert.equal(GOOGLE_PHOTOS_DEFAULT_ALBUM, "RollMori Family Archive");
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

const custom = { ...readOnlyStatus, client_source: "custom", app_client_available: true, connected: false };
assert.equal(canRestoreGoogleClient(custom), true);
assert.equal(canRestoreGoogleClient({ ...custom, connected: true }), false);
assert.equal(canRestoreGoogleClient({ ...custom, app_client_available: false }), false);
assert.equal(canRestoreGoogleClient({ ...custom, client_source: "app" }), false);
assert.equal(canRestoreGoogleClient(null), false);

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


assert.equal(canStartGoogleOAuth(true, "", ""), true);
assert.equal(canStartGoogleOAuth(true, "new", ""), false);
assert.equal(canStartGoogleOAuth(true, "", "new"), false);
assert.equal(canStartGoogleOAuth(false, "new", "pair"), true);
const client = { client_id: " id ", client_secret: " secret ", auth_uri: "http://invalid.test" };
assert.deepEqual(googleDesktopClient(JSON.stringify({installed: client})), { id: "id", secret: "secret" });
assert.equal(googleDesktopClient(JSON.stringify({web: client})), null);
assert.equal(googleDesktopClient('{"client_secret":"redacted"'), null);
assert.equal(googleOAuthScopesSummary(["https://www.googleapis.com/auth/photoslibrary.readonly.appcreateddata"]).hasAppendOnly, false);
const picked = { media_items_set: true, items_count: 1, expire_time: new Date(9000).toISOString() };
assert.equal(googlePickerDeadline(picked, 1000), 9000);
assert.equal(googlePickerDeadline({ ...picked, timeout_in_ms: 3000 }, 1000), 4000);
assert.equal(canImportGoogleSelection(picked, 3000), true);
assert.equal(canImportGoogleSelection(picked, 9000), false);
assert.equal(canImportGoogleSelection({ ...picked, items_count: 0 }, 3000), false);
assert.equal(canImportGoogleSelection({ ...picked, media_items_set: false }, 3000), false);
// Native sign-in preferences are optional, including on earlier macOS releases.
const temporary = { supported: false, remember: false };
assert.deepEqual(await sessionStatus(async () => { throw Error("fixture"); }), temporary);
assert.deepEqual(await sessionStatus(async () => ({ supported: false, remember: true })), temporary);
assert.deepEqual(await sessionStatus(async () => ({ supported: true, remember: "true" })),
  { supported: true, remember: false });
assert.deepEqual(await sessionStatus(async command => {
  assert.equal(command, "yike_session_status");
  return { supported: true, remember: true };
}), { supported: true, remember: true });
console.log("Google Photos and YiKe account helpers passed");

const closed = { open: false, saved: 2, pending: 0, failed: 1 };
const reports = [];
assert.equal(await pickYike(async () => "/selected", async () => ({ ...closed, cookie: "private" }),
  state => reports.push(state), async state => reports.push(state)), "/selected");
assert.deepEqual(reports, [closed, closed]);
assert.equal(await pickYike(async () => "", async () => ({ ...closed, saved: 0 }),
  () => {}, async () => { throw Error("offline"); }), "");
await assert.rejects(pickYike(async () => { throw Error("picker failed"); },
  async () => closed, () => {}, async () => {}), /picker failed/);
