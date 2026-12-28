package connector

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
	"github.com/zhoushoujianwork/homeroll/core/internal/media"
)

// S3ScanConfig configures read-only scanning of Aliyun OSS (S3-compatible endpoint),
// Tencent COS (S3-compatible endpoint), AWS S3, Cloudflare R2, or MinIO.
type S3ScanConfig struct {
	OnlyMissing     bool // Backfill new keys without reassigning existing archive replicas.
	SourceName      string
	Endpoint        string // e.g. https://oss-cn-hangzhou.aliyuncs.com or https://s3.amazonaws.com
	Region          string // e.g. oss-cn-hangzhou or us-east-1
	Bucket          string
	Prefix          string
	AccessKeyID     string
	SecretAccessKey string
	PathStyle       bool // true for MinIO / test servers / custom path-style endpoints
	MaxKeys         int
	HTTPClient      *http.Client
}

type listBucketResultV2 struct {
	IsTruncated           bool       `xml:"IsTruncated"`
	NextContinuationToken string     `xml:"NextContinuationToken"`
	Contents              []s3Object `xml:"Contents"`
}

type s3Object struct {
	Key            string `xml:"Key"`
	LastModified   string `xml:"LastModified"`
	ETag           string `xml:"ETag"`
	Size           int64  `xml:"Size"`
	StorageClass   string `xml:"StorageClass"`
	RestoreInfo    string `xml:"RestoreInfo"`
	TransitionTime string `xml:"TransitionTime"`
}

// IsColdStorageClass reports whether sc is an OSS/S3 cold or archive tier
// whose object body cannot be read without an explicit restore operation.
func IsColdStorageClass(sc string) bool {
	switch strings.ToLower(strings.TrimSpace(sc)) {
	case "archive", "coldarchive", "deepcoldarchive", "glacier", "deep_archive", "glacier_ir":
		return true
	default:
		return false
	}
}

// IsRestoredInfo reports whether an OSS/S3 Restore header or XML RestoreInfo
// indicates a completed restore (ongoing-request="false").
func IsRestoredInfo(restoreHeaderOrInfo string) bool {
	return strings.Contains(strings.ToLower(restoreHeaderOrInfo), `ongoing-request="false"`)
}

// IsSinglePartMD5ETag returns the lowercase 32-hex MD5 digest when etag is a
// single-part MD5 ETag (no quotes, length 32, all hex chars, no '-').
func IsSinglePartMD5ETag(etag string) (string, bool) {
	cleaned := strings.ToLower(strings.TrimSpace(strings.Trim(etag, `"`)))
	if len(cleaned) != 32 || strings.Contains(cleaned, "-") {
		return "", false
	}
	for i := 0; i < len(cleaned); i++ {
		c := cleaned[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return "", false
		}
	}
	return cleaned, true
}

// ScanS3CompatibleBucket performs a strictly read-only ListObjectsV2 scan into the HomeRoll ledger.
func ScanS3CompatibleBucket(ctx context.Context, db *ledger.DB, cfg S3ScanConfig) (ScanStats, error) {
	return ScanS3CompatibleBucketWithProgress(ctx, db, cfg, nil)
}

