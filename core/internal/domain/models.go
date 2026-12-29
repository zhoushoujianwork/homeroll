package domain

import "time"

type SourceKind string

const (
	SourceLocal        SourceKind = "local"
	SourceApplePhotos  SourceKind = "apple-photos"
	SourceS3OSS        SourceKind = "s3-oss"
	SourceGooglePhotos SourceKind = "google-photos"
	SourceYiKeImport   SourceKind = "yike-import"
)

type MediaType string

const (
	MediaPhoto       MediaType = "photo"
	MediaRAW         MediaType = "raw"
	MediaVideo       MediaType = "video"
	MediaPanorama360 MediaType = "panorama360"
)

type DateSource string

const (
	DateSourceEXIF      DateSource = "exif"
	DateSourceQuickTime DateSource = "quicktime"
	DateSourceFilename  DateSource = "filename"
	DateSourceMTime     DateSource = "mtime"
	DateSourceUnknown   DateSource = "unknown"
)

type AssetCategory string

const (
	CategoryFamily       AssetCategory = "family"
	CategoryNonPhoto     AssetCategory = "non_photo"
	CategoryScreenshot   AssetCategory = "screenshot"
	CategoryUnclassified AssetCategory = "unclassified"
)

type Family struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
}

type Member struct {
	ID        string    `json:"id"`
	FamilyID  string    `json:"family_id"`
	Name      string    `json:"name"`
	Role      string    `json:"role"`
	CreatedAt time.Time `json:"created_at"`
}

// SourceStats summarizes indexed items and deduplicated library contribution for an input source.
type SourceStats struct {
	TotalItems        int   `json:"total_items"`
	UniqueAssets      int   `json:"unique_assets"`
	ContributedAssets int   `json:"contributed_assets"`
	DuplicateItems    int   `json:"duplicate_items"`
	ExclusiveAssets   int   `json:"exclusive_assets"`
	TotalBytes        int64 `json:"total_bytes"`
}

type Source struct {
	ID         string       `json:"id"`
	FamilyID   string       `json:"family_id"`
	MemberID   string       `json:"member_id"`
	Name       string       `json:"name"`
	Kind       SourceKind   `json:"kind"`
	Location   string       `json:"location"`
	Priority   int          `json:"priority"`
	ReadOnly   bool         `json:"read_only"`
	ConfigJSON string       `json:"config_json"`
	LastScanAt *time.Time   `json:"last_scan_at,omitempty"`
	CreatedAt  time.Time    `json:"created_at"`
	Stats      *SourceStats `json:"stats,omitempty"`
}

type AssetOrigin struct {
	SourceID    string     `json:"source_id"`
	SourceName  string     `json:"source_name"`
	SourceKind  SourceKind `json:"source_kind"`
	DeviceName  string     `json:"device_name,omitempty"`
	DeviceModel string     `json:"device_model,omitempty"`
	OriginDir   string     `json:"origin_dir,omitempty"`
	OriginName  string     `json:"origin_name,omitempty"`
	IsMobile    bool       `json:"is_mobile,omitempty"`
}

// CopySite summarizes one indexed location. The full path and live availability
// are resolved only when the user opens the copy trace.
type CopySite struct {
	SourceKind SourceKind `json:"source_kind"`
	SourceName string     `json:"source_name"`
	IsMobile   bool       `json:"is_mobile,omitempty"`
	Archive    bool       `json:"archive,omitempty"`
}

