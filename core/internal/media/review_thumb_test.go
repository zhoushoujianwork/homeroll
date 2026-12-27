package media

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"
)

func TestReviewThumbnailRemovesMetadataAndRotates(t *testing.T) {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewGray(image.Rect(0, 0, 1120, 560)), nil); err != nil {
		t.Fatal(err)
	}
	exif := []byte("Exif\x00\x00II*\x00\x08\x00\x00\x00\x01\x00\x12\x01\x03\x00\x01\x00\x00\x00\x06\x00\x00\x00\x00\x00\x00\x00private-photo-location")
	body := binary.BigEndian.AppendUint16([]byte{0xff, 0xd8, 0xff, 0xe1}, uint16(2+len(exif)))
	body = append(body, exif...)
	body = append(body, buf.Bytes()[2:]...)
	input := filepath.Join(t.TempDir(), "original.jpg")
	if err := os.WriteFile(input, body, 0400); err != nil {
		t.Fatal(err)
	}
	got, err := ReviewThumbnail(input)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(got))
	if err != nil || cfg.Width != 280 || cfg.Height != 560 || bytes.Contains(got, []byte("Exif")) || bytes.Contains(got, []byte("private-photo-location")) {
		t.Fatalf("invalid preview %+v, err %v", cfg, err)
	}
	if after, err := os.ReadFile(input); err != nil || !bytes.Equal(after, body) {
		t.Fatal("source changed")
	}
}
