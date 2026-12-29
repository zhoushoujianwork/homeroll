import type { DedupeCluster, DedupeOverviewResponse, Replica } from "./api";

export type KeepPolicyId =
  | "auto"
  | "prefer_source"
  | "clean_source"
  | "highest_quality"
  | "shortest_path";

export type DedupeCategoryKey =
  | "reclaimable_local"
  | "cloud_backed_up"
  | "photos_library"
  | "sequence_frames"
  | "cloud_intra_dup"
  | "same_path_overlap";

export interface DedupeCategoryMeta {
  label: string;
  shortLabel: string;
  color: string;
  tone: "warn" | "ok" | "info" | "subtle";
  guidance: string;
}

export interface ControlledSelectionStats {
  activeGroups: number;
  skippedGroups: number;
  trashableCopies: number;
  reclaimableBytes: number;
}

function canonicalReplicaId(cluster: DedupeCluster): string {
  if (cluster.canonical_replica_id) {
    if (!cluster.replicas.length || cluster.replicas.some((r) => r.id === cluster.canonical_replica_id)) {
      return cluster.canonical_replica_id;
    }
  }
  return cluster.replicas[0]?.id || "";
}

function compareQualityThenSize(a: Replica, b: Replica): number {
  const qDiff = (b.quality_score || 0) - (a.quality_score || 0);
  if (qDiff !== 0) return qDiff;
  const sDiff = (b.size_bytes || 0) - (a.size_bytes || 0);
  if (sDiff !== 0) return sDiff;
  return a.id.localeCompare(b.id);
}

function compareHighestQuality(a: Replica, b: Replica): number {
  const qDiff = (b.quality_score || 0) - (a.quality_score || 0);
  if (qDiff !== 0) return qDiff;
  const pxA = (a.width || 0) * (a.height || 0);
  const pxB = (b.width || 0) * (b.height || 0);
  if (pxB !== pxA) return pxB - pxA;
  const sDiff = (b.size_bytes || 0) - (a.size_bytes || 0);
  if (sDiff !== 0) return sDiff;
  return a.id.localeCompare(b.id);
}

function pathDepth(uri: string): number {
  let depth = 0;
  for (let i = 0; i < uri.length; i++) {
    if (uri.charCodeAt(i) === 47) depth++;
  }
  return depth;
}

function compareShortestPath(a: Replica, b: Replica): number {
  const uriA = a.uri || "";
  const uriB = b.uri || "";
  const depthDiff = pathDepth(uriA) - pathDepth(uriB);
  if (depthDiff !== 0) return depthDiff;
  const lenDiff = uriA.length - uriB.length;
  if (lenDiff !== 0) return lenDiff;
  const qDiff = (b.quality_score || 0) - (a.quality_score || 0);
  if (qDiff !== 0) return qDiff;
  return a.id.localeCompare(b.id);
}

export function pickKeepReplicaForCluster(
  cluster: DedupeCluster,
  policy: KeepPolicyId,
  targetSourceId: string
): string {
  const replicas = cluster.replicas ?? [];
  const fallback = canonicalReplicaId(cluster);
  if (replicas.length === 0) return fallback;

  switch (policy) {
    case "auto":
      return cluster.canonical_replica_id || replicas[0]?.id || "";
    case "prefer_source": {
      if (!targetSourceId) return fallback;
      const matches = replicas.filter((r) => r.source_id === targetSourceId);
      if (matches.length === 0) return fallback;
      matches.sort(compareQualityThenSize);
      return matches[0].id;
    }
    case "clean_source": {
      if (!targetSourceId) return fallback;
      const others = replicas.filter((r) => r.source_id !== targetSourceId);
      if (others.length === 0) return fallback;
      others.sort(compareQualityThenSize);
      return others[0].id;
    }
    case "highest_quality": {
      const sorted = [...replicas].sort(compareHighestQuality);
      return sorted[0].id;
    }
    case "shortest_path": {
      const sorted = [...replicas].sort(compareShortestPath);
      return sorted[0].id;
    }
    default:
      return fallback;
  }
}

export function buildPolicyKeepOverrides(
  clusters: DedupeCluster[],
  policy: KeepPolicyId,
  targetSourceId: string
): Record<string, string> {
  const overrides: Record<string, string> = {};
  for (const cluster of clusters) {
    const picked = pickKeepReplicaForCluster(cluster, policy, targetSourceId);
    if (picked) {
      overrides[cluster.asset_id] = picked;
    }
  }
  return overrides;
}