type Asset struct {
	ID                 string        `json:"id"`
	FamilyID           string        `json:"family_id"`
	OwnerMemberID      string        `json:"owner_member_id"`
	MediaType          MediaType     `json:"media_type"`
	CaptureTime        *time.Time    `json:"capture_time,omitempty"`
	DateSource         DateSource    `json:"date_source"`
	DateReliable       bool          `json:"date_reliable"`
	PairGroup          string        `json:"pair_group,omitempty"`
	PairRole           string        `json:"pair_role,omitempty"`
	LiveVideoID        string        `json:"live_video_id,omitempty"`
	BurstID            string        `json:"burst_id,omitempty"`
	Category           AssetCategory `json:"category"`
	CanonicalReplicaID string        `json:"canonical_replica_id,omitempty"`
	PrimarySHA256      string        `json:"primary_sha256"`
	OriginalName       string        `json:"original_name,omitempty"`
	CanonicalURI       string        `json:"canonical_uri,omitempty"`
	SourceID           string        `json:"source_id,omitempty"`
	SourceName         string        `json:"source_name,omitempty"`
	SourceKind         SourceKind    `json:"source_kind,omitempty"`
	OriginDir          string        `json:"origin_dir,omitempty"`
	CopyLocations      []CopySite    `json:"copy_locations,omitempty"`
	Origins            []AssetOrigin `json:"origins,omitempty"`
	SizeBytes          int64         `json:"size_bytes,omitempty"`
	Width              int           `json:"width,omitempty"`
	Height             int           `json:"height,omitempty"`
	Tags               []string      `json:"tags,omitempty"`
	OCRSnippet         string        `json:"ocr_snippet,omitempty"`
	Archived           bool          `json:"archived,omitempty"`
	ArchivedAt         *time.Time    `json:"archived_at,omitempty"`
	ArchivedPath       string        `json:"archived_path,omitempty"`
	StorageClass       string        `json:"storage_class,omitempty"`
	RestoreStatus      string        `json:"restore_status,omitempty"`
	PreviewCached      bool          `json:"preview_cached,omitempty"`
	CreatedAt          time.Time     `json:"created_at"`

	// Only requested by the local photo browser, never included in ledger exports.
	Metadata *PhotoMetadata `json:"metadata,omitempty"`
}

type TagSummary struct {
	Tag            string `json:"tag"`
	Group          string `json:"group"` // "document" | "scene" | "media" | "custom"
	Count          int    `json:"count"`
	CoverAssetID   string `json:"cover_asset_id,omitempty"`
	CoverReplicaID string `json:"cover_replica_id,omitempty"`
	CoverURI       string `json:"cover_uri,omitempty"`
	CoverName      string `json:"cover_name,omitempty"`
	CoverMediaType string `json:"cover_media_type,omitempty"`
}

type Replica struct {
	ID             string    `json:"id"`
	AssetID        string    `json:"asset_id"`
	SourceID       string    `json:"source_id"`
	URI            string    `json:"uri"`
	OriginDir      string    `json:"origin_dir,omitempty"`
	OriginalName   string    `json:"original_name"`
	SizeBytes      int64     `json:"size_bytes"`
	SHA256         string    `json:"sha256"`
	MD5            string    `json:"md5,omitempty"`
	PerceptualHash string    `json:"perceptual_hash,omitempty"`
	Width          int       `json:"width"`
	Height         int       `json:"height"`
	QualityScore   int       `json:"quality_score"`
	Status         string    `json:"status"`
	StorageClass   string    `json:"storage_class,omitempty"`
	RestoreStatus  string    `json:"restore_status,omitempty"`
	DiscoveredAt   time.Time `json:"discovered_at"`
}

type DedupeCluster struct {
	SHA256          string    `json:"sha256"`
	AssetID         string    `json:"asset_id"`
	CanonicalID     string    `json:"canonical_replica_id"`
	ReplicaCount    int       `json:"replica_count"`
	ReclaimableSize int64     `json:"reclaimable_bytes"`
	Replicas        []Replica `json:"replicas"`
}

// DedupeCategorySummary summarizes one non-overlapping category of multi-replica assets.
type DedupeCategorySummary struct {
	Key           string `json:"key"` // "reclaimable_local" | "cloud_backed_up" | "photos_library" | "sequence_frames" | "cloud_intra_dup" | "same_path_overlap"
	Groups        int    `json:"groups"`
	ExtraReplicas int    `json:"extra_replicas"`
	Bytes         int64  `json:"bytes"`
	Actionable    bool   `json:"actionable"`
}

// DedupeBreakdown reconciles all multi-replica entries in the ledger into clear actionable vs protected buckets.
type DedupeBreakdown struct {
	TotalMultiAssets   int                     `json:"total_multi_assets"`
	TotalExtraReplicas int                     `json:"total_extra_replicas"`
	ReclaimableGroups  int                     `json:"reclaimable_groups"`
	ReclaimableCopies  int                     `json:"reclaimable_copies"`
	ReclaimableBytes   int64                   `json:"reclaimable_bytes"`
	CloudBackedGroups  int                     `json:"cloud_backed_groups"`
	ProtectedGroups    int                     `json:"protected_groups"`
	ProtectedReplicas  int                     `json:"protected_replicas"`
	ProtectedBytes     int64                   `json:"protected_bytes"`
	OverlapGroups      int                     `json:"overlap_groups"`
	OverlapReplicas    int                     `json:"overlap_replicas"`
	Categories         []DedupeCategorySummary `json:"categories"`
}

