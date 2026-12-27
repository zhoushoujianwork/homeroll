package planner

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
	"github.com/zhoushoujianwork/homeroll/core/internal/media"
)

// ApplyLocalPlan executes a previously generated dry-run plan to a local/external target directory.
// Source files are strictly read-only and never mutated or deleted. Re-running is idempotent.
func ApplyLocalPlan(db *ledger.DB, planID string, confirm bool) (domain.ApplyResult, error) {
	if !confirm {
		return domain.ApplyResult{}, fmt.Errorf("explicit confirm=true is required to apply plan %s", planID)
	}
	plan, err := db.GetPlanByID(planID)
	if err != nil {
		return domain.ApplyResult{}, fmt.Errorf("load plan %s: %w", planID, err)
	}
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

	for _, item := range plan.Items {
		if item.Action == domain.ActionSkipDuplicate {
			res.SkippedDuplicates++
			continue
		}
		if item.TargetRelPath == "" {
			continue
		}
		// Only local filesystem paths can be copied directly in local/staging mode.
		if strings.Contains(item.SourceURI, "://") {
			res.Errors = append(res.Errors, fmt.Sprintf("skipped non-local source URI (download connector required): %s", item.SourceURI))
			continue
		}

		srcHash, err := media.HashFileSHA256(item.SourceURI)
		if err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("hash source %s: %v", item.SourceURI, err))
			continue
		}

		destPath := filepath.Join(absTarget, filepath.FromSlash(item.TargetRelPath))
		if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("mkdir %s: %v", filepath.Dir(destPath), err))
			continue
		}

		// Idempotency & collision safety check: never overwrite a different file.
		if _, statErr := os.Stat(destPath); statErr == nil {
			existingHash, hErr := media.HashFileSHA256(destPath)
			if hErr == nil && existingHash == srcHash {
				res.SkippedExisting++
				continue
			}
			ext := filepath.Ext(destPath)
			stem := strings.TrimSuffix(destPath, ext)
			destPath = fmt.Sprintf("%s_%s%s", stem, srcHash[:8], ext)
			if _, statErr2 := os.Stat(destPath); statErr2 == nil {
				existingHash2, hErr2 := media.HashFileSHA256(destPath)
				if hErr2 == nil && existingHash2 == srcHash {
					res.SkippedExisting++
					continue
				}
			}
		}

		n, err := copyFileAtomic(item.SourceURI, destPath)
		if err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("copy %s -> %s: %v", item.SourceURI, destPath, err))
			continue
		}
		res.BytesWritten += n
		if item.Action == domain.ActionQuarantine {
			res.QuarantinedCount++
		} else {
			res.CopiedCount++
		}
	}

	if len(res.Errors) > 0 {
		res.Status = "applied_with_warnings"
	}
	_ = db.UpdatePlanStatus(plan.ID, res.Status)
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
