package planner

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
)

type PlanOptions struct {
	ScreenshotMode    string `json:"screenshot_mode,omitempty"`     // "compress" | "original" | "skip"
	ScreenshotQuality int    `json:"screenshot_quality,omitempty"`  // 55..95
	ScreenshotMaxEdge int    `json:"screenshot_max_edge,omitempty"` // 0 | 1920 | 2560
	BurstMode         string `json:"burst_mode,omitempty"`          // "best_only" | "all"
}

func newPlanID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return "pln_" + hex.EncodeToString(b)
}

func estimateCompressedScreenshotBytes(originalName string, sizeBytes int64) int64 {
	if sizeBytes <= 0 {
		return 0
	}
	ext := strings.ToLower(filepath.Ext(originalName))
	var est int64
	switch ext {
	case ".png", ".bmp", ".tif", ".tiff", ".heic", ".heif":
		est = sizeBytes / 4 // ~25% of source
	case ".jpg", ".jpeg":
		if sizeBytes > 300*1024 {
			est = (sizeBytes * 55) / 100 // ~55% of large JPEG
		} else {
			est = sizeBytes
		}
	default:
		est = sizeBytes
	}
	if est <= 0 {
		est = 1
	}
	if est > sizeBytes {
		est = sizeBytes
	}
	return est
}

// BuildArchivePlan creates a non-destructive dry-run archive plan from canonical replicas using legacy defaults.
func BuildArchivePlan(db *ledger.DB, targetKind domain.SourceKind, targetLocation string, persist bool) (domain.SyncPlan, error) {
	return BuildArchivePlanWithOptions(db, targetKind, targetLocation, persist, PlanOptions{})
}

