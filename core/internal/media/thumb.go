package media

import (
	"context"
	cryptosha256 "crypto/sha256"
	"encoding/hex"
	"fmt"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

var (
	videoThumbSem   = make(chan struct{}, 4)
	videoThumbLocks sync.Map // map[string]*sync.Mutex
)

// IsVideoExt reports whether ext (case-insensitive, e.g. ".mp4") is a supported video extension.
func IsVideoExt(ext string) bool {
	switch strings.ToLower(strings.TrimSpace(ext)) {
	case ".mp4", ".mov", ".m4v", ".webm", ".mkv", ".avi", ".wmv", ".3gp", ".mts", ".m2ts", ".insv":
		return true
	default:
		return false
	}
}

// VideoContentType returns the HTTP Content-Type MIME string for a video file path.
func VideoContentType(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".mp4", ".m4v", ".insv":
		return "video/mp4"
	case ".mov":
		return "video/quicktime"
	case ".webm":
		return "video/webm"
	case ".mkv":
		return "video/x-matroska"
	case ".wmv":
		return "video/x-ms-wmv"
	case ".avi":
		return "video/x-msvideo"
	case ".3gp":
		return "video/3gpp"
	case ".mts", ".m2ts":
		return "video/mp2t"
	default:
		return "application/octet-stream"
	}
}

// ResolveDisplayMedia returns a browser-renderable file path and MIME type for a local media replica.
// On macOS, Apple HEIC/HEIF/TIFF/RAW files are lazily rendered once to a cached JPEG via built-in `sips`.
// Video files lazily extract a cached JPEG poster frame via `ffmpeg` (or macOS `qlmanage` + `sips` fallback).
func ResolveDisplayMedia(uri, sha256 string) (servePath string, contentType string, err error) {
	return ResolveDisplayMediaContext(context.Background(), uri, sha256)
}

