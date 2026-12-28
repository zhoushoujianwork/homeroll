package media

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
)

var (
	photoExts = map[string]bool{
		".jpg": true, ".jpeg": true, ".heic": true, ".heif": true,
		".png": true, ".avif": true, ".bmp": true, ".tif": true, ".tiff": true,
		".gif": true, ".webp": true,
	}
	rawExts = map[string]bool{
		".arw": true, ".pef": true, ".gpr": true, ".dng": true, ".cr2": true,
		".cr3": true, ".nef": true, ".raf": true, ".rw2": true, ".orf": true,
	}
	videoExts = map[string]bool{
		".mp4": true, ".mov": true, ".m4v": true, ".avi": true, ".mkv": true, ".mts": true, ".wmv": true,
	}
	pano360Exts = map[string]bool{
		".insp": true, ".insv": true, ".lrv": true, ".360": true,
	}

	reDateFull = regexp.MustCompile(`(?i)(?:^|[^0-9])(19\d{2}|20\d{2})[-_]?([01]\d)[-_]?([0-3]\d)(?:[T _-]?([0-2]\d)[.:_-]?([0-5]\d)[.:_-]?([0-5]\d))?(?:[^0-9]|$)`)
	reBurstTag = regexp.MustCompile(`(?i)(burst[-_]?\d{6,14})`)
)

// ExtractBurstID extracts camera/Android burst sequence tags (e.g. 00100sPORTRAIT_BURST20260501102030).
func ExtractBurstID(filename string) string {
	if m := reBurstTag.FindStringSubmatch(filename); len(m) == 2 {
		return strings.ToUpper(m[1])
	}
	return ""
}

// ClassifyMedia returns the MediaType and whether the extension is a supported media asset.
func ClassifyMedia(path string) (domain.MediaType, bool) {
	lower := strings.ToLower(path)
	if strings.HasSuffix(lower, ".d.mts") || strings.HasSuffix(lower, ".d.cts") {
		return "", false
	}
	ext := strings.ToLower(filepath.Ext(path))
	switch {
	case photoExts[ext]:
		return domain.MediaPhoto, true
	case rawExts[ext]:
		return domain.MediaRAW, true
	case pano360Exts[ext]:
		return domain.MediaPanorama360, true
	case videoExts[ext]:
		return domain.MediaVideo, true
	default:
		return "", false
	}
}

// DetectCategory heuristically flags obvious screenshots vs general photos before visual ML classification.
func DetectCategory(filename string) domain.AssetCategory {
	lower := strings.ToLower(filename)
	if strings.Contains(lower, "screenshot") ||
		strings.Contains(lower, "screen shot") ||
		strings.Contains(lower, "截屏") ||
		strings.Contains(lower, "截图") ||
		strings.HasPrefix(lower, "wx_camera_screen") {
		return domain.CategoryScreenshot
	}
	return domain.CategoryUnclassified
}

// ExtractCaptureDate resolves capture date from filename first, falling back to file mtime.
func ExtractCaptureDate(filename string, modTime time.Time) (time.Time, domain.DateSource, bool) {
	nowYear := time.Now().Year()
	if m := reDateFull.FindStringSubmatch(filename); len(m) == 7 {
		y, _ := strconv.Atoi(m[1])
		mo, _ := strconv.Atoi(m[2])
		d, _ := strconv.Atoi(m[3])
		if y >= 1990 && y <= nowYear+1 && mo >= 1 && mo <= 12 && d >= 1 && d <= 31 {
			h, _ := strconv.Atoi(m[4])
			minute, _ := strconv.Atoi(m[5])
			second, _ := strconv.Atoi(m[6])
			t := time.Date(y, time.Month(mo), d, h, minute, second, 0, time.UTC)
			if t.Year() == y && int(t.Month()) == mo && t.Day() == d {
				return t, domain.DateSourceFilename, true
			}
		}
	}
	if !modTime.IsZero() && modTime.Year() >= 1990 && modTime.Year() <= nowYear+1 {
		return modTime.UTC(), domain.DateSourceMTime, false
	}
	return time.Time{}, domain.DateSourceUnknown, false
}

// PairSignature computes a pairing key for RAW+JPG, Live Photo, or Insta360 paired files in the same folder.
func PairSignature(path string) (pairGroup string, pairRole string) {
	dir := filepath.Dir(path)
	base := filepath.Base(path)
	ext := strings.ToLower(filepath.Ext(base))
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	normStem := strings.ToLower(stem)

	switch {
	case rawExts[ext]:
		return filepath.Join(dir, normStem), "raw_master"
	case ext == ".heic" || ext == ".jpg" || ext == ".jpeg":
		return filepath.Join(dir, normStem), "still_image"
	case ext == ".mov":
		return filepath.Join(dir, normStem), "motion_companion"
	case ext == ".insv" || ext == ".lrv":
		return filepath.Join(dir, normStem), strings.TrimPrefix(ext, ".")
	default:
		return "", ""
	}
}

// ComputeQualityScore ranks replicas so HomeRoll automatically picks the highest-fidelity canonical master.
func ComputeQualityScore(kind domain.SourceKind, mediaType domain.MediaType, sizeBytes int64, dateReliable bool) int {
	return ComputeQualityScoreWithDims(kind, mediaType, sizeBytes, dateReliable, 0, 0)
}

// ComputeQualityScoreWithDims extends ComputeQualityScore with resolution preference so high-res originals outrank compressed copies.
func ComputeQualityScoreWithDims(kind domain.SourceKind, mediaType domain.MediaType, sizeBytes int64, dateReliable bool, width int, height int) int {
	score := 0
	switch kind {
	case domain.SourceApplePhotos:
		score += 40
	case domain.SourceLocal:
		score += 35
	case domain.SourceS3OSS:
		score += 30
	case domain.SourceGooglePhotos:
		score += 20
	case domain.SourceYiKeImport:
		score += 10
	}

	switch mediaType {
	case domain.MediaRAW:
		score += 30
	case domain.MediaPanorama360:
		score += 25
	case domain.MediaVideo:
		score += 20
	case domain.MediaPhoto:
		score += 15
	}

	if dateReliable {
		score += 15
	}

	// Larger file size indicates less compression for the same visual content (capped at +20).
	sizeMB := int(sizeBytes / (1024 * 1024))
	if sizeMB > 20 {
		sizeMB = 20
	}
	score += sizeMB

	// Higher pixel count strongly favors uncompressed originals over thumbnails/compressed copies (capped at +25).
	if width > 0 && height > 0 {
		megapixels := (width * height) / 1_000_000
		if megapixels > 25 {
			megapixels = 25
		}
		if megapixels == 0 && width*height >= 200_000 {
			megapixels = 1
		}
		score += megapixels
	}
	return score
}

// HashFileSHA256 computes a streaming SHA-256 hex digest without loading the file into RAM.
func HashFileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()

	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
