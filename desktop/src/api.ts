import type { PrintSelection, PrintStatus, PrintDiscovery, PrintPreview, PrintProfile, PrintPluginCatalogResponse } from "./printing";
import type { TierState, TierLayout, TierBatch, TierRunAction, TierConfirmation } from "./tierLayout";
import { tr } from "./i18n";
import { readPhotoReview, type ReviewBatch, type ReviewEvent, type ReviewProgress } from "./photoReview";
import {
  confirmedIndex, type DiscoveryStatus, type IndexEdit, type IndexEvent, type IndexPreview,
  type Search, type Results,
} from "./discovery";
import type { Dimension, GroupResponse, PhotoMetadata } from "./explore";
import { confirmedRun, readOllamaRun, type OllamaPlan, type OllamaProgress, type OllamaStatus } from "./ollama";

export interface SourceHealth {
  source_id: string;
  state: "online" | "offline" | "denied" | "unknown" | "managed";
  archived_bytes: number;
  archived_assets: number;
}

export interface SourceStats {
  total_items: number;
  unique_assets: number;
  contributed_assets: number;
  duplicate_items: number;
  exclusive_assets: number;
  total_bytes: number;
}

export interface Source {
  config_json?: string;
  id: string;
  family_id: string;
  member_id: string;
  name: string;
  kind: string;
  location: string;
  priority: number;
  read_only: boolean;
  last_scan_at?: string;
  stats?: SourceStats;
}

export interface Member {
  id: string;
  family_id: string;
  name: string;
  role: string;
  created_at: string;
}

export interface LibraryInfo {
  path: string;
  source_id: string;
  photos: number;
  videos: number;
  bytes: number;
  available_bytes: number;
  total_bytes: number;
}

export interface LedgerSummary {
  library?: LibraryInfo;
  family_name: string;
  members_count: number;
  sources_count: number;
  assets_count: number;
  archived_assets_count?: number;
  replicas_count: number;
  duplicate_groups: number;
  local_duplicate_groups?: number;
  reclaimable_bytes: number;
  by_media_type: Record<string, number>;
  by_source_kind: Record<string, number>;
  dedupe_breakdown?: DedupeBreakdown;
  members?: Member[];
  sources: Source[];
}

export interface ConnectorSpec {
  kind: string;
  display_name: string;
  status: "ready" | "adapter_ready" | "planned";
  platforms: string[];
  capabilities: string[];
  description: string;
}

export interface AssetOrigin {
  source_id: string;
  source_name: string;
  source_kind: string;
  device_name?: string;
  device_model?: string;
  origin_dir?: string;
  origin_name?: string;
  is_mobile?: boolean;
}

export interface AssetCopyLocation {
  source_kind: string;
  source_name: string;
  is_mobile?: boolean;
  archive?: boolean;
}

export interface Asset {
  copy_locations?: AssetCopyLocation[];
  id: string;
  media_type: string;
  capture_time?: string;
  metadata?: PhotoMetadata;
  date_source: string;
  date_reliable: boolean;
  pair_group?: string;
  pair_role?: string;
  live_video_id?: string;
  category: string;
  canonical_replica_id?: string;
  primary_sha256: string;
  original_name?: string;
  canonical_uri?: string;
  size_bytes?: number;
  width?: number;
  height?: number;
  tags?: string[];
  ocr_snippet?: string;
  archived?: boolean;
  archived_at?: string;
  archived_path?: string;
  source_id?: string;
  source_name?: string;
  source_kind?: string;
  origin_dir?: string;
  origins?: AssetOrigin[];
  storage_class?: string;
  restore_status?: string;
  preview_cached?: boolean;
}

export interface TagSummary {
  tag: string;
  group: "document" | "scene" | "media" | "custom" | string;
  count: number;
  cover_asset_id?: string;
  cover_replica_id?: string;
  cover_uri?: string;
  cover_name?: string;
  cover_media_type?: string;
}

export interface TagListResponse {
  total_tagged_assets: number;
  untagged_local_assets: number;
  vision_available: boolean;
  tags: TagSummary[];
}

export interface Replica {
  id: string;
  asset_id: string;
  source_id: string;
  uri: string;
  original_name: string;
  origin_dir?: string;
  size_bytes: number;
  sha256: string;
  perceptual_hash?: string;
  width?: number;
  height?: number;
  quality_score: number;
  status: string;
  storage_class?: string;
  restore_status?: string;
}

export interface DedupeCluster {
  sha256: string;
  asset_id: string;
  canonical_replica_id: string;
  replica_count: number;
  reclaimable_bytes: number;
  replicas: Replica[];
}

export interface DedupeCategorySummary {
  key:
    | "reclaimable_local"
    | "cloud_backed_up"
    | "photos_library"
    | "sequence_frames"
    | "cloud_intra_dup"
    | "same_path_overlap"
    | string;
  groups: number;
  extra_replicas: number;
  bytes: number;
  actionable: boolean;
}

export interface DedupeBreakdown {
  total_multi_assets: number;
  total_extra_replicas: number;
  reclaimable_groups: number;
  reclaimable_copies: number;
  reclaimable_bytes: number;
  cloud_backed_groups: number;
  protected_groups: number;
  protected_replicas: number;
  protected_bytes: number;
  overlap_groups: number;
  overlap_replicas: number;
  categories: DedupeCategorySummary[];
}

export interface DedupeInsightItem {
  asset_id: string;
  category: string;
  original_name: string;
  replica_count: number;
  extra_bytes: number;
  canonical_replica_id: string;
  reason: string;
  replicas: Replica[];
}

export interface DedupeOverviewResponse {
  // Older daemons return only the first page and omit pagination metadata.
  category?: string;
  offset?: number;
  limit?: number;
  source_id: string;
  breakdown: DedupeBreakdown;
  insights: DedupeInsightItem[];
}

export type CopyStatus = "verified" | "changed" | "unavailable" | "unverified";

export interface CopyTrace {
  asset_id: string;
  copies: Array<{
    replica_id: string;
    source_name: string;
    source_kind?: string;
    uri: string;
    original_name: string;
    origin_dir?: string;
    size_bytes: number;
    status: CopyStatus;
  }>;
  archives: Array<{ uri: string; compressed: boolean; status: CopyStatus }>;
  origins?: AssetOrigin[];
}

export interface SimilarMember {
  relation: "reference" | "possible_compressed" | "visual";
  copy_count: number;
  archive_count: number;
  capture_time?: string;
  date_reliable: boolean;
  asset_id: string;
  replica: Replica;
  hamming_distance: number;
  is_recommended_master: boolean;
}

export interface SimilarCluster {
  preferred_asset_id?: string;
  cluster_id: string;
  canonical_asset_id: string;
  canonical_replica_id: string;
  max_distance: number;
  reclaimable_bytes: number;
  members: SimilarMember[];
}

export interface BurstStack {
  stack_id: string;
  cover_asset_id: string;
  cover_replica_id: string;
  count: number;
  start_time?: string;
  end_time?: string;
  span_seconds: number;
  reason: string;
  reclaimable_bytes: number;
  assets: Asset[];
}

export interface ApplyResult {
  plan_id: string;
  target_location: string;
  status: string;
  copied_count: number;
  quarantined_count: number;
  skipped_existing: number;
  skipped_duplicates: number;
  bytes_written: number;
  compressed_count?: number;
  bytes_saved?: number;
  skipped_burst?: number;
  skipped_archived?: number;
  skipped_non_local?: number;
  errors?: string[];
}

export interface SyncPlanItem {
  asset_id: string;
  replica_id: string;
  action:
    | "archive_copy"
    | "archive_compress"
    | "skip_duplicate"
    | "skip_burst"
    | "skip_screenshot"
    | "skip_archived"
    | "quarantine_nonphoto";
  source_uri: string;
  target_rel_path: string;
  size_bytes: number;
  reason: string;
  compress?: boolean;
  quality?: number;
  max_edge?: number;
  estimated_bytes?: number;
}

export type ArchiveMode = "local" | "s3-oss" | "both";

export type LifecycleStorageClass = "IA" | "Archive" | "ColdArchive" | "DeepColdArchive";

export interface CloudTierRule {
  after_days: number;
  storage_class: LifecycleStorageClass;
}

export interface ArchiveCloud {
  endpoint: string;
  region: string;
  bucket: string;
  prefix: string;
  path_style: boolean;
  default_storage_class?: "" | "Standard" | LifecycleStorageClass | "auto_by_age";
  require_local_preview?: boolean;
  upload_standard_thumbnail?: boolean;
  lifecycle_rules?: CloudTierRule[];
}

export interface ArchiveKeys {
  access_key_id: string;
  secret_access_key: string;
}

export interface ArchivePull {
  count: number;
  bytes: number;
  cold_count: number;
  unverified_count: number;
  deleted_count: number;
  matched_count: number;
}

