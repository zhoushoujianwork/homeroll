package connector

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/zhoushoujianwork/homeroll/core/internal/media"
)

// ErrColdArchiveNotRestored is returned when a cloud preview is requested for an object
// stored in a cold tier (Archive, ColdArchive, DeepColdArchive, Glacier) that is neither
// restored nor backed by a Standard-tier cloud thumbnail.
var ErrColdArchiveNotRestored = errors.New("S3/OSS object is in cold archive storage and not restored")

const (
	maxCloudThumbResponseBytes = 2 * 1024 * 1024 // 2 MiB max for server-resized / prebuilt thumb
	maxS3PreviewFetchBytes     = 8 * 1024 * 1024 // 8 MiB max for non-Aliyun S3 fallback resize
	ossImageResizeProcess      = "image/resize,l_480,m_lfit/auto-orient,1/format,jpg/quality,q_75"
)

func isOSSResizableImageExt(ext string) bool {
	switch strings.ToLower(strings.TrimSpace(ext)) {
	case ".jpg", ".jpeg", ".insp", ".png", ".webp", ".bmp", ".gif", ".heic", ".heif", ".tif", ".tiff":
		return true
	default:
		return false
	}
}

func signCloudGetRequest(req *http.Request, cfg CloudSyncConfig, now time.Time) {
	if cfg.AccessKeyID == "" || cfg.SecretAccessKey == "" {
		return
	}
	if isAliyunOSSEndpoint(cfg.Endpoint) && !cfg.PathStyle {
		ossRegion := normalizeAliyunOSSRegion(cfg.Endpoint, cfg.Region)
		signAliyunOSSV4WithHeaders(req, cfg.Bucket, ossRegion, cfg.AccessKeyID, cfg.SecretAccessKey, "UNSIGNED-PAYLOAD", now)
		return
	}
	signS3V4(req, cfg.Region, cfg.AccessKeyID, cfg.SecretAccessKey, now)
}

