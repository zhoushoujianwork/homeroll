package media

import (
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// CompressImageToJPEG compresses and optionally downscales an image to JPEG on disk atomically.
// Transparent images (e.g. PNG screenshots) are flattened onto an opaque white background.
// Includes a never-bloat safeguard: if the source is already JPEG and re-encoding is >= source size,
// the original file is copied verbatim and compressed=false is returned.
func CompressImageToJPEG(srcPath, dstPath string, quality int, maxEdge int) (writtenBytes int64, compressed bool, err error) {
	if quality <= 0 {
		quality = 78
	} else if quality < 55 {
		quality = 55
	} else if quality > 95 {
		quality = 95
	}

	srcInfo, err := os.Stat(srcPath)
	if err != nil {
		return 0, false, fmt.Errorf("stat source image: %w", err)
	}
	srcSize := srcInfo.Size()

	if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
		return 0, false, fmt.Errorf("create destination dir: %w", err)
	}

	ext := strings.ToLower(filepath.Ext(srcPath))
	if runtime.GOOS == "darwin" {
		switch ext {
		case ".heic", ".heif", ".tif", ".tiff", ".webp":
			return compressViaSips(srcPath, dstPath, quality, maxEdge)
		}
	}

	f, err := os.Open(srcPath)
	if err != nil {
		return 0, false, fmt.Errorf("open source image: %w", err)
	}
	srcImg, _, decErr := image.Decode(f)
	_ = f.Close()
	if decErr != nil {
		return 0, false, fmt.Errorf("decode image %s: %w", filepath.Base(srcPath), decErr)
	}

	opaque := flattenOntoWhite(srcImg)
	b := opaque.Bounds()
	srcW, srcH := b.Dx(), b.Dy()
	dstW, dstH := srcW, srcH
	if maxEdge > 0 && (srcW > maxEdge || srcH > maxEdge) {
		if srcW >= srcH {
			dstW = maxEdge
			dstH = int(math.Round(float64(srcH) * float64(maxEdge) / float64(srcW)))
			if dstH < 1 {
				dstH = 1
			}
		} else {
			dstH = maxEdge
			dstW = int(math.Round(float64(srcW) * float64(maxEdge) / float64(srcH)))
			if dstW < 1 {
				dstW = 1
			}
		}
	}

	outImg := opaque
	if dstW != srcW || dstH != srcH {
		outImg = resizeBilinearRGBA(opaque, dstW, dstH)
	}

	tmpPath := dstPath + ".homeroll.tmp"
	out, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return 0, false, fmt.Errorf("create temp jpeg: %w", err)
	}
	encErr := jpeg.Encode(out, outImg, &jpeg.Options{Quality: quality})
	closeErr := out.Close()
	if encErr != nil {
		_ = os.Remove(tmpPath)
		return 0, false, fmt.Errorf("encode jpeg: %w", encErr)
	}
	if closeErr != nil {
		_ = os.Remove(tmpPath)
		return 0, false, fmt.Errorf("close temp jpeg: %w", closeErr)
	}

	tmpInfo, err := os.Stat(tmpPath)
	if err != nil {
		_ = os.Remove(tmpPath)
		return 0, false, err
	}
	tmpSize := tmpInfo.Size()

	// Never-bloat safeguard for already-JPEG sources.
	if (ext == ".jpg" || ext == ".jpeg") && tmpSize >= srcSize {
		_ = os.Remove(tmpPath)
		n, copyErr := copyFileAtomicMedia(srcPath, dstPath)
		if copyErr != nil {
			return 0, false, copyErr
		}
		return n, false, nil
	}

	if err := os.Rename(tmpPath, dstPath); err != nil {
		_ = os.Remove(tmpPath)
		return 0, false, fmt.Errorf("commit compressed jpeg: %w", err)
	}
	return tmpSize, true, nil
}

func compressViaSips(srcPath, dstPath string, quality int, maxEdge int) (int64, bool, error) {
	tmpPath := dstPath + ".homeroll.tmp.jpg"
	args := []string{"-s", "format", "jpeg", "-s", "formatOptions", strconv.Itoa(quality)}

	if maxEdge > 0 {
		w, h := probeSipsDimensions(srcPath)
		if w > maxEdge || h > maxEdge || (w == 0 && h == 0) {
			args = append(args, "-Z", strconv.Itoa(maxEdge))
		}
	}
	args = append(args, srcPath, "--out", tmpPath)

	cmd := exec.Command("sips", args...)
	if out, err := cmd.CombinedOutput(); err != nil {
		_ = os.Remove(tmpPath)
		return 0, false, fmt.Errorf("sips compress failed: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	st, err := os.Stat(tmpPath)
	if err != nil {
		_ = os.Remove(tmpPath)
		return 0, false, err
	}
	if err := os.Rename(tmpPath, dstPath); err != nil {
		_ = os.Remove(tmpPath)
		return 0, false, err
	}
	return st.Size(), true, nil
}

func probeSipsDimensions(path string) (int, int) {
	out, err := exec.Command("sips", "-g", "pixelWidth", "-g", "pixelHeight", path).CombinedOutput()
	if err != nil {
		return 0, 0
	}
	var w, h int
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "pixelWidth:") {
			w, _ = strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(line, "pixelWidth:")))
		} else if strings.HasPrefix(line, "pixelHeight:") {
			h, _ = strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(line, "pixelHeight:")))
		}
	}
	return w, h
}

