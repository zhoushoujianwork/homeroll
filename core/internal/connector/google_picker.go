package connector

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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

const DefaultGooglePickerBaseURL = "https://photospicker.googleapis.com"

type PickerPollingConfig struct {
	PollInterval string `json:"pollInterval,omitempty"`
	TimeoutIn    string `json:"timeoutIn,omitempty"`
}

type PickerSession struct {
	ID            string               `json:"id"`
	PickerURI     string               `json:"pickerUri"`
	PollingConfig *PickerPollingConfig `json:"pollingConfig,omitempty"`
	ExpireTime    string               `json:"expireTime,omitempty"`
	MediaItemsSet bool                 `json:"mediaItemsSet"`
}

type PickedMediaFileMetadata struct {
	VideoMetadata *struct {
		ProcessingStatus string `json:"processingStatus"`
	} `json:"videoMetadata,omitempty"`
	Width  int `json:"width,omitempty"`
	Height int `json:"height,omitempty"`
}

type PickedMediaFile struct {
	BaseURL           string                   `json:"baseUrl"`
	MimeType          string                   `json:"mimeType"`
	Filename          string                   `json:"filename"`
	MediaFileMetadata *PickedMediaFileMetadata `json:"mediaFileMetadata,omitempty"`
}

type PickedMediaItem struct {
	ID         string          `json:"id"`
	CreateTime string          `json:"createTime,omitempty"`
	Type       string          `json:"type"` // "PHOTO" | "VIDEO"
	MediaFile  PickedMediaFile `json:"mediaFile"`
}

type PickerImportProgress struct {
	TotalItems     int    `json:"total_items"`
	ProcessedItems int    `json:"processed_items"`
	Downloaded     int    `json:"downloaded"`
	NewAssets      int    `json:"new_assets"`
	DuplicateHits  int    `json:"duplicate_hits"`
	BytesHashed    int64  `json:"bytes_hashed"`
	CurrentFile    string `json:"current_file"`
}

type PickerImportResult struct {
	SessionID     string   `json:"session_id"`
	SourceID      string   `json:"source_id"`
	DownloadDir   string   `json:"download_dir"`
	TotalItems    int      `json:"total_items"`
	Downloaded    int      `json:"downloaded"`
	NewAssets     int      `json:"new_assets"`
	DuplicateHits int      `json:"duplicate_hits"`
	BytesHashed   int64    `json:"bytes_hashed"`
	Errors        []string `json:"errors,omitempty"`
}

func pickerClientAndBase(client *http.Client, baseURL string) (*http.Client, string) {
	if client == nil {
		client = &http.Client{Timeout: 60 * time.Second}
	}
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		base = DefaultGooglePickerBaseURL
	}
	return client, base
}