type CoverageGap = "missing" | "cloud_only";
export type AdviceGroup = "advice_mobile" | "advice_panorama" | "advice_other";
export type RepairGroup = CoverageGap | "unregistered" | AdviceGroup;
export type AdviceTotal = { count: number; bytes: number };
export type AdviceAction = AdviceTotal & { source_id: string; group: AdviceGroup };
export type BackupAdvice = Record<"missing" | "mobile" | "panorama" | "other" | "cloud_only" | "sequence" | "unavailable", AdviceTotal> & {
  actions: AdviceAction[];
};
export interface ArchiveRepair {
  repair_source_id: string;
  repair_group: RepairGroup;
}
export interface ArchiveCoverageSource {
  source_id: string;
  name: string;
  coverage: Record<CoverageGap | "local_only" | "both", { count: number; bytes: number }>;
}

export interface ExistingBackup {
  asset_id: string;
  source_path: string;
  backup_path: string;
  bytes: number;
}
export interface ExistingRecord extends ExistingBackup { verified_at: string }
export interface ExistingPreview {
  source_id: string;
  root: string;
  preview_id: string;
  checked: number;
  unmatched: number;
  skipped: number;
  deferred: number;
  items: ExistingBackup[];
}
export type ExistingTask = { state: "idle" } | {
  state: "running" | "paused" | "completed" | "failed";
  task_id: string;
  source_id: string;
  root: string;
  total: number;
  matched: number;
  reused: number;
  read_bytes: number;
  restored?: boolean;
  preview?: ExistingPreview;
};
export type ExistingCommand =
  | { action: "start"; source_id: string; root: string }
  | { action: "pause" | "resume" | "cancel"; task_id: string };

export interface ArchivePreview extends Partial<ArchiveRepair> {
  pull?: ArchivePull;
  trial?: boolean;
  preview_id: string;
  auto_preview_id?: string;
  plans: SyncPlan[];
}

export type ArchiveReserve = 10_000_000_000 | 50_000_000_000;
export type ArchiveAutoRequest =
  | { enabled: true; preview_id: string; confirm: true; reserve_bytes: ArchiveReserve }
  | { enabled: false; confirm: true };

export interface ArchiveAuto {
  enabled: boolean;
  state: "off" | "waiting" | "checking" | "running" | "idle" | "offline" | "low_space" | "retry" | "changed" | "paused";
  reserve_bytes: number;
  pending: number;
  concurrency?: number;
  max_concurrency?: number;
  pacing_reason?: string;
  next_check_at?: string;
  last_error?: string;
  job_id?: string;
}

export interface ArchiveTarget {
  direction?: "local" | "upload" | "download";
  target_kind: Exclude<ArchiveMode, "both"> | "google-photos";
  target_location: string;
  status: ScanJob["status"] | "pending";
  total_items: number;
  processed_items: number;
  copied_count: number;
  compressed_count: number;
  skipped_existing: number;
  skipped_archived: number;
  skipped_non_local: number;
  bytes_written: number;
  error?: string;
}

export interface SyncPlan {
  non_local_count?: number;
  id: string;
  target_kind: string;
  target_location: string;
  status: string;
  total_items: number;
  copy_count: number;
  skip_count: number;
  quarantine_count: number;
  total_copy_bytes: number;
  created_at: string;
  items: SyncPlanItem[];
  compress_count?: number;
  burst_skipped_count?: number;
  already_archived_count?: number;
  estimated_saved_bytes?: number;
  estimated_write_bytes?: number;
  screenshot_mode?: string;
  burst_mode?: string;
}

export interface ArchivedRecord {
  id: string;
  asset_id: string;
  replica_id: string;
  primary_sha256: string;
  target_kind: string;
  target_location: string;
  dest_rel_path: string;
  dest_abs_path: string;
  compressed: boolean;
  source_bytes: number;
  written_bytes: number;
  saved_bytes: number;
  plan_id?: string;
  archived_at: string;
}

export interface StorageVolume {
  name: string;
  mount_path: string;
  suggested_path: string;
  total_bytes: number;
  free_bytes: number;
  used_bytes: number;
  writable: boolean;
  is_external: boolean;
  already_configured: boolean;
}

export interface ArchiveConfig {
  cloud?: ArchiveCloud;
  local_archived_count: number;
  cloud_archived_count: number;
  both_archived_count: number;
  configured: boolean;
  target_kind: string;
  target_location: string;
  volume_name: string;
  screenshot_mode: "compress" | "original" | "skip";
  screenshot_quality: number;
  screenshot_max_edge: number;
  burst_mode: "best_only" | "all";
  keep_one_source?: boolean;
  last_aligned_at?: string;
  last_plan_id?: string;
  updated_at?: string;
  volume_online: boolean;
  free_bytes: number;
  total_bytes: number;
  screenshot_count: number;
  screenshot_bytes: number;
  estimated_screenshot_savings: number;
}

export interface CleanupCandidate {
  cluster_id: string;
  cluster_kind: string; // "exact" | "burst" | "post_align"
  replica_id: string;
  keep_replica_id?: string;
  keep_archive_path?: string;
  original_name: string;
  uri: string;
  width?: number;
  height?: number;
  size_bytes: number;
  hamming_distance?: number;
  action: "move_to_trash" | "skip_non_local" | "skip_archive_unverified" | "skip_unverified";
  reason: string;
}

export interface CleanupGroup {
  cluster_id: string;
  cluster_kind: string;
  keep_replica_id?: string;
  keep_archive_path?: string;
  keep_original_name: string;
  keep_uri: string;
  keep_width?: number;
  keep_height?: number;
  keep_size_bytes: number;
  reclaimable_bytes: number;
  redundant: CleanupCandidate[];
}

export interface CleanupPlan {
  scope: string;
  max_distance: number;
  group_count: number;
  trashable_count: number;
  skipped_remote_count: number;
  skipped_offline_count?: number;
  target_location?: string;
  keep_one_source?: boolean;
  kept_source_count?: number;
  archive_online?: boolean;
  reclaimable_bytes: number;
  groups: CleanupGroup[];
}

export interface LocalCandidate {
  path: string;
  name: string;
  kind: string;
  tag: string;
  media_count: number;
  total_bytes: number;
  has_more: boolean;
  sample_names?: string[];
  already_connected: boolean;
  source_id?: string;
  note?: string;
}

export interface RescanReport {
  sources_rescanned: number;
  media_indexed: number;
  new_assets: number;
  duplicate_hits: number;
  skipped_unchanged: number;
  errors?: string[];
}

export interface ScanJob {
  archive_trial?: boolean;
  archive_repair_source_id?: string;
  archive_repair_group?: RepairGroup;
  archive_auto?: boolean;
  archive_targets?: ArchiveTarget[];
  id: string;
  kind: string;
  source_name: string;
  location: string;
  status: "running" | "completed" | "cancelled" | "failed";
  scanned_files: number;
  media_indexed: number;
  new_assets: number;
  duplicate_hits: number;
  skipped_unchanged: number;
  bytes_hashed: number;
  current_file?: string;
  error?: string;
  started_at: string;
  updated_at: string;
  finished_at?: string;
  plan_id?: string;
  total_items?: number;
  processed_items?: number;
  copied_count?: number;
  compressed_count?: number;
  skipped_existing?: number;
  skipped_archived?: number;
  skipped_non_local?: number;
  bytes_written?: number;
  bytes_saved?: number;
  tagged_count?: number;
  trashed_count?: number;
  skipped_count?: number;
  reclaimed_bytes?: number;
  queued?: boolean;
  concurrency?: number;
  max_concurrency?: number;
  pacing_reason?: string;
  advice_result?: CleanupAdviceResponse;
}

export type DeletionScope = "replica" | "local_archive" | "cloud_archive" | "all_archives";
export type ArchiveDeletionState = "pending" | "absent" | "not_selected" | "unknown";

export interface CleanupMarkPreview {
  preview_id: string;
  local_count: number;
  cloud_count: number;
}

export interface CleanupLog {
  batch_id?: string;
  archive_trashed?: boolean;
  deletion_scope?: DeletionScope;
  local_state?: ArchiveDeletionState;
  cloud_state?: ArchiveDeletionState;
  id: string;
  replica_id: string;
  asset_id: string;
  original_name: string;
  original_uri: string;
  trashed_uri: string;
  size_bytes: number;
  reason: string;
  status: string;
  created_at: string;
}

export interface RestorePreview {
  log: CleanupLog;
  preview_id: string;
  blocked: "" | "occupied" | "missing" | "changed" | "unsafe" | "archive_trashed" | "restored";
}

export interface CleanupBatch {
  batch_id: string;
  created_at: string;
  count: number;
  bytes: number;
}

export interface BatchReview {
  batch_id: string;
  preview_id: string;
  items: Pick<RestorePreview, "log" | "blocked">[];
}

export interface BatchResult {
  batch_id: string;
  restored_ids: string[];
  skipped: { log_id: string; blocked: Exclude<RestorePreview["blocked"], ""> }[];
}

export interface CleanupActionItem {
  cluster_kind?: "exact" | "burst" | "post_align" | "discarded";
  cluster_id?: string;
  replica_id: string;
  keep_replica_id?: string;
  keep_archive_path?: string;
  reason?: string;
}

export interface CleanupResult {
  trashed_count: number;
  skipped_count: number;
  reclaimed_bytes: number;
  logs: CleanupLog[];
  errors?: string[];
}

