package connector

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
	"github.com/zhoushoujianwork/homeroll/core/internal/media"
)

type ScanProgress struct {
	ScannedFiles     int    `json:"scanned_files"`
	MediaIndexed     int    `json:"media_indexed"`
	NewAssets        int    `json:"new_assets"`
	DuplicateHits    int    `json:"duplicate_hits"`
	SkippedUnchanged int    `json:"skipped_unchanged"`
	BytesHashed      int64  `json:"bytes_hashed"`
	CurrentFile      string `json:"current_file"`
}

type ScanStats struct {
	SourceID         string `json:"source_id"`
	SourceName       string `json:"source_name"`
	Kind             string `json:"kind"`
	ScannedFiles     int    `json:"scanned_files"`
	MediaIndexed     int    `json:"media_indexed"`
	NewAssets        int    `json:"new_assets"`
	DuplicateHits    int    `json:"duplicate_hits"`
	SkippedUnchanged int    `json:"skipped_unchanged"`
	SkippedNonMedia  int    `json:"skipped_non_media"`
	TotalBytesHashed int64  `json:"total_bytes_hashed"`
}

// ScanLocalDirectory performs a strictly read-only walk over a directory (local drive or YiKe export folder).
func ScanLocalDirectory(db *ledger.DB, sourceName string, kind domain.SourceKind, rootPath string) (ScanStats, error) {
	return ScanLocalDirectoryWithProgress(context.Background(), db, sourceName, kind, rootPath, nil)
}

// ScanLocalDirectoryWithProgress walks rootPath read-only with cancellation and throttled progress callbacks.
func ScanLocalDirectoryWithProgress(
	ctx context.Context,
	db *ledger.DB,
	sourceName string,
	kind domain.SourceKind,
	rootPath string,
	onProgress func(ScanProgress),
) (ScanStats, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	absRoot, err := filepath.Abs(rootPath)
	if err != nil {
		return ScanStats{}, err
	}
	info, err := os.Stat(absRoot)
	if err != nil {
		return ScanStats{}, fmt.Errorf("stat scan path: %w", err)
	}
	if !info.IsDir() {
		return ScanStats{}, fmt.Errorf("scan path is not a directory: %s", absRoot)
	}

	if kind == "" {
		kind = domain.SourceLocal
	}
	priority := 60
	if kind == domain.SourceYiKeImport {
		priority = 20
	}

	src, err := db.UpsertSource(sourceName, kind, absRoot, priority)
	if err != nil {
		return ScanStats{}, err
	}

	stats := ScanStats{
		SourceID:   src.ID,
		SourceName: src.Name,
		Kind:       string(src.Kind),
	}

	lastReport := time.Time{}
	reportProgress := func(currentName string, force bool) {
		if onProgress == nil {
			return
		}
		if !force && !lastReport.IsZero() && time.Since(lastReport) < 320*time.Millisecond {
			return
		}
		lastReport = time.Now()
		onProgress(ScanProgress{
			ScannedFiles:     stats.ScannedFiles,
			MediaIndexed:     stats.MediaIndexed,
			NewAssets:        stats.NewAssets,
			DuplicateHits:    stats.DuplicateHits,
			SkippedUnchanged: stats.SkippedUnchanged,
			BytesHashed:      stats.TotalBytesHashed,
			CurrentFile:      currentName,
		})
	}

	err = filepath.WalkDir(absRoot, func(path string, d fs.DirEntry, walkErr error) error {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if walkErr != nil {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if strings.HasPrefix(name, ".") && path != absRoot {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(name, ".") {
			return nil
		}

		stats.ScannedFiles++
		mediaType, ok := media.ClassifyMedia(path)
		if !ok {
			stats.SkippedNonMedia++
			return nil
		}

		fInfo, err := d.Info()
		if err != nil || !fInfo.Mode().IsRegular() || dataless(fInfo) {
			return nil
		}
		if prevSize, prevSHA, ok := db.GetReplicaQuickCheck(src.ID, path); ok && prevSize == fInfo.Size() && prevSHA != "" {
			stats.MediaIndexed++
			stats.SkippedUnchanged++
			reportProgress(name, false)
			return nil
		}
		reportProgress(name, false)
		hash, err := media.HashFileSHA256(path)
		if err != nil {
			return nil
		}

		meta, captureTime, dateSource, reliable := fileMetadata(path, kind, fInfo.ModTime())
		pairGroup, pairRole := media.PairSignature(path)
		category := media.DetectCategory(name)

		var fp media.ImageFingerprint
		if mediaType == domain.MediaPhoto {
			if computed, fpErr := media.ComputeImageFingerprint(path); fpErr == nil {
				fp = computed
			}
		}
		fp.Width, fp.Height = meta.DisplaySize(fp.Width, fp.Height)
		score := media.ComputeQualityScoreWithDims(kind, mediaType, fInfo.Size(), reliable, fp.Width, fp.Height)

		relDir := ""
		if rel, relErr := filepath.Rel(absRoot, filepath.Dir(path)); relErr == nil {
			relDir = ledger.NormalizeOriginDir(rel)
		}

		_, _, isDup, err := db.UpsertAssetReplica(ledger.IngestItem{
			SourceID:       src.ID,
			URI:            path,
			OriginDir:      relDir,
			OriginalName:   name,
			SizeBytes:      fInfo.Size(),
			SHA256:         hash,
			PerceptualHash: fp.PerceptualHash,
			Width:          fp.Width,
			Height:         fp.Height,
			MediaType:      mediaType,
			CaptureTime:    captureTime,
			Metadata:       meta,
			DateSource:     dateSource,
			DateReliable:   reliable,
			PairGroup:      pairGroup,
			PairRole:       pairRole,
			BurstID:        media.ExtractBurstID(name),
			Category:       category,
			QualityScore:   score,
		})
		if err != nil {
			return err
		}

		stats.MediaIndexed++
		stats.TotalBytesHashed += fInfo.Size()
		if isDup {
			stats.DuplicateHits++
		} else {
			stats.NewAssets++
		}
		reportProgress(name, false)
		return nil
	})
	reportProgress("", true)
	if err != nil {
		return stats, err
	}

	_ = db.MarkSourceScanned(src.ID)
	return stats, nil
}
