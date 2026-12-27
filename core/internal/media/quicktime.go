package media

import (
	"encoding/binary"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
)

// QuickTime metadata is stored either in a keyed mdta table or directly in
// udta. Walk only these known containers, never the mdat video payload.
type movieBox struct {
	name       string
	start, end int64 // payload, exclusive end
}

type movieReader struct {
	r         io.ReaderAt
	remaining int
	err       error
}

func (q *movieReader) read(at, size int64) []byte {
	if q.err != nil || size <= 0 || size > 1024 {
		return nil
	}
	data := make([]byte, size)
	if _, err := q.r.ReadAt(data, at); err != nil {
		q.err = err
		return nil
	}
	return data
}

func (q *movieReader) children(parent movieBox, visit func(movieBox)) {
	for pos := parent.start; pos <= parent.end-8 && q.remaining > 0; {
		q.remaining--
		header := q.read(pos, 8)
		if header == nil {
			return
		}
		size := int64(binary.BigEndian.Uint32(header))
		start := pos + 8
		switch size {
		case 0:
			size = parent.end - pos
		case 1:
			if start > parent.end-8 {
				return
			}
			extended := q.read(start, 8)
			if extended == nil {
				return
			}
			start += 8
			size = int64(binary.BigEndian.Uint64(extended))
		}
		if size < start-pos || size > parent.end-pos {
			return
		}
		pos += size
		visit(movieBox{string(header[4:]), start, pos})
	}
}

func (q *movieReader) keyed(meta movieBox, values map[string]string) {
	// ISO meta is a FullBox. Apple's older variant omits version and flags.
	if meta.end-meta.start < 8 {
		return
	}
	if head := q.read(meta.start, 4); head != nil && binary.BigEndian.Uint32(head) == 0 {
		meta.start += 4
	}
	keys := map[uint32]string{}
	var list movieBox
	q.children(meta, func(box movieBox) {
		switch box.name {
		case "keys":
			box.start += 8 // version/flags and number of keys
			var i uint32
			q.children(box, func(key movieBox) {
				i++
				if key.name == "mdta" {
					keys[i] = string(q.read(key.start, key.end-key.start))
				}
			})
		case "ilst":
			list = box
		}
	})
	q.children(list, func(item movieBox) {
		key := keys[binary.BigEndian.Uint32([]byte(item.name))]
		switch key {
		case "com.apple.quicktime.creationdate", "com.apple.quicktime.location.ISO6709", "com.apple.quicktime.make", "com.apple.quicktime.model":
			q.children(item, func(data movieBox) {
				if data.name == "data" {
					values[key] = cleanTag(string(q.read(data.start+8, data.end-data.start-8)))
				}
			})
		}
	})
}

var iso6709 = regexp.MustCompile(`^([+-][0-9]{1,2}(?:\.[0-9]+)?)([+-][0-9]{1,3}(?:\.[0-9]+)?)([+-][0-9]+(?:\.[0-9]+)?)?/?$`)

func readQuickTime(r io.ReaderAt, size int64, meta *domain.PhotoMetadata) (time.Time, error) {
	q := movieReader{r: r, remaining: 2048}
	values := map[string]string{}
	var seconds uint64
	q.children(movieBox{end: size}, func(root movieBox) {
		if root.name != "moov" {
			return
		}
		q.children(root, func(box movieBox) {
			switch box.name {
			case "trak":
				q.children(box, func(track movieBox) {
					if track.name != "tkhd" {
						return
					}
					// ISO BMFF track header stores a display matrix then 16.16 fixed-point size.
					b := q.read(track.start, min(track.end-track.start, 96))
					if len(b) < 84 {
						return
					}
					matrix := 40
					if b[0] == 1 {
						matrix += 12
					}
					if len(b) < matrix+44 {
						return
					}
					v := b[matrix:]
					w, h := int(binary.BigEndian.Uint16(v[36:])), int(binary.BigEndian.Uint16(v[40:]))
					if int64(w)*int64(h) > int64(meta.PixelWidth)*int64(meta.PixelHeight) {
						meta.PixelWidth, meta.PixelHeight = w, h
						meta.SwapAxes = binary.BigEndian.Uint32(v) == 0 && binary.BigEndian.Uint32(v[16:]) == 0 && binary.BigEndian.Uint32(v[4:]) != 0 && binary.BigEndian.Uint32(v[12:]) != 0
					}
				})
			case "mvhd":
				if data := q.read(box.start, min(box.end-box.start, 12)); len(data) >= 8 {
					if data[0] == 0 {
						seconds = uint64(binary.BigEndian.Uint32(data[4:]))
					} else if data[0] == 1 && len(data) == 12 {
						seconds = binary.BigEndian.Uint64(data[4:])
					}
				}
			case "meta":
				q.keyed(box, values)
			case "udta":
				q.children(box, func(item movieBox) {
					switch item.name {
					case "meta":
						q.keyed(item, values)
					case "\xa9xyz", "\xa9mak", "\xa9mod", "\xa9day":
						// Legacy text atoms prefix length and language.
						b := q.read(item.start, item.end-item.start)
						if len(b) >= 4 && int(binary.BigEndian.Uint16(b)) <= len(b)-4 {
							values[item.name] = cleanTag(string(b[4 : 4+int(binary.BigEndian.Uint16(b))]))
						}
					}
				})
			}
		})
	})
	value := func(suffix, legacy string) string {
		if v := values["com.apple.quicktime."+suffix]; v != "" {
			return v
		}
		return values["\xa9"+legacy]
	}
	meta.Camera = cameraName(value("make", "mak"), value("model", "mod"))
	if m := iso6709.FindStringSubmatch(value("location.ISO6709", "xyz")); m != nil {
		lat, _ := strconv.ParseFloat(m[1], 64)
		lon, _ := strconv.ParseFloat(m[2], 64)
		var altitude *float64
		if a, err := strconv.ParseFloat(m[3], 64); err == nil {
			altitude = &a
		}
		setCoordinates(meta, lat, lon, altitude, "quicktime")
	}
	taken := parseCaptureTime(meta, strings.TrimSpace(value("creationdate", "day")), "")
	// mvhd stores UTC seconds from 1904. Zero and 1970 are common placeholders.
	const epoch = 2082844800
	if taken.IsZero() && seconds > epoch && seconds <= uint64(time.Now().AddDate(1, 0, 0).Unix())+epoch {
		taken = time.Unix(int64(seconds)-epoch, 0).UTC()
		meta.LocalTime = taken.Format(localClock)
		meta.Offset = "+00:00"
	}
	return taken, q.err
}
