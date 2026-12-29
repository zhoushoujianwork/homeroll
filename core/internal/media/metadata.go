package media

import (
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/bep/imagemeta"
	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
)

var exifFormats = map[string]imagemeta.ImageFormat{
	".jpg": imagemeta.JPEG, ".jpeg": imagemeta.JPEG, ".insp": imagemeta.JPEG,
	".heif": imagemeta.HEIF, ".heic": imagemeta.HEIF, ".avif": imagemeta.AVIF,
	".tif": imagemeta.TIFF, ".tiff": imagemeta.TIFF,
	".png": imagemeta.PNG, ".webp": imagemeta.WebP,
	".dng": imagemeta.DNG, ".gpr": imagemeta.DNG, ".arw": imagemeta.ARW,
	".cr2": imagemeta.CR2, ".nef": imagemeta.NEF, ".pef": imagemeta.PEF,
}

// ReadPhotoMetadata reads only embedded information. An absent date is not an
// error: camera and GPS fields can be useful even without a capture timestamp.
func ReadPhotoMetadata(path string) (domain.PhotoMetadata, time.Time, domain.DateSource, error) {
	var meta domain.PhotoMetadata
	var taken time.Time
	source := domain.DateSourceUnknown
	ext := strings.ToLower(filepath.Ext(path))
	format, image := exifFormats[ext]
	if !image {
		switch ext {
		case ".mov", ".mp4", ".m4v", ".insv", ".lrv", ".360":
		default:
			return meta, taken, source, nil
		}
	}
	info, err := os.Lstat(path)
	if err != nil {
		return meta, taken, source, err
	}
	if !info.Mode().IsRegular() {
		return meta, taken, source, errors.New("expected regular media file")
	}
	f, err := os.Open(path)
	if err != nil {
		return meta, taken, source, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return meta, taken, source, err
	}
	if !os.SameFile(info, opened) {
		return meta, taken, source, errors.New("media changed during open")
	}
	if image {
		taken, err = readEXIF(f, info.Size(), format, &meta)
		if !taken.IsZero() {
			source = domain.DateSourceEXIF
		}
	} else {
		taken, err = readQuickTime(f, info.Size(), &meta)
		if !taken.IsZero() {
			source = domain.DateSourceQuickTime
		}
	}
	return meta, taken, source, err
}

// Limit cumulative reads across seeks, including malformed or cyclic offsets.
// Metadata can live beyond the first few MB of a RAW or HEIC file.
type exifReader struct {
	*io.SectionReader
	budget int
}

func (r *exifReader) Read(b []byte) (int, error) {
	if r.budget <= 0 {
		return 0, errors.New("EXIF read budget exceeded")
	}
	n, err := r.SectionReader.Read(b[:min(len(b), r.budget)])
	r.budget -= n
	return n, err
}

