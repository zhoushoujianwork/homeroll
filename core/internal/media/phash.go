package media

import (
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"math/bits"
	"os"
	"strconv"
)

// ImageFingerprint holds perceptual dHash and dimensions extracted without CGO.
type ImageFingerprint struct {
	PerceptualHash string
	Width          int
	Height         int
}

// ComputeImageFingerprint decodes JPEG/PNG/GIF and computes a 64-bit horizontal dHash (9x8 grayscale grid).
// Non-decodable formats (e.g. RAW/HEIC/video without external decoder) return zero value without error.
func ComputeImageFingerprint(path string) (ImageFingerprint, error) {
	f, err := os.Open(path)
	if err != nil {
		return ImageFingerprint{}, err
	}
	defer f.Close()

	img, _, err := image.Decode(f)
	if err != nil {
		return ImageFingerprint{}, err
	}
	return FingerprintFromImage(img), nil
}

// FingerprintFromImage computes dimensions and 64-bit dHash from an in-memory image.Image.
func FingerprintFromImage(img image.Image) ImageFingerprint {
	b := img.Bounds()
	w := b.Dx()
	h := b.Dy()
	if w <= 0 || h <= 0 {
		return ImageFingerprint{}
	}

	const cols = 9
	const rows = 8
	var grid [rows][cols]uint64

	// Area-averaged downsampling onto a 9x8 luma grid for compression & resize robustness.
	for gy := 0; gy < rows; gy++ {
		y0 := b.Min.Y + (gy*h)/rows
		y1 := b.Min.Y + ((gy+1)*h)/rows
		if y1 <= y0 {
			y1 = y0 + 1
		}
		for gx := 0; gx < cols; gx++ {
			x0 := b.Min.X + (gx*w)/cols
			x1 := b.Min.X + ((gx+1)*w)/cols
			if x1 <= x0 {
				x1 = x0 + 1
			}
			var sum uint64
			var cnt uint64
			for y := y0; y < y1 && y < b.Max.Y; y++ {
				for x := x0; x < x1 && x < b.Max.X; x++ {
					r, g, bl, _ := img.At(x, y).RGBA()
					// Standard Rec.601 luma in 16-bit space
					luma := (299*uint64(r) + 587*uint64(g) + 114*uint64(bl)) / 1000
					sum += luma
					cnt++
				}
			}
			if cnt > 0 {
				grid[gy][gx] = sum / cnt
			}
		}
	}

	var hash uint64
	var bit uint
	for gy := 0; gy < rows; gy++ {
		for gx := 0; gx < cols-1; gx++ {
			if grid[gy][gx] > grid[gy][gx+1] {
				hash |= 1 << bit
			}
			bit++
		}
	}

	return ImageFingerprint{
		PerceptualHash: fmt.Sprintf("%016x", hash),
		Width:          w,
		Height:         h,
	}
}

// HammingDistanceHex returns the bit difference between two 16-char hex 64-bit dHashes.
func HammingDistanceHex(a, b string) (int, error) {
	if len(a) != 16 || len(b) != 16 {
		return 64, fmt.Errorf("invalid perceptual hash length")
	}
	ua, err := strconv.ParseUint(a, 16, 64)
	if err != nil {
		return 64, err
	}
	ub, err := strconv.ParseUint(b, 16, 64)
	if err != nil {
		return 64, err
	}
	return bits.OnesCount64(ua ^ ub), nil
}
