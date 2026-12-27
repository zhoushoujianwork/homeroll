package media

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// ResolveDisplayMedia returns a browser-renderable file path and MIME type for a local media replica.
// On macOS, Apple HEIC/HEIF/TIFF/RAW files are lazily rendered once to a cached JPEG via built-in `sips`.
func ResolveDisplayMedia(uri, sha256 string) (servePath string, contentType string, err error) {
	if uri == "" || strings.Contains(uri, "://") {
		return "", "", fmt.Errorf("non-local media uri")
	}
	ext := strings.ToLower(filepath.Ext(uri))
	switch ext {
	case ".jpg", ".jpeg":
		return uri, "image/jpeg", nil
	case ".png":
		return uri, "image/png", nil
	case ".gif":
		return uri, "image/gif", nil
	case ".webp":
		return uri, "image/webp", nil
	case ".bmp":
		return uri, "image/bmp", nil
	case ".heic", ".heif", ".tif", ".tiff", ".dng", ".cr2", ".cr3", ".nef", ".arw", ".raf", ".orf", ".rw2":
		if runtime.GOOS != "darwin" {
			return "", "", fmt.Errorf("thumbnail conversion for %s requires macOS sips", ext)
		}
		home, hErr := os.UserHomeDir()
		if hErr != nil || home == "" {
			return "", "", fmt.Errorf("resolve home dir: %w", hErr)
		}
		cacheDir := filepath.Join(home, ".homeroll", "cache", "thumbs")
		if mkErr := os.MkdirAll(cacheDir, 0o755); mkErr != nil {
			return "", "", mkErr
		}
		key := sha256
		if key == "" {
			key = fmt.Sprintf("path_%x", len(uri))
		}
		outPath := filepath.Join(cacheDir, key+".jpg")
		if st, sErr := os.Stat(outPath); sErr == nil && st.Size() > 0 {
			return outPath, "image/jpeg", nil
		}
		tmpPath := outPath + ".tmp.jpg"
		cmd := exec.Command("sips", "-s", "format", "jpeg", "-s", "formatOptions", "82", "-Z", "960", uri, "--out", tmpPath)
		if out, runErr := cmd.CombinedOutput(); runErr != nil {
			_ = os.Remove(tmpPath)
			return "", "", fmt.Errorf("sips convert failed: %v (%s)", runErr, strings.TrimSpace(string(out)))
		}
		if renErr := os.Rename(tmpPath, outPath); renErr != nil {
			_ = os.Remove(tmpPath)
			return "", "", renErr
		}
		return outPath, "image/jpeg", nil
	default:
		return "", "", fmt.Errorf("unsupported preview extension: %s", ext)
	}
}
