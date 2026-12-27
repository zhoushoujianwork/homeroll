package media

import (
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func makeSyntheticScene(w, h int, shift uint8) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			// Asymmetric sky/mountain/foreground gradient so dHash carries strong structure.
			r := uint8((x*200)/w) + shift
			g := uint8((y*180)/h)
			b := uint8(((w - x) * 160) / w)
			if y > h/2 && x > w/3 && x < (2*w)/3 {
				r, g, b = 40+shift, 90, 50
			}
			img.SetRGBA(x, y, color.RGBA{R: r, G: g, B: b, A: 255})
		}
	}
	return img
}

func TestPerceptualHashMatchesOriginalAndCompressedResizedCopy(t *testing.T) {
	tmp := t.TempDir()
	hiPath := filepath.Join(tmp, "original_hi.png")
	loPath := filepath.Join(tmp, "yike_compressed.jpg")
	diffPath := filepath.Join(tmp, "different.png")

	f1, _ := os.Create(hiPath)
	_ = png.Encode(f1, makeSyntheticScene(640, 480, 0))
	_ = f1.Close()

	// Downscaled + JPEG quality=45 (simulating YiKe / WeChat compressed duplicate)
	f2, _ := os.Create(loPath)
	_ = jpeg.Encode(f2, makeSyntheticScene(240, 180, 2), &jpeg.Options{Quality: 45})
	_ = f2.Close()

	// Completely inverted scene
	diffImg := image.NewRGBA(image.Rect(0, 0, 320, 240))
	for y := 0; y < 240; y++ {
		for x := 0; x < 320; x++ {
			val := uint8(((320 - x) * 255) / 320)
			if y%40 < 20 {
				val = 255 - val
			}
			diffImg.SetRGBA(x, y, color.RGBA{R: val, G: val, B: val, A: 255})
		}
	}
	f3, _ := os.Create(diffPath)
	_ = png.Encode(f3, diffImg)
	_ = f3.Close()

	fpHi, err := ComputeImageFingerprint(hiPath)
	if err != nil {
		t.Fatalf("hi fp: %v", err)
	}
	fpLo, err := ComputeImageFingerprint(loPath)
	if err != nil {
		t.Fatalf("lo fp: %v", err)
	}
	fpDiff, err := ComputeImageFingerprint(diffPath)
	if err != nil {
		t.Fatalf("diff fp: %v", err)
	}

	if fpHi.Width != 640 || fpHi.Height != 480 || fpLo.Width != 240 || fpLo.Height != 180 {
		t.Fatalf("unexpected dimensions: hi=%+v lo=%+v", fpHi, fpLo)
	}

	distSame, err := HammingDistanceHex(fpHi.PerceptualHash, fpLo.PerceptualHash)
	if err != nil {
		t.Fatal(err)
	}
	if distSame > 6 {
		t.Fatalf("expected compressed/resized duplicate distance <= 6, got %d (hi=%s lo=%s)", distSame, fpHi.PerceptualHash, fpLo.PerceptualHash)
	}

	distDiff, err := HammingDistanceHex(fpHi.PerceptualHash, fpDiff.PerceptualHash)
	if err != nil {
		t.Fatal(err)
	}
	if distDiff <= distSame {
		t.Fatalf("expected unrelated image distance (%d) > duplicate distance (%d)", distDiff, distSame)
	}
}
