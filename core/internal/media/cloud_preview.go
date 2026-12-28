package media

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	cloudThumbDirMu       sync.RWMutex
	cloudThumbDirOverride string
)

// SetCloudThumbCacheDirForTest overrides the cloud preview thumbnail cache directory
// for hermetic tests and returns a cleanup callback that restores the previous value.
func SetCloudThumbCacheDirForTest(dir string) func() {
	cloudThumbDirMu.Lock()
	prev := cloudThumbDirOverride
	cloudThumbDirOverride = strings.TrimSpace(dir)
	cloudThumbDirMu.Unlock()
	return func() {
		cloudThumbDirMu.Lock()
		cloudThumbDirOverride = prev
		cloudThumbDirMu.Unlock()
	}
}

func cloudThumbCacheDir() (string, error) {
	cloudThumbDirMu.RLock()
	override := cloudThumbDirOverride
	cloudThumbDirMu.RUnlock()
	if override != "" {
		return override, nil
	}
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return "", fmt.Errorf("resolve home dir: %w", err)
	}
	return filepath.Join(home, ".homeroll", "cache", "cloud-thumbs"), nil
}

func cleanCloudThumbKey(sha256 string) (string, bool) {
	key := strings.ToLower(strings.TrimSpace(sha256))
	if key == "" || len(key) > 128 {
		return "", false
	}
	for i := 0; i < len(key); i++ {
		c := key[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return "", false
		}
	}
	return key, true
}

// CloudThumbPath returns the canonical .jpg path for sha256 inside the cloud preview
// cache directory, or "" when sha256 is empty or not a valid hex key.
func CloudThumbPath(sha256 string) string {
	key, ok := cleanCloudThumbKey(sha256)
	if !ok {
		return ""
	}
	dir, err := cloudThumbCacheDir()
	if err != nil || dir == "" {
		return ""
	}
	return filepath.Join(dir, key+".jpg")
}

// FindCachedCloudPreview checks for a cached cloud preview for sha256 (.webp then .jpg).
func FindCachedCloudPreview(sha256 string) (path string, contentType string, ok bool) {
	key, valid := cleanCloudThumbKey(sha256)
	if !valid {
		return "", "", false
	}
	dir, err := cloudThumbCacheDir()
	if err != nil || dir == "" {
		return "", "", false
	}
	for _, candidate := range []struct {
		ext string
		ct  string
	}{
		{".webp", "image/webp"},
		{".jpg", "image/jpeg"},
	} {
		p := filepath.Join(dir, key+candidate.ext)
		if st, sErr := os.Stat(p); sErr == nil && st.Mode().IsRegular() && st.Size() > 0 {
			return p, candidate.ct, true
		}
	}
	return "", "", false
}

// HasCachedCloudPreview reports whether a non-empty cached cloud preview exists for sha256.
func HasCachedCloudPreview(sha256 string) bool {
	_, _, ok := FindCachedCloudPreview(sha256)
	return ok
}

// SaveCachedCloudPreview atomically stores preview bytes for sha256 in the cloud preview cache.
func SaveCachedCloudPreview(sha256 string, data []byte, ext string) (string, error) {
	key, valid := cleanCloudThumbKey(sha256)
	if !valid {
		return "", errors.New("invalid sha256 cache key")
	}
	if len(data) == 0 {
		return "", errors.New("empty cloud preview data")
	}
	dir, err := cloudThumbCacheDir()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("create cloud thumb cache dir: %w", err)
	}

	normExt := strings.ToLower(strings.TrimSpace(ext))
	switch normExt {
	case "webp", ".webp":
		normExt = ".webp"
	case "", "jpg", ".jpg", "jpeg", ".jpeg":
		normExt = ".jpg"
	default:
		return "", fmt.Errorf("unsupported cloud preview extension: %s", ext)
	}

	destPath := filepath.Join(dir, key+normExt)
	tmp, err := os.CreateTemp(dir, key+".tmp-*")
	if err != nil {
		return "", fmt.Errorf("create temp cloud preview: %w", err)
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("write temp cloud preview: %w", err)
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return "", err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	if err := os.Rename(tmpPath, destPath); err != nil {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("commit cloud preview: %w", err)
	}
	return destPath, nil
}

