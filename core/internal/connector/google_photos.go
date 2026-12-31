package connector

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	"github.com/zhoushoujianwork/rollmori/core/internal/media"
)

const DefaultGooglePhotosBaseURL = "https://photoslibrary.googleapis.com"

// ScanGoogleTakeoutDirectory indexes an extracted Google Photos Takeout archive read-only,
// recovering reliable capture timestamps from Google's sidecar JSON files and computing SHA-256 + dHash.
func ScanGoogleTakeoutDirectory(db *ledger.DB, sourceName string, rootPath string) (ScanStats, error) {
	return ScanTakeout(context.Background(), db, sourceName, rootPath)
}

// ScanTakeout checks cancellation between files, including skipped entries.
func ScanTakeout(ctx context.Context, db *ledger.DB, sourceName, rootPath string) (ScanStats, error) {
	absRoot, err := filepath.Abs(rootPath)
	if err != nil {
		return ScanStats{}, err
	}
	info, err := scanRootInfo(absRoot)
	if err != nil {
		return ScanStats{}, err
	}

	if strings.TrimSpace(sourceName) == "" {
		sourceName = "Google Photos Takeout"
	}

	excluded, err := scanExclusions(db, absRoot)
	if err != nil {
		return ScanStats{}, err
	}
	src, err := db.UpsertSource(sourceName, domain.SourceGooglePhotos, absRoot, 40)
	if err != nil {
		return ScanStats{}, err
	}

	childRoots := nestedChildSourceRoots(db, src.ID, absRoot)
	stats := ScanStats{
		SourceID:   src.ID,
		SourceName: src.Name,
		Kind:       string(src.Kind),
	}

	err = filepath.WalkDir(absRoot, func(path string, d fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			return walkErr
		}
		name := d.Name()
		if d.IsDir() {
			if path != absRoot && (strings.HasPrefix(name, ".") || excluded.skipChild(absRoot, path, d) || isNestedChildDir(path, childRoots)) {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(name, ".") || strings.HasSuffix(strings.ToLower(name), ".json") {
			return nil
		}

		stats.ScannedFiles++
		mediaType, ok := media.ClassifyMedia(path)
		if !ok {
			stats.SkippedNonMedia++
			return nil
		}

		fInfo, err := d.Info()
		if err != nil {
			return err
		}
		if !fInfo.Mode().IsRegular() || dataless(fInfo) {
			return nil
		}
		if err := checkScanFile(ctx, path, fInfo); err != nil {
			return err
		}
		hash, err := media.HashFileSHA256(path)
		if err != nil {
			return fmt.Errorf("hash scanned file: %w", err)
		}

		meta, captureTime, dateSource, reliable := fileMetadata(path, domain.SourceGooglePhotos, fInfo.ModTime())

		var fp media.ImageFingerprint
		if mediaType == domain.MediaPhoto {
			if computed, fpErr := media.ComputeImageFingerprint(path); fpErr == nil {
				fp = computed
			}
		}

		pairGroup, pairRole := media.PairSignature(path)
		category := media.DetectCategory(name)
		fp.Width, fp.Height = meta.DisplaySize(fp.Width, fp.Height)
		score := media.ComputeQualityScoreWithDims(domain.SourceGooglePhotos, mediaType, fInfo.Size(), reliable, fp.Width, fp.Height)

		relDir := ""
		if rel, relErr := filepath.Rel(absRoot, filepath.Dir(path)); relErr == nil {
			relDir = ledger.NormalizeOriginDir(rel)
		}

		if err := checkScanFile(ctx, path, fInfo); err != nil {
			return err
		}
		_, _, isDup, err := db.UpsertAssetReplica(ledger.IngestItem{
			SourceID:       src.ID,
			URI:            path,
			OriginDir:      relDir,
			OriginalName:   name,
			SizeBytes:      fInfo.Size(),
			SHA256:         hash,
			PerceptualHash: fp.PerceptualHash,
			Width:          fp.Width,
			Height:         fp.Height,
			MediaType:      mediaType,
			CaptureTime:    captureTime,
			Metadata:       meta,
			DateSource:     dateSource,
			DateReliable:   reliable,
			PairGroup:      pairGroup,
			PairRole:       pairRole,
			Category:       category,
			QualityScore:   score,
		})
		if err != nil {
			return err
		}

		stats.MediaIndexed++
		stats.TotalBytesHashed += fInfo.Size()
		if isDup {
			stats.DuplicateHits++
		} else {
			stats.NewAssets++
		}
		return nil
	})
	if err != nil {
		return stats, err
	}
	if err := checkScanRoot(ctx, absRoot, info); err != nil {
		return stats, err
	}
	return stats, db.MarkSourceScanned(src.ID)
}

// GooglePhotosSyncConfig drives compliant uploads via the official photoslibrary.appendonly scope.
type GooglePhotosSyncConfig struct {
	PlanID      string
	AccessToken string
	AlbumTitle  string
	BaseURL     string
	Confirm     bool
	HTTPClient  *http.Client
}

type GooglePhotosSyncResult struct {
	PlanID             string   `json:"plan_id"`
	AlbumID            string   `json:"album_id,omitempty"`
	AlbumTitle         string   `json:"album_title,omitempty"`
	UploadedCount      int      `json:"uploaded_count"`
	SkippedAlreadyInGP int      `json:"skipped_already_in_google_photos"`
	SkippedNonArchive  int      `json:"skipped_non_archive"`
	Status             string   `json:"status"`
	Errors             []string `json:"errors,omitempty"`
}

// BuildGooglePhotosArchivePreview builds a non-destructive dry-run archive plan targeting Google Photos
// for all local canonical assets not already present in Google Photos sources or archived_records.
// When screenshotMode/burstMode are empty, defaults to full-backup ("original" + "all") so every
// unarchived local asset is preserved on this backup destination. limit <= 0 selects all eligible assets.
func BuildGooglePhotosArchivePreview(db *ledger.DB, albumTitle, screenshotMode, burstMode string, limit int) (domain.SyncPlan, error) {
	familyID, _, err := db.EnsureDefaultFamily()
	if err != nil {
		return domain.SyncPlan{}, err
	}
	albumTitle = strings.TrimSpace(albumTitle)
	targetLocation := "google-photos://library"
	if albumTitle != "" {
		targetLocation = "google-photos://album/" + albumTitle
	}
	ssMode := strings.ToLower(strings.TrimSpace(screenshotMode))
	if ssMode == "" {
		ssMode = "original"
	}
	bMode := strings.ToLower(strings.TrimSpace(burstMode))
	if bMode == "" {
		bMode = "all"
	}

	assets, err := db.ListAssets(math.MaxInt)
	if err != nil {
		return domain.SyncPlan{}, err
	}
	inGoogleSource, err := db.ListAssetIDsWithSourceKind(domain.SourceGooglePhotos)
	if err != nil {
		return domain.SyncPlan{}, err
	}
	archivedByAsset, archivedBySHA, err := db.ListArchivedAssetIDsForTargetKind(domain.SourceGooglePhotos)
	if err != nil {
		return domain.SyncPlan{}, err
	}

	skipBurst := make(map[string]bool)
	if bMode == "best_only" {
		stacks, sErr := db.ListBurstStacks(8, 14)
		if sErr != nil {
			return domain.SyncPlan{}, sErr
		}
		for _, st := range stacks {
			for _, a := range st.Assets {
				if a.ID != st.CoverAssetID {
					skipBurst[a.ID] = true
				}
			}
		}
	}

	// Find local fallback replicas for assets whose canonical replica is non-local.
	var nonLocalIDs []string
	for _, a := range assets {
		if a.CanonicalURI == "" || strings.Contains(a.CanonicalURI, "://") || !filepath.IsAbs(a.CanonicalURI) {
			nonLocalIDs = append(nonLocalIDs, a.ID)
		}
	}
	var fallbackReplicas map[string][]domain.Replica
	if len(nonLocalIDs) > 0 {
		fallbackReplicas, _, _ = db.ListActiveReplicasForAssets(nonLocalIDs)
	}

	b := make([]byte, 6)
	_, _ = rand.Read(b)
	plan := domain.SyncPlan{
		ID:             "gpln_" + hex.EncodeToString(b),
		FamilyID:       familyID,
		TargetKind:     domain.SourceGooglePhotos,
		TargetLocation: targetLocation,
		Status:         "dry_run",
		ScreenshotMode: ssMode,
		BurstMode:      bMode,
		CreatedAt:      time.Now().UTC(),
		Items:          []domain.SyncPlanItem{},
	}

	for _, a := range assets {
		if a.CanonicalReplicaID == "" {
			continue
		}
		repID := a.CanonicalReplicaID
		uri := a.CanonicalURI
		origName := filepath.Base(a.OriginalName)
		sizeBytes := a.SizeBytes

		if uri == "" || strings.Contains(uri, "://") || !filepath.IsAbs(uri) {
			foundLocal := false
			for _, cand := range fallbackReplicas[a.ID] {
				if !strings.Contains(cand.URI, "://") && filepath.IsAbs(cand.URI) && cand.SHA256 == a.PrimarySHA256 {
					repID = cand.ID
					uri = cand.URI
					origName = filepath.Base(cand.OriginalName)
					sizeBytes = cand.SizeBytes
					foundLocal = true
					break
				}
			}
			if !foundLocal {
				plan.NonLocalCount++
				plan.Items = append(plan.Items, domain.SyncPlanItem{
					AssetID:   a.ID,
					ReplicaID: repID,
					Action:    domain.ActionSkipNonLocal,
					SourceURI: uri,
					SizeBytes: sizeBytes,
					Reason:    "no_local_replica",
				})
				continue
			}
		}

		_, archAsset := archivedByAsset[a.ID]
		_, archSHA := archivedBySHA[a.PrimarySHA256]
		if inGoogleSource[a.ID] || archAsset || (a.PrimarySHA256 != "" && archSHA) {
			plan.AlreadyArchivedCount++
			plan.Items = append(plan.Items, domain.SyncPlanItem{
				AssetID:   a.ID,
				ReplicaID: repID,
				Action:    domain.ActionSkipArchived,
				SourceURI: uri,
				SizeBytes: sizeBytes,
				Reason:    "already_in_google_photos",
			})
			continue
		}

		if skipBurst[a.ID] {
			plan.BurstSkippedCount++
			plan.Items = append(plan.Items, domain.SyncPlanItem{
				AssetID:   a.ID,
				ReplicaID: repID,
				Action:    domain.ActionSkipBurst,
				SourceURI: uri,
				SizeBytes: sizeBytes,
				Reason:    "redundant_burst_frame_best_only",
			})
			continue
		}

		if a.Category == domain.CategoryScreenshot && ssMode == "skip" {
			plan.SkipCount++
			plan.Items = append(plan.Items, domain.SyncPlanItem{
				AssetID:   a.ID,
				ReplicaID: repID,
				Action:    domain.ActionSkipScreenshot,
				SourceURI: uri,
				SizeBytes: sizeBytes,
				Reason:    "screenshot_skipped",
			})
			continue
		}

		if limit > 0 && plan.CopyCount >= limit {
			continue
		}

		folder := "UnknownDate"
		if a.CaptureTime != nil && !a.CaptureTime.IsZero() {
			folder = fmt.Sprintf("%04d/%02d", a.CaptureTime.Year(), a.CaptureTime.Month())
		}
		relPath := filepath.ToSlash(filepath.Join("GooglePhotos", folder, origName))
		plan.CopyCount++
		plan.TotalCopyBytes += sizeBytes
		plan.EstimatedWriteBytes += sizeBytes
		plan.Items = append(plan.Items, domain.SyncPlanItem{
			AssetID:       a.ID,
			ReplicaID:     repID,
			Action:        domain.ActionArchiveCopy,
			SourceURI:     uri,
			TargetRelPath: relPath,
			SizeBytes:     sizeBytes,
			Reason:        "google_photos_full_backup",
		})
	}

	plan.TotalItems = len(plan.Items)
	rawItems, _ := json.Marshal(plan.Items)
	if err := db.SavePlan(plan, string(rawItems)); err != nil {
		return plan, err
	}
	return plan, nil
}

// SyncPlanToGooglePhotos uploads canonical family assets from an approved plan via official
// photoslibrary.appendonly + appcreateddata APIs, recording remote replicas for idempotency.
func SyncPlanToGooglePhotos(ctx context.Context, db *ledger.DB, cfg GooglePhotosSyncConfig) (GooglePhotosSyncResult, error) {
	return SyncPlanToGooglePhotosWithProgress(ctx, db, cfg, nil)
}

// SyncPlanToGooglePhotosWithProgress uploads canonical family assets from an approved plan with
// context cancellation, existing-album reuse (FindOrCreateGoogleAlbum), progress callbacks, and
// dual persistence in both replicas and archived_records.
func SyncPlanToGooglePhotosWithProgress(
	ctx context.Context,
	db *ledger.DB,
	cfg GooglePhotosSyncConfig,
	onProgress func(processed int, filename string, res GooglePhotosSyncResult),
) (GooglePhotosSyncResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if !cfg.Confirm {
		return GooglePhotosSyncResult{}, fmt.Errorf("explicit confirm=true is required to upload to Google Photos")
	}
	if strings.TrimSpace(cfg.PlanID) == "" {
		return GooglePhotosSyncResult{}, fmt.Errorf("plan_id is required")
	}
	if strings.TrimSpace(cfg.AccessToken) == "" {
		return GooglePhotosSyncResult{}, fmt.Errorf("OAuth access_token with photoslibrary.appendonly scope is required")
	}
	baseURL := strings.TrimRight(cfg.BaseURL, "/")
	if baseURL == "" {
		baseURL = DefaultGooglePhotosBaseURL
	}
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 60 * time.Second}
	}

	plan, err := db.GetPlanByID(cfg.PlanID)
	if err != nil {
		return GooglePhotosSyncResult{}, fmt.Errorf("load plan: %w", err)
	}

	gpSrc, err := db.UpsertSource("Google Photos (RollMori Managed)", domain.SourceGooglePhotos, "google-photos://app-created", 45)
	if err != nil {
		return GooglePhotosSyncResult{}, err
	}

	archivedByAsset, archivedBySHA, _ := db.ListArchivedAssetIDsForTargetKind(domain.SourceGooglePhotos)

	res := GooglePhotosSyncResult{
		PlanID:     plan.ID,
		AlbumTitle: cfg.AlbumTitle,
		Status:     "synced",
	}

	// Reuse an existing RollMori-created album with the same title before creating a new one.
	if strings.TrimSpace(cfg.AlbumTitle) != "" {
		albumID, err := FindOrCreateGoogleAlbum(ctx, client, baseURL, cfg.AccessToken, cfg.AlbumTitle)
		if err != nil {
			return res, fmt.Errorf("find or create album: %w", err)
		}
		res.AlbumID = albumID
	}

	targetLocation := "google-photos://library"
	if res.AlbumID != "" {
		targetLocation = "google-photos://album/" + res.AlbumID
	}

	type pendingUpload struct {
		item        domain.SyncPlanItem
		uploadToken string
		fileName    string
		sha256      string
		size        int64
	}
	var batch []pendingUpload
	processed := 0

	flushBatch := func() {
		if len(batch) == 0 {
			return
		}
		itemsPayload := make([]map[string]any, 0, len(batch))
		for _, p := range batch {
			itemsPayload = append(itemsPayload, map[string]any{
				"description":     "Archived by RollMori",
				"simpleMediaItem": map[string]any{"fileName": p.fileName, "uploadToken": p.uploadToken},
			})
		}
		createdIDs, err := batchCreateGoogleMedia(ctx, client, baseURL, cfg.AccessToken, res.AlbumID, itemsPayload)
		if err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("batchCreate failed: %v", err))
			batch = batch[:0]
			return
		}
		for idx, p := range batch {
			remoteID := ""
			if idx < len(createdIDs) {
				remoteID = createdIDs[idx]
			}
			if remoteID == "" {
				res.Errors = append(res.Errors, fmt.Sprintf("missing mediaItem id for %s", p.fileName))
				continue
			}
			mt, _ := media.ClassifyMedia(p.fileName)
			if mt == "" {
				mt = domain.MediaPhoto
			}
			assetID, replicaID, _, _ := db.UpsertAssetReplica(ledger.IngestItem{
				SourceID:     gpSrc.ID,
				URI:          "google-photos://" + remoteID,
				OriginDir:    ledger.NormalizeOriginDir(cfg.AlbumTitle),
				OriginalName: p.fileName,
				SizeBytes:    p.size,
				SHA256:       p.sha256,
				MediaType:    mt,
				DateSource:   domain.DateSourceUnknown,
				Category:     domain.CategoryFamily,
				QualityScore: media.ComputeQualityScore(domain.SourceGooglePhotos, mt, p.size, false),
			})
			if assetID == "" {
				assetID = p.item.AssetID
			}
			destRel := p.item.TargetRelPath
			if destRel == "" {
				destRel = p.fileName
			}
			_ = db.UpsertArchivedRecord(domain.ArchivedRecord{
				AssetID:        assetID,
				ReplicaID:      replicaID,
				PrimarySHA256:  p.sha256,
				TargetKind:     domain.SourceGooglePhotos,
				TargetLocation: targetLocation,
				DestRelPath:    destRel,
				DestAbsPath:    "google-photos://" + remoteID,
				SourceBytes:    p.size,
				WrittenBytes:   p.size,
				PlanID:         plan.ID,
			})
			res.UploadedCount++
			if onProgress != nil {
				onProgress(processed, p.fileName, res)
			}
		}
		batch = batch[:0]
	}

	for _, item := range plan.Items {
		if err := ctx.Err(); err != nil {
			res.Status = "cancelled"
			_ = db.UpdatePlanStatus(plan.ID, res.Status)
			return res, err
		}
		processed++
		if item.Action != domain.ActionArchiveCopy {
			res.SkippedNonArchive++
			if onProgress != nil {
				onProgress(processed, filepath.Base(item.SourceURI), res)
			}
			continue
		}
		if strings.Contains(item.SourceURI, "://") {
			res.Errors = append(res.Errors, fmt.Sprintf("cannot upload non-local source directly yet: %s", item.SourceURI))
			if onProgress != nil {
				onProgress(processed, item.SourceURI, res)
			}
			continue
		}
		// Idempotency: skip assets already present on any Google Photos source or archived_records.
		alreadySource, _ := db.AssetHasSourceKind(item.AssetID, domain.SourceGooglePhotos)
		_, alreadyArchived := archivedByAsset[item.AssetID]
		if alreadySource || alreadyArchived {
			res.SkippedAlreadyInGP++
			if onProgress != nil {
				onProgress(processed, filepath.Base(item.SourceURI), res)
			}
			continue
		}

		fInfo, err := os.Stat(item.SourceURI)
		if err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("stat %s: %v", item.SourceURI, err))
			continue
		}
		hash, err := media.HashFileSHA256(item.SourceURI)
		if err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("hash %s: %v", item.SourceURI, err))
			continue
		}
		if _, shaArchived := archivedBySHA[hash]; shaArchived {
			res.SkippedAlreadyInGP++
			if onProgress != nil {
				onProgress(processed, filepath.Base(item.SourceURI), res)
			}
			continue
		}

		fileName := filepath.Base(item.SourceURI)
		token, err := uploadGoogleBytes(ctx, client, baseURL, cfg.AccessToken, item.SourceURI, fileName)
		if err != nil {
			if ctx.Err() != nil {
				res.Status = "cancelled"
				_ = db.UpdatePlanStatus(plan.ID, res.Status)
				return res, ctx.Err()
			}
			res.Errors = append(res.Errors, fmt.Sprintf("upload %s: %v", fileName, err))
			continue
		}

		batch = append(batch, pendingUpload{
			item:        item,
			uploadToken: token,
			fileName:    fileName,
			sha256:      hash,
			size:        fInfo.Size(),
		})
		if len(batch) >= 50 {
			flushBatch()
		}
	}
	flushBatch()

	if len(res.Errors) > 0 {
		res.Status = "synced_with_warnings"
	}
	_ = db.MarkSourceScanned(gpSrc.ID)
	_ = db.UpdatePlanStatus(plan.ID, res.Status)
	return res, nil
}