// CreatePickerSession creates a new Google Photos Picker API session (POST /v1/sessions).
func CreatePickerSession(ctx context.Context, client *http.Client, baseURL, accessToken string) (PickerSession, error) {
	if strings.TrimSpace(accessToken) == "" {
		return PickerSession{}, errors.New("Google Photos access token is required")
	}
	c, base := pickerClientAndBase(client, baseURL)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/v1/sessions", bytes.NewReader([]byte(`{}`)))
	if err != nil {
		return PickerSession{}, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.Do(req)
	if err != nil {
		return PickerSession{}, fmt.Errorf("create picker session: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return PickerSession{}, fmt.Errorf("create picker session failed (HTTP %d): %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var sess PickerSession
	if err := json.Unmarshal(raw, &sess); err != nil {
		return PickerSession{}, fmt.Errorf("decode picker session: %w", err)
	}
	return sess, nil
}

// GetPickerSession polls an existing Google Photos Picker API session (GET /v1/sessions/{sessionId}).
func GetPickerSession(ctx context.Context, client *http.Client, baseURL, accessToken, sessionID string) (PickerSession, error) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return PickerSession{}, errors.New("session_id is required")
	}
	if strings.TrimSpace(accessToken) == "" {
		return PickerSession{}, errors.New("Google Photos access token is required")
	}
	c, base := pickerClientAndBase(client, baseURL)
	endpoint := base + "/v1/sessions/" + url.PathEscape(sessionID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return PickerSession{}, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)

	resp, err := c.Do(req)
	if err != nil {
		return PickerSession{}, fmt.Errorf("get picker session: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return PickerSession{}, fmt.Errorf("get picker session failed (HTTP %d): %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var sess PickerSession
	if err := json.Unmarshal(raw, &sess); err != nil {
		return PickerSession{}, fmt.Errorf("decode picker session: %w", err)
	}
	return sess, nil
}

// DeletePickerSession deletes a completed Google Photos Picker API session (DELETE /v1/sessions/{sessionId}).
func DeletePickerSession(ctx context.Context, client *http.Client, baseURL, accessToken, sessionID string) error {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" || strings.TrimSpace(accessToken) == "" {
		return nil
	}
	c, base := pickerClientAndBase(client, baseURL)
	endpoint := base + "/v1/sessions/" + url.PathEscape(sessionID)
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("delete picker session failed (HTTP %d)", resp.StatusCode)
	}
	return nil
}

// ListPickedMediaItems lists all media items selected in a Picker session with full pagination.
func ListPickedMediaItems(ctx context.Context, client *http.Client, baseURL, accessToken, sessionID string) ([]PickedMediaItem, error) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return nil, errors.New("session_id is required")
	}
	if strings.TrimSpace(accessToken) == "" {
		return nil, errors.New("Google Photos access token is required")
	}
	c, base := pickerClientAndBase(client, baseURL)

	var all []PickedMediaItem
	pageToken := ""
	seen := make(map[string]bool)
	for {
		if err := ctx.Err(); err != nil {
			return all, err
		}
		q := url.Values{}
		q.Set("sessionId", sessionID)
		q.Set("pageSize", "100")
		if pageToken != "" {
			q.Set("pageToken", pageToken)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/v1/mediaItems?"+q.Encode(), nil)
		if err != nil {
			return all, err
		}
		req.Header.Set("Authorization", "Bearer "+accessToken)

		resp, err := c.Do(req)
		if err != nil {
			return all, fmt.Errorf("list picked media items: %w", err)
		}
		raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		resp.Body.Close()
		if readErr != nil {
			return all, readErr
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return all, fmt.Errorf("list picked media items failed (HTTP %d): %s", resp.StatusCode, strings.TrimSpace(string(raw)))
		}
		var page struct {
			MediaItems    []PickedMediaItem `json:"mediaItems"`
			NextPageToken string            `json:"nextPageToken"`
		}
		if err := json.Unmarshal(raw, &page); err != nil {
			return all, fmt.Errorf("decode picked media items: %w", err)
		}
		all = append(all, page.MediaItems...)
		if strings.TrimSpace(page.NextPageToken) == "" {
			break
		}
		pageToken = page.NextPageToken
		if seen[pageToken] {
			return nil, errors.New("Google Photos Picker repeated a page token")
		}
		seen[pageToken] = true
	}
	return all, nil
}

func safePickedFilename(item PickedMediaItem) string {
	name := strings.TrimSpace(item.MediaFile.Filename)
	name = strings.ReplaceAll(name, "\\", "/")
	name = filepath.Base(name)
	name = strings.ReplaceAll(name, "\x00", "")
	name = strings.ReplaceAll(name, ":", "_")
	if !filepath.IsLocal(name) || strings.HasPrefix(name, ".") {
		ext := extForGoogleMime(item.MediaFile.MimeType, item.Type)
		idPart := strings.TrimSpace(item.ID)
		if idPart == "" {
			idPart = "media"
		}
		name = fmt.Sprintf("GP_%x%s", sha256.Sum256([]byte(idPart)), ext)
	} else if _, ok := media.ClassifyMedia(name); !ok {
		name += extForGoogleMime(item.MediaFile.MimeType, item.Type)
	}
	return name
}