export function filterExactClustersBySource(
  clusters: DedupeCluster[],
  sourceId: string
): DedupeCluster[] {
  if (!sourceId) return clusters;
  return clusters.filter((cluster) =>
    (cluster.replicas ?? []).some((r) => r.source_id === sourceId)
  );
}

export function computeControlledSelectionStats(
  clusters: DedupeCluster[],
  keepOverrides: Record<string, string>,
  skippedAssetIds: ReadonlySet<string>
): ControlledSelectionStats {
  let activeGroups = 0;
  let skippedGroups = 0;
  let trashableCopies = 0;
  let reclaimableBytes = 0;

  for (const cluster of clusters) {
    if (skippedAssetIds.has(cluster.asset_id)) {
      skippedGroups++;
      continue;
    }
    const replicas = cluster.replicas ?? [];
    const override = keepOverrides[cluster.asset_id];
    const keepId =
      override && replicas.some((r) => r.id === override)
        ? override
        : canonicalReplicaId(cluster);
    const redundant = replicas.filter((r) => r.id !== keepId);
    activeGroups++;
    trashableCopies += redundant.length;
    for (const rep of redundant) {
      reclaimableBytes += rep.size_bytes || 0;
    }
  }

  return {
    activeGroups,
    skippedGroups,
    trashableCopies,
    reclaimableBytes,
  };
}

export function dedupeCategoryMeta(key: string): DedupeCategoryMeta {
  switch (key) {
    case "reclaimable_local":
      return {
        label: "可清理本地重复",
        shortLabel: "本地重复",
        color: "#ff9f0a",
        tone: "warn",
        guidance:
          "以下为本地目录中 SHA-256 完全一致的多份副本。可按保留策略批量指定保留位置，先预览再安全移入废纸篓，随时支持一键还原。",
      };
    case "cloud_backed_up":
      return {
        label: "本地与云端索引",
        shortLabel: "本地与云端",
        color: "#30d158",
        tone: "ok",
        guidance:
          "本地与云端记录已关联。这里只读展示位置，无法据此确认内容完全一致或备份完整。",
      };
    case "photos_library":
      return {
        label: "苹果图库受保护",
        shortLabel: "苹果图库包",
        color: "#ff375f",
        tone: "info",
        guidance:
          "涉及 macOS 苹果相册（.photoslibrary）只读受保护副本。请勿直接删除图库包内部文件，以免损坏系统图库数据库；如需去重请在「照片」App 内置的重复项目工具中处理。",
      };
    case "cloud_intra_dup":
      return {
        label: "云端多路径索引",
        shortLabel: "云端多路径",
        color: "#0a84ff",
        tone: "info",
        guidance:
          "同一项关联了多个云端路径，可能跨来源。索引匹配不能确认内容完全一致，这里只读展示。",
      };
    case "sequence_frames":
      return {
        label: "连拍与序列帧",
        shortLabel: "序列帧",
        color: "#bf5af2",
        tone: "subtle",
        guidance:
          "已识别为视频/动态图/延时或动画序列帧，默认受保护避免误删导致序列断裂。可在「位置与归档」核对所在目录。",
      };
    case "same_path_overlap":
      return {
        label: "同路径重复索引",
        shortLabel: "同路径重叠",
        color: "#8e8e93",
        tone: "subtle",
        guidance:
          "多个输入源包含父子目录重叠并索引了同一磁盘路径，未额外占用任何磁盘空间。可在「输入源」中移除重复接入的子目录源以消除重叠。",
      };
    default:
      return {
        label: "其他只读重复",
        shortLabel: "其他重复",
        color: "#8e8e93",
        tone: "subtle",
        guidance:
          "此分类当前为只读受保护状态，HomeRoll 不会自动改动原始文件；点击「位置与归档」可查看全部副本路径。",
      };
  }
}

export const insightPageSize = 80;

export function insightPage(data: DedupeOverviewResponse, category: string) {
  const total = (data.breakdown.categories ?? []).reduce((sum, entry) =>
    sum + ((category ? entry.key === category : entry.key !== "reclaimable_local") ? entry.groups : 0), 0);
  const limit = data.limit ?? 0;
  const supported = Number.isInteger(limit) && limit > 0 && data.offset != null && data.category != null;
  const offset = supported ? (data.offset ?? 0) : 0;
  const count = data.insights?.length ?? 0;
  const last = supported && total ? Math.floor((total - 1) / limit) * limit : 0;
  return { total, count, offset, limit, last, supported };
}