// DedupeInsightItem is a read-only item for protected, cloud-backed, or overlap multi-replica assets.
type DedupeInsightItem struct {
	AssetID      string    `json:"asset_id"`
	Category     string    `json:"category"` // "cloud_backed_up" | "photos_library" | "sequence_frames" | "cloud_intra_dup" | "same_path_overlap"
	OriginalName string    `json:"original_name"`
	ReplicaCount int       `json:"replica_count"`
	ExtraBytes   int64     `json:"extra_bytes"`
	CanonicalID  string    `json:"canonical_replica_id"`
	Reason       string    `json:"reason"`
	Replicas     []Replica `json:"replicas"`
}

// SimilarMember is a visual comparison, never proof of a duplicate or backup.
type SimilarMember struct {
	AssetID       string     `json:"asset_id"`
	Replica       Replica    `json:"replica"`
	Distance      int        `json:"hamming_distance"`      // relative to the first member
	IsRecommended bool       `json:"is_recommended_master"` // always false, kept for API compatibility
	Relation      string     `json:"relation"`              // reference | possible_compressed | visual
	CopyCount     int        `json:"copy_count"`            // distinct active URIs with matching SHA-256, including this one
	ArchiveCount  int        `json:"archive_count"`         // records, not verified backups
	CaptureTime   *time.Time `json:"capture_time,omitempty"`
	DateReliable  bool       `json:"date_reliable"` // requires recorded capture time, never an inferred file date
}

type SimilarCluster struct {
	PreferredAssetID   string          `json:"preferred_asset_id,omitempty"` // desktop review only, never a cleanup rule
	ClusterID          string          `json:"cluster_id"`
	CanonicalAssetID   string          `json:"canonical_asset_id"`
	CanonicalReplicaID string          `json:"canonical_replica_id"`
	MaxDistance        int             `json:"max_distance"`
	ReclaimableSize    int64           `json:"reclaimable_bytes"`
	Members            []SimilarMember `json:"members"`
}

type BurstStack struct {
	StackID         string     `json:"stack_id"`
	CoverAssetID    string     `json:"cover_asset_id"`
	CoverReplicaID  string     `json:"cover_replica_id"`
	Count           int        `json:"count"`
	StartTime       *time.Time `json:"start_time,omitempty"`
	EndTime         *time.Time `json:"end_time,omitempty"`
	SpanSeconds     int        `json:"span_seconds"`
	Reason          string     `json:"reason"`
	ReclaimableSize int64      `json:"reclaimable_bytes"`
	Assets          []Asset    `json:"assets"`
}

type StorageVolume struct {
	Name              string `json:"name"`
	MountPath         string `json:"mount_path"`
	SuggestedPath     string `json:"suggested_path"`
	TotalBytes        int64  `json:"total_bytes"`
	FreeBytes         int64  `json:"free_bytes"`
	UsedBytes         int64  `json:"used_bytes"`
	Writable          bool   `json:"writable"`
	IsExternal        bool   `json:"is_external"`
	AlreadyConfigured bool   `json:"already_configured"`
}

// ArchiveBoth selects two destinations; it is never a replica source kind.
const ArchiveBoth SourceKind = "both"

// CloudTierRule defines a storage class transition rule after N days for OSS/S3 lifecycle management.
type CloudTierRule struct {
	AfterDays    int    `json:"after_days"`    // e.g. 365, 1095
	StorageClass string `json:"storage_class"` // "IA" | "Archive" | "ColdArchive" | "DeepColdArchive"
}

// ArchiveCloud stores only the public routing and tiering policy information.
// Per-session credentials are supplied when the user confirms a transfer.
type ArchiveCloud struct {
	Endpoint                string          `json:"endpoint"`
	Region                  string          `json:"region"`
	Bucket                  string          `json:"bucket"`
	Prefix                  string          `json:"prefix"`
	PathStyle               bool            `json:"path_style"`
	DefaultStorageClass     string          `json:"default_storage_class,omitempty"`     // "" | "Standard" | "IA" | "Archive" | "ColdArchive" | "DeepColdArchive" | "auto_by_age"
	RequireLocalPreview     *bool           `json:"require_local_preview,omitempty"`     // nil/true = generate local low-res preview before uploading/transitioning to cold archive
	UploadStandardThumbnail bool            `json:"upload_standard_thumbnail,omitempty"` // when true, also upload ~35KB Standard-tier preview to <prefix>/homeroll-thumbs/<sha256>.jpg
	LifecycleRules          []CloudTierRule `json:"lifecycle_rules,omitempty"`
}