func flattenOntoWhite(src image.Image) *image.RGBA {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	dst := image.NewRGBA(image.Rect(0, 0, w, h))

	// Fast path for opaque *image.RGBA
	if rgba, ok := src.(*image.RGBA); ok {
		for y := 0; y < h; y++ {
			srcOff := (y+b.Min.Y-rgba.Rect.Min.Y)*rgba.Stride + (b.Min.X-rgba.Rect.Min.X)*4
			dstOff := y * dst.Stride
			for x := 0; x < w; x++ {
				sr := uint32(rgba.Pix[srcOff])
				sg := uint32(rgba.Pix[srcOff+1])
				sb := uint32(rgba.Pix[srcOff+2])
				sa := uint32(rgba.Pix[srcOff+3])
				if sa == 255 {
					dst.Pix[dstOff] = uint8(sr)
					dst.Pix[dstOff+1] = uint8(sg)
					dst.Pix[dstOff+2] = uint8(sb)
					dst.Pix[dstOff+3] = 255
				} else {
					// Premultiplied alpha over white (255,255,255)
					inv := 255 - sa
					r := sr + inv
					g := sg + inv
					bl := sb + inv
					if r > 255 {
						r = 255
					}
					if g > 255 {
						g = 255
					}
					if bl > 255 {
						bl = 255
					}
					dst.Pix[dstOff] = uint8(r)
					dst.Pix[dstOff+1] = uint8(g)
					dst.Pix[dstOff+2] = uint8(bl)
					dst.Pix[dstOff+3] = 255
				}
				srcOff += 4
				dstOff += 4
			}
		}
		return dst
	}

	for y := 0; y < h; y++ {
		dstOff := y * dst.Stride
		for x := 0; x < w; x++ {
			r16, g16, b16, a16 := src.At(b.Min.X+x, b.Min.Y+y).RGBA()
			if a16 == 0xffff {
				dst.Pix[dstOff] = uint8(r16 >> 8)
				dst.Pix[dstOff+1] = uint8(g16 >> 8)
				dst.Pix[dstOff+2] = uint8(b16 >> 8)
				dst.Pix[dstOff+3] = 255
			} else {
				inv := 0xffff - a16
				r := (r16 + inv) >> 8
				g := (g16 + inv) >> 8
				bl := (b16 + inv) >> 8
				if r > 255 {
					r = 255
				}
				if g > 255 {
					g = 255
				}
				if bl > 255 {
					bl = 255
				}
				dst.Pix[dstOff] = uint8(r)
				dst.Pix[dstOff+1] = uint8(g)
				dst.Pix[dstOff+2] = uint8(bl)
				dst.Pix[dstOff+3] = 255
			}
			dstOff += 4
		}
	}
	return dst
}

func resizeBilinearRGBA(src *image.RGBA, dstW, dstH int) *image.RGBA {
	srcB := src.Bounds()
	srcW, srcH := srcB.Dx(), srcB.Dy()
	dst := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
	if srcW <= 0 || srcH <= 0 || dstW <= 0 || dstH <= 0 {
		return dst
	}
	scaleX := float64(srcW) / float64(dstW)
	scaleY := float64(srcH) / float64(dstH)

	for dy := 0; dy < dstH; dy++ {
		sy := (float64(dy)+0.5)*scaleY - 0.5
		if sy < 0 {
			sy = 0
		}
		y0 := int(sy)
		y1 := y0 + 1
		if y0 >= srcH-1 {
			y0 = srcH - 1
			y1 = srcH - 1
		}
		fy := sy - float64(y0)
		if fy < 0 {
			fy = 0
		}
		wy0 := 1.0 - fy
		wy1 := fy

		row0 := y0 * src.Stride
		row1 := y1 * src.Stride
		dstOff := dy * dst.Stride

		for dx := 0; dx < dstW; dx++ {
			sx := (float64(dx)+0.5)*scaleX - 0.5
			if sx < 0 {
				sx = 0
			}
			x0 := int(sx)
			x1 := x0 + 1
			if x0 >= srcW-1 {
				x0 = srcW - 1
				x1 = srcW - 1
			}
			fx := sx - float64(x0)
			if fx < 0 {
				fx = 0
			}
			wx0 := 1.0 - fx
			wx1 := fx

			p00 := row0 + x0*4
			p10 := row0 + x1*4
			p01 := row1 + x0*4
			p11 := row1 + x1*4

			w00 := wx0 * wy0
			w10 := wx1 * wy0
			w01 := wx0 * wy1
			w11 := wx1 * wy1

			for c := 0; c < 3; c++ {
				v := float64(src.Pix[p00+c])*w00 +
					float64(src.Pix[p10+c])*w10 +
					float64(src.Pix[p01+c])*w01 +
					float64(src.Pix[p11+c])*w11
				if v < 0 {
					v = 0
				} else if v > 255 {
					v = 255
				}
				dst.Pix[dstOff+c] = uint8(math.Round(v))
			}
			dst.Pix[dstOff+3] = 255
			dstOff += 4
		}
	}
	return dst
}

func copyFileAtomicMedia(srcPath, dstPath string) (int64, error) {
	in, err := os.Open(srcPath)
	if err != nil {
		return 0, err
	}
	defer in.Close()

	tmpPath := dstPath + ".homeroll.tmp"
	out, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(out, in)
	closeErr := out.Close()
	if err != nil {
		_ = os.Remove(tmpPath)
		return 0, err
	}
	if closeErr != nil {
		_ = os.Remove(tmpPath)
		return 0, closeErr
	}
	if err := os.Rename(tmpPath, dstPath); err != nil {
		_ = os.Remove(tmpPath)
		return 0, err
	}
	return n, nil
}

// unused reference to color to keep imports tidy if needed later
var _ color.Color = color.White
