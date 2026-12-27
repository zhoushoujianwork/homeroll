package media

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
)

// Build IFD0, ExifIFD and GPSIFD with offsets relative to the TIFF header.
func tiffFixture() []byte {
	le := binary.LittleEndian
	b := make([]byte, 256)
	copy(b, "II*\x00\x08")
	ifd := func(pos, n int) func(uint16, uint16, uint32, []byte) {
		le.PutUint16(b[pos:], uint16(n))
		pos += 2
		return func(id, kind uint16, count uint32, v []byte) {
			le.PutUint16(b[pos:], id)
			le.PutUint16(b[pos+2:], kind)
			le.PutUint32(b[pos+4:], count)
			if len(v) > 4 {
				le.PutUint32(b[pos+8:], uint32(len(b)))
				b = append(b, v...)
			} else {
				copy(b[pos+8:], v)
			}
			pos += 12
		}
	}
	rat := func(vals ...uint32) []byte {
		var r []byte
		for _, v := range vals {
			r = le.AppendUint32(r, v)
		}
		return r
	}
	put := ifd(8, 4)
	put(0x010f, 2, 6, []byte("Canon\x00"))
	put(0x0110, 2, 12, []byte("Canon EOS R\x00"))
	put(0x8769, 4, 1, rat(64))
	put(0x8825, 4, 1, rat(160))
	put = ifd(64, 7)
	put(0x829a, 5, 1, rat(1, 320))
	put(0x829d, 5, 1, rat(18, 10))
	put(0x8827, 3, 1, []byte{160, 0})
	put(0x9003, 2, 20, []byte("2025:01:01 01:02:03\x00"))
	put(0x9011, 2, 7, []byte("+08:00\x00"))
	put(0x920a, 5, 1, rat(50, 1))
	put(0xa434, 2, 8, []byte("RF 50mm\x00"))
	put = ifd(160, 6)
	put(1, 2, 2, []byte("S\x00"))
	put(2, 5, 3, rat(12, 1, 30, 1, 0, 1))
	put(3, 2, 2, []byte("W\x00"))
	put(4, 5, 3, rat(100, 1, 15, 1, 0, 1))
	put(5, 1, 1, []byte{1})
	put(6, 5, 1, rat(11, 2))
	return b
}

func atom(name string, parts ...[]byte) []byte {
	b := append(make([]byte, 4), name...)
	for _, v := range parts {
		b = append(b, v...)
	}
	binary.BigEndian.PutUint32(b, uint32(len(b)))
	return b
}

func heicFixture(tiff []byte) []byte {
	ftyp := atom("ftyp", []byte("heic\x00\x00\x00\x00mif1"))
	info := atom("iinf", []byte{0, 0, 0, 0, 0, 1}, atom("infe", []byte{2, 0, 0, 0, 0, 1, 0, 0}, []byte("Exif\x00")))
	location := atom("iloc", []byte{0, 0, 0, 0, 0x44, 0, 0, 1, 0, 1, 0, 0, 0, 1}, make([]byte, 8))
	payload := atom("mdat", make([]byte, 4), tiff)
	binary.BigEndian.PutUint32(location[len(location)-8:], uint32(len(ftyp)+12+len(info)+len(location)+8))
	binary.BigEndian.PutUint32(location[len(location)-4:], uint32(len(payload)-8))
	return bytes.Join([][]byte{ftyp, atom("meta", make([]byte, 4), info, location), payload}, nil)
}