func extForGoogleMime(mimeType, mediaType string) string {
	switch strings.ToLower(strings.TrimSpace(mimeType)) {
	case "image/jpeg", "image/jpg":
		return ".jpg"
	case "image/png":
		return ".png"
	case "image/heic":
		return ".heic"
	case "image/heif":
		return ".heif"
	case "image/webp":
		return ".webp"
	case "image/gif":
		return ".gif"
	case "video/mp4":
		return ".mp4"
	case "video/quicktime":
		return ".mov"
	case "video/x-matroska":
		return ".mkv"
	}
	if strings.EqualFold(mediaType, "VIDEO") {
		return ".mp4"
	}
	return ".jpg"
}

func isPickedVideo(item PickedMediaItem) bool {
	return strings.EqualFold(item.Type, "VIDEO") || strings.HasPrefix(strings.ToLower(item.MediaFile.MimeType), "video/")
}

// ImportPickedMediaItems downloads every user-selected item from a Google Photos Picker session
// into downloadDir/<YYYY>/<MM>/<safeFilename> without overwriting different files,
// computes real SHA-256 + dHash + EXIF/QuickTime metadata, and ingests into the RollMori ledger.
func ImportPickedMediaItems(
	ctx context.Context,
	db *ledger.DB,
	client *http.Client,
	baseURL string,
	accessToken string,
	sessionID string,
	downloadDir string,
	sourceName string,
	onProgress func(PickerImportProgress),
) (PickerImportResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.TrimSpace(downloadDir) == "" {
		downloadDir = DefaultGooglePhotosDownloadDir()
	}
	absDir, err := filepath.Abs(downloadDir)
	if err != nil {
		return PickerImportResult{}, err
	}
	if _, err := scanExclusions(db, absDir); err != nil {
		return PickerImportResult{}, err
	}
	// Check the nearest existing ancestor too, including symlink aliases.
	for parent := absDir; ; parent = filepath.Dir(parent) {
		resolved, resolveErr := filepath.EvalSymlinks(parent)
		if media.IsPhotoLibraryPath(absDir) || media.IsPhotoLibraryPath(resolved) {
			return PickerImportResult{}, errors.New("cannot import into an Apple Photos library")
		}
		if resolveErr == nil {
			break
		}
		if !errors.Is(resolveErr, os.ErrNotExist) || filepath.Dir(parent) == parent {
			return PickerImportResult{}, resolveErr
		}
	}
	if strings.TrimSpace(sourceName) == "" {
		sourceName = "Google Photos (在线导入)"
	}

	c, base := pickerClientAndBase(client, baseURL)
	items, err := ListPickedMediaItems(ctx, c, base, accessToken, sessionID)
	if err != nil {
		return PickerImportResult{}, err
	}

	if len(items) == 0 {
		return PickerImportResult{}, errors.New("Google Photos Picker returned no selected items")
	}
	if err := os.MkdirAll(absDir, 0o755); err != nil {
		return PickerImportResult{}, fmt.Errorf("create download dir: %w", err)
	}
	root, err := os.OpenRoot(absDir)
	if err != nil {
		return PickerImportResult{}, err
	}
	defer root.Close()
	// Media transfers (especially videos) can exceed the API request timeout.
	downloadClient := *c
	if client == nil {
		downloadClient.Timeout = 60 * time.Minute
	}
	src, err := db.UpsertSource(sourceName, domain.SourceGooglePhotos, absDir, 42)
	if err != nil {
		return PickerImportResult{}, err
	}

	res := PickerImportResult{
		SessionID:   sessionID,
		SourceID:    src.ID,
		DownloadDir: absDir,
		TotalItems:  len(items),
	}

	emit := func(processed int, name string) {
		if onProgress == nil {
			return
		}
		onProgress(PickerImportProgress{
			TotalItems:     res.TotalItems,
			ProcessedItems: processed,
			Downloaded:     res.Downloaded,
			NewAssets:      res.NewAssets,
			DuplicateHits:  res.DuplicateHits,
			BytesHashed:    res.BytesHashed,
			CurrentFile:    name,
		})
	}
	emit(0, "")

	for i, item := range items {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		safeName := safePickedFilename(item)
		if strings.TrimSpace(item.MediaFile.BaseURL) == "" {
			res.Errors = append(res.Errors, fmt.Sprintf("%s: missing baseUrl", safeName))
			emit(i+1, safeName)
			continue
		}
		dlURL := item.MediaFile.BaseURL + "=d"
		if isPickedVideo(item) {
			if md := item.MediaFile.MediaFileMetadata; md != nil && md.VideoMetadata != nil && md.VideoMetadata.ProcessingStatus != "READY" {
				res.Errors = append(res.Errors, fmt.Sprintf("%s: Google video not ready (%s)", safeName, md.VideoMetadata.ProcessingStatus))
				emit(i+1, safeName)
				continue
			}
			dlURL = item.MediaFile.BaseURL + "=dv"
		}

		if base == DefaultGooglePickerBaseURL {
			u, err := url.Parse(dlURL)
			if err != nil || u.Scheme != "https" || !strings.HasSuffix(strings.ToLower(u.Hostname()), ".googleusercontent.com") {
				res.Errors = append(res.Errors, fmt.Sprintf("%s: untrusted Google Photos download URL", safeName))
				emit(i+1, safeName)
				continue
			}
		}
		tmpPath, fileSHA, fileSize, dlErr := downloadPickedFileToTemp(ctx, &downloadClient, dlURL, accessToken, absDir, filepath.Ext(safeName))
		if dlErr != nil {
			if errors.Is(dlErr, context.Canceled) {
				return res, dlErr
			}
			res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", safeName, dlErr))
			emit(i+1, safeName)
			continue
		}

		// Parse embedded metadata using the original extension. Never infer
		// capture dates from a random staging name or the download time.
		embedded, captureTime, dateSource, _ := media.ReadPhotoMetadata(tmpPath)
		meta := &embedded
		reliable := !captureTime.IsZero()
		localize(meta, captureTime, dateSource == domain.DateSourceQuickTime && meta.Offset == "" && meta.LocalTime == "")
		if !reliable && strings.TrimSpace(item.CreateTime) != "" {
			if ct, parseErr := time.Parse(time.RFC3339, item.CreateTime); parseErr == nil && !ct.IsZero() {
				captureTime = ct.UTC()
				dateSource = domain.DateSourceTakeout
				reliable = true
				localize(meta, captureTime, true)
			}
		}

		if !reliable {
			captureTime, dateSource, reliable = media.ExtractCaptureDate(safeName, time.Time{})
			localize(meta, captureTime, false)
		}
		folder := "UnknownDate"
		if !captureTime.IsZero() {
			folder = fmt.Sprintf("%04d/%02d", captureTime.Year(), captureTime.Month())
		}

		finalPath, placeErr := placeDownloadedFile(root, filepath.Base(tmpPath), filepath.FromSlash(folder), safeName, fileSHA)
		if placeErr != nil {
			_ = os.Remove(tmpPath)
			res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", safeName, placeErr))
			emit(i+1, safeName)
			continue
		}

		mediaType, ok := media.ClassifyMedia(finalPath)
		if !ok {
			if isPickedVideo(item) {
				mediaType = domain.MediaVideo
			} else {
				mediaType = domain.MediaPhoto
			}
		}

		var fp media.ImageFingerprint
		if mediaType == domain.MediaPhoto {
			if computed, fpErr := media.ComputeImageFingerprint(finalPath); fpErr == nil {
				fp = computed
			}
		}
		if item.MediaFile.MediaFileMetadata != nil {
			if fp.Width == 0 {
				fp.Width = item.MediaFile.MediaFileMetadata.Width
			}
			if fp.Height == 0 {
				fp.Height = item.MediaFile.MediaFileMetadata.Height
			}
		}
		fp.Width, fp.Height = meta.DisplaySize(fp.Width, fp.Height)

		pairGroup, pairRole := media.PairSignature(finalPath)
		category := media.DetectCategory(filepath.Base(finalPath))
		score := media.ComputeQualityScoreWithDims(domain.SourceGooglePhotos, mediaType, fileSize, reliable, fp.Width, fp.Height)

		_, _, isDup, err := db.UpsertAssetReplica(ledger.IngestItem{
			SourceID:       src.ID,
			URI:            finalPath,
			OriginDir:      ledger.NormalizeOriginDir(folder),
			OriginalName:   filepath.Base(finalPath),
			SizeBytes:      fileSize,
			SHA256:         fileSHA,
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
			res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", safeName, err))
			emit(i+1, safeName)
			continue
		}

		res.Downloaded++
		res.BytesHashed += fileSize
		if isDup {
			res.DuplicateHits++
		} else {
			res.NewAssets++
		}
		emit(i+1, filepath.Base(finalPath))
	}

	if err := ctx.Err(); err != nil {
		return res, err
	}
	if len(res.Errors) > 0 {
		// Preserve the session for retry until it expires.
		return res, nil
	}
	if err := db.MarkSourceScanned(src.ID); err != nil {
		return res, err
	}
	// Best-effort cleanup of the Picker session after import completes.
	cleanupCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	_ = DeletePickerSession(cleanupCtx, c, base, accessToken, sessionID)
	cancel()

	return res, nil
}

func downloadPickedFileToTemp(ctx context.Context, client *http.Client, dlURL, accessToken, stagingRoot, extension string) (tmpPath, shaHex string, written int64, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, dlURL, nil)
	if err != nil {
		return "", "", 0, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)

	resp, err := client.Do(req)
	if err != nil {
		// Keep short-lived media URLs out of job errors and SSE payloads.
		var requestErr *url.Error
		if errors.As(err, &requestErr) {
			err = requestErr.Err
		}
		return "", "", 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", "", 0, fmt.Errorf("download failed (HTTP %d)", resp.StatusCode)
	}

	tmp, err := os.CreateTemp(stagingRoot, ".homeroll-gp-*"+extension)
	if err != nil {
		return "", "", 0, err
	}
	tmpPath = tmp.Name()
	h := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(tmp, h), resp.Body)
	closeErr := tmp.Close()
	if copyErr != nil {
		_ = os.Remove(tmpPath)
		return "", "", 0, copyErr
	}
	if closeErr != nil {
		_ = os.Remove(tmpPath)
		return "", "", 0, closeErr
	}
	if n == 0 {
		_ = os.Remove(tmpPath)
		return "", "", 0, errors.New("downloaded empty media file")
	}
	return tmpPath, hex.EncodeToString(h.Sum(nil)), n, nil
}

