package connector

import (
	"context"
	"crypto/md5" // S3 single-part ETag compatibility
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
	"github.com/zhoushoujianwork/homeroll/core/internal/media"
	hruntime "github.com/zhoushoujianwork/homeroll/core/internal/runtime"
)

// ArchiveToS3 runs only the writes authorized by a confirmed preview. Each
// successful object is indexed immediately, so an interrupted plan can be
// previewed again without transferring already verified files.
func ArchiveToS3(ctx context.Context, db *ledger.DB, plan domain.SyncPlan, cfg CloudSyncConfig, confirm bool, progress func(processed int, filename string, result domain.ApplyResult)) (domain.ApplyResult, error) {
	if !confirm {
		return domain.ApplyResult{}, errors.New("S3 archive requires explicit confirm=true")
	}
	location, err := ArchiveS3Location(cfg)
	if err != nil {
		return domain.ApplyResult{}, err
	}
	if plan.ID == "" || plan.TargetKind != domain.SourceS3OSS || plan.TargetLocation != location {
		return domain.ApplyResult{}, errors.New("S3 destination changed; preview the archive again")
	}
	if strings.TrimSpace(cfg.AccessKeyID) == "" || strings.TrimSpace(cfg.SecretAccessKey) == "" {
		return domain.ApplyResult{}, errors.New("S3 access key and secret are required")
	}
	if cfg.Region == "" {
		cfg.Region = "oss-cn-hangzhou"
	}
	cfg.HTTPClient = s3Client(cfg.HTTPClient, 30*time.Minute)
	res := domain.ApplyResult{PlanID: plan.ID, TargetLocation: location, Status: "applied"}
	finish := func() (domain.ApplyResult, error) {
		if err := publishDesktopHandoff(ctx, db, cfg, location); err != nil {
			if ctx.Err() != nil {
				res.Status = "cancelled"
				return res, ctx.Err()
			}
			err = fmt.Errorf("archive complete, mobile handoff failed: %w", err)
			res.Status = "failed"
			res.Errors = append(res.Errors, err.Error())
			return res, err
		}
		return res, nil
	}
	limiter := hruntime.AdaptiveLimiterFromContext(ctx)

	if limiter == nil || limiter.Max() <= 1 || len(plan.Items) <= 1 {
		var last time.Time
		for i, item := range plan.Items {
			if err := ctx.Err(); err != nil {
				res.Status = "cancelled"
				return res, err
			}
			var outcome s3ItemOutcome
			start := time.Now()
			var itemErr error
			switch item.Action {
			case domain.ActionSkipNonLocal:
				res.SkippedNonLocal++
			case domain.ActionSkipArchived:
				res.SkippedArchived++
			case domain.ActionSkipDuplicate:
				res.SkippedDuplicates++
			case domain.ActionSkipBurst:
				res.SkippedBurst++
			case domain.ActionSkipScreenshot:
			case domain.ActionArchiveCopy, domain.ActionArchiveCompress, domain.ActionQuarantine:
				if strings.Contains(item.SourceURI, "://") {
					res.SkippedNonLocal++
				} else {
					outcome, itemErr = uploadArchiveItem(ctx, db, cfg, plan.ID, location, item)
					if itemErr == nil {
						applyS3Outcome(&res, item.Action, outcome)
					}
					if limiter != nil {
						limiter.SetRemaining(len(plan.Items) - (i + 1))
						limiter.Release(outcome.writtenBytes, time.Since(start), itemErr)
					}
				}
			default:
				itemErr = errors.New("unsupported S3 archive action")
			}
			if ctx.Err() != nil {
				res.Status = "cancelled"
				return res, ctx.Err()
			}
			if itemErr != nil {
				res.Status = "failed"
				if progress != nil {
					progress(i, path.Base(item.TargetRelPath), res)
				}
				res.Errors = append(res.Errors, itemErr.Error())
				return res, fmt.Errorf("S3 archive item %d: %w", i+1, itemErr)
			}
			if progress != nil && (i+1 == len(plan.Items) || time.Since(last) >= 120*time.Millisecond) {
				progress(i+1, path.Base(item.TargetRelPath), res)
				last = time.Now()
			}
		}
		return finish()
	}

	runCtx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()

	var (
		resMu        sync.Mutex
		wg           sync.WaitGroup
		processed    int
		lastEmit     time.Time
		firstErr     error
		firstErrIdx  int
		failedName   string
		failedRawErr string
	)
	recordErr := func(idx int, name string, err error) {
		resMu.Lock()
		if firstErr == nil || idx < firstErrIdx {
			firstErr = fmt.Errorf("S3 archive item %d: %w", idx+1, err)
			firstErrIdx = idx
			failedName = name
			failedRawErr = err.Error()
		}
		resMu.Unlock()
		cancelRun()
	}

	total := len(plan.Items)
	for i, item := range plan.Items {
		if runCtx.Err() != nil {
			break
		}
		var handled bool
		var unsupported bool
		resMu.Lock()
		switch item.Action {
		case domain.ActionSkipNonLocal:
			res.SkippedNonLocal++
			handled = true
		case domain.ActionSkipArchived:
			res.SkippedArchived++
			handled = true
		case domain.ActionSkipDuplicate:
			res.SkippedDuplicates++
			handled = true
		case domain.ActionSkipBurst:
			res.SkippedBurst++
			handled = true
		case domain.ActionSkipScreenshot:
			handled = true
		case domain.ActionArchiveCopy, domain.ActionArchiveCompress, domain.ActionQuarantine:
			if strings.Contains(item.SourceURI, "://") {
				res.SkippedNonLocal++
				handled = true
			}
		default:
			unsupported = true
		}
		if handled {
			processed++
			limiter.SetRemaining(total - processed)
			if progress != nil && (processed == total || time.Since(lastEmit) >= 120*time.Millisecond) {
				progress(processed, path.Base(item.TargetRelPath), res)
				lastEmit = time.Now()
			}
		}
		resMu.Unlock()
		if unsupported {
			recordErr(i, path.Base(item.TargetRelPath), errors.New("unsupported S3 archive action"))
			break
		}
		if handled {
			continue
		}

		if err := limiter.Acquire(runCtx); err != nil {
			break
		}
		wg.Add(1)
		go func(idx int, item domain.SyncPlanItem) {
			defer wg.Done()
			start := time.Now()
			outcome, err := uploadArchiveItem(runCtx, db, cfg, plan.ID, location, item)
			elapsed := time.Since(start)
			if err != nil {
				if ctx.Err() == nil && runCtx.Err() == nil {
					recordErr(idx, path.Base(item.TargetRelPath), err)
				}
				limiter.Release(0, elapsed, err)
				return
			}
			resMu.Lock()
			applyS3Outcome(&res, item.Action, outcome)
			processed++
			limiter.SetRemaining(total - processed)
			if progress != nil && (processed == total || time.Since(lastEmit) >= 120*time.Millisecond) {
				progress(processed, path.Base(item.TargetRelPath), res)
				lastEmit = time.Now()
			}
			resMu.Unlock()
			limiter.Release(outcome.writtenBytes, elapsed, nil)
		}(i, item)
	}

	wg.Wait()

	if ctx.Err() != nil {
		res.Status = "cancelled"
		return res, ctx.Err()
	}
	if firstErr != nil {
		res.Status = "failed"
		if progress != nil {
			progress(processed, failedName, res)
		}
		res.Errors = append(res.Errors, failedRawErr)
		return res, firstErr
	}
	if progress != nil {
		progress(total, "", res)
	}
	return finish()
}

