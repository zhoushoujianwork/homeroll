package connector

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	"github.com/zhoushoujianwork/rollmori/core/internal/media"
)

type ApplePhotoRecord struct {
	Latitude         *float64 `json:"latitude,omitempty"`
	Longitude        *float64 `json:"longitude,omitempty"`
	Altitude         *float64 `json:"altitude,omitempty"`
	LocalIdentifier  string   `json:"localIdentifier"`
	MediaType        string   `json:"mediaType"`
	CreationDate     string   `json:"creationDate"`
	PixelWidth       int      `json:"pixelWidth"`
	PixelHeight      int      `json:"pixelHeight"`
	IsFavorite       bool     `json:"isFavorite"`
	OriginalFilename string   `json:"originalFilename"`
	BurstIdentifier  string   `json:"burstIdentifier,omitempty"`
	AlbumName        string   `json:"albumName,omitempty"`
}

type ApplePhotosStatus struct {
	Platform            string `json:"platform"`
	AuthorizationStatus string `json:"authorizationStatus"`
}

// ResolveApplePhotosHelper finds the compiled macOS PhotoKit helper binary.
func ResolveApplePhotosHelper(explicit string) string {
	candidates := []string{explicit, os.Getenv("HOMEROLL_APPLE_PHOTOS_BIN")}
	if home, err := os.UserHomeDir(); err == nil {
		candidates = append(candidates, filepath.Join(home, ".local", "bin", "homeroll-apple-photos"))
	}
	candidates = append(candidates, "helpers/apple-photos/.build/homeroll-apple-photos")
	for _, c := range candidates {
		if c == "" {
			continue
		}
		if info, err := os.Stat(c); err == nil && !info.IsDir() {
			return c
		}
	}
	return "homeroll-apple-photos"
}

// ScanApplePhotosViaHelper invokes the native macOS PhotoKit helper read-only and ingests results into SQLite.
func ScanApplePhotosViaHelper(ctx context.Context, db *ledger.DB, sourceName, helperBin string, limit int) (ScanStats, error) {
	if runtime.GOOS != "darwin" {
		return ScanStats{}, fmt.Errorf("Apple Photos PhotoKit helper is only available on macOS")
	}
	bin := ResolveApplePhotosHelper(helperBin)
	st, err := CheckApplePhotosStatus(ctx, bin)
	if err != nil {
		return ScanStats{}, err
	}
	if st.AuthorizationStatus != "authorized" && st.AuthorizationStatus != "limited" {
		return ScanStats{}, fmt.Errorf("Apple Photos access status is %q; grant Photos permission in macOS System Settings > Privacy & Security > Photos", st.AuthorizationStatus)
	}
	if limit <= 0 {
		limit = 2000
	}
	out, err := exec.CommandContext(ctx, bin, "list", strconv.Itoa(limit)).CombinedOutput()
	if err != nil {
		return ScanStats{}, fmt.Errorf("apple-photos helper list failed: %v (%s)", err, string(out))
	}
	var records []ApplePhotoRecord
	if err := json.Unmarshal(out, &records); err != nil {
		return ScanStats{}, fmt.Errorf("parse apple-photos list json: %w", err)
	}
	return IngestAppleRecords(ctx, db, sourceName, records)
}

// CheckApplePhotosStatus invokes the macOS Swift PhotoKit helper to inspect Photos permission status.
func CheckApplePhotosStatus(ctx context.Context, helperBin string) (ApplePhotosStatus, error) {
	if runtime.GOOS != "darwin" {
		return ApplePhotosStatus{Platform: runtime.GOOS, AuthorizationStatus: "unsupported_platform"}, nil
	}
	out, err := exec.CommandContext(ctx, helperBin, "status").CombinedOutput()
	if err != nil {
		return ApplePhotosStatus{}, fmt.Errorf("apple-photos helper status failed: %v (%s)", err, string(out))
	}
	var st ApplePhotosStatus
	if err := json.Unmarshal(out, &st); err != nil {
		return ApplePhotosStatus{}, fmt.Errorf("parse apple-photos status: %w", err)
	}
	return st, nil
}

// IngestApplePhotosRecords ingests PhotoKit JSON metadata into the SQLite ledger (cross-platform testable).
func IngestApplePhotosRecords(db *ledger.DB, sourceName string, records []ApplePhotoRecord) (ScanStats, error) {
	return IngestAppleRecords(context.Background(), db, sourceName, records)
}

// IngestAppleRecords checks cancellation inside the metadata transaction.
func IngestAppleRecords(ctx context.Context, db *ledger.DB, sourceName string, records []ApplePhotoRecord) (ScanStats, error) {
	if sourceName == "" {
		sourceName = "Mac Apple Photos"
	}
	src, err := db.UpsertSource(sourceName, domain.SourceApplePhotos, "apple-photos://system-library", 80)
	if err != nil {
		return ScanStats{}, err
	}
	stats := ScanStats{
		SourceID:   src.ID,
		SourceName: src.Name,
		Kind:       string(src.Kind),
	}

	err = db.WithIngestBatch(func(ingest ledger.IngestFunc) error {
		for _, rec := range records {
			if err := ctx.Err(); err != nil {
				return err
			}
			stats.ScannedFiles++
			if rec.LocalIdentifier == "" {
				stats.SkippedNonMedia++
				continue
			}
			name := rec.OriginalFilename
			if name == "" {
				name = rec.LocalIdentifier
			}

			mt := domain.MediaPhoto
			if rec.MediaType == "video" {
				mt = domain.MediaVideo
			} else if classified, ok := media.ClassifyMedia(name); ok {
				mt = classified
			}

			meta, capTime, dateSource, reliable := appleMetadata(rec)

			category := media.DetectCategory(name)
			// Estimated uncompressed size proxy when only PhotoKit metadata is fetched (exact hash upgraded on export).
			estSize := int64(rec.PixelWidth * rec.PixelHeight / 2)
			if estSize < 0 {
				estSize = 0
			}
			score := media.ComputeQualityScoreWithDims(domain.SourceApplePhotos, mt, estSize, reliable, rec.PixelWidth, rec.PixelHeight)
			metaHash := sha256Hex("apple-photos:" + rec.LocalIdentifier)

			_, _, isDup, err := ingest(ledger.IngestItem{
				SourceID:     src.ID,
				URI:          "apple-photos://" + rec.LocalIdentifier,
				OriginDir:    ledger.NormalizeOriginDir(rec.AlbumName),
				OriginalName: name,
				SizeBytes:    estSize,
				SHA256:       metaHash,
				Width:        rec.PixelWidth,
				Height:       rec.PixelHeight,
				MediaType:    mt,
				CaptureTime:  capTime,
				Metadata:     meta,
				DateSource:   dateSource,
				DateReliable: reliable,
				BurstID:      rec.BurstIdentifier,
				Category:     category,
				QualityScore: score,
			})
			if err != nil {
				return err
			}

			stats.MediaIndexed++
			if isDup {
				stats.DuplicateHits++
			} else {
				stats.NewAssets++
			}
		}
		return db.MarkSourceScanned(src.ID)
	})
	return stats, err
}
