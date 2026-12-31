export interface TierNode {
  id: string;
  name: string;
  location: string;
  kind: string;
  online: boolean;
  count: number;
  bytes: number;
  can_release: boolean;
  can_target: boolean;
}
export type Retention = "keep" | "after" | "30" | "90" | "365";
export interface TierLayout {
  levels: string[][];
  release: Record<string, Retention>;
}
export interface TierState {
  revision: string;
  nodes: TierNode[];
  layout: TierLayout;
  warnings: string[];
}
export type TierAction = "copy" | "release";
type SafetyCount = { count: number; bytes: number };
export interface TierSafety {
  verified: SafetyCount;
  missing: SafetyCount;
  unverified: SafetyCount;
  pending_cloud: SafetyCount;
  examples: { source: string; reason: "missing" | "unverified" }[];
}
export interface TierBatch {
  // Informational only. Approval is always scoped to preview_id and items.
  safety?: TierSafety;
  preview_id: string;
  next_offset?: number;
  items: {
    source: string;
    targets: string[];
    bytes: number;
    cloud_uri?: string;
    storage_class?: string;
    restore_expires_at?: string;
  }[];
  cloud?: {
    local_missing: number;
    unmapped: number;
    blocked: number;
    ready: number;
    checked: number;
    download_bytes: number;
  };
  warnings: string[];
}

export interface TierConfirmation {
  preview_id: string;
  confirm: true;
  confirm_downloads?: true;
}

// Only the items in this release preview can request a billable read.
export function tierDownloadBytes(action: TierAction, plan: TierBatch): number | undefined {
  if (action !== "release") return undefined;
  const cloudItems = plan.items?.filter(item => item.cloud_uri);
  if (!cloudItems?.length) return undefined;
  return plan.cloud?.download_bytes || cloudItems.reduce((sum, item) => sum + item.bytes, 0);
}

export function tierConfirmation(action: TierAction, plan: TierBatch, consent: boolean): TierConfirmation | undefined {
  if (!plan.preview_id || !plan.items?.length) return;
  const body: TierConfirmation = { preview_id: plan.preview_id, confirm: true };
  if (tierDownloadBytes(action, plan) !== undefined) {
    if (!consent) return;
    body.confirm_downloads = true;
  }
  return body;
}

export function accepts(node: TierNode, position: number, length: number) {
  return position === 0 || (node.can_target && (position === length - 1 || (node.kind === "local" && node.can_release)));
}

// Draft edits never mutate the saved layout. A former destination starts with
// a fresh retention choice, even if moved back within the same editing session.
export function moveTier(layout: TierLayout, node: TierNode, position: number): TierLayout {
  const { id } = node;
  const from = layout.levels.findIndex(level => level.includes(id));
  const n = layout.levels.length;
  if (!layout.levels[position] || from < 0 || from === position || !accepts(node, position, n)) return layout;
  const levels = layout.levels.map(level => level.filter(item => item !== id));
  levels[position].push(id);
  const release = { ...layout.release };
  if (position === n - 1 || from === n - 1 || !node.can_release) delete release[id];
  return { levels, release };
}

export function editStage(layout: TierLayout, index: number, remove: boolean): TierLayout {
  const levels = [...layout.levels];
  if (index < 1 || index >= levels.length) return layout;
  if (remove) {
    if (index === levels.length - 1 || levels[index].length) return layout;
    levels.splice(index, 1);
  } else {
    levels.splice(index, 0, []);
  }
  return { ...layout, levels };
}
