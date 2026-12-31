package planner

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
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
	input, err := loadArchiveInput(db, opts.BurstMode, false)
	if err != nil {
		return domain.SyncPlan{}, err
	}
	return input.build(db, targetKind, targetLocation, persist, opts)
}

// BuildArchiveTargets freezes one selection for both destinations. Only the
// already-archived lookup and therefore the remaining work differ per target.
func BuildArchiveTargets(db *ledger.DB, cfg domain.ArchiveConfig) ([]domain.SyncPlan, error) {
	return buildArchiveTargets(db, cfg, false)
}

// BuildLocalArchiveTrial uses the normal archive selection and destination.
// Only the selected writes belong to the trial, including its item and byte totals.
func BuildLocalArchiveTrial(db *ledger.DB, cfg domain.ArchiveConfig) ([]domain.SyncPlan, error) {
	if cfg.TargetKind != domain.SourceLocal {
		return nil, fmt.Errorf("trial requires a local archive destination")
	}
	return buildArchiveTargets(db, cfg, true)
}

func buildArchiveTargets(db *ledger.DB, cfg domain.ArchiveConfig, trial bool) ([]domain.SyncPlan, error) {
	opts := PlanOptions{ScreenshotMode: cfg.ScreenshotMode, ScreenshotQuality: cfg.ScreenshotQuality,
		ScreenshotMaxEdge: cfg.ScreenshotMaxEdge, BurstMode: cfg.BurstMode}
	input, err := loadArchiveInput(db, opts.BurstMode, true)
	if err != nil {
		return nil, err
	}
	if trial {
		input.trial = true
		input.clusters = nil // Duplicate paths have already been resolved to one master.
	}
	plans := []domain.SyncPlan{}
	if cfg.TargetKind == domain.SourceLocal || cfg.TargetKind == domain.ArchiveBoth {
		local, err := input.build(db, domain.SourceLocal, cfg.TargetLocation, false, opts)
		if err != nil {
			return nil, err
		}
		plans = append(plans, local)
	}
	if cfg.TargetKind == domain.SourceS3OSS || cfg.TargetKind == domain.ArchiveBoth {
		var originals map[string]bool
		if cfg.TargetKind == domain.ArchiveBoth {
			originals, err = input.preferLocalArchive(db, cfg)
			if err != nil {
				return nil, err
			}
		}
		cloud, err := input.build(db, domain.SourceS3OSS, cfg.CloudLocation, false, opts)
		if err != nil {
			return nil, err
		}
		for i := range cloud.Items {
			item := &cloud.Items[i]
			if originals[item.AssetID] && (item.Action == domain.ActionArchiveCopy || item.Action == domain.ActionArchiveCompress || item.Action == domain.ActionQuarantine) {
				item.Reason = "local_archive_backfill"
			}
		}
		plans = append(plans, cloud)
	}
	return plans, nil
}

// Prefer exact local archive bytes for the cloud leg, including assets whose
// last active input was released. Feed them through the normal policy filters.
func (in *archiveInput) preferLocalArchive(db *ledger.DB, cfg domain.ArchiveConfig) (map[string]bool, error) {
	originals, err := db.LocalArchiveOriginals(cfg.TargetLocation)
	if err != nil {
		return nil, err
	}
	existing := make(map[string]int, len(in.assets))
	for i, a := range in.assets {
		existing[a.ID] = i
	}
	selected := make(map[string]bool)
	released := make(map[string]bool)
	dirs := cleanupDirs{}
	for _, a := range originals {
		if _, err := dirs.archiveSource(canonicalSource(a)); err != nil || !ledger.ArchiveOriginalPath(cfg.TargetLocation, a.CanonicalURI) {
			continue
		}
		if i, ok := existing[a.ID]; ok {
			in.assets[i] = a
		} else {
			in.assets = append(in.assets, a)
			released[a.ID] = true
		}
		selected[a.ID] = true
		delete(in.unavailable, a.ID)
	}
	if cfg.BurstMode == "best_only" && len(released) > 0 {
		stacks, err := db.ListArchiveBurstStacks(cfg.TargetLocation, released)
		if err != nil {
			return nil, err
		}
		for _, stack := range stacks {
			for _, frame := range stack.Assets {
				if frame.ID != stack.CoverAssetID {
					in.skipBurst[frame.ID] = true
				}
			}
		}
	}
	return selected, nil
}

type archiveInput struct {
	familyID    string
	assets      []domain.Asset
	clusters    []domain.DedupeCluster
	skipBurst   map[string]bool
	unavailable map[string]bool
	localFiles  bool
	trial       bool
}