// ScanS3CompatibleBucketWithProgress performs a strictly read-only ListObjectsV2 scan with optional
// progress reporting, StorageClass/RestoreInfo recording, and lazy local MD5 deduplication.
func ScanS3CompatibleBucketWithProgress(ctx context.Context, db *ledger.DB, cfg S3ScanConfig, onProgress func(ScanProgress)) (ScanStats, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.TrimSpace(cfg.Endpoint) == "" || strings.TrimSpace(cfg.Bucket) == "" {
		return ScanStats{}, fmt.Errorf("endpoint and bucket are required")
	}
	if cfg.Region == "" {
		cfg.Region = "us-east-1"
	}
	if cfg.SourceName == "" {
		cfg.SourceName = fmt.Sprintf("S3/OSS: %s", cfg.Bucket)
	}
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}

	location := fmt.Sprintf("s3://%s/%s", cfg.Bucket, strings.TrimPrefix(cfg.Prefix, "/"))
	src, err := db.UpsertSource(cfg.SourceName, domain.SourceS3OSS, location, 50)
	if err != nil {
		return ScanStats{}, err
	}

	stats := ScanStats{
		SourceID:   src.ID,
		SourceName: src.Name,
		Kind:       string(src.Kind),
	}

	// Lazy local MD5 cache keyed by file size so regular S3 scans deduplicate against local files without downloading.
	localBySize := make(map[int64][]*localReplicaEntry)
	md5LoadedSizes := make(map[int64]bool)
	findLocalByMD5 := func(size int64, etagMD5 string) *localReplicaEntry {
		if size <= 0 || etagMD5 == "" {
			return nil
		}
		if !md5LoadedSizes[size] {
			md5LoadedSizes[size] = true
			reps, qErr := db.ListLocalReplicasBySizes([]int64{size})
			if qErr == nil {
				for _, r := range reps {
					localBySize[size] = append(localBySize[size], &localReplicaEntry{Replica: r})
				}
			}
		}
		for _, cand := range localBySize[size] {
			if cand.MD5 == "" && !cand.md5Tried {
				cand.md5Tried = true
				if computed, mErr := computeLocalFileMD5(cand.URI, cand.SizeBytes); mErr == nil {
					cand.MD5 = computed
					_ = db.UpdateReplicaMD5(cand.ID, computed)
				}
			}
			if cand.MD5 != "" && strings.EqualFold(cand.MD5, etagMD5) {
				return cand
			}
		}
		return nil
	}

	var lastReport time.Time
	reportProgress := func(currentName string, force bool) {
		if onProgress == nil {
			return
		}
		if !force && !lastReport.IsZero() && time.Since(lastReport) < 250*time.Millisecond {
			return
		}
		lastReport = time.Now()
		onProgress(ScanProgress{
			ScannedFiles:  stats.ScannedFiles,
			MediaIndexed:  stats.MediaIndexed,
			NewAssets:     stats.NewAssets,
			DuplicateHits: stats.DuplicateHits,
			BytesHashed:   stats.TotalBytesHashed,
			CurrentFile:   currentName,
		})
	}

	started := time.Now()
	continuation := ""
	for {
		if err := ctx.Err(); err != nil {
			return stats, err
		}
		res, err := listS3Page(ctx, client, cfg, continuation)
		if err != nil {
			return stats, err
		}
		for _, obj := range res.Contents {
			if err := ctx.Err(); err != nil {
				return stats, err
			}
			if strings.HasSuffix(obj.Key, "/") {
				continue
			}
			if isHomeRollThumbKey(obj.Key) {
				continue
			}
			stats.ScannedFiles++
			baseName := path.Base(obj.Key)
			mediaType, ok := media.ClassifyMedia(baseName)
			if !ok {
				stats.SkippedNonMedia++
				continue
			}

			uri := fmt.Sprintf("s3://%s/%s", cfg.Bucket, strings.TrimPrefix(obj.Key, "/"))
			if cfg.OnlyMissing {
				exists, err := db.HasIndexedReplica(src.ID, uri)
				if err != nil {
					return stats, err
				}
				if exists {
					stats.SkippedUnchanged++
					continue
				}
			}
			modTime, _ := time.Parse(time.RFC3339, obj.LastModified)
			captureTime, dateSource, reliable := media.ExtractCaptureDate(baseName, modTime)
			pairGroup, pairRole := media.PairSignature(obj.Key)
			category := media.DetectCategory(baseName)
			score := media.ComputeQualityScore(domain.SourceS3OSS, mediaType, obj.Size, reliable)

			storageClass := strings.TrimSpace(obj.StorageClass)
			if storageClass == "" {
				storageClass = "Standard"
			}
			restoreInfo := strings.TrimSpace(obj.RestoreInfo)

			// Prefer exact local SHA-256 merge when single-part ETag matches a local file's MD5.
			etag := strings.Trim(obj.ETag, `"`)
			etagMD5, isMD5 := IsSinglePartMD5ETag(obj.ETag)
			contentHash := sha256Hex(fmt.Sprintf("s3-etag:%s:%d", etag, obj.Size))
			if isMD5 {
				if matched := findLocalByMD5(obj.Size, etagMD5); matched != nil && matched.SHA256 != "" {
					contentHash = matched.SHA256
				}
			}

			relKey := strings.TrimPrefix(obj.Key, "/")
			normPrefix := strings.Trim(strings.TrimSpace(cfg.Prefix), "/")
			if normPrefix != "" && strings.HasPrefix(relKey, normPrefix+"/") {
				relKey = strings.TrimPrefix(relKey, normPrefix+"/")
			}
			relDir := ""
			if dir := path.Dir(relKey); dir != "." && dir != "/" {
				relDir = ledger.NormalizeOriginDir(dir)
			}

			_, _, isDup, err := db.UpsertAssetReplica(ledger.IngestItem{
				SourceID:      src.ID,
				URI:           uri,
				OriginDir:     relDir,
				OriginalName:  baseName,
				SizeBytes:     obj.Size,
				SHA256:        contentHash,
				MD5:           etagMD5,
				MediaType:     mediaType,
				CaptureTime:   captureTime,
				DateSource:    dateSource,
				DateReliable:  reliable,
				PairGroup:     pairGroup,
				PairRole:      pairRole,
				Category:      category,
				QualityScore:  score,
				StorageClass:  storageClass,
				RestoreStatus: restoreInfo,
			})
			if err != nil {
				return stats, err
			}

			stats.MediaIndexed++
			stats.TotalBytesHashed += obj.Size
			if isDup {
				stats.DuplicateHits++
			} else {
				stats.NewAssets++
			}
			reportProgress(baseName, false)
			if cfg.MaxKeys > 0 && stats.MediaIndexed >= cfg.MaxKeys {
				reportProgress(baseName, true)
				_ = db.MarkSourceScanned(src.ID)
				return stats, nil
			}
		}

		if !res.IsTruncated || res.NextContinuationToken == "" {
			break
		}
		continuation = res.NextContinuationToken
	}

	reportProgress("", true)
	// A partial backfill cannot attest to the freshness of older ETags.
	// Leave the mobile manifest's full-scan window intact.
	if cfg.OnlyMissing {
		return stats, nil
	}
	target, _ := ArchiveS3Location(CloudSyncConfig{Endpoint: cfg.Endpoint, Region: cfg.Region, Bucket: cfg.Bucket, Prefix: cfg.Prefix, PathStyle: cfg.PathStyle})
	return stats, db.MarkS3Index(src.ID, target, started, domain.ArchiveCloud{Endpoint: cfg.Endpoint, Region: cfg.Region, Bucket: cfg.Bucket, Prefix: cfg.Prefix, PathStyle: cfg.PathStyle})
}

