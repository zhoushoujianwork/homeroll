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

type Source struct {
	ID         string     `json:"id"`
	FamilyID   string     `json:"family_id"`
	MemberID   string     `json:"member_id"`
	Name       string     `json:"name"`
	Kind       SourceKind `json:"kind"`
	Location   string     `json:"location"`
	Priority   int        `json:"priority"`
	ReadOnly   bool       `json:"read_only"`
	ConfigJSON string     `json:"config_json"`
	LastScanAt *time.Time `json:"last_scan_at,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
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
	BurstID            string        `json:"burst_id,omitempty"`
	Category           AssetCategory `json:"category"`
	CanonicalReplicaID string        `json:"canonical_replica_id,omitempty"`
	PrimarySHA256      string        `json:"primary_sha256"`
	OriginalName       string        `json:"original_name,omitempty"`
	CanonicalURI       string        `json:"canonical_uri,omitempty"`
	SizeBytes          int64         `json:"size_bytes,omitempty"`
	Width              int           `json:"width,omitempty"`
	Height             int           `json:"height,omitempty"`
	CreatedAt          time.Time     `json:"created_at"`
}

type Replica struct {
	ID             string    `json:"id"`
	AssetID        string    `json:"asset_id"`
	SourceID       string    `json:"source_id"`
	URI            string    `json:"uri"`
	OriginalName   string    `json:"original_name"`
	SizeBytes      int64     `json:"size_bytes"`
	SHA256         string    `json:"sha256"`
	PerceptualHash string    `json:"perceptual_hash,omitempty"`
	Width          int       `json:"width"`
	Height         int       `json:"height"`
	QualityScore   int       `json:"quality_score"`
	Status         string    `json:"status"`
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

type SimilarMember struct {
	AssetID      string  `json:"asset_id"`
	Replica      Replica `json:"replica"`
	Distance     int     `json:"hamming_distance"`
	IsRecommended bool   `json:"is_recommended_master"`
}

type SimilarCluster struct {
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

type ApplyResult struct {
	PlanID            string   `json:"plan_id"`
	TargetLocation    string   `json:"target_location"`
	Status            string   `json:"status"`
	CopiedCount       int      `json:"copied_count"`
	QuarantinedCount  int      `json:"quarantined_count"`
	SkippedExisting   int      `json:"skipped_existing"`
	SkippedDuplicates int      `json:"skipped_duplicates"`
	BytesWritten      int64    `json:"bytes_written"`
	Errors            []string `json:"errors,omitempty"`
}

type PlanActionKind string

const (
	ActionArchiveCopy   PlanActionKind = "archive_copy"
	ActionSkipDuplicate PlanActionKind = "skip_duplicate"
	ActionQuarantine    PlanActionKind = "quarantine_nonphoto"
)

type SyncPlanItem struct {
	AssetID         string         `json:"asset_id"`
	ReplicaID       string         `json:"replica_id"`
	Action          PlanActionKind `json:"action"`
	SourceURI       string         `json:"source_uri"`
	TargetRelPath   string         `json:"target_rel_path"`
	SizeBytes       int64          `json:"size_bytes"`
	Reason          string         `json:"reason"`
}

type SyncPlan struct {
	ID              string         `json:"id"`
	FamilyID        string         `json:"family_id"`
	TargetKind      SourceKind     `json:"target_kind"`
	TargetLocation  string         `json:"target_location"`
	Status          string         `json:"status"`
	TotalItems      int            `json:"total_items"`
	CopyCount       int            `json:"copy_count"`
	SkipCount       int            `json:"skip_count"`
	QuarantineCount int            `json:"quarantine_count"`
	TotalCopyBytes  int64          `json:"total_copy_bytes"`
	CreatedAt       time.Time      `json:"created_at"`
	Items           []SyncPlanItem `json:"items"`
}

type LedgerSummary struct {
	FamilyName      string             `json:"family_name"`
	MembersCount    int                `json:"members_count"`
	SourcesCount    int                `json:"sources_count"`
	AssetsCount     int                `json:"assets_count"`
	ReplicasCount   int                `json:"replicas_count"`
	DuplicateGroups int                `json:"duplicate_groups"`
	ReclaimableByte int64              `json:"reclaimable_bytes"`
	ByMediaType     map[string]int     `json:"by_media_type"`
	BySourceKind    map[string]int     `json:"by_source_kind"`
	Members         []Member           `json:"members"`
	Sources         []Source           `json:"sources"`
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
	SourceDevice      string `json:"source_device"`
	MembersMerged     int    `json:"members_merged"`
	SourcesMerged     int    `json:"sources_merged"`
	ReplicasMerged    int    `json:"replicas_merged"`
	CrossDeviceDupes  int    `json:"cross_device_duplicates"`
	NewFamilyAssets   int    `json:"new_family_assets"`
}