// FetchS3Thumbnail fetches a low-resolution (~25-60KB) JPEG thumbnail for an S3/OSS object:
//  1. First attempts the Standard-tier HomeRoll cloud thumbnail `<ThumbPrefix(cfg)>/<sha256>.jpg`
//     (works even when the original object is in DeepColdArchive — zero restore fees).
//  2. Refuses to fetch un-restored cold archive objects, returning ErrColdArchiveNotRestored.
//  3. For Standard/IA/restored objects: uses Aliyun OSS server-side image processing
//     (`?x-oss-process=image/resize,l_480,m_lfit/auto-orient,1/format,jpg/quality,q_75`) on
//     `*.aliyuncs.com`, or bounded GET + local 480px JPEG compression on non-Aliyun S3/MinIO.
func FetchS3Thumbnail(ctx context.Context, cfg CloudSyncConfig, objectKey, sha256HexKey, storageClass, restoreStatus string) (data []byte, contentType string, source string, err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, err := ArchiveS3Location(cfg); err != nil {
		return nil, "", "", err
	}
	cleanKey := strings.TrimPrefix(strings.TrimSpace(objectKey), "/")
	if cleanKey == "" {
		return nil, "", "", errors.New("object key is required")
	}
	if cfg.Region == "" {
		cfg.Region = "oss-cn-hangzhou"
	}
	client := s3Client(cfg.HTTPClient, 20*time.Second)

	// Step 1: Try Standard-tier HomeRoll cloud thumbnail first (zero restore fees even for DeepColdArchive).
	cleanSHA := strings.ToLower(strings.TrimSpace(sha256HexKey))
	if cleanSHA != "" {
		thumbKey := ThumbPrefix(cfg) + "/" + cleanSHA + ".jpg"
		if thumbURL, uErr := buildS3ObjectURL(cfg, thumbKey); uErr == nil {
			if req, rErr := http.NewRequestWithContext(ctx, http.MethodGet, thumbURL, nil); rErr == nil {
				signCloudGetRequest(req, cfg, time.Now().UTC())
				if resp, dErr := client.Do(req); dErr == nil {
					body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxCloudThumbResponseBytes+1))
					resp.Body.Close()
					if readErr == nil && resp.StatusCode == http.StatusOK && len(body) > 0 && len(body) <= maxCloudThumbResponseBytes {
						ct := strings.TrimSpace(resp.Header.Get("Content-Type"))
						if ct == "" || !strings.HasPrefix(strings.ToLower(ct), "image/") {
							ct = "image/jpeg"
						}
						return body, ct, "cloud-thumb", nil
					}
				}
			}
		}
	}

	// Step 2: Refuse cold archive objects that have not been restored.
	if IsColdStorageClass(storageClass) && !IsRestoredInfo(restoreStatus) {
		return nil, "", "", ErrColdArchiveNotRestored
	}

	ext := strings.ToLower(path.Ext(cleanKey))
	if media.IsVideoExt(ext) {
		return nil, "", "", errors.New("cloud video thumbnail extraction is not supported without local preview")
	}

	// Step 3a: Aliyun OSS server-side thumbnail resize via x-oss-process (tiny ~30KB response).
	if isAliyunOSSEndpoint(cfg.Endpoint) && isOSSResizableImageExt(ext) {
		objURL, err := buildS3ObjectURL(cfg, cleanKey)
		if err != nil {
			return nil, "", "", err
		}
		u, err := url.Parse(objURL)
		if err != nil {
			return nil, "", "", err
		}
		q := u.Query()
		q.Set("x-oss-process", ossImageResizeProcess)
		u.RawQuery = q.Encode()

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
		if err != nil {
			return nil, "", "", err
		}
		signCloudGetRequest(req, cfg, time.Now().UTC())
		resp, err := client.Do(req)
		if err != nil {
			return nil, "", "", fmt.Errorf("OSS thumbnail request failed: %w", err)
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxCloudThumbResponseBytes+1))
		resp.Body.Close()
		if readErr != nil {
			return nil, "", "", readErr
		}
		if resp.StatusCode != http.StatusOK {
			return nil, "", "", fmt.Errorf("OSS thumbnail fetch failed (HTTP %d)", resp.StatusCode)
		}
		if len(body) == 0 || len(body) > maxCloudThumbResponseBytes {
			return nil, "", "", errors.New("OSS thumbnail response empty or exceeded 2 MiB limit")
		}
		return body, "image/jpeg", "oss-resize", nil
	}

	// Step 3b: Non-Aliyun S3 / MinIO / test server fallback: bounded GET (8 MiB max) + local 480px JPEG compression.
	objURL, err := buildS3ObjectURL(cfg, cleanKey)
	if err != nil {
		return nil, "", "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, objURL, nil)
	if err != nil {
		return nil, "", "", err
	}
	signCloudGetRequest(req, cfg, time.Now().UTC())
	resp, err := client.Do(req)
	if err != nil {
		return nil, "", "", fmt.Errorf("S3 preview fetch failed: %w", err)
	}
	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, maxS3PreviewFetchBytes+1))
	resp.Body.Close()
	if readErr != nil {
		return nil, "", "", readErr
	}
	if resp.StatusCode != http.StatusOK {
		return nil, "", "", fmt.Errorf("S3 preview fetch failed (HTTP %d)", resp.StatusCode)
	}
	if len(raw) == 0 {
		return nil, "", "", errors.New("empty S3 preview object")
	}
	if len(raw) > maxS3PreviewFetchBytes {
		return nil, "", "", errors.New("S3 object exceeds 8 MiB preview fetch limit")
	}

	tmpDir, err := os.MkdirTemp("", "homeroll-s3-prev-*")
	if err != nil {
		return nil, "", "", err
	}
	defer os.RemoveAll(tmpDir)

	if ext == "" {
		ext = ".jpg"
	}
	srcPath := filepath.Join(tmpDir, "source"+ext)
	if err := os.WriteFile(srcPath, raw, 0o600); err != nil {
		return nil, "", "", err
	}
	dstPath := filepath.Join(tmpDir, "thumb.jpg")
	if _, _, err := media.CompressImageToJPEG(srcPath, dstPath, 75, 480); err != nil {
		return nil, "", "", fmt.Errorf("compress S3 preview: %w", err)
	}
	thumbBytes, err := os.ReadFile(dstPath)
	if err != nil {
		return nil, "", "", err
	}
	return thumbBytes, "image/jpeg", "oss-resize", nil
}