// FindOrCreateGoogleAlbum lists RollMori's app-created albums first and reuses an existing album
// with a matching title before calling POST /v1/albums.
func FindOrCreateGoogleAlbum(ctx context.Context, client *http.Client, baseURL, token, title string) (string, error) {
	want := strings.TrimSpace(title)
	if want == "" {
		return "", fmt.Errorf("album title is required")
	}
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		base = DefaultGooglePhotosBaseURL
	}

	pageToken := ""
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		q := url.Values{}
		q.Set("excludeNonAppCreatedData", "true")
		q.Set("pageSize", "50")
		if pageToken != "" {
			q.Set("pageToken", pageToken)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/v1/albums?"+q.Encode(), nil)
		if err != nil {
			return "", err
		}
		req.Header.Set("Authorization", "Bearer "+token)

		resp, err := client.Do(req)
		if err != nil {
			return "", err
		}
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
		resp.Body.Close()

		// If the token lacks readonly.appcreateddata or backend doesn't support listing, fall back to create.
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			break
		}
		var page struct {
			Albums []struct {
				ID    string `json:"id"`
				Title string `json:"title"`
			} `json:"albums"`
			NextPageToken string `json:"nextPageToken"`
		}
		if err := json.Unmarshal(raw, &page); err != nil {
			break
		}
		for _, alb := range page.Albums {
			if strings.EqualFold(strings.TrimSpace(alb.Title), want) && strings.TrimSpace(alb.ID) != "" {
				return alb.ID, nil
			}
		}
		if strings.TrimSpace(page.NextPageToken) == "" {
			break
		}
		pageToken = page.NextPageToken
	}

	return createGoogleAlbum(ctx, client, base, token, want)
}

