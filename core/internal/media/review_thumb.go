package media

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/bep/imagemeta"
)

// ReviewThumbnail always re-encodes pixels in memory. Archive compression can
// return an unmodified original, which must never be used as a model preview.
func ReviewThumbnail(path string) ([]byte, error) {
	return ReviewThumbnailContext(context.Background(), path)
}

func ReviewThumbnailContext(ctx context.Context, path string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 96<<20 {
		return nil, errors.New("unavailable thumbnail source")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if opened, err := f.Stat(); err != nil || !os.SameFile(info, opened) {
		return nil, errors.New("thumbnail source changed")
	}
	cfg, _, err := image.DecodeConfig(io.NewSectionReader(f, 0, info.Size()))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 50_000_000/cfg.Height {
		return nil, errors.New("invalid or oversized thumbnail source")
	}
	src, _, err := image.Decode(thumbnailReader{ctx, io.NewSectionReader(f, 0, info.Size())})
	if err != nil {
		return nil, err
	}
	orientation := exifOrientation(io.NewSectionReader(f, 0, info.Size()), filepath.Ext(path))
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	w, h := cfg.Width, cfg.Height
	if edge := max(w, h); edge > 560 {
		w, h = max(1, w*560/edge), max(1, h*560/edge)
	}
	thumb := flattenOntoWhite(src)
	if w != cfg.Width || h != cfg.Height {
		thumb = resizeBilinearRGBA(thumb, w, h)
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, oriented(thumb, orientation), &jpeg.Options{Quality: 82}); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

type thumbnailReader struct {
	ctx context.Context
	src io.Reader
}

func (r thumbnailReader) Read(buf []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.src.Read(buf)
}

// OrientJPEG uses the original EXIF even when the working pixels have been
// normalized by ColorSync. Both decoders return zero-origin images.
func OrientJPEG(data []byte, src image.Image) image.Image {
	return oriented(src, exifOrientation(io.NewSectionReader(bytes.NewReader(data), 0, int64(len(data))), ".jpg"))
}

func exifOrientation(r *io.SectionReader, ext string) int {
	orientation := 1
	if format, ok := exifFormats[strings.ToLower(ext)]; ok {
		_, _ = imagemeta.Decode(imagemeta.Options{
			R:           &exifReader{r, 4 << 20},
			ImageFormat: format, Sources: imagemeta.EXIF, LimitNumTags: 2048, LimitTagSize: 512,
			ShouldHandleTag: func(t imagemeta.TagInfo) bool { return t.Tag == "Orientation" && t.Namespace == "IFD0" },
			HandleTag: func(t imagemeta.TagInfo) error {
				orientation = int(tagNumber(t.Value))
				return imagemeta.ErrStopWalking
			},
			Warnf: func(string, ...any) {},
		})
	}
	return orientation
}

func oriented(src image.Image, orientation int) image.Image {
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	if orientation >= 2 && orientation <= 8 {
		dw, dh := w, h
		if orientation >= 5 {
			dw, dh = h, w
		}
		dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				dx, dy := x, y
				if orientation >= 5 {
					dx, dy = y, x
				}
				if orientation == 2 || orientation == 3 || orientation == 6 || orientation == 7 {
					dx = dw - 1 - dx
				}
				if orientation == 3 || orientation == 4 || orientation == 7 || orientation == 8 {
					dy = dh - 1 - dy
				}
				dst.Set(dx, dy, src.At(x, y))
			}
		}
		return dst
	}
	return src
}