// Publish without replacing an existing file, even when two jobs race.
// Every collision candidate must be checked, including hash-suffixed names.
func placeDownloadedFile(root *os.Root, tmp, folder, name, wantSHA string) (string, error) {
	if err := root.MkdirAll(folder, 0755); err != nil {
		return "", err
	}
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for _, n := range []int{0, 8, 16, 32, 64} {
		candidate := name
		if n > 0 {
			candidate = stem + "_" + wantSHA[:n] + ext
		}
		target := filepath.Join(folder, candidate)
		path := filepath.Join(root.Name(), target)
		err := root.Link(tmp, target)
		if err == nil {
			_ = root.Remove(tmp)
			return path, nil
		}
		info, statErr := root.Lstat(target)
		if errors.Is(statErr, os.ErrNotExist) {
			// exFAT and some network drives have no hard links.
			if err := copyPickedExclusive(root, tmp, target); err != nil {
				return "", err
			}
			_ = root.Remove(tmp)
			return path, nil
		}
		if statErr != nil {
			return "", statErr
		}
		if !info.Mode().IsRegular() {
			continue
		}
		existing, err := root.Open(target)
		if err != nil {
			return "", err
		}
		h := sha256.New()
		_, err = io.Copy(h, existing)
		existing.Close()
		if err != nil {
			return "", err
		}
		if hex.EncodeToString(h.Sum(nil)) == wantSHA {
			_ = root.Remove(tmp)
			return path, nil
		}
	}
	return "", errors.New("all download names are occupied")
}

func copyPickedExclusive(root *os.Root, tmp, target string) error {
	in, err := root.Open(tmp)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := root.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = root.Remove(target)
	}
	return err
}