export interface BYOKConfig {
  base_url: string;
  api_key: string;
  model: string;
  send_thumbnails: boolean;
}

export interface AIProviderModel {
  id: string;
  label: string;
  vision: boolean;
  note?: string;
}

export interface AIProviderPreset {
  id: string; // "qwen" | "gemini" | "openai" | "deepseek" | "zhipu" | "siliconflow" | "openrouter" | "ollama" | "custom"
  name: string;
  badge: string;
  region: "cn" | "global" | "local" | string;
  base_url: string;
  default_model: string;
  requires_key: boolean;
  supports_vision: boolean;
  key_placeholder: string;
  console_url?: string;
  docs_url?: string;
  key_hint: string;
  models: AIProviderModel[];
  local_detected?: boolean;
  local_models?: string[];
}

export interface SavedAIConfig {
  configured: boolean;
  provider_id: string;
  base_url: string;
  api_key: string;
  has_api_key: boolean;
  api_key_masked?: string;
  model: string;
  send_thumbnails: boolean;
  verified_at?: string;
  last_test_reply?: string;
  updated_at?: string;
}

export interface ClusterAdvice {
  cluster_id: string;
  recommended_keep_replica_id: string;
  confidence: string;
  reason: string;
  suggest_trash_redundant: boolean;
}

export interface CleanupAdviceResponse {
  model: string;
  summary: string;
  advices: ClusterAdvice[];
}

export interface HarnessStatus {
  id: string; // "codex" | "claude" | "agy" | "opencode" | "gemini" | "cursor"
  name: string;
  kind: "cli" | "ide" | string;
  detected: boolean;
  binary_path?: string;
  config_path?: string;
  skill_path?: string;
  mcp_configured: boolean;
  skill_installed: boolean;
  plugin_installed: boolean;
  recognized: boolean;
  health_status: "healthy" | "configured_only" | "not_installed" | "not_detected" | "error" | string;
  health_detail: string;
  mcp_tool_count: number;
  bridge_live: boolean;
  can_install: boolean;
  can_launch_terminal: boolean;
  launch_command?: string;
  last_checked_at?: string;
}

export interface HarnessReport {
  core_binary: string;
  core_binary_exists: boolean;
  bridge_socket: string;
  bridge_live: boolean;
  mcp_tool_count: number;
  detected_count: number;
  installed_count: number;
  healthy_count: number;
  harnesses: HarnessStatus[];
}

export interface LaunchTerminalResult {
  ok: boolean;
  harness_id: string;
  terminal: string;
  command: string;
}

export type UpdatePhase =
  | "idle"
  | "checking"
  | "up_to_date"
  | "available"
  | "downloading"
  | "verifying"
  | "ready"
  | "installing"
  | "error"
  | "disabled";

export interface AppInfo {
  verify_hidden?: boolean;
  name: string;
  version: string;
  build: number;
  channel: "dev" | "release" | string;
  prerelease: boolean;
  bundle_id: string;
  bundle_path: string;
  os_version: string;
  platform: string;
  min_macos: string;
  core_url: string;
  core_reachable: boolean;
}

export interface UpdateState {
  phase: UpdatePhase;
  installed_version: string;
  installed_build: number;
  channel: "dev" | "release" | string;
  prerelease?: boolean;
  platform?: string;
  os_version?: string;
  bundle_id?: string;
  feed_url?: string;
  auto_check: boolean;
  auto_download: boolean;
  last_checked_at?: string;
  target_version?: string;
  target_build?: number;
  target_channel?: string;
  target_min_os?: string;
  target_pub_date?: string;
  release_notes?: string[];
  installed_release_notes?: string[];
  staged_artifact_path?: string;
  staged_sha256?: string;
  downloaded_bytes?: number;
  total_bytes?: number;
  progress?: number;
  install_on_quit?: boolean;
  deferred_version?: string;
  error?: string;
  error_code?: string;
  check_count?: number;
}

export interface UIState {
  active_tab: string;
  selected_asset_id?: string;
  last_action?: string;
  last_action_by?: string;
  last_plan_id?: string;
  window_title: string;
  connected_ui: number;
  updated_at: string;
  app_version?: string;
  app_build?: number;
  app_channel?: string;
  bundle_id?: string;
  update_popover_open?: boolean;
  updater?: UpdateState;
}

export interface MobileDeviceInfo {
  member_id?: string;
  id: string;
  name: string;
  device_model?: string;
  device_model_id?: string;
  os_version?: string;
  platform: string;
  app_version: string;
  created_at: string;
  last_seen_at: string;
  uploaded_count: number;
  revoked: boolean;
}

export interface PendingMobileRequest {
  purpose?: string;
  cloud_target?: string;
  request_id: string;
  device_name: string;
  device_model?: string;
  device_model_id?: string;
  os_version?: string;
  platform: string;
  app_version?: string;
  sas_code: string;
  created_at: string;
  expires_at: number;
}

export interface FamilyInboxPreview {
  shared_devices?: number;
  preview_id: string;
  count: number;
  bytes: number;
  devices: number;
  target: string;
  local: string;
}

export interface MobileStatus {
  online_count?: number;
  running: boolean;
  enabled: boolean;
  available: boolean;
  last_error?: string;
  paired_device_name?: string;
  paired_shared_cloud?: boolean;
  host: string;
  port: number;
  listen_addr: string;
  inbox_dir: string;
  protocol_version: number;
  total_ingested: number;
  devices: MobileDeviceInfo[];
  pending_requests?: PendingMobileRequest[];
  storage_pipeline?: string;
  archive_configured?: boolean;
  archive_target_label?: string;
  auto_archive_enabled?: boolean;
  auto_archive_state?: string;
  inbox_staging_count?: number;
  inbox_staging_bytes?: number;
  inbox_releasable_count?: number;
  inbox_releasable_bytes?: number;
}

export interface MobilePairingSession {
  share_cloud?: boolean;
  member_id?: string;
  session_id: string;
  uri: string;
  qr_svg: string;
  host: string;
  port: number;
  expires_at: number;
  ttl_seconds: number;
}

export interface S3AlignSample {
  key: string;
  size_bytes: number;
  etag: string;
  storage_class: string;
  restore_info?: string;
  match_method: "exact_md5" | "homeroll_sha16" | "multipart_name_size" | "cloud_only";
  asset_id?: string;
  replica_id?: string;
  primary_sha256?: string;
  local_path?: string;
  original_name: string;
  last_modified?: string;
}

export interface S3AlignReport {
  preview_id?: string;
  applied: boolean;
  bucket: string;
  prefix: string;
  endpoint: string;
  region: string;
  target_location: string;
  total_objects: number;
  media_objects: number;
  skipped_non_media: number;
  storage_classes: Record<string, number>;
  cold_archive_objects: number;
  matched_exact_md5: number;
  matched_homeroll_key: number;
  matched_multipart_name_size: number;
  total_matched: number;
  cloud_only_count: number;
  local_not_in_cloud_count: number;
  total_matched_bytes: number;
  cloud_only_bytes: number;
  archived_records_added: number;
  replicas_indexed: number;
  samples_matched?: S3AlignSample[];
  samples_cloud_only?: S3AlignSample[];
}

export interface S3ScanPayload {
  source_name: string;
  endpoint: string;
  region: string;
  bucket: string;
  prefix: string;
  access_key_id: string;
  secret_access_key: string;
  path_style?: boolean;
}

export interface S3AlignPreviewRequest {
  endpoint: string;
  region: string;
  bucket: string;
  prefix: string;
  access_key_id: string;
  secret_access_key: string;
  path_style: boolean;
  max_keys?: number;
  source_name?: string;
}

export interface S3AlignApplyRequest {
  preview_id: string;
  confirm: true;
  include_multipart_name_size: boolean;
  index_cloud_only: boolean;
}

export interface AliyunCLIProfileSummary {
  name: string;
  region?: string;
  is_current?: boolean;
  access_key_hint?: string;
}

export interface S3CredentialStatus {
  saved: boolean;
  matches_config: boolean;
  backend: "macos-keychain" | "windows-dpapi" | "linux-secret-service" | "file-0600" | string;
  access_key_hint: string;
  endpoint?: string;
  region?: string;
  bucket?: string;
  prefix?: string;
  path_style?: boolean;
  permission_mode?: "readonly" | "backup_full" | "custom" | string;
  ram_user_name?: string;
  device_label?: string;
  saved_at?: string;
  aliyun_cli_profiles?: AliyunCLIProfileSummary[];
}

export interface AliyunProvisionRequest {
  bucket: string;
  endpoint?: string;
  region?: string;
  prefix?: string;
  path_style?: boolean;
  mode?: "readonly" | "backup_full";
  allow_restore?: boolean;
  device_label?: string;
  aliyun_profile?: string;
  admin_access_key_id?: string;
  admin_secret_access_key?: string;
  save_to_local_vault?: boolean;
  export_bundle_path?: string;
  bundle_passphrase?: string;
  confirm: boolean;
}

