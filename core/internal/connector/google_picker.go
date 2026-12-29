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
	}
	return all, nil
}

func safePickedFilename(item PickedMediaItem) string {
	name := strings.TrimSpace(item.MediaFile.Filename)
	name = strings.ReplaceAll(name, "\\", "/")
	name = filepath.Base(name)
	name = strings.ReplaceAll(name, "\x00", "")
	if name == "" || name == "." || name == "/" || name == ".." {
		ext := extForGoogleMime(item.MediaFile.MimeType, item.Type)
		idPart := strings.TrimSpace(item.ID)
		if idPart == "" {
			idPart = "media"
		}
		name = "GP_" + idPart + ext
	} else if filepath.Ext(name) == "" {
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
// into downloadDir/<YYYY>/<MM>/<safeFilename> atomically without overwriting different files,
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
	if err := os.MkdirAll(absDir, 0o755); err != nil {
		return PickerImportResult{}, fmt.Errorf("create download dir: %w", err)
	}
	if strings.TrimSpace(sourceName) == "" {
		sourceName = "Google Photos (在线导入)"
	}

	c, base := pickerClientAndBase(client, baseURL)
	items, err := ListPickedMediaItems(ctx, c, base, accessToken, sessionID)
	if err != nil {
		return PickerImportResult{}, err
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
			dlURL = item.MediaFile.BaseURL + "=dv"
		}

		tmpPath, fileSHA, fileSize, dlErr := downloadPickedFileToTemp(ctx, c, dlURL, accessToken, absDir)
		if dlErr != nil {
			if errors.Is(dlErr, context.Canceled) {
				return res, dlErr
			}
			res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", safeName, dlErr))
			emit(i+1, safeName)
			continue
		}

		meta, captureTime, dateSource, reliable := fileMetadata(tmpPath, domain.SourceGooglePhotos, time.Now().UTC())
		if !reliable && strings.TrimSpace(item.CreateTime) != "" {
			if ct, parseErr := time.Parse(time.RFC3339, item.CreateTime); parseErr == nil && !ct.IsZero() {
				captureTime = ct.UTC()
				dateSource = domain.DateSourceTakeout
				reliable = true
				if meta == nil {
					meta = &domain.PhotoMetadata{}
				}
				localize(meta, captureTime, true)
			}
		}

		folder := "UnknownDate"
		if !captureTime.IsZero() {
			folder = fmt.Sprintf("%04d/%02d", captureTime.Year(), captureTime.Month())
		}

		finalPath, placeErr := placeDownloadedFile(tmpPath, filepath.Join(absDir, filepath.FromSlash(folder)), safeName, fileSHA)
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

	_ = db.MarkSourceScanned(src.ID)
	// Best-effort cleanup of the Picker session after import completes.
	cleanupCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	_ = DeletePickerSession(cleanupCtx, c, base, accessToken, sessionID)
	cancel()

	return res, nil
}

func downloadPickedFileToTemp(ctx context.Context, client *http.Client, dlURL, accessToken, stagingRoot string) (tmpPath, shaHex string, written int64, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, dlURL, nil)
	if err != nil {
		return "", "", 0, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)

	resp, err := client.Do(req)
	if err != nil {
		return "", "", 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", "", 0, fmt.Errorf("download failed (HTTP %d)", resp.StatusCode)
	}

	tmp, err := os.CreateTemp(stagingRoot, ".homeroll-gp-*.tmp")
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

func placeDownloadedFile(tmpPath, destDir, safeName, wantSHA string) (string, error) {
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return "", err
	}
	target := filepath.Join(destDir, safeName)
	if _, err := os.Lstat(target); err == nil {
		existingSHA, hErr := media.HashFileSHA256(target)
		if hErr == nil && existingSHA == wantSHA {
			_ = os.Remove(tmpPath)
			return target, nil
		}
		ext := filepath.Ext(safeName)
		stem := strings.TrimSuffix(safeName, ext)
		target = filepath.Join(destDir, fmt.Sprintf("%s_%s%s", stem, wantSHA[:8], ext))
		if _, err2 := os.Lstat(target); err2 == nil {
			existingSHA2, hErr2 := media.HashFileSHA256(target)
			if hErr2 == nil && existingSHA2 == wantSHA {
				_ = os.Remove(tmpPath)
				return target, nil
			}
			target = filepath.Join(destDir, fmt.Sprintf("%s_%s%s", stem, wantSHA[:16], ext))
		}
	}
	if err := os.Rename(tmpPath, target); err != nil {
		return "", err
	}
	return target, nil
}