func createGoogleAlbum(ctx context.Context, client *http.Client, baseURL, token, title string) (string, error) {
	body, _ := json.Marshal(map[string]any{"album": map[string]any{"title": title}})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/v1/albums", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(raw))
	}
	var out struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", err
	}
	return out.ID, nil
}

func uploadGoogleBytes(ctx context.Context, client *http.Client, baseURL, token, filePath, fileName string) (string, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return "", err
	}
	defer f.Close()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/v1/uploads", f)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("X-Goog-Upload-Content-Type", "application/octet-stream")
	req.Header.Set("X-Goog-Upload-Protocol", "raw")
	req.Header.Set("X-Goog-Upload-File-Name", fileName)

	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(raw))
	}
	return strings.TrimSpace(string(raw)), nil
}

func batchCreateGoogleMedia(ctx context.Context, client *http.Client, baseURL, token, albumID string, newItems []map[string]any) ([]string, error) {
	payload := map[string]any{"newMediaItems": newItems}
	if albumID != "" {
		payload["albumId"] = albumID
	}
	body, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/v1/mediaItems:batchCreate", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(raw))
	}
	var out struct {
		NewMediaItemResults []struct {
			MediaItem struct {
				ID string `json:"id"`
			} `json:"mediaItem"`
		} `json:"newMediaItemResults"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(out.NewMediaItemResults))
	for _, r := range out.NewMediaItemResults {
		ids = append(ids, r.MediaItem.ID)
	}
	return ids, nil
}