func listS3Page(ctx context.Context, client *http.Client, cfg S3ScanConfig, continuation string) (listBucketResultV2, error) {
	u, err := url.Parse(strings.TrimRight(cfg.Endpoint, "/"))
	if err != nil {
		return listBucketResultV2{}, fmt.Errorf("invalid endpoint: %w", err)
	}
	if cfg.PathStyle {
		u.Path = "/" + cfg.Bucket
	} else {
		u.Host = cfg.Bucket + "." + u.Host
		u.Path = "/"
	}

	q := url.Values{}
	q.Set("list-type", "2")
	if cfg.Prefix != "" {
		q.Set("prefix", cfg.Prefix)
	}
	if continuation != "" {
		q.Set("continuation-token", continuation)
	}
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return listBucketResultV2{}, err
	}
	if cfg.AccessKeyID != "" && cfg.SecretAccessKey != "" {
		if isAliyunOSSEndpoint(cfg.Endpoint) && !cfg.PathStyle {
			ossRegion := normalizeAliyunOSSRegion(cfg.Endpoint, cfg.Region)
			signAliyunOSSV4(req, cfg.Bucket, ossRegion, cfg.AccessKeyID, cfg.SecretAccessKey, time.Now().UTC())
		} else {
			signS3V4(req, cfg.Region, cfg.AccessKeyID, cfg.SecretAccessKey, time.Now().UTC())
		}
	}

	resp, err := client.Do(req)
	if err != nil {
		return listBucketResultV2{}, fmt.Errorf("s3 list request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return listBucketResultV2{}, fmt.Errorf("s3 list failed (HTTP %d)", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return listBucketResultV2{}, err
	}

	var parsed listBucketResultV2
	if err := xml.Unmarshal(body, &parsed); err != nil {
		return listBucketResultV2{}, fmt.Errorf("parse s3 xml: %w", err)
	}
	for i := range parsed.Contents {
		if strings.TrimSpace(parsed.Contents[i].StorageClass) == "" && strings.TrimSpace(parsed.Contents[i].TransitionTime) != "" {
			parsed.Contents[i].StorageClass = "Archive"
		}
	}
	return parsed, nil
}

func isAliyunOSSEndpoint(endpoint string) bool {
	u, err := url.Parse(strings.TrimSpace(endpoint))
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == "aliyuncs.com" || strings.HasSuffix(host, ".aliyuncs.com")
}

