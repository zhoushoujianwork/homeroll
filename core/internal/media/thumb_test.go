package media

import (
	"bytes"
	"image"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestIsVideoExt(t *testing.T) {
	supported := []string{
		".mp4", ".mov", ".m4v", ".webm", ".mkv", ".avi", ".3gp", ".mts", ".m2ts", ".insv",
		".WMV", ".MP4", ".MOV", " .MkV ",
	}
	for _, ext := range supported {
		if !IsVideoExt(ext) {
			t.Errorf("IsVideoExt(%q) = false, want true", ext)
		}
	}

	unsupported := []string{"", ".jpg", ".jpeg", ".png", ".heic", ".gif", ".txt", "mp4", ".insp"}
	for _, ext := range unsupported {
		if IsVideoExt(ext) {
			t.Errorf("IsVideoExt(%q) = true, want false", ext)
		}
	}
}

func TestVideoContentType(t *testing.T) {
	cases := map[string]string{
		"clip.mp4":     "video/mp4",
		"CLIP.M4V":     "video/mp4",
		"/a/b/VID.MOV": "video/quicktime",
		"demo.webm":    "video/webm",
		"movie.mkv":    "video/x-matroska",
		"old.avi":      "video/x-msvideo",
		"phone.3gp":    "video/3gpp",
		"cam.WMV":      "video/x-ms-wmv",
		"cam.mts":      "video/mp2t",
		"cam2.m2ts":    "video/mp2t",
		"pano360.insv": "video/mp4",
		"unknown.bin":  "application/octet-stream",
		"noext":        "application/octet-stream",
	}
	for p, want := range cases {
		if got := VideoContentType(p); got != want {
			t.Errorf("VideoContentType(%q) = %q, want %q", p, got, want)
		}
	}
}

func TestResolveDisplayMediaImageBasics(t *testing.T) {
	if _, _, err := ResolveDisplayMedia("apple-photos://abc", ""); err == nil {
		t.Fatalf("expected error for non-local URI")
	}
	if _, _, err := ResolveDisplayMedia("/tmp/sample.xyz", ""); err == nil {
		t.Fatalf("expected error for unsupported extension")
	}
	p, ct, err := ResolveDisplayMedia("/tmp/photo.JPG", "")
	if err != nil || p != "/tmp/photo.JPG" || ct != "image/jpeg" {
		t.Fatalf("unexpected jpeg resolve: path=%q ct=%q err=%v", p, ct, err)
	}
}

func TestResolveDisplayMediaVideoPoster(t *testing.T) {
	ffmpegBin := resolveFFmpegPath()
	if ffmpegBin == "" {
		t.Skip("ffmpeg not available in test environment")
	}

	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	t.Setenv("USERPROFILE", homeDir)

	mediaDir := t.TempDir()
	normalMP4 := filepath.Join(mediaDir, "test_1s.mp4")
	shortMP4 := filepath.Join(mediaDir, "test_short.mp4")

	// Generate a tiny 1-second test mp4 (160x120 solid color)
	cmd := exec.Command(
		ffmpegBin, "-hide_banner", "-loglevel", "error",
		"-f", "lavfi", "-i", "color=c=blue:s=160x120:d=1",
		"-c:v", "mpeg4", "-pix_fmt", "yuv420p", "-y", normalMP4,
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("generate 1s test mp4 failed: %v (%s)", err, string(out))
	}

	// Generate a very short 0.2s test mp4 to exercise the -ss 0 fallback
	cmdShort := exec.Command(
		ffmpegBin, "-hide_banner", "-loglevel", "error",
		"-f", "lavfi", "-i", "color=c=red:s=160x120:d=0.2",
		"-c:v", "mpeg4", "-pix_fmt", "yuv420p", "-y", shortMP4,
	)
	if out, err := cmdShort.CombinedOutput(); err != nil {
		t.Fatalf("generate 0.2s test mp4 failed: %v (%s)", err, string(out))
	}

	// 1. Extract poster with explicit sha256
	posterPath, contentType, err := ResolveDisplayMedia(normalMP4, "deadbeef1234")
	if err != nil {
		t.Fatalf("ResolveDisplayMedia(normalMP4) failed: %v", err)
	}
	if contentType != "image/jpeg" {
		t.Fatalf("contentType = %q, want image/jpeg", contentType)
	}
	wantSuffix := filepath.Join(".homeroll", "cache", "thumbs", "deadbeef1234_vid.jpg")
	if !strings.HasSuffix(posterPath, wantSuffix) {
		t.Fatalf("posterPath = %q, expected suffix %q", posterPath, wantSuffix)
	}
	raw, err := os.ReadFile(posterPath)
	if err != nil {
		t.Fatalf("read poster: %v", err)
	}
	if len(raw) < 3 || !bytes.Equal(raw[:3], []byte{0xFF, 0xD8, 0xFF}) {
		t.Fatalf("poster is not a valid JPEG (len=%d, hdr=%x)", len(raw), raw[:min(3, len(raw))])
	}

	// 2. Verify cache hit on second call (mtime must remain identical)
	st1, err := os.Stat(posterPath)
	if err != nil {
		t.Fatal(err)
	}
	posterPath2, contentType2, err := ResolveDisplayMedia(normalMP4, "deadbeef1234")
	if err != nil || posterPath2 != posterPath || contentType2 != "image/jpeg" {
		t.Fatalf("cached ResolveDisplayMedia failed: path=%q ct=%q err=%v", posterPath2, contentType2, err)
	}
	st2, err := os.Stat(posterPath2)
	if err != nil {
		t.Fatal(err)
	}
	if !st1.ModTime().Equal(st2.ModTime()) {
		t.Fatalf("expected cache hit without regenerating poster")
	}

	// 3. Extract poster for very short video with empty sha256 (deterministic URI hash + -ss 0 retry)
	shortPoster, shortCT, err := ResolveDisplayMedia(shortMP4, "")
	if err != nil {
		t.Fatalf("ResolveDisplayMedia(shortMP4) failed: %v", err)
	}
	if shortCT != "image/jpeg" || !strings.HasSuffix(shortPoster, "_vid.jpg") {
		t.Fatalf("unexpected short poster: path=%q ct=%q", shortPoster, shortCT)
	}
	shortRaw, err := os.ReadFile(shortPoster)
	if err != nil || len(shortRaw) < 3 || !bytes.Equal(shortRaw[:3], []byte{0xFF, 0xD8, 0xFF}) {
		t.Fatalf("short poster invalid JPEG: err=%v len=%d", err, len(shortRaw))
	}

	// 4. Verify concurrent requests for the same uncached video succeed cleanly
	var wg sync.WaitGroup
	errs := make(chan error, 6)
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p, ct, e := ResolveDisplayMedia(normalMP4, "concurrentkey999")
			if e != nil {
				errs <- e
				return
			}
			if ct != "image/jpeg" || !isValidJPEGFile(p) {
				errs <- os.ErrInvalid
			}
		}()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Fatalf("concurrent ResolveDisplayMedia failed: %v", e)
	}
}

func TestINSPStill(t *testing.T) {
	file := filepath.Join(t.TempDir(), "pano.INSP")
	if err := os.WriteFile(file, []byte("unknown"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ResolveDisplayMedia(file, ""); err == nil {
		t.Fatal("invalid INSP served as JPEG")
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewGray(image.Rect(0, 0, 16, 8)), nil); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	if p, m, err := ResolveDisplayMedia(file, ""); err != nil || p != file || m != "image/jpeg" {
		t.Fatalf("%q %q %v", p, m, err)
	}
}
