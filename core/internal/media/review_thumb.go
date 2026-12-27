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
	orientation := 1
	if format, ok := exifFormats[strings.ToLower(filepath.Ext(path))]; ok {
		_, _ = imagemeta.Decode(imagemeta.Options{
			R:           &exifReader{io.NewSectionReader(f, 0, info.Size()), 4 << 20},
			ImageFormat: format, Sources: imagemeta.EXIF, LimitNumTags: 2048, LimitTagSize: 512,
			ShouldHandleTag: func(t imagemeta.TagInfo) bool { return t.Tag == "Orientation" && t.Namespace == "IFD0" },
			HandleTag: func(t imagemeta.TagInfo) error {
				orientation = int(tagNumber(t.Value))
				return imagemeta.ErrStopWalking
			},
			Warnf: func(string, ...any) {},
		})
	}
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
				dst.SetRGBA(dx, dy, thumb.RGBAAt(x, y))
			}
		}
		thumb = dst
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, thumb, &jpeg.Options{Quality: 82}); err != nil {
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
