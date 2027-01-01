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
  workspace?: string;
  release: Record<string, Retention>;
}
export interface TierState {
  revision: string;
  workspace_auto?: boolean;
  workspace_disabled?: boolean;
  nodes: TierNode[];
  layout: TierLayout;
  warnings: string[];
}
export type TierAction = "copy" | "stage" | "finish" | "release";
export type TierRunAction = TierAction | "ready" | "workspace_release";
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
    original_name?: string;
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
  selected_indices?: number[];
}

// Only the items in this release preview can request a billable read.
export function tierDownloadBytes(action: TierRunAction, plan: TierBatch): number | undefined {
  if (action !== "release" && action !== "workspace_release") return undefined;
  const cloudItems = plan.items?.filter(item => item.cloud_uri);
  if (!cloudItems?.length) return undefined;
  return plan.cloud?.download_bytes || cloudItems.reduce((sum, item) => sum + item.bytes, 0);
}

export function tierConfirmation(action: TierRunAction, plan: TierBatch, consent: boolean, selected?: number[]): TierConfirmation | undefined {
  if (!plan.preview_id || !plan.items?.length) return;
  const body: TierConfirmation = { preview_id: plan.preview_id, confirm: true };
  if (action === "stage" || action === "finish" || action === "ready" || action === "workspace_release") {
    if (!selected?.length || new Set(selected).size !== selected.length ||
        selected.some(i => !Number.isInteger(i) || i < 0 || i >= plan.items.length)) return;
    body.selected_indices = [...selected].sort((a, b) => a - b);
  }
  if (tierDownloadBytes(action, plan) !== undefined) {
    if (!consent) return;
    body.confirm_downloads = true;
  }
  return body;
}

export function accepts(node: TierNode, position: number, length: number) {
  return position === 0 || (node.can_target && (position === length - 1 || (node.kind === "local" && node.can_release)));
}

// Core owns detection. Keep the indication during unrelated edits only.
export function workspaceSelection(state: TierState, layout: TierLayout) {
  if (!layout.workspace) return state.workspace_disabled || state.layout.workspace ? "off" : "unmatched";
  return state.workspace_auto && layout.workspace === state.layout.workspace ? "auto" : "manual";
}

// A workspace replaces only an empty middle tier or its sole existing member.
// Never collapse unrelated staging tiers as a side effect of choosing a disk.
export function setWorkspace(layout: TierLayout, node?: TierNode): TierLayout {
  const { levels, workspace } = layout;
  if (!node && !workspace) return layout;
  if (levels.length < 2 || levels.length > 3) return layout;
  if (node && (!accepts(node, 1, 3) || node.id === workspace || !levels.some(level => level.includes(node.id)))) return layout;
  if (levels.length === 3 && levels[1].some(id => id !== (workspace || node?.id))) return layout;
  const inputs = levels[0].filter(id => id !== node?.id);
  if (workspace) inputs.push(workspace);
  const peers = levels[levels.length - 1].filter(id => id !== node?.id);
  const release = { ...layout.release };
  if (workspace) release[workspace] = "keep";
  if (!node) return { levels: [inputs, peers], release };
  release[node.id] = "keep";
  return { levels: [inputs, [node.id], peers], release, workspace: node.id };
}

// Draft edits never mutate the saved layout. A former destination starts with
// a fresh retention choice, even if moved back within the same editing session.
export function moveTier(layout: TierLayout, node: TierNode, position: number): TierLayout {
  const { id } = node;
  const from = layout.levels.findIndex(level => level.includes(id));
  const n = layout.levels.length;
  if (!layout.levels[position] || from < 0 || from === position || !accepts(node, position, n)) return layout;
  if (layout.workspace && position === 1) return setWorkspace(layout, node);
  if (id === layout.workspace) {
    const cleared = setWorkspace(layout);
    return position === 0 ? cleared : moveTier(cleared, node, 1);
  }
  const levels = layout.levels.map(level => level.filter(item => item !== id));
  levels[position].push(id);
  const release = { ...layout.release };
  if (position === n - 1 || from === n - 1 || !node.can_release) delete release[id];
  return { ...layout, levels, release };
}

export function editStage(layout: TierLayout, index: number, remove: boolean): TierLayout {
  const levels = [...layout.levels];
  if (layout.workspace || index < 1 || index >= levels.length) return layout;
  if (remove) {
    if (index === levels.length - 1 || levels[index].length) return layout;
    levels.splice(index, 1);
  } else {
    levels.splice(index, 0, []);
  }
  return { ...layout, levels };
}
