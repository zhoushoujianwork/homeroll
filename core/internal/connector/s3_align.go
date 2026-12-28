package connector

import (
	"context"
	"crypto/md5" // S3/OSS single-part ETag verification without downloading objects
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
	"time"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
	"github.com/zhoushoujianwork/homeroll/core/internal/media"
)

type S3AlignConfig struct {
	CloudSyncConfig
	SourceName string `json:"source_name"`
	MaxKeys    int    `json:"max_keys"`
}

type S3AlignSample struct {
	Key           string `json:"key"`
	SizeBytes     int64  `json:"size_bytes"`
	ETag          string `json:"etag"`
	StorageClass  string `json:"storage_class"`
	RestoreInfo   string `json:"restore_info,omitempty"`
	MatchMethod   string `json:"match_method"` // "exact_md5" | "homeroll_sha16" | "multipart_name_size" | "cloud_only"
	AssetID       string `json:"asset_id,omitempty"`
	ReplicaID     string `json:"replica_id,omitempty"`
	PrimarySHA256 string `json:"primary_sha256,omitempty"`
	LocalPath     string `json:"local_path,omitempty"`
	OriginalName  string `json:"original_name"`
	LastModified  string `json:"last_modified,omitempty"`
}

type S3AlignReport struct {
	PreviewID            string          `json:"preview_id,omitempty"`
	Applied              bool            `json:"applied"`
	Bucket               string          `json:"bucket"`
	Prefix               string          `json:"prefix"`
	Endpoint             string          `json:"endpoint"`
	Region               string          `json:"region"`
	TargetLocation       string          `json:"target_location"`
	TotalObjects         int             `json:"total_objects"`
	MediaObjects         int             `json:"media_objects"`
	SkippedNonMedia      int             `json:"skipped_non_media"`
	StorageClasses       map[string]int  `json:"storage_classes"`
	ColdArchiveObjects   int             `json:"cold_archive_objects"`
	MatchedExactMD5      int             `json:"matched_exact_md5"`
	MatchedHomeRollKey   int             `json:"matched_homeroll_key"`
	MatchedMultipartName int             `json:"matched_multipart_name_size"`
	TotalMatched         int             `json:"total_matched"`
	CloudOnlyCount       int             `json:"cloud_only_count"`
	LocalNotInCloudCount int             `json:"local_not_in_cloud_count"`
	TotalMatchedBytes    int64           `json:"total_matched_bytes"`
	CloudOnlyBytes       int64           `json:"cloud_only_bytes"`
	ArchivedRecordsAdded int             `json:"archived_records_added"`
	ReplicasIndexed      int             `json:"replicas_indexed"`
	SamplesMatched       []S3AlignSample `json:"samples_matched,omitempty"`
	SamplesCloudOnly     []S3AlignSample `json:"samples_cloud_only,omitempty"`
}

type localReplicaEntry struct {
	domain.Replica
	md5Tried bool
}

type nameSizeKey struct {
	lowerName string
	sizeBytes int64
}