export interface AliyunProvisionResult {
  applied: boolean;
  can_auto_provision: boolean;
  caller_identity_arn?: string;
  caller_profile?: string;
  permission_reason?: string;
  bucket: string;
  endpoint: string;
  region: string;
  prefix?: string;
  mode: "readonly" | "backup_full" | string;
  allow_restore: boolean;
  device_label?: string;
  ram_user_name: string;
  policy_name: string;
  policy_document_json: string;
  user_existed?: boolean;
  policy_existed?: boolean;
  access_key_hint?: string;
  saved_to_vault: boolean;
  vault_backend?: string;
  exported_bundle_path?: string;
  manual_cli_commands?: string[];
  warnings?: string[];
}

export interface CloudPreviewStatus {
  enabled: boolean;
  has_session_keys: boolean;
  budget_bytes: number;
  bytes_downloaded: number;
  fetched_count: number;
  cache_hits: number;
  blocked_cold_count: number;
  local_cache_count: number;
  local_cache_bytes: number;
}

export interface S3LifecycleTransition {
  days: number;
  storage_class: string;
}

export interface S3LifecycleRemoteRule {
  id: string;
  prefix: string;
  status: string;
  managed_by_homeroll?: boolean;
  transitions?: S3LifecycleTransition[];
}

export interface S3PreviewCoverage {
  total_cloud_assets: number;
  with_local_preview: number;
  missing_preview_standard: number;
  missing_preview_cold: number;
  cold_archive_count: number;
}

export interface S3LifecycleInspectResult {
  bucket: string;
  prefix: string;
  archive_prefix?: string;
  thumbs_prefix?: string;
  remote_rules_available?: boolean;
  remote_error?: string;
  remote_rules: S3LifecycleRemoteRule[];
  homeroll_rules?: CloudTierRule[];
  preserved_rule_count?: number;
  coverage?: S3PreviewCoverage;
  total_cloud_assets?: number;
  with_local_preview?: number;
  missing_preview_standard?: number;
  missing_preview_cold?: number;
  cold_archive_count?: number;
}

export interface S3LifecyclePreviewResult {
  preview_id: string;
  bucket: string;
  archive_prefix: string;
  thumbs_prefix?: string;
  rules: CloudTierRule[];
  existing_rules?: S3LifecycleRemoteRule[];
  preserved_rules?: S3LifecycleRemoteRule[];
  preserved_rule_count?: number;
  blocked_by_missing_local_preview: boolean;
  missing_local_preview_count?: number;
  missing_standard_preview_count?: number;
  missing_cold_preview_count?: number;
  coverage?: S3PreviewCoverage;
  warnings?: string[];
  xml_preview?: string;
  previous_xml?: string;
}

export interface S3LifecycleApplyResult {
  ok?: boolean;
  applied: boolean;
  bucket: string;
  archive_prefix: string;
  rule_id?: string;
  rules_applied: number;
  preserved_rule_count?: number;
}

export interface LibraryOriginal {
  status: "none" | "waiting" | "downloading" | "saved" | "failed" | "cancelled";
  message?: string;
  path?: string;
  library_path: string;
}

export interface S3RestorePreviewResult {
  library_path?: string;
  library_only?: boolean;
  library_reason?: string;
  preview_id: string;
  tier: string;
  days: number;
  count: number;
  total_bytes: number;
  storage_classes: Record<string, number>;
  estimated_hours: string;
  warnings?: string[];
}

export interface S3RestoreApplyResult {
  library_queued?: boolean;
  requested_count: number;
  already_restored_count: number;
  errors: string[] | null;
}

export interface MobilePreviewStatus {
  state: "idle" | "preparing" | "ready" | "publishing" | "completed" | "failed";
  candidates: number;
  generated: number;
  skipped: number;
  bytes: number;
  plan_id: string;
  published: number;
  failed: number;
  error?: string;
  target?: string;
}

export interface GooglePhotosStatus {
  client_source: "app" | "custom" | "none";
  app_client_available: boolean;
  configured: boolean;
  connected: boolean;
  write_enabled: boolean;
  client_id_hint: string;
  account_email: string;
  account_name: string;
  scopes: string[];
  expires_at?: string;
  default_download_dir: string;
  indexed_count: number;
  uploaded_count: number;
  last_error?: string;
}

export interface GoogleOAuthStartResult {
  session_id: string;
  auth_url: string;
  redirect_uri: string;
}

export interface GoogleOAuthStatusResult {
  state: "pending" | "connected" | "error";
  error?: string;
  status?: GooglePhotosStatus;
}

export interface GooglePickerSessionCreateResult {
  id: string;
  picker_uri: string;
  poll_interval_ms?: number;
  timeout_in_ms?: number;
  media_items_set: boolean;
  expire_time?: string;
}

export interface GooglePickerSampleItem {
  id: string;
  filename: string;
  mime_type: string;
  type: string;
  create_time?: string;
  width?: number;
  height?: number;
}

export interface GooglePickerSessionStatus {
  id: string;
  picker_uri: string;
  poll_interval_ms?: number;
  timeout_in_ms?: number;
  media_items_set: boolean;
  expire_time?: string;
  items_count?: number;
  photo_count?: number;
  video_count?: number;
  sample_items?: GooglePickerSampleItem[];
}

export interface GooglePhotosArchivePreviewResult {
  preview_id: string;
  album_title: string;
  plan: SyncPlan;
}

export const CORE_BASE =
  (import.meta.env.VITE_HOMEROLL_CORE_URL as string | undefined) ??
  "http://127.0.0.1:47891";

let runtimeCoreBase = CORE_BASE;

export function setCoreBase(url: string) {
  const cleaned = url.trim().replace(/\/+$/, "");
  if (cleaned) {
    runtimeCoreBase = cleaned;
  }
}

export function getCoreBase(): string {
  return runtimeCoreBase;
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(`${runtimeCoreBase}${path}`, {
    headers: { "Content-Type": "application/json" },
    ...init,
  });
  const data = await res.json();
  if (!res.ok) {
    throw Object.assign(new Error(data.error || `HTTP ${res.status}`), { status: res.status });
  }
  return data as T;
}

function discoveryRequest<T>(action: string, data: object, signal?: AbortSignal) {
  return request<T>(`/api/ai/discovery/${action}`, { method: "POST", body: JSON.stringify(data), signal });
}

export type PhotoTaskKind = "review" | "index";
export interface PhotoTaskSnapshot<Event> {
  id: string;
  status: "running" | "completed" | "failed" | "cancelled";
  events: Event[];
  applied?: number;
}

function tierRequest<T>(path: string, body: object) {
  return request<T>("/api/archive/tiers/" + path, { method: "POST", body: JSON.stringify(body) });
}

export interface WorkspaceItem {
  asset_id: string;
  replica_id: string;
  sha256: string;
  source: string;
  original_name: string;
  bytes: number;
}
export interface WorkspacePage {
  revision: string;
  workspace: string;
  workspace_disabled?: boolean;
  pending_count: number;
  ready_count: number;
  items: WorkspaceItem[];
  next_offset?: number;
}

export interface ArchiveResultItem {
  record_id?: string;
  asset_id: string;
  local_replica_id?: string;
  name: string;
  path: string;
  bytes: number;
  archived_at: string;
  media_type: string;
}

export interface ArchiveResultsPage {
  total: number;
  bytes: number;
  eligible: number;
  covered: number;
  items: ArchiveResultItem[];
  disks: {
    name: string; path: string; online: boolean; free_bytes: number;
    total_bytes: number; count: number; bytes: number;
  }[];
  history: { day: string; count: number; bytes: number }[];
  has_more: boolean;
}