func loadArchiveInput(db *ledger.DB, burstMode string, localFiles bool) (archiveInput, error) {
	in := archiveInput{skipBurst: make(map[string]bool), localFiles: localFiles}
	var err error
	if in.familyID, _, err = db.EnsureDefaultFamily(); err != nil {
		return in, err
	}
	if in.assets, err = db.ListAssets(math.MaxInt); err != nil {
		return in, err
	}
	if in.clusters, err = db.ListDuplicateClusters(); err != nil {
		return in, err
	}
	if err := in.selectBursts(context.Background(), db, burstMode); err != nil {
		return in, err
	}
	if localFiles {
		// Older ledgers can have canonical paths inside a Photos package.
		// Apply must never read them. Use the same metadata-only guard here
		// so a protected or missing master cannot block every automatic batch.
		dirs := cleanupDirs{}
		in.unavailable = make(map[string]bool)
		var ids []string
		for _, a := range in.assets {
			if _, err := dirs.archiveSource(canonicalSource(a)); err != nil {
				ids = append(ids, a.ID)
				in.unavailable[a.ID] = true
			}
		}
		// Duplicate clusters list only assets with two or more local paths.
		// A single matching file is sufficient to archive a remote master.
		replicas, _, err := db.ListActiveReplicasForAssets(ids)
		if err != nil {
			return in, err
		}
		selected := make(map[string]string)
		for i := range in.assets {
			a := &in.assets[i]
			for _, rep := range replicas[a.ID] {
				if rep.ID == a.CanonicalReplicaID || rep.SHA256 != a.PrimarySHA256 || !filepath.IsAbs(rep.URI) {
					continue
				}
				if _, err := dirs.archiveSource(rep); err != nil {
					continue
				}
				a.CanonicalReplicaID, a.CanonicalURI = rep.ID, rep.URI
				a.OriginalName, a.SizeBytes = rep.OriginalName, rep.SizeBytes
				selected[a.ID] = rep.ID
				delete(in.unavailable, a.ID)
				break
			}
		}
		for i, c := range in.clusters {
			if id := selected[c.AssetID]; id != "" {
				in.clusters[i].CanonicalID = id
			}
		}
	}
	return in, nil
}

const (
	trialMaxPhotos      = 10
	trialMaxSourceBytes = 100 << 20
)

// ListAssets joins active canonical replicas. Apply rechecks the actual
// replica in the ledger and verifies the bytes, even after a fallback.
func canonicalSource(a domain.Asset) domain.Replica {
	return domain.Replica{URI: a.CanonicalURI, Status: "active", SizeBytes: a.SizeBytes, SHA256: a.PrimarySHA256}
}

// Test openability without decoding or hashing the library. Apply revalidates
// the source and digest before publishing anything at the destination.
func (dirs cleanupDirs) readableTrialPhoto(a domain.Asset) bool {
	if a.MediaType != domain.MediaPhoto || a.Category == domain.CategoryNonPhoto || !filepath.IsAbs(a.CanonicalURI) {
		return false
	}
	rep := canonicalSource(a)
	if _, err := dirs.archiveSource(rep); err != nil {
		return false
	}
	f, err := os.Open(rep.URI)
	if err != nil {
		return false
	}
	return f.Close() == nil
}

