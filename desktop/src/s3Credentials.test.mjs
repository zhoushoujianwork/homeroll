import assert from "node:assert/strict";
import { archiveRequest, emptyCloud, emptyKeys } from "./archive.ts";
import { canPreviewS3Align } from "./s3Align.ts";
import {
  aliyunWizardPermissions,
  bundleFilename,
  hasSavedVaultForCloud,
  inferAliyunEndpointForRegion,
  inferAliyunRegionFromEndpoint,
  permissionModeMeta,
  s3CredentialsErrorMessage,
  validateBundlePassphrase,
  validateImportBundleJson,
  vaultBackendLabel,
} from "./s3Credentials.ts";

// Vault backend labels
assert.equal(vaultBackendLabel("macos-keychain"), "macOS 钥匙串");
assert.equal(vaultBackendLabel("windows-dpapi"), "Windows DPAPI");
assert.equal(vaultBackendLabel("linux-secret-service"), "Linux 安全存储");
assert.equal(vaultBackendLabel("file-0600"), "本机加密文件");
assert.equal(vaultBackendLabel(""), "本机安全存储");
assert.equal(vaultBackendLabel("custom-vault"), "custom-vault");

// New OSS app accounts can restore by default. Read-only mode always suppresses restore.
assert.deepEqual(aliyunWizardPermissions(), { mode: "backup_full", allow_restore: true });
assert.deepEqual(aliyunWizardPermissions("backup_full", false), { mode: "backup_full", allow_restore: false });
assert.deepEqual(aliyunWizardPermissions("readonly", true), { mode: "readonly", allow_restore: false });

// Permission mode badges
assert.deepEqual(permissionModeMeta("readonly"), { label: "只读", tone: "info" });
assert.deepEqual(permissionModeMeta("backup_full"), { label: "全量备份", tone: "ok" });
assert.deepEqual(permissionModeMeta("custom"), { label: "自定义权限", tone: "subtle" });
assert.deepEqual(permissionModeMeta(""), { label: "已授权", tone: "subtle" });

// Destination matching against OS Vault status
const cloud = {
  ...emptyCloud,
  endpoint: "https://oss-cn-hangzhou.aliyuncs.com/",
  region: "oss-cn-hangzhou",
  bucket: "family-archive",
  prefix: "/family/",
  path_style: false,
};
const matchingVault = {
  saved: true,
  matches_config: true,
  backend: "macos-keychain",
  access_key_hint: "LTAI5t...9x2A",
  endpoint: "https://oss-cn-hangzhou.aliyuncs.com",
  region: "oss-cn-hangzhou",
  bucket: "family-archive",
  prefix: "family",
  path_style: false,
  permission_mode: "backup_full",
};
assert.equal(hasSavedVaultForCloud(matchingVault, cloud), true);
assert.equal(hasSavedVaultForCloud(null, cloud), false);
assert.equal(hasSavedVaultForCloud({ ...matchingVault, saved: false }, cloud), false);
assert.equal(hasSavedVaultForCloud(matchingVault, emptyCloud), false);
assert.equal(hasSavedVaultForCloud(matchingVault, { ...cloud, bucket: "other-bucket" }), false);
assert.equal(hasSavedVaultForCloud(matchingVault, { ...cloud, endpoint: "https://oss-cn-shanghai.aliyuncs.com" }), false);
assert.equal(hasSavedVaultForCloud(matchingVault, { ...cloud, prefix: "photos" }), false);
assert.equal(hasSavedVaultForCloud(matchingVault, { ...cloud, path_style: true }), false);
// Fallback to matches_config when status omits endpoint/bucket
assert.equal(
  hasSavedVaultForCloud(
    { saved: true, matches_config: true, backend: "windows-dpapi", access_key_hint: "LTAI..." },
    cloud
  ),
  true
);
assert.equal(
  hasSavedVaultForCloud(
    { saved: true, matches_config: false, backend: "windows-dpapi", access_key_hint: "LTAI..." },
    cloud
  ),
  false
);

// Vault-backed archiveRequest & canPreviewS3Align
assert.equal(archiveRequest("p1", "s3-oss", emptyKeys), null);
assert.deepEqual(archiveRequest("p1", "s3-oss", emptyKeys, false, true), {
  preview_id: "p1",
  confirm: true,
  use_saved_credentials: true,
});
assert.deepEqual(archiveRequest("p2", "both", emptyKeys, false, true), {
  preview_id: "p2",
  confirm: true,
  use_saved_credentials: true,
});
assert.equal(canPreviewS3Align(cloud, emptyKeys), false);
assert.equal(canPreviewS3Align(cloud, emptyKeys, true), true);
assert.equal(canPreviewS3Align(emptyCloud, emptyKeys, true), false);

// Passphrase & bundle JSON validation
assert.match(validateBundlePassphrase("short"), /至少 8 位/);
assert.equal(validateBundlePassphrase("12345678"), "");
assert.match(validateBundlePassphrase("12345678", "87654321"), /不一致/);
assert.equal(validateBundlePassphrase("12345678", "12345678"), "");

assert.match(validateImportBundleJson("   "), /homeroll-cred/);
assert.match(validateImportBundleJson("not-json"), /无效/);
assert.match(validateImportBundleJson("[]"), /无效/);
assert.equal(validateImportBundleJson('{"format":"homeroll-s3-cred-bundle-v1"}'), "");

// Aliyun region/endpoint helpers & filename
assert.equal(inferAliyunEndpointForRegion("oss-cn-shanghai"), "https://oss-cn-shanghai.aliyuncs.com");
assert.equal(inferAliyunEndpointForRegion("cn-hangzhou"), "https://oss-cn-hangzhou.aliyuncs.com");
assert.equal(inferAliyunRegionFromEndpoint("https://oss-cn-hangzhou.aliyuncs.com"), "oss-cn-hangzhou");
assert.equal(inferAliyunRegionFromEndpoint("https://s3.example.com"), "");
assert.equal(bundleFilename("Family-Photos", "Mom Windows"), "rollmori-family-photos-mom-windows.homeroll-cred");
assert.equal(bundleFilename("", ""), "rollmori-oss.homeroll-cred");

// Error translation
assert.match(s3CredentialsErrorMessage(new Error("passphrase must be at least 8 characters")), /至少 8 位/);
assert.match(s3CredentialsErrorMessage(new Error("cipher: message authentication failed")), /解密失败/);
assert.match(s3CredentialsErrorMessage(new Error("invalid bundle format")), /格式无效/);
assert.match(s3CredentialsErrorMessage(new Error("no saved credentials")), /暂无已保存/);
assert.match(s3CredentialsErrorMessage(new Error("HTTP 403 AccessDenied")), /权限不足/);
assert.match(s3CredentialsErrorMessage(new Error("bucket is required")), /存储桶名称/);

console.log("S3 OS Vault, multi-device bundle & Aliyun provisioning helpers passed");
