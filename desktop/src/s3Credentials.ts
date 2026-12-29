import type { AliyunProvisionRequest, ArchiveCloud, S3CredentialStatus } from "./api";
import { hasCloud, normalizedCloud } from "./archive.ts";
import { tr } from "./i18n.ts";

export function vaultBackendLabel(backend?: string): string {
  switch ((backend || "").trim()) {
    case "macos-keychain":
      return tr("macOS 钥匙串");
    case "windows-dpapi":
      return tr("Windows DPAPI");
    case "linux-secret-service":
      return tr("Linux 安全存储");
    case "file-0600":
      return tr("本机加密文件");
    default:
      return backend?.trim() || tr("本机安全存储");
  }
}

// Keep the backup preference when toggling modes, but never send it for read-only access.
export function aliyunWizardPermissions(
  mode: NonNullable<AliyunProvisionRequest["mode"]> = "backup_full",
  allowRestore = true
) {
  return { mode, allow_restore: mode === "backup_full" && allowRestore };
}

export function permissionModeMeta(
  mode?: string
): { label: string; tone: "ok" | "info" | "warn" | "subtle" } {
  switch ((mode || "").trim()) {
    case "readonly":
      return { label: tr("只读"), tone: "info" };
    case "backup_full":
      return { label: tr("全量备份"), tone: "ok" };
    case "custom":
      return { label: tr("自定义权限"), tone: "subtle" };
    default:
      return { label: tr("已授权"), tone: "subtle" };
  }
}

export function hasSavedVaultForCloud(
  status: S3CredentialStatus | null | undefined,
  cloud: ArchiveCloud | null | undefined
): boolean {
  if (!status?.saved || !cloud || !hasCloud(cloud)) return false;
  const target = normalizedCloud(cloud);
  if (status.endpoint?.trim() && status.bucket?.trim()) {
    const saved = normalizedCloud({
      endpoint: status.endpoint,
      region: status.region || target.region,
      bucket: status.bucket,
      prefix: status.prefix ?? "",
      path_style: Boolean(status.path_style),
    });
    return (
      saved.endpoint === target.endpoint &&
      saved.bucket === target.bucket &&
      saved.prefix === target.prefix &&
      Boolean(saved.path_style) === Boolean(target.path_style)
    );
  }
  return Boolean(status.matches_config);
}

export function validateBundlePassphrase(passphrase: string, confirmPassphrase?: string): string {
  if (passphrase.length < 8) {
    return tr("口令长度至少 8 位，用于加密跨设备凭证包");
  }
  if (confirmPassphrase !== undefined && passphrase !== confirmPassphrase) {
    return tr("两次输入的加密口令不一致");
  }
  return "";
}

export function validateImportBundleJson(raw: string): string {
  const trimmed = raw.trim();
  if (!trimmed) {
    return tr("请先选择 .homeroll-cred 文件或粘贴加密凭证包 JSON");
  }
  try {
    const parsed = JSON.parse(trimmed);
    if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) {
      return tr("凭证包格式无效，请确认粘贴的是完整的 JSON 内容");
    }
    return "";
  } catch {
    return tr("凭证包格式无效，请确认粘贴的是完整的 JSON 内容");
  }
}

export function inferAliyunEndpointForRegion(region: string): string {
  const clean = region.trim().replace(/^oss-/, "");
  if (!clean) return "";
  return `https://oss-${clean}.aliyuncs.com`;
}

export function inferAliyunRegionFromEndpoint(endpoint: string): string {
  const match = /^https?:\/\/(oss-[a-z0-9-]+)\.aliyuncs\.com/i.exec(endpoint.trim());
  return match ? match[1].toLowerCase() : "";
}

export function bundleFilename(bucket?: string, deviceLabel?: string): string {
  const sanitize = (v?: string) =>
    (v || "")
      .trim()
      .toLowerCase()
      .replace(/[^a-z0-9_-]+/g, "-")
      .replace(/^-+|-+$/g, "");
  const parts = ["rollmori", sanitize(bucket) || "oss", sanitize(deviceLabel)].filter(Boolean);
  return `${parts.join("-")}.homeroll-cred`;
}

export function s3CredentialsErrorMessage(error: unknown): string {
  const text = error instanceof Error ? error.message : String(error);
  const lower = text.toLowerCase();
  if (lower.includes("passphrase") && (lower.includes("8") || lower.includes("short") || lower.includes("at least"))) {
    return tr("口令长度至少 8 位，用于加密跨设备凭证包");
  }
  if (
    lower.includes("decrypt") ||
    lower.includes("message authentication failed") ||
    lower.includes("wrong passphrase") ||
    lower.includes("cipher")
  ) {
    return tr("解密失败，请检查口令是否正确或凭证包是否完整");
  }
  if (lower.includes("bundle") && (lower.includes("invalid") || lower.includes("malformed") || lower.includes("unsupported"))) {
    return tr("凭证包格式无效，请确认文件内容未被篡改");
  }
  if (lower.includes("no saved") || (lower.includes("credential") && lower.includes("not found"))) {
    return tr("本机安全存储中暂无已保存的云端密钥");
  }
  if (
    lower.includes("accessdenied") ||
    lower.includes("nopermission") ||
    lower.includes("http 403") ||
    lower.includes("http 401")
  ) {
    return tr("云端权限不足或密钥无效，请检查管理员权限或改用下方手动策略。");
  }
  if (lower.includes("bucket is required") || lower.includes("bucket name is required")) {
    return tr("请先填写存储桶名称");
  }
  return text;
}