// normalizeAliyunOSSRegion converts "oss-cn-shanghai" to "cn-shanghai" for native OSS4 signing,
// falling back to inferring the region from the endpoint hostname when region is empty.
func normalizeAliyunOSSRegion(endpoint, region string) string {
	r := strings.TrimSpace(region)
	if r == "" {
		if u, err := url.Parse(strings.TrimSpace(endpoint)); err == nil {
			host := strings.ToLower(u.Hostname())
			if first, _, ok := strings.Cut(host, "."); ok {
				r = first
			}
		}
	}
	r = strings.TrimPrefix(strings.ToLower(r), "oss-")
	r = strings.TrimSuffix(r, "-internal")
	if r == "" {
		return "cn-hangzhou"
	}
	return r
}

// signAliyunOSSV4 signs an Aliyun OSS REST request using native OSS4-HMAC-SHA256 with UNSIGNED-PAYLOAD
// so that ListObjectsV2 returns accurate Aliyun StorageClass values (Archive, ColdArchive, DeepColdArchive)
// instead of S3-compatibility mode omitting them.
func signAliyunOSSV4(req *http.Request, bucket, region, accessKey, secretKey string, now time.Time) {
	signAliyunOSSV4WithHeaders(req, bucket, region, accessKey, secretKey, "UNSIGNED-PAYLOAD", now)
}

// signAliyunOSSV4WithHeaders signs an Aliyun OSS REST request using native OSS4-HMAC-SHA256,
// automatically including content-md5 (if set), content-type (if set), and all sorted x-oss-* headers.
func signAliyunOSSV4WithHeaders(req *http.Request, bucket, region, accessKey, secretKey, payloadHash string, now time.Time) {
	ossDate := now.Format("20060102T150405Z")
	dateStamp := now.Format("20060102")
	if strings.TrimSpace(payloadHash) == "" {
		payloadHash = "UNSIGNED-PAYLOAD"
	}

	req.Header.Set("x-oss-date", ossDate)
	req.Header.Set("x-oss-content-sha256", payloadHash)

	uriPath := req.URL.EscapedPath()
	if uriPath == "" {
		uriPath = "/"
	}
	canonicalURI := "/" + bucket + uriPath
	canonicalQuery := canonicalizeOSSQuery(req.URL.Query())

	// Collect default-signed OSS4 headers: content-md5, content-type, and all x-oss-* headers.
	signedMap := make(map[string]string, 4)
	for name, vals := range req.Header {
		lower := strings.ToLower(strings.TrimSpace(name))
		if lower == "content-md5" || lower == "content-type" || strings.HasPrefix(lower, "x-oss-") {
			if len(vals) == 0 {
				continue
			}
			trimmed := make([]string, 0, len(vals))
			for _, v := range vals {
				trimmed = append(trimmed, strings.TrimSpace(v))
			}
			val := strings.Join(trimmed, ",")
			if val != "" {
				signedMap[lower] = val
			}
		}
	}
	headerKeys := make([]string, 0, len(signedMap))
	for k := range signedMap {
		headerKeys = append(headerKeys, k)
	}
	sort.Strings(headerKeys)
	var ch strings.Builder
	for _, k := range headerKeys {
		ch.WriteString(k)
		ch.WriteByte(':')
		ch.WriteString(signedMap[k])
		ch.WriteByte('\n')
	}
	canonicalHeaders := ch.String()
	additionalHeaders := ""
	canonicalReq := strings.Join([]string{
		req.Method,
		canonicalURI,
		canonicalQuery,
		canonicalHeaders,
		additionalHeaders,
		payloadHash,
	}, "\n")

	scope := fmt.Sprintf("%s/%s/oss/aliyun_v4_request", dateStamp, region)
	stringToSign := strings.Join([]string{
		"OSS4-HMAC-SHA256",
		ossDate,
		scope,
		sha256Hex(canonicalReq),
	}, "\n")

	kDate := hmacSHA256([]byte("aliyun_v4"+secretKey), dateStamp)
	kRegion := hmacSHA256(kDate, region)
	kService := hmacSHA256(kRegion, "oss")
	kSigning := hmacSHA256(kService, "aliyun_v4_request")
	signature := hex.EncodeToString(hmacSHA256(kSigning, stringToSign))

	auth := fmt.Sprintf("OSS4-HMAC-SHA256 Credential=%s/%s,Signature=%s",
		accessKey, scope, signature)
	req.Header.Set("Authorization", auth)
}

