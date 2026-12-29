import type { CopyTrace } from "./api";

// Identifies a video for metadata and poster handling, not native codec support.
// Insta360 INSV contains video; INSP is a still panorama.
const VIDEO_EXTENSIONS = [
  ".mp4", ".mov", ".m4v", ".webm", ".mkv", ".avi", ".3gp", ".mts", ".m2ts", ".wmv", ".insv",
];

export function isVideoAsset(mediaType?: string, name?: string, uri?: string): boolean {
  if (mediaType === "video") return true;
  const lower = (name || uri || "").toLowerCase();
  return VIDEO_EXTENSIONS.some((ext) => lower.endsWith(ext));
}

// /media/video accepts a replica ID, not the companion asset ID.
// Only use verified on-disk copies. Never trigger cloud retrieval for a Live Photo.
export function localLiveReplica(companionID: string, trace: CopyTrace): string | undefined {
  if (!companionID || trace.asset_id !== companionID) return;
  return trace.copies?.find(copy => copy.status === "verified" && copy.replica_id &&
    copy.uri && !copy.uri.includes("://") && copy.source_kind !== "s3-oss")?.replica_id;
}