type s3ItemOutcome struct {
	existing     bool
	compressed   bool
	writtenBytes int64
	savedBytes   int64
}

func applyS3Outcome(res *domain.ApplyResult, action domain.PlanActionKind, outcome s3ItemOutcome) {
	if outcome.existing {
		res.SkippedExisting++
		return
	}
	res.BytesWritten += outcome.writtenBytes
	res.BytesSaved += outcome.savedBytes
	switch {
	case outcome.compressed:
		res.CompressedCount++
	case action == domain.ActionQuarantine:
		res.QuarantinedCount++
	default:
		res.CopiedCount++
	}
}

// A signed request must never be redirected to a different location.
func s3Client(client *http.Client, timeout time.Duration) *http.Client {
	c := http.Client{Timeout: timeout}
	if client != nil {
		c = *client
	}
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &c
}

type archiveDigest struct {
	size                   int64
	sha256, checksum, etag string
}

// Read once for the request signature and source identity check. Keep the
// descriptor open for upload so renaming a file won't swap the source.
func archiveFileDigest(ctx context.Context, f *os.File) (archiveDigest, error) {
	sha, etag := sha256.New(), md5.New()
	hashes := io.MultiWriter(sha, etag)
	buf := make([]byte, 128*1024)
	var bytes int64
	for {
		if err := ctx.Err(); err != nil {
			return archiveDigest{}, err
		}
		n, err := f.Read(buf)
		hashes.Write(buf[:n])
		bytes += int64(n)
		if err == io.EOF {
			break
		}
		if err != nil {
			return archiveDigest{}, errors.New("cannot read S3 archive source")
		}
	}
	if bytes == 0 {
		return archiveDigest{}, errors.New("empty S3 archive source")
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return archiveDigest{}, errors.New("cannot rewind S3 archive source")
	}
	return archiveDigest{
		size:     bytes,
		sha256:   hex.EncodeToString(sha.Sum(nil)),
		checksum: base64.StdEncoding.EncodeToString(sha.Sum(nil)),
		etag:     hex.EncodeToString(etag.Sum(nil)),
	}, nil
}

