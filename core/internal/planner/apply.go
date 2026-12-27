package planner

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
	"github.com/zhoushoujianwork/homeroll/core/internal/media"
)

type ApplyProgress struct {
	TotalItems      int    `json:"total_items"`
	ProcessedItems  int    `json:"processed_items"`
	CopiedCount     int    `json:"copied_count"`
	CompressedCount int    `json:"compressed_count"`
	SkippedExisting int    `json:"skipped_existing"`
	SkippedArchived int    `json:"skipped_archived,omitempty"`
	SkippedNonLocal int    `json:"skipped_non_local"`
	BytesWritten    int64  `json:"bytes_written"`
	BytesSaved      int64  `json:"bytes_saved"`
	CurrentFile     string `json:"current_file,omitempty"`
}

// ApplyLocalPlan executes a previously generated dry-run plan to a local/external target directory.
// Source files are strictly read-only and never mutated or deleted. Re-running is idempotent.
func ApplyLocalPlan(db *ledger.DB, planID string, confirm bool) (domain.ApplyResult, error) {
	return ApplyLocalPlanWithProgress(context.Background(), db, planID, confirm, nil)
}

// ApplyLocalPlanWithProgress executes a dry-run plan with cancellable context and live progress reporting.
// Supports lossless copy, atomic screenshot JPEG compression, best-only burst skip, and clean non-local skip.
func ApplyLocalPlanWithProgress(ctx context.Context, db *ledger.DB, planID string, confirm bool, onProgress func(ApplyProgress)) (domain.ApplyResult, error) {
	if !confirm {
		return domain.ApplyResult{}, fmt.Errorf("explicit confirm=true is required to apply plan %s", planID)
	}
	plan, err := db.GetPlanByID(planID)
	if err != nil {
		return domain.ApplyResult{}, fmt.Errorf("load plan %s: %w", planID, err)
	}
	return applyLocal(ctx, db, plan, true, onProgress)
}

// ApplyLocalTarget is one leg of a confirmed archive. The batch owner marks
// the configuration aligned only after all destinations succeed.
func ApplyLocalTarget(ctx context.Context, db *ledger.DB, plan domain.SyncPlan, confirm bool, onProgress func(ApplyProgress)) (domain.ApplyResult, error) {
	if !confirm || plan.TargetKind != domain.SourceLocal || plan.ID == "" {
		return domain.ApplyResult{}, fmt.Errorf("a confirmed local preview is required")
	}
	return applyLocal(ctx, db, plan, false, onProgress)
}