func TestEmbeddedPhotoMetadata(t *testing.T) {
	tiff := tiffFixture()
	var jpg, pngFile bytes.Buffer
	pixel := image.NewRGBA(image.Rect(0, 0, 1, 1))
	if err := jpeg.Encode(&jpg, pixel, nil); err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(&pngFile, pixel); err != nil {
		t.Fatal(err)
	}
	app1 := binary.BigEndian.AppendUint16([]byte{255, 216, 255, 225}, uint16(8+len(tiff)))
	app1 = append(app1, "Exif\x00\x00"...)
	chunk := binary.BigEndian.AppendUint32(nil, uint32(len(tiff)))
	chunk = append(append(chunk, "eXIf"...), tiff...)
	chunk = binary.BigEndian.AppendUint32(chunk, crc32.ChecksumIEEE(chunk[4:]))
	webp := binary.LittleEndian.AppendUint32([]byte("RIFF"), uint32(len(tiff)+12))
	webp = binary.LittleEndian.AppendUint32(append(webp, "WEBPEXIF"...), uint32(len(tiff)))
	for ext, data := range map[string][]byte{
		".tif": tiff, ".DNG": tiff, ".HEIC": heicFixture(tiff),
		".jpg":  bytes.Join([][]byte{app1, tiff, jpg.Bytes()[2:]}, nil),
		".png":  bytes.Join([][]byte{pngFile.Bytes()[:33], chunk, pngFile.Bytes()[33:]}, nil),
		".webp": append(webp, tiff...),
	} {
		t.Run(ext, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "IMG_20221212"+ext)
			if err := os.WriteFile(path, data, 0400); err != nil {
				t.Fatal(err)
			}
			m, tm, src, err := ReadPhotoMetadata(path)
			if err != nil || src != domain.DateSourceEXIF || tm.UTC().Format(time.RFC3339) != "2024-12-31T17:02:03Z" || m.Offset != "+08:00" || m.LocalTime != "2025-01-01T01:02:03" {
				t.Fatalf("time: %+v %v %v %v", m, tm, src, err)
			}
			if m.Camera != "Canon EOS R" || m.Lens != "RF 50mm" || m.ISO != 160 || m.FocalLength != 50 || m.Aperture != 1.8 || m.Exposure != "1/320" {
				t.Fatalf("device: %+v", m)
			}
			if m.LocationSource != "exif" || m.Latitude == nil || *m.Latitude != -12.5 || *m.Longitude != -100.25 || m.Altitude == nil || *m.Altitude != -5.5 {
				t.Fatalf("coordinates: %+v", m)
			}
			if b, err := os.ReadFile(path); err != nil || !bytes.Equal(b, data) {
				t.Fatal("source changed")
			}
		})
	}
}

func TestMovieMetadata(t *testing.T) {
	be := binary.BigEndian
	values := []string{"2025-03-01T00:31:07+0800", "+01.2500+103.5000+041.25/", "Apple", "iPhone 15"}
	keys := be.AppendUint32(make([]byte, 4), uint32(len(values)))
	var items []byte
	for i, name := range []string{"creationdate", "location.ISO6709", "make", "model"} {
		keys = append(keys, atom("mdta", []byte("com.apple.quicktime."+name))...)
		id := string(be.AppendUint32(nil, uint32(i+1)))
		items = append(items, atom(id, atom("data", []byte{0, 0, 0, 1, 0, 0, 0, 0}, []byte(values[i])))...)
	}
	mvhd := atom("mvhd", be.AppendUint32(make([]byte, 4), 2082844800+1257894000))
	meta := atom("meta", atom("keys", keys), atom("ilst", items))
	movie := append(atom("mdat", atom("moov", mvhd)), atom("moov", mvhd, meta)...)
	path := filepath.Join(t.TempDir(), "IMG.MOV")
	if err := os.WriteFile(path, movie, 0400); err != nil {
		t.Fatal(err)
	}
	m, tm, src, err := ReadPhotoMetadata(path)
	if err != nil || src != domain.DateSourceQuickTime || tm.UTC().Format(time.RFC3339) != "2025-02-28T16:31:07Z" || m.LocalTime != "2025-03-01T00:31:07" || m.Offset != "+08:00" || m.Camera != "Apple iPhone 15" || m.LocationSource != "quicktime" || *m.Latitude != 1.25 || *m.Longitude != 103.5 || *m.Altitude != 41.25 {
		t.Fatalf("movie: %+v %v %v %v", m, tm, src, err)
	}
	coord := "-15.00+102.25/"
	legacy := atom("\xa9xyz", []byte{0, byte(len(coord)), 0, 0}, []byte(coord))
	data := atom("moov", mvhd, atom("udta", legacy))
	m = domain.PhotoMetadata{}
	tm, err = readQuickTime(bytes.NewReader(data), int64(len(data)), &m)
	if err != nil || tm.Unix() != 1257894000 || m.Latitude == nil || *m.Latitude != -15 || *m.Longitude != 102.25 || m.Altitude != nil {
		t.Fatalf("legacy: %+v %v %v", m, tm, err)
	}
}