func resolveUploadStorageClass(cfg CloudSyncConfig, captureTime *time.Time, now time.Time) string {
	sc := strings.TrimSpace(cfg.DefaultStorageClass)
	if sc == "" || strings.EqualFold(sc, "Standard") {
		return "Standard"
	}
	if strings.EqualFold(sc, "auto_by_age") {
		if captureTime == nil || captureTime.IsZero() || len(cfg.LifecycleRules) == 0 {
			return "Standard"
		}
		ageDays := int(now.Sub(*captureTime).Hours() / 24)
		bestClass := "Standard"
		bestOrder := 0
		for _, rule := range cfg.LifecycleRules {
			order, ok := lifecycleTierOrder[strings.TrimSpace(rule.StorageClass)]
			if !ok || rule.AfterDays < 1 {
				continue
			}
			if ageDays >= rule.AfterDays && order > bestOrder {
				bestOrder = order
				bestClass = strings.TrimSpace(rule.StorageClass)
			}
		}
		return bestClass
	}
	if canon, ok := CanonicalStorageClass(sc); ok && canon != "auto_by_age" {
		return canon
	}
	return sc
}

func uploadArchiveItem(ctx context.Context, db *ledger.DB, cfg CloudSyncConfig, planID, targetLocation string, item domain.SyncPlanItem) (s3ItemOutcome, error) {
	if item.TargetRelPath == "." || !fs.ValidPath(item.TargetRelPath) || strings.Contains(item.TargetRelPath, "\\") {
		return s3ItemOutcome{}, errors.New("invalid S3 archive relative path")
	}
	var rep domain.Replica
	var err error
	if item.Reason == "local_archive_backfill" {
		rep, err = db.ArchiveOriginalForUpload(item, targetLocation)
		if err != nil {
			return s3ItemOutcome{}, err
		}
	} else {
		rep, err = db.GetReplicaByID(item.ReplicaID)
		if err != nil || rep.Status != "active" || rep.AssetID != item.AssetID || rep.URI != item.SourceURI || !filepath.IsAbs(rep.URI) {
			return s3ItemOutcome{}, errors.New("S3 archive source unavailable or changed; rescan and preview again")
		}
	}
	info, err := os.Lstat(rep.URI)
	if err != nil || !info.Mode().IsRegular() {
		return s3ItemOutcome{}, errors.New("S3 archive source must be an accessible regular file")
	}
	f, err := os.Open(rep.URI)
	if err != nil {
		return s3ItemOutcome{}, errors.New("cannot open S3 archive source")
	}
	defer f.Close()
	digest, err := archiveFileDigest(ctx, f)
	if err != nil {
		return s3ItemOutcome{}, err
	}
	if digest.sha256 != rep.SHA256 || digest.size != rep.SizeBytes || digest.size != item.SizeBytes {
		return s3ItemOutcome{}, errors.New("S3 archive source changed since indexing; rescan and preview again")
	}

	captureTime, mediaType, _ := db.GetAssetCaptureTime(item.AssetID)
	tier := resolveUploadStorageClass(cfg, captureTime, time.Now().UTC())
	requireLocal := cfg.RequireLocalPreview == nil || *cfg.RequireLocalPreview

	// Preview-First Guarantee: generate a tiny local JPEG preview before cold-tier upload
	// (and optionally upload a ~35KB Standard-tier cloud thumbnail).
	if requireLocal || cfg.UploadStandardThumbnail {
		thumbPath, _, thumbErr := media.EnsureLocalPreviewForFile(ctx, rep.URI, rep.SHA256, 480, 75)
		if IsColdStorageClass(tier) && requireLocal && thumbErr != nil && (mediaType == domain.MediaPhoto || mediaType == domain.MediaRAW) {
			return s3ItemOutcome{}, fmt.Errorf("cold-tier upload requires local preview generation: %w", thumbErr)
		}
		if cfg.UploadStandardThumbnail && thumbErr == nil && thumbPath != "" {
			if err := ensureS3ThumbObject(ctx, cfg, rep.SHA256, thumbPath); err != nil {
				return s3ItemOutcome{}, err
			}
		}
	}

	compressed := false
	if item.Action == domain.ActionArchiveCompress {
		tmp, err := os.MkdirTemp("", "homeroll-s3-*")
		if err != nil {
			return s3ItemOutcome{}, errors.New("cannot allocate temporary screenshot folder")
		}
		defer os.RemoveAll(tmp) // Only the private, generated encoding.
		jpeg := filepath.Join(tmp, "screenshot.jpg")
		_, compressed, err = media.CompressImageToJPEG(rep.URI, jpeg, item.Quality, item.MaxEdge)
		if err != nil {
			return s3ItemOutcome{}, errors.New("S3 archive screenshot compression failed")
		}
		f, err = os.Open(jpeg)
		if err != nil {
			return s3ItemOutcome{}, errors.New("cannot open compressed screenshot")
		}
		defer f.Close()
		digest, err = archiveFileDigest(ctx, f)
		if err != nil {
			return s3ItemOutcome{}, err
		}
	}
	// Separate distinct photos even if two cameras chose the same filename.
	ext := path.Ext(item.TargetRelPath)
	rel := strings.TrimSuffix(item.TargetRelPath, ext) + "_" + digest.sha256[:16] + ext
	key := archiveRoot(cfg) + "/" + rel
	objURL, err := buildS3ObjectURL(cfg, key)
	if err != nil || len(key) > 1024 {
		return s3ItemOutcome{}, errors.New("invalid S3 object key")
	}
	existing, err := ensureS3Object(ctx, cfg, objURL, f, digest, tier)
	if err != nil {
		return s3ItemOutcome{}, err
	}
	if err := ctx.Err(); err != nil {
		return s3ItemOutcome{}, err
	}
	saved := max(int64(0), rep.SizeBytes-digest.size)
	err = db.UpsertArchivedRecord(domain.ArchivedRecord{
		AssetID: rep.AssetID, ReplicaID: rep.ID, PrimarySHA256: rep.SHA256,
		TargetKind: domain.SourceS3OSS, TargetLocation: targetLocation,
		DestRelPath: rel, DestAbsPath: "s3://" + cfg.Bucket + "/" + key,
		StorageClass: tier,
		Compressed:   compressed, SourceBytes: rep.SizeBytes, WrittenBytes: digest.size,
		SavedBytes: saved, PlanID: planID,
	})
	if err != nil {
		return s3ItemOutcome{}, errors.New("S3 object verified but archive index update failed")
	}
	return s3ItemOutcome{
		existing:     existing,
		compressed:   compressed,
		writtenBytes: digest.size,
		savedBytes:   saved,
	}, nil
}

