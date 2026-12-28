import type { ArchiveMode, ScanJob } from "./api";

export type Route = "lan" | "local" | "upload" | "download" | "public" | "mark";
export const walkthrough: Route[] = ["lan", "local", "upload", "public", "download", "mark"];

export function activeRoute(job?: ScanJob): Route | undefined {
  if (job?.status !== "running" || job.queued) return;
  return job.archive_targets?.find(t => t.status === "running")?.direction;
}

export function flowPaths(mode: ArchiveMode) {
  const paths: Route[] = ["lan"];
  if (mode !== "s3-oss") paths.push("local");
  if (mode !== "local") paths.push("public", "upload");
  if (mode === "both") paths.push("download");
  return paths;
}
