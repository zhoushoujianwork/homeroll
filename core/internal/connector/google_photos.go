package connector

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
	"github.com/zhoushoujianwork/homeroll/core/internal/media"
)

const DefaultGooglePhotosBaseURL = "https://photoslibrary.googleapis.com"

type takeoutSidecar struct {
	Title          string `json:"title"`
	PhotoTakenTime struct {
		Timestamp string `json:"timestamp"`
	} `json:"photoTakenTime"`
	CreationTime struct {
		Timestamp string `json:"timestamp"`
	} `json:"creationTime"`
}

// ScanGoogleTakeoutDirectory indexes an extracted Google Photos Takeout archive read-only,
// recovering reliable capture timestamps from Google's sidecar JSON files and computing SHA-256 + dHash.
func ScanGoogleTakeoutDirectory(db *ledger.DB, sourceName string, rootPath string) (ScanStats, error) {
	absRoot, err := filepath.Abs(rootPath)
	if err != nil {
		return ScanStats{}, err
	}
	info, err := os.Stat(absRoot)
	if err != nil || !info.IsDir() {
		return ScanStats{}, fmt.Errorf("takeout path is not a readable directory: %s", absRoot)
	}
	if strings.TrimSpace(sourceName) == "" {
		sourceName = "Google Photos Takeout"
	}

	src, err := db.UpsertSource(sourceName, domain.SourceGooglePhotos, absRoot, 40)
	if err != nil {
		return ScanStats{}, err
	}

	stats := ScanStats{
		SourceID:   src.ID,
		SourceName: src.Name,
		Kind:       string(src.Kind),
	}

	err = filepath.WalkDir(absRoot, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if strings.HasPrefix(name, ".") && path != absRoot {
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
			return nil
		}
		hash, err := media.HashFileSHA256(path)
		if err != nil {
			return nil
		}

		// Prefer Google Takeout JSON sidecar photoTakenTime over filename/mtime.
		captureTime, dateSource, reliable := readTakeoutTimestamp(path)
		if !reliable {
			captureTime, dateSource, reliable = media.ExtractCaptureDate(name, fInfo.ModTime())
		}

		var fp media.ImageFingerprint
		if mediaType == domain.MediaPhoto {
			if computed, fpErr := media.ComputeImageFingerprint(path); fpErr == nil {
				fp = computed
			}
		}

		pairGroup, pairRole := media.PairSignature(path)
		category := media.DetectCategory(name)
		score := media.ComputeQualityScoreWithDims(domain.SourceGooglePhotos, mediaType, fInfo.Size(), reliable, fp.Width, fp.Height)

		_, _, isDup, err := db.UpsertAssetReplica(ledger.IngestItem{
			SourceID:       src.ID,
			URI:            path,
			OriginalName:   name,
			SizeBytes:      fInfo.Size(),
			SHA256:         hash,
			PerceptualHash: fp.PerceptualHash,
			Width:          fp.Width,
			Height:         fp.Height,
			MediaType:      mediaType,
			CaptureTime:    captureTime,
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
	_ = db.MarkSourceScanned(src.ID)
	return stats, nil
}

func readTakeoutTimestamp(mediaPath string) (time.Time, domain.DateSource, bool) {
	candidates := []string{
		mediaPath + ".supplemental-metadata.json",
		mediaPath + ".json",
	}
	for _, cand := range candidates {
		raw, err := os.ReadFile(cand)
		if err != nil {
			continue
		}
		var sc takeoutSidecar
		if err := json.Unmarshal(raw, &sc); err != nil {
			continue
		}
		ts := sc.PhotoTakenTime.Timestamp
		if ts == "" {
			ts = sc.CreationTime.Timestamp
		}
		if sec, err := strconv.ParseInt(ts, 10, 64); err == nil && sec > 0 {
			t := time.Unix(sec, 0).UTC()
			if t.Year() >= 1990 && t.Year() <= time.Now().Year()+1 {
				return t, domain.DateSourceEXIF, true
			}
		}
	}
	return time.Time{}, domain.DateSourceUnknown, false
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
	PlanID              string   `json:"plan_id"`
	AlbumID             string   `json:"album_id,omitempty"`
	AlbumTitle          string   `json:"album_title,omitempty"`
	UploadedCount       int      `json:"uploaded_count"`
	SkippedAlreadyInGP  int      `json:"skipped_already_in_google_photos"`
	SkippedNonArchive   int      `json:"skipped_non_archive"`
	Status              string   `json:"status"`
	Errors              []string `json:"errors,omitempty"`
}

// SyncPlanToGooglePhotos uploads canonical family assets from an approved plan via official
// photoslibrary.appendonly + appcreateddata APIs, recording remote replicas for idempotency.
func SyncPlanToGooglePhotos(ctx context.Context, db *ledger.DB, cfg GooglePhotosSyncConfig) (GooglePhotosSyncResult, error) {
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

	gpSrc, err := db.UpsertSource("Google Photos (HomeRoll Managed)", domain.SourceGooglePhotos, "google-photos://app-created", 45)
	if err != nil {
		return GooglePhotosSyncResult{}, err
	}

	res := GooglePhotosSyncResult{
		PlanID:     plan.ID,
		AlbumTitle: cfg.AlbumTitle,
		Status:     "synced",
	}

	// Optionally create a managed album when requested.
	if strings.TrimSpace(cfg.AlbumTitle) != "" {
		albumID, err := createGoogleAlbum(ctx, client, baseURL, cfg.AccessToken, cfg.AlbumTitle)
		if err != nil {
			return res, fmt.Errorf("create album: %w", err)
		}
		res.AlbumID = albumID
	}

	type pendingUpload struct {
		item        domain.SyncPlanItem
		uploadToken string
		fileName    string
		sha256      string
		size        int64
	}
	var batch []pendingUpload

	flushBatch := func() {
		if len(batch) == 0 {
			return
		}
		itemsPayload := make([]map[string]any, 0, len(batch))
		for _, p := range batch {
			itemsPayload = append(itemsPayload, map[string]any{
				"description":     "Archived by HomeRoll",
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
			_, _, _, _ = db.UpsertAssetReplica(ledger.IngestItem{
				SourceID:     gpSrc.ID,
				URI:          "google-photos://" + remoteID,
				OriginalName: p.fileName,
				SizeBytes:    p.size,
				SHA256:       p.sha256,
				MediaType:    mt,
				DateSource:   domain.DateSourceUnknown,
				Category:     domain.CategoryFamily,
				QualityScore: media.ComputeQualityScore(domain.SourceGooglePhotos, mt, p.size, false),
			})
			res.UploadedCount++
		}
		batch = batch[:0]
	}

	for _, item := range plan.Items {
		if item.Action != domain.ActionArchiveCopy {
			res.SkippedNonArchive++
			continue
		}
		if strings.Contains(item.SourceURI, "://") {
			res.Errors = append(res.Errors, fmt.Sprintf("cannot upload non-local source directly yet: %s", item.SourceURI))
			continue
		}
		// Idempotency: skip assets already present on any Google Photos source in the ledger.
		if already, _ := db.AssetHasSourceKind(item.AssetID, domain.SourceGooglePhotos); already {
			res.SkippedAlreadyInGP++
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
		fileName := filepath.Base(item.SourceURI)
		token, err := uploadGoogleBytes(ctx, client, baseURL, cfg.AccessToken, item.SourceURI, fileName)
		if err != nil {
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