func applyLocal(ctx context.Context, db *ledger.DB, plan domain.SyncPlan, persisted bool, onProgress func(ApplyProgress)) (domain.ApplyResult, error) {
	if plan.TargetKind != domain.SourceLocal && plan.TargetKind != domain.SourceGooglePhotos {
		return domain.ApplyResult{}, fmt.Errorf("direct apply currently supports local/staging targets, got %s", plan.TargetKind)
	}
	if strings.TrimSpace(plan.TargetLocation) == "" {
		return domain.ApplyResult{}, fmt.Errorf("plan target_location is empty")
	}

	absTarget, err := filepath.Abs(plan.TargetLocation)
	if err != nil {
		return domain.ApplyResult{}, err
	}
	if err := os.MkdirAll(absTarget, 0o755); err != nil {
		return domain.ApplyResult{}, fmt.Errorf("create target root: %w", err)
	}

	res := domain.ApplyResult{
		PlanID:         plan.ID,
		TargetLocation: absTarget,
		Status:         "applied",
	}

	total := len(plan.Items)
	lastEmit := time.Time{}
	emitProgress := func(processed int, currentFile string, force bool) {
		if onProgress == nil {
			return
		}
		now := time.Now()
		if !force && total > 50 && now.Sub(lastEmit) < 120*time.Millisecond {
			return
		}
		lastEmit = now
		onProgress(ApplyProgress{
			TotalItems:      total,
			ProcessedItems:  processed,
			CopiedCount:     res.CopiedCount,
			CompressedCount: res.CompressedCount,
			SkippedExisting: res.SkippedExisting,
			SkippedArchived: res.SkippedArchived,
			SkippedNonLocal: res.SkippedNonLocal,
			BytesWritten:    res.BytesWritten,
			BytesSaved:      res.BytesSaved,
			CurrentFile:     currentFile,
		})
	}

	recordTargetLoc := plan.TargetLocation
	recordArchived := func(item domain.SyncPlanItem, primarySHA, destRelPath, destAbsPath string, compressed bool, writtenBytes, savedBytes int64) {
		if primarySHA == "" && item.ReplicaID != "" {
			if rep, rErr := db.GetReplicaByID(item.ReplicaID); rErr == nil {
				primarySHA = rep.SHA256
			}
		}
		if savedBytes < 0 {
			savedBytes = 0
		}
		if err := db.UpsertArchivedRecord(domain.ArchivedRecord{
			AssetID:        item.AssetID,
			ReplicaID:      item.ReplicaID,
			PrimarySHA256:  primarySHA,
			TargetKind:     plan.TargetKind,
			TargetLocation: recordTargetLoc,
			DestRelPath:    destRelPath,
			DestAbsPath:    destAbsPath,
			Compressed:     compressed,
			SourceBytes:    item.SizeBytes,
			WrittenBytes:   writtenBytes,
			SavedBytes:     savedBytes,
			PlanID:         plan.ID,
			ArchivedAt:     time.Now().UTC(),
		}); err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("record archive: %v", err))
		}
	}

	writtenOps := 0
	for idx, item := range plan.Items {
		if ctx != nil && ctx.Err() != nil {
			res.Status = "cancelled"
			if persisted {
				_ = db.UpdatePlanStatus(plan.ID, res.Status)
			}
			return res, ctx.Err()
		}

		currentName := filepath.Base(item.SourceURI)
		if item.TargetRelPath != "" {
			currentName = filepath.Base(item.TargetRelPath)
		}

		switch item.Action {
		case domain.ActionSkipDuplicate:
			res.SkippedDuplicates++
			emitProgress(idx+1, currentName, false)
			continue
		case domain.ActionSkipBurst:
			res.SkippedBurst++
			emitProgress(idx+1, currentName, false)
			continue
		case domain.ActionSkipScreenshot:
			emitProgress(idx+1, currentName, false)
			continue
		case domain.ActionSkipArchived:
			res.SkippedArchived++
			emitProgress(idx+1, currentName, false)
			continue
		}

		// Non-local URIs (e.g. apple-photos://, s3://) are cleanly skipped rather than polluting Errors.
		if strings.Contains(item.SourceURI, "://") {
			res.SkippedNonLocal++
			emitProgress(idx+1, currentName, false)
			continue
		}

		if !filepath.IsLocal(filepath.FromSlash(item.TargetRelPath)) {
			return res, fmt.Errorf("invalid archive path")
		}
		var expected string
		if !persisted {
			rep, err := db.GetReplicaByID(item.ReplicaID)
			if err != nil || rep.Status != "active" || rep.URI != item.SourceURI || rep.AssetID != item.AssetID || !filepath.IsAbs(rep.URI) {
				return res, fmt.Errorf("archive source changed, rescan before continuing")
			}
			expected = rep.SHA256
			info, err := os.Lstat(rep.URI)
			if err != nil || !info.Mode().IsRegular() || info.Size() != item.SizeBytes {
				return res, fmt.Errorf("source missing or changed: %s", currentName)
			}
			if item.Action == domain.ActionArchiveCompress {
				hash, err := media.HashFileSHA256(rep.URI)
				if err != nil || hash != rep.SHA256 {
					return res, fmt.Errorf("source changed: %s", currentName)
				}
			}
		}
		destPath := filepath.Join(absTarget, filepath.FromSlash(item.TargetRelPath))
		if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("mkdir %s: %v", filepath.Dir(destPath), err))
			emitProgress(idx+1, currentName, false)
			continue
		}

		if item.Action == domain.ActionArchiveCompress {
			// Idempotent check: if compressed output already exists and is non-empty, skip cleanly.
			if st, statErr := os.Stat(destPath); statErr == nil && st.Size() > 0 {
				res.SkippedExisting++
				recordArchived(item, "", item.TargetRelPath, destPath, true, st.Size(), item.SizeBytes-st.Size())
				emitProgress(idx+1, currentName, false)
				continue
			}

			n, _, compErr := media.CompressImageToJPEG(item.SourceURI, destPath, item.Quality, item.MaxEdge)
			if compErr != nil {
				res.Errors = append(res.Errors, fmt.Sprintf("compress %s -> %s: %v", item.SourceURI, destPath, compErr))
				emitProgress(idx+1, currentName, false)
				continue
			}
			res.CompressedCount++
			res.BytesWritten += n
			var saved int64
			if item.SizeBytes > n {
				saved = item.SizeBytes - n
				res.BytesSaved += saved
			}
			recordArchived(item, "", item.TargetRelPath, destPath, true, n, saved)
			emitProgress(idx+1, currentName, false)
			writtenOps++
			if writtenOps%16 == 0 && !waitWithContext(ctx, 15*time.Millisecond) {
				res.Status = "cancelled"
				if persisted {
					_ = db.UpdatePlanStatus(plan.ID, res.Status)
				}
				return res, ctx.Err()
			}
			continue
		}

		srcHash, err := media.HashFileSHA256(item.SourceURI)
		if err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("hash source %s: %v", item.SourceURI, err))
			emitProgress(idx+1, currentName, false)
			continue
		}

		if expected != "" && expected != srcHash {
			return res, fmt.Errorf("source changed: %s", currentName)
		}

		// Idempotency & collision safety check: never overwrite a different file.
		if st, statErr := os.Stat(destPath); statErr == nil {
			existingHash, hErr := media.HashFileSHA256(destPath)
			if hErr == nil && existingHash == srcHash {
				res.SkippedExisting++
				recordArchived(item, srcHash, item.TargetRelPath, destPath, false, st.Size(), 0)
				emitProgress(idx+1, currentName, false)
				continue
			}
			ext := filepath.Ext(destPath)
			stem := strings.TrimSuffix(destPath, ext)
			destPath = fmt.Sprintf("%s_%s%s", stem, srcHash[:8], ext)
			if st2, statErr2 := os.Stat(destPath); statErr2 == nil {
				existingHash2, hErr2 := media.HashFileSHA256(destPath)
				if hErr2 == nil && existingHash2 == srcHash {
					res.SkippedExisting++
					actualRel := item.TargetRelPath
					if rel, rErr := filepath.Rel(absTarget, destPath); rErr == nil {
						actualRel = filepath.ToSlash(rel)
					}
					recordArchived(item, srcHash, actualRel, destPath, false, st2.Size(), 0)
					emitProgress(idx+1, currentName, false)
					continue
				}
			}
		}

		n, err := copyFileAtomic(item.SourceURI, destPath)
		if err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("copy %s -> %s: %v", item.SourceURI, destPath, err))
			emitProgress(idx+1, currentName, false)
			continue
		}
		res.BytesWritten += n
		if item.Action == domain.ActionQuarantine {
			res.QuarantinedCount++
		} else {
			res.CopiedCount++
		}
		actualRel := item.TargetRelPath
		if rel, rErr := filepath.Rel(absTarget, destPath); rErr == nil {
			actualRel = filepath.ToSlash(rel)
		}
		recordArchived(item, srcHash, actualRel, destPath, false, n, 0)
		emitProgress(idx+1, currentName, false)
		writtenOps++
		if writtenOps%16 == 0 && !waitWithContext(ctx, 15*time.Millisecond) {
			res.Status = "cancelled"
			if persisted {
				_ = db.UpdatePlanStatus(plan.ID, res.Status)
			}
			return res, ctx.Err()
		}
	}

	emitProgress(total, "", true)

	if len(res.Errors) > 0 {
		res.Status = "applied_with_warnings"
	}
	if persisted {
		_ = db.UpdatePlanStatus(plan.ID, res.Status)
		if len(res.Errors) == 0 {
			_ = db.MarkArchiveAligned(plan.ID)
		}
	}
	return res, nil
}

func copyFileAtomic(srcPath, dstPath string) (int64, error) {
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