// ensureS3ThumbObject idempotently uploads a small Standard-tier JPEG preview to
// `<ThumbPrefix(cfg)>/<sha256>.jpg` so cold-archived originals remain browseable with zero restore fees.
func ensureS3ThumbObject(ctx context.Context, cfg CloudSyncConfig, sha256HexKey, thumbPath string) error {
	cleanSHA := strings.ToLower(strings.TrimSpace(sha256HexKey))
	if cleanSHA == "" {
		return nil
	}
	thumbKey := ThumbPrefix(cfg) + "/" + cleanSHA + ".jpg"
	thumbURL, err := buildS3ObjectURL(cfg, thumbKey)
	if err != nil {
		return err
	}
	headReq, err := http.NewRequestWithContext(ctx, http.MethodHead, thumbURL, nil)
	if err != nil {
		return err
	}
	signCloudGetRequest(headReq, cfg, time.Now().UTC())
	headResp, err := cfg.HTTPClient.Do(headReq)
	if err != nil {
		return errors.New("S3 thumbnail check failed")
	}
	headResp.Body.Close()
	if headResp.StatusCode == http.StatusOK {
		return nil
	}

	data, err := os.ReadFile(thumbPath)
	if err != nil || len(data) == 0 {
		return errors.New("cannot read local thumbnail for S3 upload")
	}
	sum := sha256.Sum256(data)
	putReq, err := http.NewRequestWithContext(ctx, http.MethodPut, thumbURL, strings.NewReader(string(data)))
	if err != nil {
		return err
	}
	putReq.ContentLength = int64(len(data))
	putReq.Header.Set("Content-Type", "image/jpeg")
	putReq.Header.Set("If-None-Match", "*")
	if isAliyunOSSEndpoint(cfg.Endpoint) && !cfg.PathStyle {
		ossRegion := normalizeAliyunOSSRegion(cfg.Endpoint, cfg.Region)
		signAliyunOSSV4WithHeaders(putReq, cfg.Bucket, ossRegion, cfg.AccessKeyID, cfg.SecretAccessKey, "UNSIGNED-PAYLOAD", time.Now().UTC())
	} else {
		signS3V4WithDigest(putReq, cfg.Region, cfg.AccessKeyID, cfg.SecretAccessKey, hex.EncodeToString(sum[:]), time.Now().UTC())
	}
	putResp, err := cfg.HTTPClient.Do(putReq)
	if err != nil {
		return errors.New("S3 thumbnail upload request failed")
	}
	putResp.Body.Close()
	if putResp.StatusCode == http.StatusPreconditionFailed || (putResp.StatusCode >= 200 && putResp.StatusCode < 300) {
		return nil
	}
	return fmt.Errorf("S3 thumbnail upload failed (HTTP %d)", putResp.StatusCode)
}

