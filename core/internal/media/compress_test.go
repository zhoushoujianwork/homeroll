package media_test

import (
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/zhoushoujianwork/rollmori/core/internal/media"
)

func TestCompressImageToJPEGDownscaleFlattenAndShrink(t *testing.T) {
	tmp := t.TempDir()
	srcPath := filepath.Join(tmp, "Screenshot_20260401_120000.png")
	dstPath := filepath.Join(tmp, "out", "Screenshot_20260401_120000.jpg")

	// Create a realistic 2400x1400 Retina PNG screenshot with textured photo wallpaper, UI cards, and transparent corners.
	img := image.NewNRGBA(image.Rect(0, 0, 2400, 1400))
	var seed uint32 = 0x12345678
	nextNoise := func() uint8 {
		seed ^= seed << 13
		seed ^= seed >> 17
		seed ^= seed << 5
		return uint8(seed & 0x1f)
	}
	for y := 0; y < 1400; y++ {
		for x := 0; x < 2400; x++ {
			if x < 64 && y < 64 {
				// Fully transparent corner (must flatten to white, not black)
				img.SetNRGBA(x, y, color.NRGBA{R: 0, G: 0, B: 0, A: 0})
				continue
			}
			n := nextNoise()
			r := uint8(((x*180)/2400 + int(n)) & 0xff)
			g := uint8(((y*170)/1400 + int(n>>1)) & 0xff)
			b := uint8((((x+y)*110)/3800 + int(n)) & 0xff)
			if y%160 < 12 || x%240 < 10 {
				r, g, b = 36+n/2, 52+n/2, 78+n/2
			}
			img.SetNRGBA(x, y, color.NRGBA{R: r, G: g, B: b, A: 255})
		}
	}

	f, err := os.Create(srcPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	_ = f.Close()

	srcInfo, err := os.Stat(srcPath)
	if err != nil {
		t.Fatal(err)
	}

	written, compressed, err := media.CompressImageToJPEG(srcPath, dstPath, 78, 1920)
	if err != nil {
		t.Fatalf("CompressImageToJPEG failed: %v", err)
	}
	if !compressed {
		t.Fatalf("expected PNG screenshot to be compressed")
	}
	if written <= 0 || written >= srcInfo.Size() {
		t.Fatalf("expected compressed JPEG (%d bytes) to be strictly smaller than source PNG (%d bytes)", written, srcInfo.Size())
	}

	// Verify output is a valid JPEG downscaled proportionally to 1920x1120
	outF, err := os.Open(dstPath)
	if err != nil {
		t.Fatal(err)
	}
	defer outF.Close()

	decoded, format, err := image.Decode(outF)
	if err != nil {
		t.Fatalf("decode compressed output: %v", err)
	}
	if format != "jpeg" {
		t.Fatalf("expected jpeg format, got %s", format)
	}
	bounds := decoded.Bounds()
	if bounds.Dx() != 1920 || bounds.Dy() != 1120 {
		t.Fatalf("expected downscaled dimensions 1920x1120, got %dx%d", bounds.Dx(), bounds.Dy())
	}

	// Verify transparent top-left corner flattened onto white (high R,G,B) rather than black
	r, g, b, _ := decoded.At(8, 8).RGBA()
	if (r>>8) < 230 || (g>>8) < 230 || (b>>8) < 230 {
		t.Fatalf("expected transparent corner to flatten to white, got RGB(%d,%d,%d)", r>>8, g>>8, b>>8)
	}
}

func TestCompressImageToJPEGNeverBloatSafeguard(t *testing.T) {
	tmp := t.TempDir()
	srcPath := filepath.Join(tmp, "already_small.jpg")
	dstPath := filepath.Join(tmp, "out", "already_small.jpg")

	img := image.NewRGBA(image.Rect(0, 0, 320, 240))
	for y := 0; y < 240; y++ {
		for x := 0; x < 320; x++ {
			img.SetRGBA(x, y, color.RGBA{
				R: uint8((x * 7) % 256),
				G: uint8((y * 11) % 256),
				B: uint8(((x ^ y) * 5) % 256),
				A: 255,
			})
		}
	}
	f, err := os.Create(srcPath)
	if err != nil {
		t.Fatal(err)
	}
	// Encode at low quality so re-encoding at quality=95 without resizing would bloat the file.
	if err := jpeg.Encode(f, img, &jpeg.Options{Quality: 45}); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	_ = f.Close()

	srcInfo, _ := os.Stat(srcPath)
	written, compressed, err := media.CompressImageToJPEG(srcPath, dstPath, 95, 0)
	if err != nil {
		t.Fatalf("CompressImageToJPEG failed: %v", err)
	}
	if compressed {
		t.Fatalf("expected never-bloat safeguard to keep original JPEG (compressed=false)")
	}
	if written != srcInfo.Size() {
		t.Fatalf("expected original size %d, got %d", srcInfo.Size(), written)
	}
}