func ResolveDisplayMediaContext(ctx context.Context, uri, sha256 string) (servePath string, contentType string, err error) {
	if err := ctx.Err(); err != nil {
		return "", "", err
	}
	if uri == "" || strings.Contains(uri, "://") {
		return "", "", fmt.Errorf("non-local media uri")
	}
	ext := strings.ToLower(filepath.Ext(uri))
	if IsVideoExt(ext) {
		return resolveVideoPoster(ctx, uri, sha256)
	}
	switch ext {
	case ".insp":
		// Insta360 stills can carry a JPEG image plus vendor metadata.
		// Only expose the image when the header actually decodes.
		f, err := os.Open(uri)
		if err != nil {
			return "", "", err
		}
		defer f.Close()
		if _, err := jpeg.DecodeConfig(f); err != nil {
			return "", "", fmt.Errorf("unsupported INSP image: %w", err)
		}
		return uri, "image/jpeg", nil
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
		cmd := exec.CommandContext(ctx, "sips", "-s", "format", "jpeg", "-s", "formatOptions", "82", "-Z", "960", uri, "--out", tmpPath)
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

func resolveVideoPoster(ctx context.Context, uri, sha256Hash string) (string, string, error) {
	st, statErr := os.Stat(uri)
	if statErr != nil {
		return "", "", fmt.Errorf("stat video: %w", statErr)
	}
	if st.IsDir() {
		return "", "", fmt.Errorf("video path is a directory")
	}

	home, hErr := os.UserHomeDir()
	if hErr != nil || home == "" {
		return "", "", fmt.Errorf("resolve home dir: %w", hErr)
	}
	cacheDir := filepath.Join(home, ".homeroll", "cache", "thumbs")
	if mkErr := os.MkdirAll(cacheDir, 0o755); mkErr != nil {
		return "", "", mkErr
	}

	key := strings.TrimSpace(sha256Hash)
	if key == "" {
		sum := cryptosha256.Sum256([]byte(uri))
		key = hex.EncodeToString(sum[:])
	}
	outPath := filepath.Join(cacheDir, key+"_vid.jpg")
	if cst, sErr := os.Stat(outPath); sErr == nil && cst.Size() > 0 {
		return outPath, "image/jpeg", nil
	}

	muVal, _ := videoThumbLocks.LoadOrStore(outPath, &sync.Mutex{})
	mu := muVal.(*sync.Mutex)
	mu.Lock()
	defer mu.Unlock()

	if cst, sErr := os.Stat(outPath); sErr == nil && cst.Size() > 0 {
		return outPath, "image/jpeg", nil
	}

	select {
	case videoThumbSem <- struct{}{}:
	case <-ctx.Done():
		return "", "", ctx.Err()
	}
	defer func() { <-videoThumbSem }()

	tmpPath := outPath + ".tmp.jpg"
	_ = os.Remove(tmpPath)

	var lastErr error
	if ffmpegBin := resolveFFmpegPath(); ffmpegBin != "" {
		if err := extractVideoPosterFFmpeg(ctx, ffmpegBin, uri, tmpPath, "00:00:00.5"); err == nil {
			lastErr = nil
		} else {
			lastErr = err
			_ = os.Remove(tmpPath)
			if retryErr := extractVideoPosterFFmpeg(ctx, ffmpegBin, uri, tmpPath, "0"); retryErr == nil {
				lastErr = nil
			} else {
				lastErr = retryErr
				_ = os.Remove(tmpPath)
			}
		}
	} else {
		lastErr = fmt.Errorf("ffmpeg not found in PATH")
	}

	if ctx.Err() == nil && lastErr != nil && runtime.GOOS == "darwin" {
		_ = os.Remove(tmpPath)
		if qlErr := extractVideoPosterQLManage(ctx, cacheDir, uri, tmpPath); qlErr == nil {
			lastErr = nil
		} else {
			lastErr = fmt.Errorf("%v; qlmanage fallback failed: %w", lastErr, qlErr)
			_ = os.Remove(tmpPath)
		}
	}

	if lastErr != nil {
		_ = os.Remove(tmpPath)
		return "", "", fmt.Errorf("extract video poster failed: %w", lastErr)
	}
	if !isValidJPEGFile(tmpPath) {
		_ = os.Remove(tmpPath)
		return "", "", fmt.Errorf("extract video poster produced empty or invalid jpeg")
	}

	_ = os.Remove(outPath)
	if renErr := os.Rename(tmpPath, outPath); renErr != nil {
		_ = os.Remove(tmpPath)
		return "", "", renErr
	}
	return outPath, "image/jpeg", nil
}

func resolveFFmpegPath() string {
	if p, err := exec.LookPath("ffmpeg"); err == nil && p != "" {
		return p
	}
	for _, candidate := range []string{"/opt/homebrew/bin/ffmpeg", "/usr/local/bin/ffmpeg"} {
		if st, err := os.Stat(candidate); err == nil && !st.IsDir() {
			return candidate
		}
	}
	return ""
}

func extractVideoPosterFFmpeg(parent context.Context, ffmpegBin, srcPath, dstPath, seek string) error {
	ctx, cancel := context.WithTimeout(parent, 8*time.Second)
	defer cancel()

	cmd := exec.CommandContext(
		ctx,
		ffmpegBin,
		"-hide_banner",
		"-loglevel", "error",
		"-ss", seek,
		"-i", srcPath,
		"-frames:v", "1",
		"-vf", "scale='min(960,iw)':-2",
		"-q:v", "4",
		"-y", dstPath,
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		_ = os.Remove(dstPath)
		return fmt.Errorf("ffmpeg (%s) failed: %v (%s)", seek, err, strings.TrimSpace(string(out)))
	}
	if !isValidJPEGFile(dstPath) {
		_ = os.Remove(dstPath)
		return fmt.Errorf("ffmpeg (%s) produced empty or invalid output", seek)
	}
	return nil
}

func extractVideoPosterQLManage(parent context.Context, cacheDir, srcPath, dstPath string) error {
	tmpDir, err := os.MkdirTemp(cacheDir, "ql-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpDir)

	ctx, cancel := context.WithTimeout(parent, 8*time.Second)
	defer cancel()

	qlOut, qlErr := exec.CommandContext(ctx, "qlmanage", "-t", "-s", "960", "-o", tmpDir, srcPath).CombinedOutput()
	if qlErr != nil {
		return fmt.Errorf("qlmanage failed: %v (%s)", qlErr, strings.TrimSpace(string(qlOut)))
	}

	entries, err := os.ReadDir(tmpDir)
	if err != nil {
		return err
	}
	var pngPath string
	for _, ent := range entries {
		if ent.IsDir() {
			continue
		}
		if strings.EqualFold(filepath.Ext(ent.Name()), ".png") {
			candidate := filepath.Join(tmpDir, ent.Name())
			if st, sErr := os.Stat(candidate); sErr == nil && st.Size() > 0 {
				pngPath = candidate
				break
			}
		}
	}
	if pngPath == "" {
		return fmt.Errorf("qlmanage produced no png thumbnail")
	}

	sipsCtx, sipsCancel := context.WithTimeout(parent, 8*time.Second)
	defer sipsCancel()
	sipsOut, sipsErr := exec.CommandContext(
		sipsCtx,
		"sips", "-s", "format", "jpeg", "-s", "formatOptions", "82", pngPath, "--out", dstPath,
	).CombinedOutput()
	if sipsErr != nil {
		_ = os.Remove(dstPath)
		return fmt.Errorf("sips convert failed: %v (%s)", sipsErr, strings.TrimSpace(string(sipsOut)))
	}
	if !isValidJPEGFile(dstPath) {
		_ = os.Remove(dstPath)
		return fmt.Errorf("sips produced empty or invalid jpeg")
	}
	return nil
}

func isValidJPEGFile(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.IsDir() || st.Size() < 4 {
		return false
	}
	var hdr [3]byte
	n, err := f.Read(hdr[:])
	return err == nil && n == 3 && hdr[0] == 0xFF && hdr[1] == 0xD8 && hdr[2] == 0xFF
}