type ArchiveConfig struct {
	Cloud                      *ArchiveCloud `json:"cloud,omitempty"`
	CloudLocation              string        `json:"-"`
	LocalArchivedCount         int           `json:"local_archived_count"`
	CloudArchivedCount         int           `json:"cloud_archived_count"`
	BothArchivedCount          int           `json:"both_archived_count"`
	Configured                 bool          `json:"configured"`
	TargetKind                 SourceKind    `json:"target_kind"`
	TargetLocation             string        `json:"target_location"`
	VolumeName                 string        `json:"volume_name"`
	ScreenshotMode             string        `json:"screenshot_mode"`     // "compress" | "original" | "skip"
	ScreenshotQuality          int           `json:"screenshot_quality"`  // 55..95
	ScreenshotMaxEdge          int           `json:"screenshot_max_edge"` // 0 | 1920 | 2560
	BurstMode                  string        `json:"burst_mode"`          // "best_only" | "all"
	KeepOneSource              bool          `json:"keep_one_source"`
	LastAlignedAt              *time.Time    `json:"last_aligned_at,omitempty"`
	LastPlanID                 string        `json:"last_plan_id,omitempty"`
	UpdatedAt                  time.Time     `json:"updated_at"`
	VolumeOnline               bool          `json:"volume_online"`
	FreeBytes                  int64         `json:"free_bytes"`
	TotalBytes                 int64         `json:"total_bytes"`
	ScreenshotCount            int           `json:"screenshot_count"`
	ScreenshotBytes            int64         `json:"screenshot_bytes"`
	EstimatedScreenshotSavings int64         `json:"estimated_screenshot_savings"`
}

type ApplyResult struct {
	PlanID            string   `json:"plan_id"`
	TargetLocation    string   `json:"target_location"`
	Status            string   `json:"status"`
	CopiedCount       int      `json:"copied_count"`
	CompressedCount   int      `json:"compressed_count,omitempty"`
	QuarantinedCount  int      `json:"quarantined_count"`
	SkippedExisting   int      `json:"skipped_existing"`
	SkippedDuplicates int      `json:"skipped_duplicates"`
	SkippedBurst      int      `json:"skipped_burst,omitempty"`
	SkippedArchived   int      `json:"skipped_archived,omitempty"`
	SkippedNonLocal   int      `json:"skipped_non_local,omitempty"`
	BytesWritten      int64    `json:"bytes_written"`
	BytesSaved        int64    `json:"bytes_saved,omitempty"`
	Errors            []string `json:"errors,omitempty"`
}

type PlanActionKind string

const (
	ActionArchiveCopy     PlanActionKind = "archive_copy"
	ActionArchiveCompress PlanActionKind = "archive_compress"
	ActionSkipDuplicate   PlanActionKind = "skip_duplicate"
	ActionSkipBurst       PlanActionKind = "skip_burst"
	ActionSkipScreenshot  PlanActionKind = "skip_screenshot"
	ActionSkipArchived    PlanActionKind = "skip_archived"
	ActionSkipNonLocal    PlanActionKind = "skip_non_local"
	ActionQuarantine      PlanActionKind = "quarantine_nonphoto"
)

type SyncPlanItem struct {
	AssetID        string         `json:"asset_id"`
	ReplicaID      string         `json:"replica_id"`
	Action         PlanActionKind `json:"action"`
	SourceURI      string         `json:"source_uri"`
	TargetRelPath  string         `json:"target_rel_path"`
	SizeBytes      int64          `json:"size_bytes"`
	Reason         string         `json:"reason"`
	Compress       bool           `json:"compress,omitempty"`
	Quality        int            `json:"quality,omitempty"`
	MaxEdge        int            `json:"max_edge,omitempty"`
	EstimatedBytes int64          `json:"estimated_bytes,omitempty"`
}