// The initial HEAD also protects against overwrites on compatible backends
// lacking conditional PUT support. Always verify even after a successful PUT.
func ensureS3Object(ctx context.Context, cfg CloudSyncConfig, objURL string, f *os.File, digest archiveDigest, storageClass string) (bool, error) {
	exists, err := verifyS3Object(ctx, cfg, objURL, digest)
	if err != nil || exists {
		return exists, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, objURL, io.LimitReader(f, digest.size))
	if err != nil {
		return false, errors.New("invalid S3 upload request")
	}
	req.ContentLength = digest.size
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("If-None-Match", "*")
	if storageClass != "" && !strings.EqualFold(storageClass, "Standard") {
		if isAliyunOSSEndpoint(cfg.Endpoint) {
			req.Header.Set("x-oss-storage-class", storageClass)
		} else {
			req.Header.Set("x-amz-storage-class", storageClass)
		}
	}
	if isAliyunOSSEndpoint(cfg.Endpoint) && !cfg.PathStyle {
		ossRegion := normalizeAliyunOSSRegion(cfg.Endpoint, cfg.Region)
		signAliyunOSSV4WithHeaders(req, cfg.Bucket, ossRegion, cfg.AccessKeyID, cfg.SecretAccessKey, "UNSIGNED-PAYLOAD", time.Now().UTC())
	} else {
		signS3V4WithDigest(req, cfg.Region, cfg.AccessKeyID, cfg.SecretAccessKey, digest.sha256, time.Now().UTC())
	}
	resp, err := cfg.HTTPClient.Do(req)
	if err != nil {
		return false, errors.New("S3 upload request failed")
	}
	resp.Body.Close()
	raced := resp.StatusCode == http.StatusPreconditionFailed
	if !raced && (resp.StatusCode < 200 || resp.StatusCode >= 300) {
		return false, fmt.Errorf("S3 upload failed (HTTP %d)", resp.StatusCode)
	}
	ok, err := verifyS3Object(ctx, cfg, objURL, digest)
	if err != nil {
		return false, err
	}
	if !ok {
		return false, errors.New("S3 object missing after transfer")
	}
	return raced, nil
}