func computeLocalFileMD5(filePath string, expectedSize int64) (string, error) {
	info, err := os.Lstat(filePath)
	if err != nil || !info.Mode().IsRegular() || dataless(info) {
		return "", fmt.Errorf("local file unavailable")
	}
	if expectedSize > 0 && info.Size() != expectedSize {
		return "", fmt.Errorf("local file size mismatch")
	}
	f, err := os.Open(filePath)
	if err != nil {
		return "", err
	}
	defer f.Close()

	h := md5.New()
	buf := make([]byte, 128*1024)
	if _, err := io.CopyBuffer(h, f, buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// extractHomeRollSHA16 parses HomeRoll's deterministic archive suffix "_<16-hex>.<ext>".
func extractHomeRollSHA16(baseName string) string {
	ext := path.Ext(baseName)
	stem := strings.TrimSuffix(baseName, ext)
	idx := strings.LastIndexByte(stem, '_')
	if idx < 0 || len(stem)-idx-1 != 16 {
		return ""
	}
	candidate := strings.ToLower(stem[idx+1:])
	for i := 0; i < len(candidate); i++ {
		c := candidate[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return ""
		}
	}
	return candidate
}

func isHomeRollSyncMetadataKey(key string) bool {
	norm := strings.TrimPrefix(key, "/")
	return strings.HasPrefix(norm, "homeroll-sync/devices/") ||
		strings.Contains(norm, "/homeroll-sync/devices/") ||
		isHomeRollThumbKey(norm)
}

// PreviewS3ArchiveAlignment performs a strictly read-only, zero-download ListObjectsV2 alignment
// preview against an Aliyun OSS / S3-compatible archive bucket, safely supporting Archive and
// ColdArchive tiers without issuing any GET or Restore requests.
func PreviewS3ArchiveAlignment(ctx context.Context, db *ledger.DB, cfg S3AlignConfig) (S3AlignReport, []S3AlignSample, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	targetLocation, err := ArchiveS3Location(cfg.CloudSyncConfig)
	if err != nil {
		return S3AlignReport{}, nil, err
	}
	if cfg.Region == "" {
		cfg.Region = "oss-cn-hangzhou"
	}
	client := s3Client(cfg.HTTPClient, 60*time.Second)

	localReps, err := db.ListActiveLocalReplicasForAlignment()
	if err != nil {
		return S3AlignReport{}, nil, fmt.Errorf("load local replicas: %w", err)
	}

	bySize := make(map[int64][]*localReplicaEntry)
	bySHA16 := make(map[string][]*localReplicaEntry)
	byNameSize := make(map[nameSizeKey][]*localReplicaEntry)
	localAssets := make(map[string]string) // assetID -> primarySHA256

	for _, r := range localReps {
		entry := &localReplicaEntry{Replica: r}
		bySize[r.SizeBytes] = append(bySize[r.SizeBytes], entry)
		if len(r.SHA256) >= 16 {
			sha16 := strings.ToLower(r.SHA256[:16])
			bySHA16[sha16] = append(bySHA16[sha16], entry)
		}
		nk := nameSizeKey{lowerName: strings.ToLower(path.Base(r.OriginalName)), sizeBytes: r.SizeBytes}
		byNameSize[nk] = append(byNameSize[nk], entry)
		if _, exists := localAssets[r.AssetID]; !exists {
			localAssets[r.AssetID] = r.SHA256
		}
	}

	report := S3AlignReport{
		Applied:        false,
		Bucket:         cfg.Bucket,
		Prefix:         cfg.Prefix,
		Endpoint:       cfg.Endpoint,
		Region:         cfg.Region,
		TargetLocation: targetLocation,
		StorageClasses: make(map[string]int),
	}

	scanCfg := S3ScanConfig{
		Endpoint:        cfg.Endpoint,
		Region:          cfg.Region,
		Bucket:          cfg.Bucket,
		Prefix:          cfg.Prefix,
		AccessKeyID:     cfg.AccessKeyID,
		SecretAccessKey: cfg.SecretAccessKey,
		PathStyle:       cfg.PathStyle,
		HTTPClient:      client,
	}

	var allItems []S3AlignSample
	matchedAssets := make(map[string]bool)

	continuation := ""
	reachedLimit := false
	for !reachedLimit {
		if err := ctx.Err(); err != nil {
			return report, nil, err
		}
		page, err := listS3Page(ctx, client, scanCfg, continuation)
		if err != nil {
			return report, nil, err
		}
		for _, obj := range page.Contents {
			if err := ctx.Err(); err != nil {
				return report, nil, err
			}
			if strings.HasSuffix(obj.Key, "/") {
				continue
			}
			report.TotalObjects++

			sc := strings.TrimSpace(obj.StorageClass)
			if sc == "" {
				sc = "Standard"
			}
			report.StorageClasses[sc]++
			if IsColdStorageClass(sc) {
				report.ColdArchiveObjects++
			}

			baseName := path.Base(obj.Key)
			if isHomeRollSyncMetadataKey(obj.Key) {
				report.SkippedNonMedia++
				continue
			}
			if _, ok := media.ClassifyMedia(baseName); !ok {
				report.SkippedNonMedia++
				continue
			}

			report.MediaObjects++
			cleanedETag := strings.Trim(obj.ETag, `"`)
			sample := S3AlignSample{
				Key:          obj.Key,
				SizeBytes:    obj.Size,
				ETag:         cleanedETag,
				StorageClass: sc,
				RestoreInfo:  strings.TrimSpace(obj.RestoreInfo),
				MatchMethod:  "cloud_only",
				OriginalName: baseName,
				LastModified: obj.LastModified,
			}

			var matched *localReplicaEntry

			// 1. Check HomeRoll archive key suffix _<16-hex>.<ext>
			if sha16 := extractHomeRollSHA16(baseName); sha16 != "" {
				if cands := bySHA16[sha16]; len(cands) > 0 {
					for _, c := range cands {
						if c.SizeBytes == obj.Size {
							matched = c
							sample.MatchMethod = "homeroll_sha16"
							break
						}
					}
				}
			}

			// 2. Exact MD5 match for single-part ETag (lazy local MD5 computation, zero OSS download)
			if matched == nil {
				if etagMD5, ok := IsSinglePartMD5ETag(obj.ETag); ok {
					for _, cand := range bySize[obj.Size] {
						if cand.MD5 == "" && !cand.md5Tried {
							cand.md5Tried = true
							if computed, mErr := computeLocalFileMD5(cand.URI, cand.SizeBytes); mErr == nil {
								cand.MD5 = computed
								_ = db.UpdateReplicaMD5(cand.ID, computed)
							}
						}
						if cand.MD5 != "" && strings.EqualFold(cand.MD5, etagMD5) {
							matched = cand
							sample.MatchMethod = "exact_md5"
							break
						}
					}
				}
			}

			// 3. Unique (lowercase basename, size) fallback for multipart uploads or opaque ETags
			if matched == nil {
				nk := nameSizeKey{lowerName: strings.ToLower(baseName), sizeBytes: obj.Size}
				if cands := byNameSize[nk]; len(cands) > 0 {
					uniqueAssetID := ""
					ambiguous := false
					for _, c := range cands {
						if uniqueAssetID == "" {
							uniqueAssetID = c.AssetID
						} else if c.AssetID != uniqueAssetID {
							ambiguous = true
							break
						}
					}
					if !ambiguous && uniqueAssetID != "" {
						matched = cands[0]
						sample.MatchMethod = "multipart_name_size"
					}
				}
			}

			if matched != nil {
				sample.AssetID = matched.AssetID
				sample.ReplicaID = matched.ID
				sample.PrimarySHA256 = matched.SHA256
				sample.LocalPath = matched.URI
				matchedAssets[matched.AssetID] = true

				report.TotalMatched++
				report.TotalMatchedBytes += obj.Size
				switch sample.MatchMethod {
				case "exact_md5":
					report.MatchedExactMD5++
				case "homeroll_sha16":
					report.MatchedHomeRollKey++
				case "multipart_name_size":
					report.MatchedMultipartName++
				}
				if len(report.SamplesMatched) < 50 {
					report.SamplesMatched = append(report.SamplesMatched, sample)
				}
			} else {
				report.CloudOnlyCount++
				report.CloudOnlyBytes += obj.Size
				if len(report.SamplesCloudOnly) < 50 {
					report.SamplesCloudOnly = append(report.SamplesCloudOnly, sample)
				}
			}

			allItems = append(allItems, sample)
			if cfg.MaxKeys > 0 && report.MediaObjects >= cfg.MaxKeys {
				reachedLimit = true
				break
			}
		}

		if !page.IsTruncated || page.NextContinuationToken == "" {
			break
		}
		continuation = page.NextContinuationToken
	}

	alreadyByAsset, alreadyBySHA, err := db.ListArchivedAssetIDsForTarget(targetLocation)
	if err != nil {
		return report, allItems, err
	}
	notInCloud := 0
	for assetID, sha := range localAssets {
		if matchedAssets[assetID] {
			continue
		}
		if _, ok := alreadyByAsset[assetID]; ok {
			continue
		}
		if sha != "" {
			if _, ok := alreadyBySHA[sha]; ok {
				continue
			}
		}
		notInCloud++
	}
	report.LocalNotInCloudCount = notInCloud

	return report, allItems, nil
}

// ApplyS3ArchiveAlignment persists a previewed S3/OSS alignment into the ledger,
// merging matched OSS objects under their local asset IDs and recording archived_records
// so subsequent archive plans skip all already-backed-up assets.
func ApplyS3ArchiveAlignment(
	db *ledger.DB,
	cfg S3AlignConfig,
	targetLocation string,
	items []S3AlignSample,
	includeMultipartNameSize bool,
	indexCloudOnly bool,
) (S3AlignReport, error) {
	if strings.TrimSpace(targetLocation) == "" {
		var err error
		targetLocation, err = ArchiveS3Location(cfg.CloudSyncConfig)
		if err != nil {
			return S3AlignReport{}, err
		}
	}
	if cfg.Region == "" {
		cfg.Region = "oss-cn-hangzhou"
	}
	sourceName := strings.TrimSpace(cfg.SourceName)
	if sourceName == "" {
		sourceName = fmt.Sprintf("S3/OSS: %s", cfg.Bucket)
	}
	location := fmt.Sprintf("s3://%s/%s", cfg.Bucket, strings.TrimPrefix(cfg.Prefix, "/"))
	started := time.Now()
	src, err := db.UpsertSource(sourceName, domain.SourceS3OSS, location, 50)
	if err != nil {
		return S3AlignReport{}, err
	}

	report := S3AlignReport{
		Applied:        true,
		Bucket:         cfg.Bucket,
		Prefix:         cfg.Prefix,
		Endpoint:       cfg.Endpoint,
		Region:         cfg.Region,
		TargetLocation: targetLocation,
		StorageClasses: make(map[string]int),
	}

	normPrefix := strings.Trim(strings.TrimSpace(cfg.Prefix), "/")

	err = db.WithBatchTx(func() error {
		for _, item := range items {
			sc := strings.TrimSpace(item.StorageClass)
			if sc == "" {
				sc = "Standard"
			}
			report.TotalObjects++
			report.MediaObjects++
			report.StorageClasses[sc]++
			if IsColdStorageClass(sc) {
				report.ColdArchiveObjects++
			}

			relKey := strings.TrimPrefix(item.Key, "/")
			if normPrefix != "" && strings.HasPrefix(relKey, normPrefix+"/") {
				relKey = strings.TrimPrefix(relKey, normPrefix+"/")
			}
			relDir := ""
			if dir := path.Dir(relKey); dir != "." && dir != "/" {
				relDir = ledger.NormalizeOriginDir(dir)
			}
			baseName := item.OriginalName
			if baseName == "" {
				baseName = path.Base(item.Key)
			}
			uri := fmt.Sprintf("s3://%s/%s", cfg.Bucket, strings.TrimPrefix(item.Key, "/"))
			mediaType, ok := media.ClassifyMedia(baseName)
			if !ok {
				mediaType = domain.MediaPhoto
			}
			modTime, _ := time.Parse(time.RFC3339, item.LastModified)
			captureTime, dateSource, reliable := media.ExtractCaptureDate(baseName, modTime)
			pairGroup, pairRole := media.PairSignature(item.Key)
			category := media.DetectCategory(baseName)
			score := media.ComputeQualityScore(domain.SourceS3OSS, mediaType, item.SizeBytes, reliable)
			etagMD5, _ := IsSinglePartMD5ETag(item.ETag)

			isMatched := item.MatchMethod == "exact_md5" ||
				item.MatchMethod == "homeroll_sha16" ||
				(includeMultipartNameSize && item.MatchMethod == "multipart_name_size")

			if isMatched && item.PrimarySHA256 != "" {
				assetID, replicaID, _, err := db.UpsertAssetReplica(ledger.IngestItem{
					SourceID:      src.ID,
					URI:           uri,
					OriginDir:     relDir,
					OriginalName:  baseName,
					SizeBytes:     item.SizeBytes,
					SHA256:        item.PrimarySHA256,
					MD5:           etagMD5,
					MediaType:     mediaType,
					CaptureTime:   captureTime,
					DateSource:    dateSource,
					DateReliable:  reliable,
					PairGroup:     pairGroup,
					PairRole:      pairRole,
					Category:      category,
					QualityScore:  score,
					StorageClass:  sc,
					RestoreStatus: item.RestoreInfo,
				})
				if err != nil {
					return err
				}
				report.ReplicasIndexed++

				if err := db.UpsertArchivedRecord(domain.ArchivedRecord{
					AssetID:        assetID,
					ReplicaID:      replicaID,
					PrimarySHA256:  item.PrimarySHA256,
					TargetKind:     domain.SourceS3OSS,
					TargetLocation: targetLocation,
					DestRelPath:    relKey,
					DestAbsPath:    uri,
					StorageClass:   sc,
					SourceBytes:    item.SizeBytes,
					WrittenBytes:   item.SizeBytes,
				}); err != nil {
					return err
				}
				report.ArchivedRecordsAdded++
				report.TotalMatched++
				report.TotalMatchedBytes += item.SizeBytes
				switch item.MatchMethod {
				case "exact_md5":
					report.MatchedExactMD5++
				case "homeroll_sha16":
					report.MatchedHomeRollKey++
				case "multipart_name_size":
					report.MatchedMultipartName++
				}
				if len(report.SamplesMatched) < 50 {
					report.SamplesMatched = append(report.SamplesMatched, item)
				}
				continue
			}

			if item.MatchMethod == "cloud_only" {
				report.CloudOnlyCount++
				report.CloudOnlyBytes += item.SizeBytes
				if len(report.SamplesCloudOnly) < 50 {
					report.SamplesCloudOnly = append(report.SamplesCloudOnly, item)
				}
				if indexCloudOnly {
					pseudoHash := sha256Hex(fmt.Sprintf("s3-etag:%s:%d", strings.Trim(item.ETag, `"`), item.SizeBytes))
					if _, _, _, err := db.UpsertAssetReplica(ledger.IngestItem{
						SourceID:      src.ID,
						URI:           uri,
						OriginDir:     relDir,
						OriginalName:  baseName,
						SizeBytes:     item.SizeBytes,
						SHA256:        pseudoHash,
						MD5:           etagMD5,
						MediaType:     mediaType,
						CaptureTime:   captureTime,
						DateSource:    dateSource,
						DateReliable:  reliable,
						PairGroup:     pairGroup,
						PairRole:      pairRole,
						Category:      category,
						QualityScore:  score,
						StorageClass:  sc,
						RestoreStatus: item.RestoreInfo,
					}); err != nil {
						return err
					}
					report.ReplicasIndexed++
				}
			}
		}
		return nil
	})
	if err != nil {
		return report, err
	}

	if err := db.MarkS3Index(src.ID, targetLocation, started, domain.ArchiveCloud{Endpoint: cfg.Endpoint, Region: cfg.Region, Bucket: cfg.Bucket, Prefix: cfg.Prefix, PathStyle: cfg.PathStyle}); err != nil {
		return report, err
	}
	if notInCloud, err := db.CountActiveLocalCanonicalAssetsNotArchived(targetLocation); err == nil {
		report.LocalNotInCloudCount = notInCloud
	}
	return report, nil
}