export const api = {
  printPlugins: (signal: AbortSignal) =>
    request<PrintPluginCatalogResponse>("/api/printing/plugins", { method: "POST", body: "{}", signal }),
  printProfiles: (signal: AbortSignal) =>
    request<{ profiles: PrintProfile[] }>("/api/printing/profiles", { method: "POST", body: "{}", signal }),
  renderPrint: (draft: Omit<PrintSelection, "device_id">, signal: AbortSignal) =>
    request<{ image: string }>("/api/printing/render", { method: "POST", body: JSON.stringify(draft), signal }),
  discoverPrinters: (signal: AbortSignal) =>
    request<PrintDiscovery>("/api/printing/discover", { method: "POST", body: "{}", signal }),
  previewPrint: (selection: PrintSelection, signal: AbortSignal) =>
    request<PrintPreview>("/api/printing/preview", { method: "POST", body: JSON.stringify(selection), signal }),
  printStatus: (device_id: string | undefined, signal: AbortSignal) =>
    request<PrintStatus>("/api/printing/status", { method: "POST", body: JSON.stringify({ device_id }), signal }),
  submitPrint: (approval: { token: string; confirm: true }) =>
    request<{ job_id: string }>("/api/printing/submit", { method: "POST", body: JSON.stringify(approval) }),
  archiveResultURL: (recordId: string) =>
    `${runtimeCoreBase}/api/archive/results/thumb?record_id=${encodeURIComponent(recordId)}`,
  archiveResults: (offset: number, limit: number, signal: AbortSignal) =>
    request<ArchiveResultsPage>(`/api/archive/results?offset=${offset}&limit=${limit}`, { signal, cache: "no-store" }),
  workspace: (ready: boolean, offset: number, signal: AbortSignal) =>
    request<WorkspacePage>(`/api/archive/workspace?ready=${ready}&offset=${offset}`, { signal, cache: "no-store" }),
  setWorkspaceReady: (revision: string, { asset_id, sha256 }: WorkspaceItem, ready: boolean) =>
    request<{ ok: boolean }>("/api/archive/workspace", {
      method: "POST", body: JSON.stringify({ revision, asset_id, sha256, ready }),
    }),
  archiveTiers: (signal?: AbortSignal) => request<TierState>("/api/archive/tiers", { signal, cache: "no-store" }),
  previewTiers: (revision: string, layout: TierLayout) =>
    tierRequest<TierState & { preview_id: string }>("preview", { revision, layout }),
  applyTiers: (preview_id: string) => tierRequest<TierState>("apply", { preview_id, confirm: true }),
  previewTierBatch: (revision: string, action: TierRunAction, offset?: number) =>
    tierRequest<TierBatch>("run/preview", { revision, action, offset }),
  applyTierBatch: (confirmation: TierConfirmation) =>
    tierRequest<{ completed: number; warnings: string[] }>("run/apply", confirmation),
  getPhotoTask: <Event>(kind: PhotoTaskKind, signal: AbortSignal) =>
    request<PhotoTaskSnapshot<Event> | null>(`/api/ai/photo-tasks/${kind}`, { signal, cache: "no-store" }),
  cancelPhotoTask: <Event>(kind: PhotoTaskKind, id: string, signal: AbortSignal) =>
    request<PhotoTaskSnapshot<Event>>(`/api/ai/photo-tasks/${kind}/cancel`, {
      method: "POST",
      body: JSON.stringify({ id }),
      signal,
    }),
  health: () => request<{ status: string; version: string; mcp_enabled?: boolean }>("/health"),
  connectors: () => request<{ connectors: ConnectorSpec[] }>("/api/connectors"),
  discoverLocal: () => request<{ count: number; candidates: LocalCandidate[] }>("/api/discover/local"),
  sourceHealth: (signal: AbortSignal) =>
    request<{ sources: SourceHealth[] }>("/api/sources/health", { signal, cache: "no-store" }),
  rescanSources: (sourceId = "") =>
    request<RescanReport>("/api/sources/rescan", {
      method: "POST",
      body: JSON.stringify({ source_id: sourceId }),
    }),
  deleteSource: (sourceId: string) =>
    request<{ ok: boolean; source_id: string; removed_replicas: number; removed_orphan_assets: number }>(
      "/api/sources/delete",
      {
        method: "POST",
        body: JSON.stringify({ source_id: sourceId }),
      }
    ),
  listJobs: () => request<{ jobs: ScanJob[] }>("/api/jobs"),
  cancelJob: (jobId: string) =>
    request<ScanJob>("/api/jobs/cancel", {
      method: "POST",
      body: JSON.stringify({ job_id: jobId }),
    }),
  startLocalScanJob: (payload: { source_name: string; kind: string; path: string }) =>
    request<ScanJob>("/api/jobs/scan/local", {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  startTakeoutScanJob: (payload: { source_name: string; path: string }) =>
    request<ScanJob>("/api/jobs/scan/takeout", {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  startRescanJob: (sourceId = "") =>
    request<ScanJob>("/api/jobs/rescan", {
      method: "POST",
      body: JSON.stringify({ source_id: sourceId }),
    }),
  cleanupBatches: (signal: AbortSignal) =>
    request<{ batches: CleanupBatch[] }>("/api/cleanup/batches", { signal }),
  previewBatch: (batch_id: string, signal: AbortSignal) =>
    request<BatchReview>("/api/cleanup/batches/preview", {
      method: "POST", body: JSON.stringify({ batch_id }), signal,
    }),
  restoreBatch: (body: { batch_id: string; preview_id: string; confirm: true }) =>
    request<BatchResult>("/api/cleanup/batches/restore", { method: "POST", body: JSON.stringify(body) }),
  cleanupLogs: () => request<{ logs: CleanupLog[] }>("/api/cleanup/logs"),
  executeCleanup: (payload: { items: CleanupActionItem[]; confirm: boolean }) =>
    request<CleanupResult>("/api/cleanup/execute", {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  startCleanupJob: (payload: { items: CleanupActionItem[]; confirm: boolean; label?: string }) =>
    request<ScanJob>("/api/jobs/cleanup", {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  startAIAdviseJob: (payload: {
    base_url: string;
    api_key: string;
    model: string;
    send_thumbnails: boolean;
    scope?: string;
    max_distance?: number;
  }) =>
    request<ScanJob>("/api/jobs/ai-advise", {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  previewCleanupMark: (logId: string, scope: DeletionScope) =>
    request<CleanupMarkPreview>("/api/cleanup/mark/preview", {
      method: "POST",
      body: JSON.stringify({ log_id: logId, scope }),
    }),
  previewMarkedTrash: (logId: string, restore: boolean) =>
    request<{ preview_id: string; path: string; bytes: number }>("/api/cleanup/marked-trash/preview", {
      method: "POST", body: JSON.stringify({ log_id: logId, restore }),
    }),
  applyMarkedTrash: (previewId: string) =>
    request<CleanupLog>("/api/cleanup/marked-trash/apply", {
      method: "POST", body: JSON.stringify({ preview_id: previewId, confirm: true }),
    }),
  applyCleanupMark: (previewId: string) =>
    request<CleanupLog>("/api/cleanup/mark/apply", {
      method: "POST",
      body: JSON.stringify({ preview_id: previewId, confirm: true }),
    }),
  previewRestore: (logId: string, signal: AbortSignal) =>
    request<RestorePreview>("/api/cleanup/restore/preview", {
      method: "POST", signal, body: JSON.stringify({ log_id: logId }),
    }),
  restoreCleanupLog: (body: { log_id: string; preview_id: string; confirm: true }) =>
    request<CleanupLog>("/api/cleanup/restore", {
      method: "POST", body: JSON.stringify(body),
    }),
  discovery: {
    status: (signal: AbortSignal) => discoveryRequest<DiscoveryStatus>("status", {}, signal),
    preview: (limit: number) => discoveryRequest<IndexPreview>("preview", { limit }),
    startBuild: (preview: IndexPreview, signal: AbortSignal) =>
      discoveryRequest<PhotoTaskSnapshot<IndexEvent>>("build?background=1", confirmedIndex(preview), signal),
    search: (search: Search, limit: number, signal: AbortSignal) =>
      discoveryRequest<Results>("search", { ...search, limit }, signal),
    edit: (edit: IndexEdit) => discoveryRequest<{ preview_id: string; count: number }>("edit", edit),
    apply: (preview: { preview_id: string }) =>
      discoveryRequest<{ ok: true }>("apply", confirmedIndex(preview)),
  },
  startPhotoReview: (batch: ReviewBatch, useOllama: boolean, signal: AbortSignal) =>
    request<PhotoTaskSnapshot<ReviewEvent>>("/api/ai/photo-review?background=1", {
      method: "POST",
      body: JSON.stringify({ ...batch, use_ollama: useOllama }),
      signal,
    }),
  reviewPhotos: async (
    batch: ReviewBatch,
    useOllama: boolean, query: string, signal: AbortSignal, onProgress: (event: ReviewProgress) => void
  ) => {
    const response = await fetch(`${getCoreBase()}/api/ai/photo-review`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      signal,
      body: JSON.stringify({ ...batch, use_ollama: useOllama, query: query || undefined }),
    });
    return readPhotoReview(response, onProgress);
  },
  applyPhotoReview: (previewId: string, assetIds: string[]) =>
    request<{ added: number }>("/api/ai/photo-review/apply", {
      method: "POST",
      body: JSON.stringify({ preview_id: previewId, asset_ids: assetIds, confirm: true }),
    }),
  ollamaStatus: (signal?: AbortSignal) =>
    request<OllamaStatus>("/api/ai/ollama/status", { signal, cache: "no-store" }),
  previewOllama: (model: string, sendThumbnails: boolean, signal: AbortSignal) =>
    request<OllamaPlan>("/api/ai/ollama/run", {
      method: "POST",
      signal,
      body: JSON.stringify({ model, send_thumbnails: sendThumbnails, confirm: false }),
    }),
  runOllama: async (
    plan: OllamaPlan, sendThumbnails: boolean, signal: AbortSignal,
    onProgress: (event: OllamaProgress) => void
  ) => {
    const response = await fetch(`${getCoreBase()}/api/ai/ollama/run`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      signal,
      body: JSON.stringify(confirmedRun(plan, sendThumbnails)),
    });
    return readOllamaRun(response, plan.model, onProgress);
  },
  aiProviders: () => request<{ providers: AIProviderPreset[] }>("/api/ai/providers"),
  openAIProviderConsole: (payload: { provider_id?: string; url?: string }) =>
    request<{ ok: boolean; provider_id: string; url: string }>("/api/ai/providers/open-console", {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  getAIConfig: () => request<SavedAIConfig>("/api/ai/config"),
  saveAIConfig: (payload: Partial<SavedAIConfig>) =>
    request<SavedAIConfig>("/api/ai/config", {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  fetchAIModels: (cfg: BYOKConfig) =>
    request<{ count: number; models: string[] }>("/api/ai/models", {
      method: "POST",
      body: JSON.stringify(cfg),
    }),
  testAI: (cfg: BYOKConfig & { save_on_success?: boolean; provider_id?: string }) =>
    request<{ ok: boolean; model: string; reply: string; saved?: boolean; config?: SavedAIConfig }>(
      "/api/ai/test",
      {
        method: "POST",
        body: JSON.stringify(cfg),
      }
    ),
  adviseCleanup: (payload: BYOKConfig & { scope?: string; max_distance?: number }) =>
    request<CleanupAdviceResponse>("/api/ai/advise-cleanup", {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  harnesses: (verify = false) =>
    request<HarnessReport>(`/api/ai/harnesses?verify=${verify ? "1" : "0"}`),
  installHarness: (harnessId: string) =>
    request<{ ok: boolean; installed: string[]; report: HarnessReport }>("/api/ai/harnesses/install", {
      method: "POST",
      body: JSON.stringify({ harness_id: harnessId }),
    }),
  verifyHarnesses: (harnessId = "all") =>
    request<HarnessReport>("/api/ai/harnesses/verify", {
      method: "POST",
      body: JSON.stringify({ harness_id: harnessId }),
    }),
  launchHarnessTerminal: (payload: { harness_id: string; prompt?: string }) =>
    request<LaunchTerminalResult>("/api/ai/harnesses/launch-terminal", {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  summary: () => request<LedgerSummary>("/api/summary"),
  assets: (
    limitOrOpts:
      | number
      | {
          limit?: number;
          media_type?: string;
          category?: string;
          tag?: string;
          q?: string;
          source_id?: string;
          exclude_clutter?: boolean;
          exclude_archived?: boolean;
          only_archived?: boolean;
        } = 100,
    signal?: AbortSignal
  ) => {
    const params = new URLSearchParams({ collapse_live: "1" });
    if (typeof limitOrOpts === "number") {
      params.set("limit", String(limitOrOpts));
    } else {
      params.set("limit", String(limitOrOpts.limit ?? 100));
      if (limitOrOpts.media_type) params.set("media_type", limitOrOpts.media_type);
      if (limitOrOpts.category) params.set("category", limitOrOpts.category);
      if (limitOrOpts.tag) params.set("tag", limitOrOpts.tag);
      if (limitOrOpts.q) params.set("q", limitOrOpts.q);
      if (limitOrOpts.source_id) params.set("source_id", limitOrOpts.source_id);
      if (limitOrOpts.exclude_clutter) params.set("exclude_clutter", "1");
      if (limitOrOpts.exclude_archived) params.set("exclude_archived", "1");
      if (limitOrOpts.only_archived) params.set("only_archived", "1");
    }
    return request<{ assets: Asset[] }>(`/api/assets?${params.toString()}`, { signal });
  },
  photoGroups: (
    dimension: Dimension,
    filters: string,
    signal: AbortSignal,
    options?: { countsOnly?: boolean }
  ) => {
    const params = new URLSearchParams(filters);
    params.set("collapse_live", "1");
    params.set("dimension", dimension);
    if (options?.countsOnly) params.set("counts_only", "1");
    return request<GroupResponse>(`/api/assets/groups?${params}`, { signal, cache: "no-store" });
  },
  exploreAssets: (filters: string, offset: number, limit: number, signal: AbortSignal) => {
    const params = new URLSearchParams(filters);
    params.set("collapse_live", "1");
    params.set("offset", String(offset));
    params.set("limit", String(limit));
    return request<{ assets: Asset[] }>(`/api/assets?${params}`, { signal, cache: "no-store" });
  },
  startPhotoMetadata: () =>
    request<ScanJob>("/api/jobs/photo-metadata", { method: "POST", body: "{}" }),
  tags: (excludeClutter = false) =>
    request<TagListResponse>(`/api/tags?exclude_clutter=${excludeClutter ? "1" : "0"}`),
  setAssetTags: (payload: {
    asset_id: string;
    add?: string[];
    remove?: string[];
    source?: string;
  }) =>
    request<{ ok: boolean; asset_id: string; tags: string[] }>("/api/assets/tags", {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  batchAssetTags: (payload: {
    asset_ids: string[];
    add?: string[];
    remove?: string[];
    source?: string;
  }) =>
    request<{ updated: number }>("/api/assets/batch-tags", {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  batchAssetCategory: (payload: {
    asset_ids: string[];
    category: "family" | "non_photo" | "screenshot" | "unclassified";
  }) =>
    request<{ updated: number; category: string }>("/api/assets/batch-category", {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  startTagIndexJob: (payload?: { mode?: string; limit?: number; reprocess?: boolean }) =>
    request<ScanJob>("/api/jobs/tag-index", {
      method: "POST",
      body: JSON.stringify(payload ?? { mode: "smart", limit: 300 }),
    }),
  liveCopy: (assetId: string, signal: AbortSignal) =>
    request<CopyTrace>(`/api/assets/${encodeURIComponent(assetId)}/copies?purpose=live`, { signal }),
  copies: (assetId: string, signal: AbortSignal) =>
    request<CopyTrace>(`/api/assets/${encodeURIComponent(assetId)}/copies`, { signal }),
  duplicates: (signal?: AbortSignal) => request<{ clusters: DedupeCluster[] }>("/api/duplicates", { signal }),
  similar: (maxDistance = 8, signal?: AbortSignal) =>
    request<{ max_distance: number; clusters: SimilarCluster[] }>(`/api/similar?max_distance=${maxDistance}`, { signal }),
  async similarPreference(cluster: SimilarCluster, assetId: string, confirm: boolean, signal?: AbortSignal) {
    const result = await request<{ cluster_id: string; preferred_asset_id: string; applied: boolean }>(
      "/api/similar/preference", {
        method: "POST",
        signal,
        body: JSON.stringify({
          cluster_id: cluster.cluster_id,
          member_ids: cluster.members.map(m => m.asset_id),
          preferred_asset_id: assetId,
          max_distance: 8,
          confirm,
        }),
      }
    );
    if (result.cluster_id !== cluster.cluster_id || result.preferred_asset_id !== assetId || result.applied !== confirm) {
      throw new Error(tr("预览内容已变化，请刷新后重试。"));
    }
  },
  bursts: (windowSec = 8, maxDistance = 14, signal?: AbortSignal) =>
    request<{ count: number; stacks: BurstStack[] }>(
      `/api/bursts?window=${windowSec}&max_distance=${maxDistance}`, { signal }
    ),
  scanLocal: (payload: { source_name: string; kind: string; path: string }) =>
    request<{
      source_id: string;
      media_indexed: number;
      new_assets: number;
      duplicate_hits: number;
    }>("/api/scan/local", { method: "POST", body: JSON.stringify(payload) }),
  scanTakeout: (payload: { source_name: string; path: string }) =>
    request<{
      source_id: string;
      media_indexed: number;
      new_assets: number;
      duplicate_hits: number;
    }>("/api/scan/takeout", { method: "POST", body: JSON.stringify(payload) }),
  applePhotosStatus: () =>
    request<{ platform: string; authorizationStatus: string; error?: string }>("/api/apple-photos/status"),
  scanApplePhotos: (payload: { source_name?: string; limit?: number }) =>
    request<{
      source_id: string;
      media_indexed: number;
      new_assets: number;
      duplicate_hits: number;
    }>("/api/scan/apple-photos", { method: "POST", body: JSON.stringify(payload) }),
  ingestApplePhotos: (payload: { source_name: string; records: unknown[] }) =>
    request<{
      source_id: string;
      media_indexed: number;
      new_assets: number;
      duplicate_hits: number;
    }>("/api/scan/apple-photos/ingest", { method: "POST", body: JSON.stringify(payload) }),
  scanS3: (payload: S3ScanPayload) =>
    request<{
      source_id: string;
      media_indexed: number;
      new_assets: number;
      duplicate_hits: number;
    }>("/api/scan/s3", { method: "POST", body: JSON.stringify(payload) }),
  startS3ScanJob: (payload: S3ScanPayload) =>
    request<ScanJob & {reused?: boolean}>("/api/jobs/scan/s3", { method: "POST", body: JSON.stringify(payload) }),
  previewS3Align: (payload: S3AlignPreviewRequest) =>
    request<S3AlignReport>("/api/s3/align/preview", { method: "POST", body: JSON.stringify(payload) }),
  applyS3Align: (payload: S3AlignApplyRequest) =>
    request<S3AlignReport>("/api/s3/align/apply", { method: "POST", body: JSON.stringify(payload) }),
  getMobilePreviewStatus: () =>
    request<MobilePreviewStatus>("/api/s3/mobile-previews/status", { cache: "no-store" }),
  syncMobilePreviews: (payload: { publish_when_ready: true; target: string }) =>
    request<MobilePreviewStatus>("/api/s3/mobile-previews/preview", {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  prepareRestoredPreview: (assetID: string) =>
    request<MobilePreviewStatus>("/api/s3/mobile-previews/preview", {
      method: "POST",
      body: JSON.stringify({ restored_asset_id: assetID, confirm_download: true }),
    }),
  publishMobilePreviews: (planId: string) =>
    request<MobilePreviewStatus>("/api/s3/mobile-previews/apply", {
      method: "POST",
      body: JSON.stringify({ plan_id: planId, confirm: true }),
    }),
  getCloudPreviewStatus: () =>
    request<CloudPreviewStatus>("/api/s3/preview/status", { cache: "no-store" }),
  setCloudPreviewSettings: (payload: {
    enabled: boolean;
    budget_mb?: number;
    access_key_id?: string;
    secret_access_key?: string;
  }) =>
    request<CloudPreviewStatus>("/api/s3/preview/settings", {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  startWarmupPreviewsJob: (payload: {
    mode: "local_only" | "standard_cloud";
    max_items?: number;
    budget_mb?: number;
    access_key_id?: string;
    secret_access_key?: string;
  }) =>
    request<ScanJob>("/api/jobs/s3/warmup-previews", {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  inspectS3Lifecycle: (payload: {
    endpoint: string;
    region: string;
    bucket: string;
    prefix: string;
    path_style: boolean;
    access_key_id?: string;
    secret_access_key?: string;
  }) =>
    request<S3LifecycleInspectResult>("/api/s3/lifecycle/inspect", {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  previewS3Lifecycle: (payload: {
    endpoint: string;
    region: string;
    bucket: string;
    prefix: string;
    path_style: boolean;
    access_key_id: string;
    secret_access_key: string;
    rules: CloudTierRule[];
    require_local_preview: boolean;
  }) =>
    request<S3LifecyclePreviewResult>("/api/s3/lifecycle/preview", {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  applyS3Lifecycle: (payload: {
    preview_id: string;
    confirm: true;
    access_key_id: string;
    secret_access_key: string;
  }) =>
    request<S3LifecycleApplyResult>("/api/s3/lifecycle/apply", {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  getLibraryOriginal: (assetID?: string, signal?: AbortSignal) =>
    request<LibraryOriginal>("/api/library/original" + (assetID ? "?asset_id=" + encodeURIComponent(assetID) : ""),
      { cache: "no-store", signal }),
  cancelLibraryOriginal: (payload: { asset_id: string; confirm: true }) =>
    request<LibraryOriginal>("/api/library/original/cancel", {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  previewS3Restore: (payload: {
    save_to_library: true;
    asset_ids: string[];
    tier?: "Standard" | "Expedited" | "Bulk";
    days?: number;
  }) =>
    request<S3RestorePreviewResult>("/api/s3/restore/preview", {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  applyS3Restore: (payload: {
    save_to_library: boolean;
    preview_id: string;
    confirm: true;
    access_key_id?: string;
    secret_access_key?: string;
  }) =>
    request<S3RestoreApplyResult>("/api/s3/restore/apply", {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  getS3CredentialsStatus: () =>
    request<S3CredentialStatus>("/api/s3/credentials/status", { cache: "no-store" }),
  saveS3Credentials: (payload: {
    endpoint: string;
    region: string;
    bucket: string;
    prefix: string;
    path_style: boolean;
    access_key_id: string;
    secret_access_key: string;
    permission_mode?: string;
    device_label?: string;
  }) =>
    request<S3CredentialStatus>("/api/s3/credentials/save", {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  clearS3Credentials: () =>
    request<S3CredentialStatus>("/api/s3/credentials/clear", {
      method: "POST",
      body: JSON.stringify({}),
    }),
  exportS3CredentialBundle: (payload: {
    passphrase: string;
    file_path?: string;
    device_label?: string;
  }) =>
    request<{
      bundle_json: string;
      file_path?: string;
      bucket: string;
      endpoint: string;
      device_label?: string;
    }>("/api/s3/credentials/export-bundle", {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  importS3CredentialBundle: (payload: {
    passphrase: string;
    bundle_json?: string;
    file_path?: string;
    apply_cloud_config?: boolean;
  }) =>
    request<S3CredentialStatus>("/api/s3/credentials/import-bundle", {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  provisionAliyunOSS: (payload: AliyunProvisionRequest) =>
    request<AliyunProvisionResult>("/api/s3/aliyun/provision", {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  getGooglePhotosStatus: () =>
    request<GooglePhotosStatus>("/api/google-photos/status", { cache: "no-store" }),
  restoreGooglePhotosClient: (payload: { confirm: true }) =>
    request<GooglePhotosStatus>("/api/google-photos/config/default", {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  saveGooglePhotosConfig: (payload: { client_id: string; client_secret: string }) =>
    request<GooglePhotosStatus>("/api/google-photos/config", {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  startGooglePhotosOAuth: (payload: { open_browser?: boolean; allow_write?: boolean } = { open_browser: true, allow_write: false }) =>
    request<GoogleOAuthStartResult>("/api/google-photos/oauth/start", {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  getGooglePhotosOAuthStatus: (sessionId: string) =>
    request<GoogleOAuthStatusResult>(
      `/api/google-photos/oauth/status?session_id=${encodeURIComponent(sessionId)}`,
      { cache: "no-store" }
    ),
  cancelGooglePhotosOAuth: (session_id: string) =>
    request<{ cancelled: boolean }>("/api/google-photos/oauth/cancel", {
      method: "POST",
      body: JSON.stringify({ session_id }),
    }),
  disconnectGooglePhotos: () =>
    request<GooglePhotosStatus>("/api/google-photos/oauth/disconnect", {
      method: "POST",
      body: JSON.stringify({}),
    }),
  createGooglePickerSession: (payload: { open_browser?: boolean } = { open_browser: true }) =>
    request<GooglePickerSessionCreateResult>("/api/google-photos/picker/sessions", {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  getGooglePickerSession: (id: string) =>
    request<GooglePickerSessionStatus>(
      `/api/google-photos/picker/sessions/${encodeURIComponent(id)}`,
      { cache: "no-store" }
    ),
  startGooglePickerImportJob: (payload: {
    session_id: string;
    download_dir?: string;
    source_name?: string;
    confirm: true;
  }) =>
    request<ScanJob>("/api/jobs/google-photos/picker-import", {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  previewGooglePhotosArchive: (payload: {
    album_title?: string;
    screenshot_mode?: string;
    burst_mode?: string;
    limit?: number;
  }) =>
    request<GooglePhotosArchivePreviewResult>("/api/google-photos/archive/preview", {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  startGooglePhotosArchiveJob: (payload: { preview_id: string; confirm: true }) =>
    request<ScanJob>("/api/jobs/google-photos/archive", {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  storageVolumes: () => request<{ count: number; volumes: StorageVolume[] }>("/api/storage/volumes"),
  getArchiveConfig: () => request<ArchiveConfig>("/api/archive/config"),
  getArchiveAuto: () => request<ArchiveAuto>("/api/archive/auto", { cache: "no-store" }),
  setArchiveAuto: (payload: ArchiveAutoRequest) =>
    request<ArchiveAuto>("/api/archive/auto", { method: "POST", body: JSON.stringify(payload) }),
  saveArchiveConfig: (payload: Partial<ArchiveConfig>) =>
    request<ArchiveConfig>("/api/archive/config", {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  archiveAdvice: (signal: AbortSignal) =>
    request<BackupAdvice>("/api/archive/advice", { signal, cache: "no-store" }),
  archiveCoverage: () => request<{ sources: ArchiveCoverageSource[] }>("/api/archive/coverage"),
  existingBackups: (source_id: string, signal: AbortSignal) =>
    request<{ items: ExistingRecord[] }>("/api/archive/existing?" + new URLSearchParams({ source_id }), { signal, cache: "no-store" }),
  existingTask: (source_id: string, signal: AbortSignal) =>
    request<ExistingTask>("/api/archive/existing/task?" + new URLSearchParams({ source_id }), { signal, cache: "no-store" }),
  controlExistingTask: (command: ExistingCommand) =>
    request<ExistingTask>("/api/archive/existing/task", { method: "POST", body: JSON.stringify(command) }),
  previewExisting: (source_id: string, root: string, signal: AbortSignal) =>
    request<ExistingPreview>("/api/archive/existing/preview", {
      method: "POST", signal, body: JSON.stringify({ source_id, root, include_large: false }),
    }),
  registerExisting: (preview_id: string) =>
    request<{ registered: number; bytes: number }>("/api/archive/existing/apply", {
      method: "POST", body: JSON.stringify({ preview_id, confirm: true }),
    }),
  previewRepair: (config: ArchiveConfig, scope: ArchiveRepair) =>
    request<ArchivePreview>("/api/archive/preview", { method: "POST", body: JSON.stringify({ config, ...scope }) }),
  previewArchive: (config: ArchiveConfig, trial = false) =>
    request<ArchivePreview>("/api/archive/preview", { method: "POST", body: JSON.stringify({ config, trial }) }),
  startArchiveJob: (
    payload: { preview_id: string; confirm: true; trial?: boolean; use_saved_credentials?: boolean; confirm_downloads?: true } & Partial<ArchiveKeys>
  ) =>
    request<ScanJob>("/api/jobs/archive", { method: "POST", body: JSON.stringify(payload) }),
  archiveRecords: (targetLocation = "", limit = 100) => {
    const params = new URLSearchParams();
    if (targetLocation) params.set("target_location", targetLocation);
    params.set("limit", String(limit));
    return request<{ count: number; archived_assets_count: number; records: ArchivedRecord[] }>(
      `/api/archive/records?${params.toString()}`
    );
  },
  previewCleanup: (payload: {
    scope?: string;
    asset_id?: string;
    asset_ids?: string[];
    window?: number;
    max_distance?: number;
    keep_overrides?: Record<string, string>;
    target_location?: string;
    keep_one_source?: boolean;
  }, signal?: AbortSignal) =>
    request<CleanupPlan>("/api/cleanup/preview", {
      signal,
      method: "POST",
      body: JSON.stringify(payload),
    }),
  dedupeOverview: (params?: { source_id?: string; category?: string; limit?: number; offset?: number }) => {
    const qs = new URLSearchParams();
    if (params?.source_id) qs.set("source_id", params.source_id);
    if (params?.category) qs.set("category", params.category);
    if (params?.limit) qs.set("limit", String(params.limit));
    if (params?.offset != null) qs.set("offset", String(params.offset));
    const q = qs.toString();
    return request<DedupeOverviewResponse>(`/api/duplicates/overview${q ? "?" + q : ""}`);
  },
  previewPlan: (payload: {
    target_kind: string;
    target_location: string;
    persist: boolean;
    screenshot_mode?: string;
    screenshot_quality?: number;
    screenshot_max_edge?: number;
    burst_mode?: string;
  }) =>
    request<SyncPlan>("/api/plans/preview", { method: "POST", body: JSON.stringify(payload) }),
  startApplyPlanJob: (payload: { plan_id: string; confirm: boolean }) =>
    request<ScanJob>("/api/jobs/apply-plan", { method: "POST", body: JSON.stringify(payload) }),
  applyPlan: (payload: { plan_id: string; confirm: boolean }) =>
    request<ApplyResult>("/api/plans/apply", { method: "POST", body: JSON.stringify(payload) }),
  getUpdateState: () => request<UpdateState>("/api/updater/state"),
  configureUpdater: (payload: {
    installed_version?: string;
    installed_build?: number;
    channel?: string;
    prerelease?: boolean;
    platform?: string;
    os_version?: string;
    bundle_id?: string;
    feed_url?: string;
    auto_check?: boolean;
    auto_download?: boolean;
  }) =>
    request<UpdateState>("/api/updater/config", {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  checkUpdates: (manual = false, force = false) =>
    request<UpdateState>("/api/updater/check", {
      method: "POST",
      body: JSON.stringify({ manual, force }),
    }),
  downloadUpdate: (wait = false) =>
    request<UpdateState>("/api/updater/download", {
      method: "POST",
      body: JSON.stringify({ wait }),
    }),
  deferUpdate: (version = "") =>
    request<UpdateState>("/api/updater/defer", {
      method: "POST",
      body: JSON.stringify({ version }),
    }),
  setInstallOnQuit: (enabled: boolean) =>
    request<UpdateState>("/api/updater/install-on-quit", {
      method: "POST",
      body: JSON.stringify({ enabled }),
    }),
  resetUpdateError: () =>
    request<UpdateState>("/api/updater/reset-error", {
      method: "POST",
      body: JSON.stringify({}),
    }),
  reportYikePicker: (value: import("./yikeSession").YikeProgress) =>
    request<{ ok: boolean }>("/api/ui/yike-picker", {
      method: "POST", body: JSON.stringify(value), signal: AbortSignal.timeout(2000),
    }),
  syncUIState: (payload: {
    active_tab: string;
    selected_asset_id?: string;
    update_popover_open?: boolean;
    app_version?: string;
    app_build?: number;
    app_channel?: string;
    bundle_id?: string;
  }) =>
    request<UIState>("/api/ui/state", { method: "POST", body: JSON.stringify(payload) }),
  submitCaptureResult: (payload: {
    request_id: string;
    path?: string;
    width?: number;
    height?: number;
    bytes?: number;
    base64?: string;
    error?: string;
  }) => request<{ delivered: boolean }>("/api/capture/result", { method: "POST", body: JSON.stringify(payload) }),
  addMember: (payload: { name: string; role: string }) =>
    request<Member>("/api/members", { method: "POST", body: JSON.stringify(payload) }),
  setCategory: (payload: { asset_id: string; category: string }) =>
    request<{ ok: boolean }>("/api/assets/category", { method: "POST", body: JSON.stringify(payload) }),
  syncSnapshot: (payload: { mode: "export" | "import"; file_path: string; device_name?: string }) =>
    request<Record<string, unknown>>("/api/sync/snapshot", { method: "POST", body: JSON.stringify(payload) }),
  cloudSync: (payload: {
    use_archive_cloud: true;
    action: "push" | "pull" | "both";
    endpoint: string;
    region: string;
    bucket: string;
    prefix: string;
    access_key_id: string;
    secret_access_key: string;
    device_name?: string;
    path_style?: boolean;
  }) =>
    request<{
      action: string;
      bucket: string;
      pushed_key?: string;
      pushed_bytes?: number;
      pulled_devices: number;
      merged_new_assets: number;
      cross_device_duplicates: number;
    }>("/api/sync/cloud", { method: "POST", body: JSON.stringify(payload) }),
  mediaFileURL: (replicaId?: string) =>
    replicaId ? `${runtimeCoreBase}/api/media/file?replica_id=${encodeURIComponent(replicaId)}` : "",
  mediaVideoURL: (replicaId?: string) =>
    replicaId ? `${runtimeCoreBase}/api/media/video?replica_id=${encodeURIComponent(replicaId)}` : "",
  registerAppleVideoSession: (payload: { replica_id: string; local_path: string }) =>
    request<{ ok: boolean; replica_id: string; stream_url: string }>("/api/media/video/apple-session", {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  openMediaExternal: (payload: { replica_id: string; local_path?: string }) =>
    request<{ ok: boolean; path: string }>("/api/media/open-external", {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  familyInboxStatus: () => request<{ready:boolean; enabled:boolean; running:boolean; failed:boolean; pending_revocations:number; last_success_at?:string}>("/api/mobile/family-inbox"),
  familyInboxAction: (body: object) => request<FamilyInboxPreview | {enabled:boolean; preview_id?:never} | {queued:true; preview_id?:never}>("/api/mobile/family-inbox", {
    method: "POST", body: JSON.stringify(body),
  }),
  getMobileStatus: (sessionId?: string) =>
    request<MobileStatus>(sessionId ? "/api/mobile/status?pairing_session_id=" + encodeURIComponent(sessionId) : "/api/mobile/status"),
  setMobileListener: (enabled: boolean) =>
    request<{ enabled: boolean }>("/api/mobile/listener", {
      method: "POST",
      body: JSON.stringify({ enabled }),
    }),
  startMobilePairing: (memberId?: string, shareCloud = false) =>
    request<MobilePairingSession>("/api/mobile/pairing/start", {
      method: "POST",
      body: JSON.stringify({ member_id: memberId, share_cloud: memberId && shareCloud ? true : undefined }),
    }),
  revokeMobileDevice: (deviceId: string) =>
    request<{ ok: boolean; device_id?: string }>("/api/mobile/devices/revoke", {
      method: "POST",
      body: JSON.stringify({ device_id: deviceId }),
    }),
  removeMobileDevice: (deviceID: string) =>
    request<{ ok: boolean; device_id?: string; removed: number }>(
      "/api/mobile/devices/remove",
      {
        method: "POST",
        body: JSON.stringify({ device_id: deviceID }),
      }
    ),
  clearRevokedMobileDevices: () =>
    request<{ ok: boolean; removed: number }>("/api/mobile/devices/remove", {
      method: "POST",
      body: JSON.stringify({ clear_revoked: true }),
    }),
  approveMobileDiscovery: (requestId: string) =>
    request<{ ok: boolean; request_id?: string; device_id?: string }>(
      "/api/mobile/discovery/approve",
      {
        method: "POST",
        body: JSON.stringify({ request_id: requestId }),
      }
    ),
  approveMobileCredentials: (approval: { request_id: string; confirm_credentials: true; sas_code: string }) =>
    request<{ ok: boolean }>("/api/mobile/discovery/approve", {
      method: "POST",
      body: JSON.stringify(approval),
    }),
  rejectMobileDiscovery: (requestId: string) =>
    request<{ ok: boolean; request_id?: string }>("/api/mobile/discovery/reject", {
      method: "POST",
      body: JSON.stringify({ request_id: requestId }),
    }),
  previewMobileInboxRelease: (deviceId?: string) =>
    request<CleanupPlan>("/api/mobile/inbox/release/preview", {
      method: "POST",
      body: JSON.stringify(deviceId ? { device_id: deviceId } : {}),
    }),
  applyMobileInboxRelease: (confirm: boolean, deviceId?: string) =>
    request<CleanupResult>("/api/mobile/inbox/release/apply", {
      method: "POST",
      body: JSON.stringify(
        deviceId ? { confirm, device_id: deviceId } : { confirm }
      ),
    }),
  eventsURL: () => `${runtimeCoreBase}/api/events`,
};