type SyncPlan struct {
	ID                   string         `json:"id"`
	FamilyID             string         `json:"family_id"`
	TargetKind           SourceKind     `json:"target_kind"`
	TargetLocation       string         `json:"target_location"`
	Status               string         `json:"status"`
	TotalItems           int            `json:"total_items"`
	NonLocalCount        int            `json:"non_local_count,omitempty"`
	CopyCount            int            `json:"copy_count"`
	CompressCount        int            `json:"compress_count,omitempty"`
	SkipCount            int            `json:"skip_count"`
	BurstSkippedCount    int            `json:"burst_skipped_count,omitempty"`
	AlreadyArchivedCount int            `json:"already_archived_count,omitempty"`
	QuarantineCount      int            `json:"quarantine_count"`
	TotalCopyBytes       int64          `json:"total_copy_bytes"`
	EstimatedSavedBytes  int64          `json:"estimated_saved_bytes,omitempty"`
	EstimatedWriteBytes  int64          `json:"estimated_write_bytes,omitempty"`
	ScreenshotMode       string         `json:"screenshot_mode,omitempty"`
	BurstMode            string         `json:"burst_mode,omitempty"`
	CreatedAt            time.Time      `json:"created_at"`
	Items                []SyncPlanItem `json:"items"`
}

type ArchivedRecord struct {
	ID             string     `json:"id"`
	AssetID        string     `json:"asset_id"`
	ReplicaID      string     `json:"replica_id"`
	PrimarySHA256  string     `json:"primary_sha256"`
	TargetKind     SourceKind `json:"target_kind"`
	TargetLocation string     `json:"target_location"`
	DestRelPath    string     `json:"dest_rel_path"`
	DestAbsPath    string     `json:"dest_abs_path"`
	StorageClass   string     `json:"storage_class,omitempty"`
	Compressed     bool       `json:"compressed"`
	SourceBytes    int64      `json:"source_bytes"`
	WrittenBytes   int64      `json:"written_bytes"`
	SavedBytes     int64      `json:"saved_bytes"`
	PlanID         string     `json:"plan_id,omitempty"`
	ArchivedAt     time.Time  `json:"archived_at"`
}

type LibrarySummary struct {
	Path           string `json:"path"`
	SourceID       string `json:"source_id"`
	Photos         int    `json:"photos"`
	Videos         int    `json:"videos"`
	Bytes          int64  `json:"bytes"`
	AvailableBytes int64  `json:"available_bytes"`
	TotalBytes     int64  `json:"total_bytes"`
}

type LedgerSummary struct {
	Library              LibrarySummary   `json:"library"`
	FamilyName           string           `json:"family_name"`
	MembersCount         int              `json:"members_count"`
	SourcesCount         int              `json:"sources_count"`
	AssetsCount          int              `json:"assets_count"`
	ArchivedAssetsCount  int              `json:"archived_assets_count"`
	ReplicasCount        int              `json:"replicas_count"`
	DuplicateGroups      int              `json:"duplicate_groups"`
	LocalDuplicateGroups int              `json:"local_duplicate_groups"`
	ReclaimableByte      int64            `json:"reclaimable_bytes"`
	DedupeBreakdown      *DedupeBreakdown `json:"dedupe_breakdown,omitempty"`
	ByMediaType          map[string]int   `json:"by_media_type"`
	BySourceKind         map[string]int   `json:"by_source_kind"`
	Members              []Member         `json:"members"`
	Sources              []Source         `json:"sources"`
}

type LedgerSnapshot struct {
	SchemaVersion int       `json:"schema_version"`
	ExportedAt    time.Time `json:"exported_at"`
	DeviceName    string    `json:"device_name"`
	Family        Family    `json:"family"`
	Members       []Member  `json:"members"`
	Sources       []Source  `json:"sources"`
	Assets        []Asset   `json:"assets"`
	Replicas      []Replica `json:"replicas"`
}

type SnapshotMergeResult struct {
	SourceDevice     string `json:"source_device"`
	MembersMerged    int    `json:"members_merged"`
	SourcesMerged    int    `json:"sources_merged"`
	ReplicasMerged   int    `json:"replicas_merged"`
	CrossDeviceDupes int    `json:"cross_device_duplicates"`
	NewFamilyAssets  int    `json:"new_family_assets"`
}

type SavedAIConfig struct {
	Configured     bool       `json:"configured"`
	ProviderID     string     `json:"provider_id"`
	BaseURL        string     `json:"base_url"`
	APIKey         string     `json:"api_key"`
	HasAPIKey      bool       `json:"has_api_key"`
	APIKeyMasked   string     `json:"api_key_masked,omitempty"`
	Model          string     `json:"model"`
	SendThumbnails bool       `json:"send_thumbnails"`
	VerifiedAt     *time.Time `json:"verified_at,omitempty"`
	LastTestReply  string     `json:"last_test_reply,omitempty"`
	UpdatedAt      time.Time  `json:"updated_at"`
}