// BuildArchivePlanWithOptions creates a non-destructive dry-run archive plan with optional screenshot compression
// and best-only burst filtering. When both opts.ScreenshotMode and opts.BurstMode are empty, exact legacy behavior
// (Quarantine/<category>/<name>) is preserved for full backward compatibility.
func BuildArchivePlanWithOptions(db *ledger.DB, targetKind domain.SourceKind, targetLocation string, persist bool, opts PlanOptions) (domain.SyncPlan, error) {
	familyID, _, err := db.EnsureDefaultFamily()
	if err != nil {
		return domain.SyncPlan{}, err
	}
	assets, err := db.ListAssets(100000)
	if err != nil {
		return domain.SyncPlan{}, err
	}

	legacyMode := opts.ScreenshotMode == "" && opts.BurstMode == ""

	ssMode := opts.ScreenshotMode
	ssQuality := opts.ScreenshotQuality
	ssMaxEdge := opts.ScreenshotMaxEdge
	burstMode := opts.BurstMode

	if !legacyMode {
		if ssMode == "" {
			ssMode = "compress"
		}
		if ssQuality <= 0 {
			ssQuality = 78
		} else if ssQuality < 55 {
			ssQuality = 55
		} else if ssQuality > 95 {
			ssQuality = 95
		}
		if ssMaxEdge <= 0 {
			ssMaxEdge = 1920
		}
		if burstMode == "" {
			burstMode = "all"
		}
	}

	skipBurstAssets := map[string]bool{}
	if !legacyMode && burstMode == "best_only" {
		if stacks, bErr := db.ListBurstStacks(8, 14); bErr == nil {
			for _, st := range stacks {
				for _, a := range st.Assets {
					if a.ID != st.CoverAssetID {
						skipBurstAssets[a.ID] = true
					}
				}
			}
		}
	}

	archivedByAsset, archivedBySHA, err := db.ListArchivedAssetIDsForTarget(targetLocation)
	if err != nil {
		return domain.SyncPlan{}, err
	}

	plan := domain.SyncPlan{
		ID:             newPlanID(),
		FamilyID:       familyID,
		TargetKind:     targetKind,
		TargetLocation: targetLocation,
		Status:         "dry_run",
		CreatedAt:      time.Now().UTC(),
		Items:          []domain.SyncPlanItem{},
	}
	if !legacyMode {
		plan.ScreenshotMode = ssMode
		plan.BurstMode = burstMode
	}

	for _, a := range assets {
		if a.CanonicalReplicaID == "" {
			continue
		}
		rep, err := db.GetReplicaByID(a.CanonicalReplicaID)
		if err != nil {
			continue
		}

		existingRec, alreadyArchived := archivedByAsset[a.ID]
		if !alreadyArchived && a.PrimarySHA256 != "" {
			existingRec, alreadyArchived = archivedBySHA[a.PrimarySHA256]
		}
		if alreadyArchived {
			plan.AlreadyArchivedCount++
			plan.Items = append(plan.Items, domain.SyncPlanItem{
				AssetID:       a.ID,
				ReplicaID:     rep.ID,
				Action:        domain.ActionSkipArchived,
				SourceURI:     rep.URI,
				TargetRelPath: existingRec.DestRelPath,
				SizeBytes:     rep.SizeBytes,
				Reason:        "already_archived_in_index",
			})
			continue
		}

		folder := "UnknownDate"
		if a.CaptureTime != nil && !a.CaptureTime.IsZero() {
			folder = fmt.Sprintf("%04d/%02d", a.CaptureTime.Year(), a.CaptureTime.Month())
		}

		if legacyMode {
			var relPath string
			action := domain.ActionArchiveCopy
			reason := "canonical_master"

			if a.Category == domain.CategoryScreenshot || a.Category == domain.CategoryNonPhoto {
				action = domain.ActionQuarantine
				reason = "isolated_non_family_media"
				relPath = filepath.ToSlash(filepath.Join("Quarantine", string(a.Category), rep.OriginalName))
				plan.QuarantineCount++
			} else {
				relPath = filepath.ToSlash(filepath.Join("FamilyArchive", folder, rep.OriginalName))
				plan.CopyCount++
				plan.TotalCopyBytes += rep.SizeBytes
			}

			plan.Items = append(plan.Items, domain.SyncPlanItem{
				AssetID:       a.ID,
				ReplicaID:     rep.ID,
				Action:        action,
				SourceURI:     rep.URI,
				TargetRelPath: relPath,
				SizeBytes:     rep.SizeBytes,
				Reason:        reason,
			})
			continue
		}

		// Aligned Storage Mode (with screenshot policy + optional best_only burst filtering)
		if skipBurstAssets[a.ID] {
			plan.BurstSkippedCount++
			plan.Items = append(plan.Items, domain.SyncPlanItem{
				AssetID:       a.ID,
				ReplicaID:     rep.ID,
				Action:        domain.ActionSkipBurst,
				SourceURI:     rep.URI,
				TargetRelPath: "",
				SizeBytes:     rep.SizeBytes,
				Reason:        "redundant_burst_frame_best_only",
			})
			continue
		}

		if a.Category == domain.CategoryScreenshot {
			switch ssMode {
			case "compress":
				ext := filepath.Ext(rep.OriginalName)
				stem := strings.TrimSuffix(rep.OriginalName, ext)
				relPath := filepath.ToSlash(filepath.Join("Screenshots", folder, stem+".jpg"))
				estBytes := estimateCompressedScreenshotBytes(rep.OriginalName, rep.SizeBytes)
				plan.CompressCount++
				if rep.SizeBytes > estBytes {
					plan.EstimatedSavedBytes += rep.SizeBytes - estBytes
				}
				plan.EstimatedWriteBytes += estBytes
				plan.Items = append(plan.Items, domain.SyncPlanItem{
					AssetID:        a.ID,
					ReplicaID:      rep.ID,
					Action:         domain.ActionArchiveCompress,
					SourceURI:      rep.URI,
					TargetRelPath:  relPath,
					SizeBytes:      rep.SizeBytes,
					Reason:         fmt.Sprintf("screenshot_compressed_q%d", ssQuality),
					Compress:       true,
					Quality:        ssQuality,
					MaxEdge:        ssMaxEdge,
					EstimatedBytes: estBytes,
				})
			case "original":
				relPath := filepath.ToSlash(filepath.Join("Screenshots", folder, rep.OriginalName))
				plan.CopyCount++
				plan.TotalCopyBytes += rep.SizeBytes
				plan.EstimatedWriteBytes += rep.SizeBytes
				plan.Items = append(plan.Items, domain.SyncPlanItem{
					AssetID:       a.ID,
					ReplicaID:     rep.ID,
					Action:        domain.ActionArchiveCopy,
					SourceURI:     rep.URI,
					TargetRelPath: relPath,
					SizeBytes:     rep.SizeBytes,
					Reason:        "screenshot_original",
				})
			case "skip":
				plan.SkipCount++
				plan.Items = append(plan.Items, domain.SyncPlanItem{
					AssetID:       a.ID,
					ReplicaID:     rep.ID,
					Action:        domain.ActionSkipScreenshot,
					SourceURI:     rep.URI,
					TargetRelPath: "",
					SizeBytes:     rep.SizeBytes,
					Reason:        "screenshot_skipped",
				})
			default:
				// Fallback to original copy if unknown mode
				relPath := filepath.ToSlash(filepath.Join("Screenshots", folder, rep.OriginalName))
				plan.CopyCount++
				plan.TotalCopyBytes += rep.SizeBytes
				plan.EstimatedWriteBytes += rep.SizeBytes
				plan.Items = append(plan.Items, domain.SyncPlanItem{
					AssetID:       a.ID,
					ReplicaID:     rep.ID,
					Action:        domain.ActionArchiveCopy,
					SourceURI:     rep.URI,
					TargetRelPath: relPath,
					SizeBytes:     rep.SizeBytes,
					Reason:        "screenshot_original",
				})
			}
			continue
		}

		if a.Category == domain.CategoryNonPhoto {
			relPath := filepath.ToSlash(filepath.Join("Quarantine", string(a.Category), rep.OriginalName))
			plan.QuarantineCount++
			plan.EstimatedWriteBytes += rep.SizeBytes
			plan.Items = append(plan.Items, domain.SyncPlanItem{
				AssetID:       a.ID,
				ReplicaID:     rep.ID,
				Action:        domain.ActionQuarantine,
				SourceURI:     rep.URI,
				TargetRelPath: relPath,
				SizeBytes:     rep.SizeBytes,
				Reason:        "isolated_non_family_media",
			})
			continue
		}

		// Normal family photo / video / raw
		relPath := filepath.ToSlash(filepath.Join("FamilyArchive", folder, rep.OriginalName))
		plan.CopyCount++
		plan.TotalCopyBytes += rep.SizeBytes
		plan.EstimatedWriteBytes += rep.SizeBytes
		plan.Items = append(plan.Items, domain.SyncPlanItem{
			AssetID:       a.ID,
			ReplicaID:     rep.ID,
			Action:        domain.ActionArchiveCopy,
			SourceURI:     rep.URI,
			TargetRelPath: relPath,
			SizeBytes:     rep.SizeBytes,
			Reason:        "canonical_master",
		})
	}

	// Count redundant exact-duplicate replicas that will automatically be skipped.
	clusters, err := db.ListDuplicateClusters()
	if err == nil {
		for _, c := range clusters {
			for _, r := range c.Replicas {
				if r.ID == c.CanonicalID {
					continue
				}
				plan.SkipCount++
				plan.Items = append(plan.Items, domain.SyncPlanItem{
					AssetID:       c.AssetID,
					ReplicaID:     r.ID,
					Action:        domain.ActionSkipDuplicate,
					SourceURI:     r.URI,
					TargetRelPath: "",
					SizeBytes:     r.SizeBytes,
					Reason:        "exact_duplicate_of_canonical",
				})
			}
		}
	}

	plan.TotalItems = len(plan.Items)
	if persist {
		raw, _ := json.Marshal(plan.Items)
		if err := db.SavePlan(plan, string(raw)); err != nil {
			return plan, err
		}
	}
	return plan, nil
}