func TestPhotoMetadataFallback(t *testing.T) {
	var m domain.PhotoMetadata
	if taken := parseCaptureTime(&m, "2023:07:01 21:22:23", ""); taken.IsZero() || m.LocalTime != "2023-07-01T21:22:23" || m.Offset != "" {
		t.Fatalf("camera zone guessed: %+v", m)
	}
	for _, v := range []string{"0000:00:00 00:00:00", "2024:02:30 00:04:00", "2024-02-02T05:06:07+25:00"} {
		if !parseCaptureTime(&m, v, "").IsZero() {
			t.Fatalf("accepted %q", v)
		}
	}
	for _, pair := range [][2]float64{{0, 0}, {91, 1}, {22, -200}} {
		setCoordinates(&m, pair[0], pair[1], nil, "exif")
		if m.Latitude != nil {
			t.Fatal("accepted bogus location")
		}
	}
	dir := t.TempDir()
	for _, ext := range []string{".jpg", ".heic", ".dng", ".mov", ".png", ".webp"} {
		path := filepath.Join(dir, "20250908"+ext)
		if err := os.WriteFile(path, []byte{0, 0, 0, 1, 'm', 'o', 'o', 'v', 255, 255, 255, 255}, 0400); err != nil {
			t.Fatal(err)
		}
		m, tm, src, _ := ReadPhotoMetadata(path)
		if !tm.IsZero() || src != domain.DateSourceUnknown || m.Latitude != nil {
			t.Fatalf("guessed metadata: %+v %v %v", m, tm, src)
		}
	}
}

func TestOriginalDisplayDimensions(t *testing.T) {
	// 90° track matrix stores an encoded landscape video displayed as portrait.
	track := make([]byte, 84)
	be := binary.BigEndian
	be.PutUint32(track[44:], 0x00010000)
	be.PutUint32(track[52:], 0xffff0000)
	be.PutUint16(track[76:], 1920)
	be.PutUint16(track[80:], 1080)
	movie := atom("moov", atom("trak", atom("tkhd", track)))
	var m domain.PhotoMetadata
	if _, err := readQuickTime(bytes.NewReader(movie), int64(len(movie)), &m); err != nil {
		t.Fatal(err)
	}
	if w, h := m.DisplaySize(0, 0); w != 1080 || h != 1920 {
		t.Fatal(w, h)
	}
	tiff := make([]byte, 52)
	copy(tiff, "II*\x00\x08")
	le := binary.LittleEndian
	le.PutUint16(tiff[8:], 3)
	for i, n := range []uint16{4000, 3000, 6} {
		entry := tiff[10+i*12:]
		le.PutUint16(entry, []uint16{0x100, 0x101, 0x112}[i])
		le.PutUint16(entry[2:], 3)
		le.PutUint32(entry[4:], 1)
		le.PutUint16(entry[8:], n)
	}
	path := filepath.Join(t.TempDir(), "portrait.tiff")
	if err := os.WriteFile(path, tiff, 0400); err != nil {
		t.Fatal(err)
	}
	m, _, _, err := ReadPhotoMetadata(path)
	if w, h := m.DisplaySize(0, 0); err != nil || w != 3000 || h != 4000 {
		t.Fatal(w, h, err)
	}
}