func readEXIF(r io.ReaderAt, size int64, format imagemeta.ImageFormat, meta *domain.PhotoMetadata) (time.Time, error) {
	tags := map[string]any{}
	badGPS := false
	_, err := imagemeta.Decode(imagemeta.Options{
		R:            &exifReader{io.NewSectionReader(r, 0, size), 4 << 20},
		ImageFormat:  format,
		Sources:      imagemeta.EXIF,
		LimitNumTags: 2048,
		LimitTagSize: 512,
		ShouldHandleTag: func(t imagemeta.TagInfo) bool {
			if !strings.HasPrefix(t.Namespace, "IFD0") {
				return false
			}
			switch t.Tag {
			case "DateTimeOriginal", "OffsetTimeOriginal", "CreateDate", "OffsetTimeDigitized",
				"ImageWidth", "ImageHeight", "ExifImageWidth", "ExifImageHeight", "Orientation",
				"Make", "Model", "LensModel", "FNumber", "ExposureTime", "FocalLength", "ISO",
				"GPSLatitude", "GPSLatitudeRef", "GPSLongitude", "GPSLongitudeRef", "GPSAltitude", "GPSAltitudeRef":
				return true
			}
			return false
		},
		HandleTag: func(t imagemeta.TagInfo) error {
			tags[t.Tag] = t.Value
			return nil
		},
		Warnf: func(format string, args ...any) {
			// A failed conversion may have been reported as zero degrees.
			if strings.Contains(fmt.Sprintf(format, args...), "GPS") {
				badGPS = true
			}
		},
	})
	text := func(tag string) string {
		v, _ := tags[tag].(string)
		return cleanTag(v)
	}
	meta.PixelWidth, meta.PixelHeight = int(tagNumber(tags["ExifImageWidth"])), int(tagNumber(tags["ExifImageHeight"]))
	if meta.PixelWidth == 0 || meta.PixelHeight == 0 {
		meta.PixelWidth, meta.PixelHeight = int(tagNumber(tags["ImageWidth"])), int(tagNumber(tags["ImageHeight"]))
	}
	orientation := tagNumber(tags["Orientation"])
	meta.SwapAxes = orientation >= 5 && orientation <= 8
	meta.Camera = cameraName(text("Make"), text("Model"))
	meta.Lens = text("LensModel")
	meta.ISO = int(tagNumber(tags["ISO"]))
	meta.Aperture = tagNumber(tags["FNumber"])
	meta.FocalLength = tagNumber(tags["FocalLength"])
	if v := tags["ExposureTime"]; tagNumber(v) > 0 {
		meta.Exposure = fmt.Sprint(v)
	}
	lat, latOK := tags["GPSLatitude"].(float64)
	lon, lonOK := tags["GPSLongitude"].(float64)
	ns, ew := text("GPSLatitudeRef"), text("GPSLongitudeRef")
	if !badGPS && latOK && lonOK && lat >= 0 && lon >= 0 && (ns == "N" || ns == "S") && (ew == "W" || ew == "E") {
		if ns == "S" {
			lat = -lat
		}
		if ew == "W" {
			lon = -lon
		}
		var altitude *float64
		if v, ok := tags["GPSAltitude"].(imagemeta.Rat[uint32]); ok && v.Den() != 0 {
			a := v.Float64()
			if tagNumber(tags["GPSAltitudeRef"]) == 1 {
				a = -a
			}
			altitude = &a
		}
		setCoordinates(meta, lat, lon, altitude, "exif")
	}
	taken := parseCaptureTime(meta, text("DateTimeOriginal"), text("OffsetTimeOriginal"))
	if taken.IsZero() {
		taken = parseCaptureTime(meta, text("CreateDate"), text("OffsetTimeDigitized"))
	}
	return taken, err
}

func tagNumber(v any) float64 {
	switch n := v.(type) {
	case uint8:
		return float64(n)
	case uint16:
		return float64(n)
	case uint32:
		return float64(n)
	case imagemeta.Rat[uint32]:
		if n.Den() != 0 {
			return n.Float64()
		}
	}
	return 0
}

func cleanTag(s string) string {
	s = strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

func cameraName(makeName, model string) string {
	if strings.HasPrefix(strings.ToLower(model), strings.ToLower(makeName)) {
		return model
	}
	return strings.TrimSpace(makeName + " " + model)
}

func setCoordinates(m *domain.PhotoMetadata, lat, lon float64, altitude *float64, source string) {
	if !(math.Abs(lat) <= 90 && math.Abs(lon) <= 180) || (lat == 0 && lon == 0) {
		return
	}
	m.Latitude, m.Longitude, m.LocationSource = &lat, &lon, source
	if altitude != nil && math.Abs(*altitude) < 100000 {
		m.Altitude = altitude
	}
}

const localClock = "2006-01-02T15:04:05"

// Preserve wall time independently of the UTC ledger timestamp. A missing
// offset stays missing: the indexing computer's zone need not be the camera's.
func parseCaptureTime(m *domain.PhotoMetadata, value, offset string) time.Time {
	if len(value) < len(localClock) {
		return time.Time{}
	}
	if value[4] == ':' && value[7] == ':' {
		value = strings.Replace(value, ":", "-", 2)
	}
	year, err := strconv.Atoi(value[:4])
	if err != nil || year < 1800 || year > time.Now().Year()+1 {
		return time.Time{}
	}
	value = strings.Replace(value, " ", "T", 1)
	if t, err := time.Parse(localClock, value); err == nil {
		if offset == "" {
			m.LocalTime = t.Format(localClock)
			return t
		}
		value += offset
	}
	// Apple stores creationdate with a compact zone such as +0800.
	if i := len(value) - 5; i >= len(localClock) && (value[i] == '+' || value[i] == '-') {
		value = value[:i+3] + ":" + value[i+3:]
	}
	t, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return time.Time{}
	}
	_, zone := t.Zone()
	if zone < -14*3600 || zone > 14*3600 {
		return time.Time{}
	}
	if !strings.HasSuffix(value, "Z") {
		if minutes, err := strconv.Atoi(value[len(value)-2:]); err != nil || minutes > 59 {
			return time.Time{}
		}
	}
	m.LocalTime, m.Offset = t.Format(localClock), t.Format("-07:00")
	return t
}