func verifyS3Object(ctx context.Context, cfg CloudSyncConfig, objURL string, want archiveDigest) (bool, error) {
	request := func(method string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, method, objURL, nil)
		if err != nil {
			return nil, errors.New("invalid S3 verification request")
		}
		req.Header.Set("Accept-Encoding", "identity")
		signCloudGetRequest(req, cfg, time.Now().UTC())
		resp, err := cfg.HTTPClient.Do(req)
		if err != nil {
			return nil, errors.New("S3 verification request failed")
		}
		return resp, nil
	}
	head, err := request(http.MethodHead)
	if err != nil {
		return false, err
	}
	head.Body.Close()
	if head.StatusCode == http.StatusNotFound {
		return false, nil
	}
	if head.StatusCode != http.StatusOK {
		return false, fmt.Errorf("S3 object check failed (HTTP %d)", head.StatusCode)
	}
	storageClass := strings.TrimSpace(head.Header.Get("x-oss-storage-class"))
	if storageClass == "" {
		storageClass = strings.TrimSpace(head.Header.Get("x-amz-storage-class"))
	}
	restoreHeader := strings.TrimSpace(head.Header.Get("x-oss-restore"))
	if restoreHeader == "" {
		restoreHeader = strings.TrimSpace(head.Header.Get("x-amz-restore"))
	}

	mismatch := errors.New("S3 object content mismatch; existing object was not replaced")
	if head.ContentLength >= 0 && head.ContentLength != want.size {
		return false, mismatch
	}
	if checksum := head.Header.Get("x-amz-checksum-sha256"); checksum != "" {
		if checksum != want.checksum {
			return false, mismatch
		}
		return true, nil
	}
	if head.ContentLength == want.size && strings.EqualFold(strings.Trim(head.Header.Get("ETag"), `"`), want.etag) {
		return true, nil
	}

	// Never issue a GET against an un-restored Archive/ColdArchive/Glacier object:
	// it would fail with InvalidObjectState or risk costly restore/retrieval fees.
	if IsColdStorageClass(storageClass) && !IsRestoredInfo(restoreHeader) {
		return false, fmt.Errorf("S3 object is in cold storage class (%s) and cannot be read back without restore", storageClass)
	}

	// Encrypted objects and some providers have opaque ETags. Never treat
	// length or user-supplied object metadata alone as proof of content.
	resp, err := request(http.MethodGet)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false, fmt.Errorf("S3 readback failed (HTTP %d)", resp.StatusCode)
	}
	hash := sha256.New()
	n, err := io.Copy(hash, io.LimitReader(resp.Body, want.size+1))
	if err != nil || n != want.size || hex.EncodeToString(hash.Sum(nil)) != want.sha256 {
		return false, mismatch
	}
	return true, nil
}
