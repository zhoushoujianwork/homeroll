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