// EnsureLocalPreviewForFile generates (or reuses) a low-resolution JPEG preview in the
// persistent local cloud-thumbs cache for a local photo, RAW, HEIC, or video file.
func EnsureLocalPreviewForFile(ctx context.Context, localPath, sha256 string, maxEdge, quality int) (thumbPath string, sizeBytes int64, err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return "", 0, err
	}
	key, valid := cleanCloudThumbKey(sha256)
	if !valid {
		return "", 0, errors.New("invalid sha256 cache key")
	}
	if p, _, ok := FindCachedCloudPreview(key); ok {
		if st, sErr := os.Stat(p); sErr == nil && st.Size() > 0 {
			return p, st.Size(), nil
		}
	}
	if strings.TrimSpace(localPath) == "" || strings.Contains(localPath, "://") {
		return "", 0, errors.New("local file path is required")
	}
	if maxEdge <= 0 {
		maxEdge = 480
	}
	if quality <= 0 {
		quality = 75
	}

	srcPath := localPath
	ext := strings.ToLower(filepath.Ext(localPath))
	switch ext {
	case ".jpg", ".jpeg", ".png", ".gif":
		// Directly decodable by Go's standard image decoders in CompressImageToJPEG.
	default:
		resolved, _, rErr := ResolveDisplayMediaContext(ctx, localPath, key)
		if rErr != nil {
			return "", 0, fmt.Errorf("resolve display media for preview: %w", rErr)
		}
		srcPath = resolved
	}

	dir, err := cloudThumbCacheDir()
	if err != nil {
		return "", 0, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", 0, fmt.Errorf("create cloud thumb cache dir: %w", err)
	}

	finalPath := filepath.Join(dir, key+".jpg")
	tmpDest := filepath.Join(dir, fmt.Sprintf("%s.%d.enc.jpg", key, time.Now().UnixNano()))
	defer os.Remove(tmpDest)

	written, _, err := CompressImageToJPEG(srcPath, tmpDest, quality, maxEdge)
	if err != nil {
		return "", 0, fmt.Errorf("compress local preview: %w", err)
	}
	if err := os.Chmod(tmpDest, 0o600); err != nil {
		return "", 0, err
	}
	if err := os.Rename(tmpDest, finalPath); err != nil {
		return "", 0, fmt.Errorf("commit local preview: %w", err)
	}
	return finalPath, written, nil
}

// CloudThumbCacheStats returns the file count and total disk bytes of cached cloud previews.
func CloudThumbCacheStats() (count int, totalBytes int64) {
	dir, err := cloudThumbCacheDir()
	if err != nil || dir == "" {
		return 0, 0
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, 0
	}
	for _, ent := range entries {
		if ent.IsDir() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(ent.Name()))
		if ext != ".jpg" && ext != ".webp" {
			continue
		}
		if strings.Contains(ent.Name(), ".tmp") || strings.Contains(ent.Name(), ".enc.") {
			continue
		}
		if info, err := ent.Info(); err == nil && info.Mode().IsRegular() {
			count++
			totalBytes += info.Size()
		}
	}
	return count, totalBytes
}

// EvictCloudThumbCacheToLimit removes oldest cached cloud previews (by mtime) until totalBytes <= maxBytes.
func EvictCloudThumbCacheToLimit(maxBytes int64) error {
	if maxBytes < 0 {
		return nil
	}
	dir, err := cloudThumbCacheDir()
	if err != nil || dir == "" {
		return err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	type cacheFile struct {
		path    string
		size    int64
		modTime time.Time
	}
	var files []cacheFile
	var total int64
	for _, ent := range entries {
		if ent.IsDir() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(ent.Name()))
		if ext != ".jpg" && ext != ".webp" {
			continue
		}
		if strings.Contains(ent.Name(), ".tmp") || strings.Contains(ent.Name(), ".enc.") {
			continue
		}
		info, iErr := ent.Info()
		if iErr != nil || !info.Mode().IsRegular() {
			continue
		}
		files = append(files, cacheFile{
			path:    filepath.Join(dir, ent.Name()),
			size:    info.Size(),
			modTime: info.ModTime(),
		})
		total += info.Size()
	}
	if total <= maxBytes {
		return nil
	}
	sort.Slice(files, func(i, j int) bool {
		if !files[i].modTime.Equal(files[j].modTime) {
			return files[i].modTime.Before(files[j].modTime)
		}
		return files[i].path < files[j].path
	})
	for _, f := range files {
		if total <= maxBytes {
			break
		}
		if err := os.Remove(f.path); err == nil || os.IsNotExist(err) {
			total -= f.size
		}
	}
	return nil
}
