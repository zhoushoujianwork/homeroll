package media

import (
	"testing"
	"time"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
)

func TestClassifyMedia(t *testing.T) {
	cases := []struct {
		name string
		want domain.MediaType
		ok   bool
	}{
		{"IMG_20250412.HEIC", domain.MediaPhoto, true},
		{"DSC01234.ARW", domain.MediaRAW, true},
		{"VID_20250412.MOV", domain.MediaVideo, true},
		{"VID_20250412.insv", domain.MediaPanorama360, true},
		{"clip.MTS", domain.MediaVideo, true},
		{"film-doc.d.mts", "", false},
		{"types.d.cts", "", false},
		{"clip.WmV", domain.MediaVideo, true},
		{"still.INSP", domain.MediaPanorama360, true},
		{"notes.txt", "", false},
	}
	for _, tc := range cases {
		got, ok := ClassifyMedia(tc.name)
		if ok != tc.ok || got != tc.want {
			t.Fatalf("ClassifyMedia(%q) = (%q, %v), want (%q, %v)", tc.name, got, ok, tc.want, tc.ok)
		}
	}
}

func TestExtractCaptureDate(t *testing.T) {
	fallback := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)

	got, src, reliable := ExtractCaptureDate("IMG_20240917_183022.JPG", fallback)
	if !reliable || src != domain.DateSourceFilename || got.Format(time.RFC3339) != "2024-09-17T18:30:22Z" {
		t.Fatalf("unexpected filename date result: got=%v src=%v reliable=%v", got, src, reliable)
	}

	for _, name := range []string{"VID_20240917183022.mp4", "2024-09-17 18.30.22.jpg", "2024_09_17T18-30-22.heic"} {
		if tm, _, _ := ExtractCaptureDate(name, fallback); !tm.Equal(got) {
			t.Errorf("filename %s: %v", name, tm)
		}
	}

	got, src, reliable = ExtractCaptureDate("random_photo.jpg", fallback)
	if reliable || src != domain.DateSourceMTime || got.Format("2006-01-02") != "2026-12-26" {
		t.Fatalf("unexpected mtime fallback result: got=%v src=%v reliable=%v", got, src, reliable)
	}
}

func TestQualityScorePrefersOriginalOverCompressedImport(t *testing.T) {
	appleScore := ComputeQualityScore(domain.SourceApplePhotos, domain.MediaPhoto, 6*1024*1024, true)
	yikeScore := ComputeQualityScore(domain.SourceYiKeImport, domain.MediaPhoto, 512*1024, false)
	if appleScore <= yikeScore {
		t.Fatalf("expected Apple Photos original (%d) > YiKe compressed (%d)", appleScore, yikeScore)
	}
}