// canonicalizeOSSQuery serializes URL query parameters per Aliyun OSS4 rules:
// valueless subresources like ?lifecycle or ?restore omit the trailing "=".
func canonicalizeOSSQuery(v url.Values) string {
	keys := make([]string, 0, len(v))
	for k := range v {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		vals := append([]string(nil), v[k]...)
		sort.Strings(vals)
		for _, val := range vals {
			if val == "" {
				parts = append(parts, awsPercentEncode(k))
			} else {
				parts = append(parts, awsPercentEncode(k)+"="+awsPercentEncode(val))
			}
		}
	}
	return strings.Join(parts, "&")
}

func isHomeRollThumbKey(key string) bool {
	norm := strings.TrimPrefix(key, "/")
	return strings.HasPrefix(norm, "homeroll-thumbs/") || strings.Contains(norm, "/homeroll-thumbs/")
}

func signS3V4(req *http.Request, region, accessKey, secretKey string, now time.Time) {
	signS3V4WithPayload(req, region, accessKey, secretKey, nil, now)
}

func signS3V4WithPayload(req *http.Request, region, accessKey, secretKey string, payload []byte, now time.Time) {
	sum := sha256.Sum256(payload)
	signS3V4WithDigest(req, region, accessKey, secretKey, hex.EncodeToString(sum[:]), now)
}

// Use the digest of the streaming request body without loading the whole file.
func signS3V4WithDigest(req *http.Request, region, accessKey, secretKey, payloadHash string, now time.Time) {
	amzDate := now.Format("20060102T150405Z")
	dateStamp := now.Format("20060102")

	req.Header.Set("Host", req.URL.Host)
	req.Header.Set("x-amz-date", amzDate)
	req.Header.Set("x-amz-content-sha256", payloadHash)

	canonicalURI := req.URL.EscapedPath()
	if canonicalURI == "" {
		canonicalURI = "/"
	}
	canonicalQuery := canonicalizeQuery(req.URL.Query())

	headerMap := map[string]string{
		"host":                 req.URL.Host,
		"x-amz-content-sha256": payloadHash,
		"x-amz-date":           amzDate,
	}
	if md5Val := strings.TrimSpace(req.Header.Get("Content-MD5")); md5Val != "" {
		headerMap["content-md5"] = md5Val
	}
	if scVal := strings.TrimSpace(req.Header.Get("x-amz-storage-class")); scVal != "" {
		headerMap["x-amz-storage-class"] = scVal
	}
	keys := make([]string, 0, len(headerMap))
	for k := range headerMap {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var ch strings.Builder
	for _, k := range keys {
		ch.WriteString(k)
		ch.WriteByte(':')
		ch.WriteString(headerMap[k])
		ch.WriteByte('\n')
	}
	canonicalHeaders := ch.String()
	signedHeaders := strings.Join(keys, ";")
	canonicalReq := strings.Join([]string{
		req.Method,
		canonicalURI,
		canonicalQuery,
		canonicalHeaders,
		signedHeaders,
		payloadHash,
	}, "\n")

	scope := fmt.Sprintf("%s/%s/s3/aws4_request", dateStamp, region)
	stringToSign := strings.Join([]string{
		"AWS4-HMAC-SHA256",
		amzDate,
		scope,
		sha256Hex(canonicalReq),
	}, "\n")

	kDate := hmacSHA256([]byte("AWS4"+secretKey), dateStamp)
	kRegion := hmacSHA256(kDate, region)
	kService := hmacSHA256(kRegion, "s3")
	kSigning := hmacSHA256(kService, "aws4_request")
	signature := hex.EncodeToString(hmacSHA256(kSigning, stringToSign))

	auth := fmt.Sprintf("AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		accessKey, scope, signedHeaders, signature)
	req.Header.Set("Authorization", auth)
}

func canonicalizeQuery(v url.Values) string {
	keys := make([]string, 0, len(v))
	for k := range v {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		vals := append([]string(nil), v[k]...)
		sort.Strings(vals)
		for _, val := range vals {
			parts = append(parts, awsPercentEncode(k)+"="+awsPercentEncode(val))
		}
	}
	return strings.Join(parts, "&")
}

func awsPercentEncode(s string) string {
	esc := url.QueryEscape(s)
	esc = strings.ReplaceAll(esc, "+", "%20")
	esc = strings.ReplaceAll(esc, "*", "%2A")
	esc = strings.ReplaceAll(esc, "%7E", "~")
	return esc
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func hmacSHA256(key []byte, data string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(data))
	return mac.Sum(nil)
}
