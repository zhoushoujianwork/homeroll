package media_test

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/media"
)

func makeTestPNG(t *testing.T, path string, w, h int) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: uint8((x * 255) / max(1, w)), G: uint8((y * 255) / max(1, h)), B: 120, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestCloudPreviewCachePathValidationAndSaveFind(t *testing.T) {
	cacheDir := t.TempDir()
	restore := media.SetCloudThumbCacheDirForTest(cacheDir)
	defer restore()

	// Path traversal and non-hex keys must be rejected.
	for _, bad := range []string{"", "../etc/passwd", "a/b", "abc.jpg", "ZZZZ1234", strings.Repeat("a", 129)} {
		if got := media.CloudThumbPath(bad); got != "" {
			t.Errorf("expected empty path for invalid key %q, got %q", bad, got)
		}
		if _, err := media.SaveCachedCloudPreview(bad, []byte("x"), ".jpg"); err == nil {
			t.Errorf("expected SaveCachedCloudPreview to reject %q", bad)
		}
	}

	sha := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	if media.HasCachedCloudPreview(sha) {
		t.Fatalf("expected HasCachedCloudPreview=false initially")
	}

	jpgPath, err := media.SaveCachedCloudPreview(sha, []byte{0xff, 0xd8, 0xff, 0xd9}, ".jpg")
	if err != nil {
		t.Fatalf("SaveCachedCloudPreview jpg: %v", err)
	}
	if got, ct, ok := media.FindCachedCloudPreview(sha); !ok || got != jpgPath || ct != "image/jpeg" {
		t.Fatalf("FindCachedCloudPreview jpg mismatch: got=%q ct=%q ok=%v", got, ct, ok)
	}
	if !media.HasCachedCloudPreview(sha) {
		t.Fatalf("expected HasCachedCloudPreview=true after save")
	}

	// .webp takes precedence over .jpg when both exist.
	webpPath, err := media.SaveCachedCloudPreview(sha, []byte("RIFFxxxxWEBP"), "webp")
	if err != nil {
		t.Fatalf("SaveCachedCloudPreview webp: %v", err)
	}
	if got, ct, ok := media.FindCachedCloudPreview(sha); !ok || got != webpPath || ct != "image/webp" {
		t.Fatalf("expected .webp precedence, got=%q ct=%q ok=%v", got, ct, ok)
	}
}

func TestEnsureLocalPreviewForFileAndLRUEviction(t *testing.T) {
	cacheDir := t.TempDir()
	restore := media.SetCloudThumbCacheDirForTest(cacheDir)
	defer restore()

	srcDir := t.TempDir()
	srcPNG := filepath.Join(srcDir, "IMG_0001.png")
	makeTestPNG(t, srcPNG, 1200, 800)

	sha1 := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	thumbPath, size1, err := media.EnsureLocalPreviewForFile(context.Background(), srcPNG, sha1, 480, 75)
	if err != nil {
		t.Fatalf("EnsureLocalPreviewForFile: %v", err)
	}
	if size1 <= 0 || !strings.HasSuffix(thumbPath, sha1+".jpg") {
		t.Fatalf("unexpected thumb result: path=%q size=%d", thumbPath, size1)
	}
	f, err := os.Open(thumbPath)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := jpeg.DecodeConfig(f)
	f.Close()
	if err != nil {
		t.Fatalf("decode generated thumb jpeg: %v", err)
	}
	if cfg.Width != 480 || cfg.Height != 320 {
		t.Fatalf("expected 480x320 thumbnail, got %dx%d", cfg.Width, cfg.Height)
	}

	// Second call reuses existing cache immediately even if source file is removed.
	_ = os.Remove(srcPNG)
	thumbPath2, size2, err := media.EnsureLocalPreviewForFile(context.Background(), srcPNG, sha1, 480, 75)
	if err != nil || thumbPath2 != thumbPath || size2 != size1 {
		t.Fatalf("expected cache reuse, got path=%q size=%d err=%v", thumbPath2, size2, err)
	}

	// Save two more previews with controlled mtimes to verify LRU eviction.
	sha2 := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	sha3 := "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
	p2, err := media.SaveCachedCloudPreview(sha2, bytes.Repeat([]byte("b"), 4000), ".jpg")
	if err != nil {
		t.Fatal(err)
	}
	p3, err := media.SaveCachedCloudPreview(sha3, bytes.Repeat([]byte("c"), 4000), ".jpg")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	_ = os.Chtimes(thumbPath, now.Add(-3*time.Hour), now.Add(-3*time.Hour))
	_ = os.Chtimes(p2, now.Add(-2*time.Hour), now.Add(-2*time.Hour))
	_ = os.Chtimes(p3, now.Add(-1*time.Hour), now.Add(-1*time.Hour))

	cnt, total := media.CloudThumbCacheStats()
	if cnt != 3 || total != size1+8000 {
		t.Fatalf("unexpected cache stats: cnt=%d total=%d", cnt, total)
	}

	// Evict down to 5000 bytes -> oldest two (sha1, sha2) evicted, newest (sha3) preserved.
	if err := media.EvictCloudThumbCacheToLimit(5000); err != nil {
		t.Fatalf("EvictCloudThumbCacheToLimit: %v", err)
	}
	cnt, total = media.CloudThumbCacheStats()
	if cnt != 1 || total != 4000 {
		t.Fatalf("expected 1 file (4000 bytes) after LRU eviction, got cnt=%d total=%d", cnt, total)
	}
	if media.HasCachedCloudPreview(sha1) || media.HasCachedCloudPreview(sha2) || !media.HasCachedCloudPreview(sha3) {
		t.Fatalf("wrong files survived LRU eviction: sha1=%v sha2=%v sha3=%v",
			media.HasCachedCloudPreview(sha1), media.HasCachedCloudPreview(sha2), media.HasCachedCloudPreview(sha3))
	}
}