func (in archiveInput) build(db *ledger.DB, targetKind domain.SourceKind, targetLocation string, persist bool, opts PlanOptions) (domain.SyncPlan, error) {
	legacyMode := !in.trial && opts.ScreenshotMode == "" && opts.BurstMode == ""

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
		if ssMaxEdge < 0 || (!in.localFiles && ssMaxEdge == 0) {
			ssMaxEdge = 1920
		}
		if burstMode == "" {
			burstMode = "all"
		}
	}

	archivedByAsset, archivedBySHA, err := db.ListArchivedAssetIDsForTarget(targetLocation)
	if err != nil {
		return domain.SyncPlan{}, err
	}

	plan := domain.SyncPlan{
		ID:             newPlanID(),
		FamilyID:       in.familyID,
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

	dirs := cleanupDirs{}
	remaining := int64(trialMaxSourceBytes)
	for _, a := range in.assets {
		if in.trial && (len(plan.Items) >= trialMaxPhotos || remaining == 0) {
			break
		}
		if a.CanonicalReplicaID == "" {
			continue
		}
		rep := domain.Replica{ID: a.CanonicalReplicaID, URI: a.CanonicalURI, SizeBytes: a.SizeBytes, OriginalName: filepath.Base(a.OriginalName)}

		existingRec, alreadyArchived := archivedByAsset[a.ID]
		if !alreadyArchived && a.PrimarySHA256 != "" {
			existingRec, alreadyArchived = archivedBySHA[a.PrimarySHA256]
		}
		if alreadyArchived && in.localFiles && targetKind == domain.SourceLocal {
			alreadyArchived = dirs.localArchivePresent(existingRec)
		}
		if in.trial {
			if alreadyArchived || in.skipBurst[a.ID] || a.SizeBytes > remaining ||
				(a.Category == domain.CategoryScreenshot && ssMode == "skip") || !dirs.readableTrialPhoto(a) {
				continue
			}
			remaining -= a.SizeBytes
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

		if in.unavailable[a.ID] && (legacyMode || (!in.skipBurst[a.ID] && !(a.Category == domain.CategoryScreenshot && ssMode == "skip"))) {
			plan.NonLocalCount++
			plan.Items = append(plan.Items, domain.SyncPlanItem{AssetID: a.ID, ReplicaID: rep.ID,
				Action: domain.ActionSkipNonLocal, SizeBytes: rep.SizeBytes, Reason: "no_local_replica"})
			continue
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
		if in.skipBurst[a.ID] {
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
	for _, c := range in.clusters {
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

	plan.TotalItems = len(plan.Items)
	if persist {
		raw, _ := json.Marshal(plan.Items)
		if err := db.SavePlan(plan, string(raw)); err != nil {
			return plan, err
		}
	}
	return plan, nil
}

func (in *archiveInput) selectBursts(ctx context.Context, db *ledger.DB, burstMode string) error {
	if burstMode == "best_only" {
		stacks, err := db.ListBurstStacksContext(ctx, 8, 14)
		if err != nil {
			return err
		}
		for _, st := range stacks {
			for _, a := range st.Assets {
				if a.ID != st.CoverAssetID {
					in.skipBurst[a.ID] = true
				}
			}
		}
	}

	return nil
}

// TierDefaultDir resolves the directory once per destination during preview. The planner
// still validates every target (including links and inaccessible directories)
// and recorded destinations always take precedence over the default.
func TierDefaultDir(root, suffix string) string {
	legacy := filepath.Join(root, "HomeRoll-"+suffix)
	if _, err := os.Lstat(legacy); os.IsNotExist(err) {
		return filepath.Join(root, "RollMori-"+suffix)
	}
	return legacy
}

// BuildLocalRepair applies the saved archive policies to a single input and
// group. Prefer a usable replica from that input, once per logical asset.
func BuildLocalRepair(ctx context.Context, db *ledger.DB, cfg domain.ArchiveConfig, sourceID, group string) ([]domain.SyncPlan, error) {
	var candidates []domain.Asset
	var err error
	if domain.IsAdviceGroup(group) {
		_, candidates, err = ArchiveAdvice(ctx, db, &cfg, sourceID, group)
	} else {
		candidates, err = db.LocalRepairCandidates(ctx, cfg, sourceID, group)
	}
	if err != nil {
		return nil, err
	}
	in := archiveInput{localFiles: true, unavailable: map[string]bool{}, skipBurst: map[string]bool{}}
	dirs := cleanupDirs{}
	for _, a := range candidates {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		i := len(in.assets) - 1
		duplicate := i >= 0 && in.assets[i].ID == a.ID
		if duplicate && !in.unavailable[a.ID] {
			continue
		}
		_, err := dirs.archiveSource(canonicalSource(a))
		if duplicate {
			if err == nil {
				in.assets[i] = a
				delete(in.unavailable, a.ID)
			}
			continue
		}
		in.familyID = a.FamilyID
		in.assets = append(in.assets, a)
		in.unavailable[a.ID] = err != nil
	}
	if len(in.assets) > 0 {
		if err := in.selectBursts(ctx, db, cfg.BurstMode); err != nil {
			return nil, err
		}
	}
	plan, err := in.build(db, domain.SourceLocal, cfg.TargetLocation, false, PlanOptions{ScreenshotMode: cfg.ScreenshotMode, ScreenshotQuality: cfg.ScreenshotQuality, ScreenshotMaxEdge: cfg.ScreenshotMaxEdge, BurstMode: cfg.BurstMode})
	// Use the same managed layout as the tier writer for new full originals.
	// Keep compression, quarantine and ordinary repair policies intact.
	if err == nil && (group == "unregistered" || domain.IsAdviceGroup(group)) && plan.CopyCount > 0 {
		dir := filepath.Base(TierDefaultDir(cfg.TargetLocation, "Originals"))
		hashes := make(map[string]string, len(in.assets))
		for _, a := range in.assets {
			hashes[a.ID] = a.PrimarySHA256
		}
		for i := range plan.Items {
			item := &plan.Items[i]
			if item.Action != domain.ActionArchiveCopy {
				continue
			}
			sha := hashes[item.AssetID]
			if len(sha) != 64 {
				return nil, fmt.Errorf("invalid original digest")
			}
			rel := filepath.Join(dir, sha[:2], sha+filepath.Ext(item.SourceURI))
			if !ledger.ValidTierArchivePath(cfg.TargetLocation, sha, rel, filepath.Join(cfg.TargetLocation, rel)) {
				return nil, fmt.Errorf("invalid original destination")
			}
			item.TargetRelPath = filepath.ToSlash(rel)
		}
	}
	return []domain.SyncPlan{plan}, err
}
