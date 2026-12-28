package planner

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
	"github.com/zhoushoujianwork/homeroll/core/internal/media"
)

type CleanupCandidate struct {
	ClusterID       string `json:"cluster_id"`
	ClusterKind     string `json:"cluster_kind"` // exact | burst | post_align
	ReplicaID       string `json:"replica_id"`
	KeepReplicaID   string `json:"keep_replica_id,omitempty"`
	KeepArchivePath string `json:"keep_archive_path,omitempty"`
	OriginalName    string `json:"original_name"`
	URI             string `json:"uri"`
	Width           int    `json:"width,omitempty"`
	Height          int    `json:"height,omitempty"`
	SizeBytes       int64  `json:"size_bytes"`
	Distance        int    `json:"hamming_distance,omitempty"`
	Action          string `json:"action"` // move_to_trash | skip_non_local | skip_unverified | skip_archive_unverified
	Reason          string `json:"reason"`
}

type CleanupGroup struct {
	ClusterID        string             `json:"cluster_id"`
	ClusterKind      string             `json:"cluster_kind"`
	KeepReplicaID    string             `json:"keep_replica_id,omitempty"`
	KeepArchivePath  string             `json:"keep_archive_path,omitempty"`
	KeepOriginalName string             `json:"keep_original_name"`
	KeepURI          string             `json:"keep_uri"`
	KeepWidth        int                `json:"keep_width,omitempty"`
	KeepHeight       int                `json:"keep_height,omitempty"`
	KeepSizeBytes    int64              `json:"keep_size_bytes"`
	ReclaimableBytes int64              `json:"reclaimable_bytes"`
	Redundant        []CleanupCandidate `json:"redundant"`
}

type CleanupPlan struct {
	Scope               string         `json:"scope"`
	MaxDistance         int            `json:"max_distance"`
	GroupCount          int            `json:"group_count"`
	TrashableCount      int            `json:"trashable_count"`
	SkippedRemoteCount  int            `json:"skipped_remote_count"`
	SkippedOfflineCount int            `json:"skipped_offline_count,omitempty"`
	ReclaimableBytes    int64          `json:"reclaimable_bytes"`
	TargetLocation      string         `json:"target_location,omitempty"`
	KeepOneSource       *bool          `json:"keep_one_source,omitempty"`
	KeptSourceCount     int            `json:"kept_source_count,omitempty"`
	ArchiveOnline       *bool          `json:"archive_online,omitempty"`
	Groups              []CleanupGroup `json:"groups"`
}

type CleanupPreviewOptions struct {
	AssetID        string            `json:"asset_id,omitempty"`
	AssetIDs       []string          `json:"asset_ids,omitempty"`
	Scope          string            `json:"scope"`
	MaxDistance    int               `json:"max_distance"`
	Window         int               `json:"window"`
	KeepOverrides  map[string]string `json:"keep_overrides"`
	TargetLocation string            `json:"target_location"`
	KeepOneSource  *bool             `json:"keep_one_source"`
}

type CleanupActionItem struct {
	ClusterKind     string `json:"cluster_kind,omitempty"`
	ClusterID       string `json:"cluster_id,omitempty"`
	ReplicaID       string `json:"replica_id"`
	KeepReplicaID   string `json:"keep_replica_id,omitempty"`
	KeepArchivePath string `json:"keep_archive_path,omitempty"`
	Reason          string `json:"reason,omitempty"`
}

type CleanupResult struct {
	TrashedCount  int                 `json:"trashed_count"`
	SkippedCount  int                 `json:"skipped_count"`
	ReclaimedByte int64               `json:"reclaimed_bytes"`
	Logs          []ledger.CleanupLog `json:"logs"`
	Errors        []string            `json:"errors,omitempty"`
}

// EventPayload exposes only confirmed changes. If the active replicas cannot
// be checked, consumers can still refresh from the original counts-only event.
func (res CleanupResult) EventPayload(db *ledger.DB) map[string]any {
	payload := map[string]any{
		"trashed_count":   res.TrashedCount,
		"reclaimed_bytes": res.ReclaimedByte,
	}
	if ids, err := db.RemovedAssetIDs(res.Logs); err == nil {
		payload["removed_asset_ids"] = ids
	}
	return payload
}

type CleanupProgress struct {
	TotalItems     int    `json:"total_items"`
	ProcessedItems int    `json:"processed_items"`
	TrashedCount   int    `json:"trashed_count"`
	SkippedCount   int    `json:"skipped_count"`
	ReclaimedBytes int64  `json:"reclaimed_bytes"`
	CurrentFile    string `json:"current_file,omitempty"`
}

// MobileInboxStats summarizes active staging replicas in the per-device mobile inbox
// and how many of them have verified copies in the unified local archive and can be safely released.
type MobileInboxStats struct {
	StagingCount    int   `json:"staging_count"`
	StagingBytes    int64 `json:"staging_bytes"`
	ReleasableCount int   `json:"releasable_count"`
	ReleasableBytes int64 `json:"releasable_bytes"`
}

func resolveLocalArchiveTargetForMobileInbox(cfg domain.ArchiveConfig) (normTarget string, ok bool) {
	if cfg.TargetKind != domain.SourceLocal && cfg.TargetKind != domain.ArchiveBoth {
		return "", false
	}
	target := strings.TrimSpace(cfg.TargetLocation)
	if !isLocalTrashableURI(target) {
		return "", false
	}
	return filepath.Clean(target), true
}

// ComputeMobileInboxStats reports total staged mobile inbox files and the subset
// whose unified local archive copies are verified on disk and safe to release to Trash.
func ComputeMobileInboxStats(db *ledger.DB, inboxDir, deviceID string) (MobileInboxStats, error) {
	replicas, err := db.ListActiveMobileInboxReplicas(inboxDir, deviceID)
	if err != nil {
		return MobileInboxStats{}, err
	}
	if len(replicas) == 0 {
		return MobileInboxStats{}, nil
	}

	var stats MobileInboxStats
	cfg, cfgErr := db.GetArchiveConfig()
	normTarget := ""
	hasLocalTarget := false
	archiveOnline := false
	var archivedByAsset map[string]domain.ArchivedRecord
	dirs := cleanupDirs{}

	if cfgErr == nil {
		if t, ok := resolveLocalArchiveTargetForMobileInbox(cfg); ok {
			normTarget = t
			hasLocalTarget = true
			if dirs.checkDir(normTarget) == nil {
				if st, statErr := os.Stat(normTarget); statErr == nil && st.IsDir() {
					archiveOnline = true
				}
			}
			if archiveOnline {
				archivedByAsset, _, _ = db.ListArchivedAssetIDsForTarget(normTarget)
			}
		}
	}

	for _, r := range replicas {
		if hasLocalTarget && isPathInsideTarget(r.URI, normTarget) {
			continue
		}
		stats.StagingCount++
		stats.StagingBytes += r.SizeBytes
		if !archiveOnline || len(archivedByAsset) == 0 {
			continue
		}
		rec, ok := archivedByAsset[r.AssetID]
		if !ok {
			continue
		}
		if isLocalTrashableURI(rec.DestAbsPath) && filepath.Clean(r.URI) == filepath.Clean(rec.DestAbsPath) {
			continue
		}
		if !dirs.verifyArchivedFileOnDisk(rec) {
			continue
		}
		if _, err := dirs.indexedLocalFile(r); err != nil {
			continue
		}
		stats.ReleasableCount++
		stats.ReleasableBytes += r.SizeBytes
	}

	return stats, nil
}

// BuildMobileInboxReleasePlan computes a strictly read-only Dry-Run cleanup plan for releasing
// per-device mobile inbox staging files that are already verified in the unified local family archive.
func BuildMobileInboxReleasePlan(db *ledger.DB, inboxDir, deviceID string) (CleanupPlan, error) {
	cfg, err := db.GetArchiveConfig()
	if err != nil {
		return CleanupPlan{}, err
	}

	normTarget, hasLocalTarget := resolveLocalArchiveTargetForMobileInbox(cfg)
	dirs := cleanupDirs{}
	archiveOnline := false
	if hasLocalTarget && dirs.checkDir(normTarget) == nil {
		if st, statErr := os.Stat(normTarget); statErr == nil && st.IsDir() {
			archiveOnline = true
		}
	}

	archiveOnlineVal := archiveOnline
	plan := CleanupPlan{
		Scope:          "mobile_inbox",
		TargetLocation: normTarget,
		ArchiveOnline:  &archiveOnlineVal,
		Groups:         []CleanupGroup{},
	}

	replicas, err := db.ListActiveMobileInboxReplicas(inboxDir, deviceID)
	if err != nil {
		return plan, err
	}
	if len(replicas) == 0 {
		return plan, nil
	}

	var archivedByAsset map[string]domain.ArchivedRecord
	if hasLocalTarget {
		archivedByAsset, _, err = db.ListArchivedAssetIDsForTarget(normTarget)
		if err != nil {
			return plan, err
		}
	}

	groupOrder := make([]string, 0)
	groupByAsset := make(map[string]*CleanupGroup)
	for _, r := range replicas {
		if hasLocalTarget && isPathInsideTarget(r.URI, normTarget) {
			continue
		}
		rec, hasArchived := archivedByAsset[r.AssetID]
		if hasArchived && isLocalTrashableURI(rec.DestAbsPath) && filepath.Clean(r.URI) == filepath.Clean(rec.DestAbsPath) {
			continue
		}

		grp, exists := groupByAsset[r.AssetID]
		if !exists {
			keepOrig := r.OriginalName
			keepURI := ""
			keepPath := ""
			keepSize := r.SizeBytes
			if hasArchived {
				keepPath = rec.DestAbsPath
				keepURI = rec.DestAbsPath
				if rec.DestAbsPath != "" {
					keepOrig = filepath.Base(rec.DestAbsPath)
				}
				if rec.WrittenBytes > 0 {
					keepSize = rec.WrittenBytes
				} else if rec.SourceBytes > 0 {
					keepSize = rec.SourceBytes
				}
			}
			grp = &CleanupGroup{
				ClusterID:        r.AssetID,
				ClusterKind:      "mobile_inbox",
				KeepArchivePath:  keepPath,
				KeepOriginalName: keepOrig,
				KeepURI:          keepURI,
				KeepSizeBytes:    keepSize,
				Redundant:        []CleanupCandidate{},
			}
			groupByAsset[r.AssetID] = grp
			groupOrder = append(groupOrder, r.AssetID)
		}

		cand := CleanupCandidate{
			ClusterID:    r.AssetID,
			ClusterKind:  "mobile_inbox",
			ReplicaID:    r.ID,
			OriginalName: r.OriginalName,
			URI:          r.URI,
			Width:        r.Width,
			Height:       r.Height,
			SizeBytes:    r.SizeBytes,
		}
		if hasArchived {
			cand.KeepArchivePath = rec.DestAbsPath
		}

		if !hasLocalTarget || !archiveOnline || !hasArchived || !dirs.verifyArchivedFileOnDisk(rec) {
			cand.Action = "skip_unverified"
			cand.Reason = "尚未归档完成或归档盘离线，暂保留收件暂存"
			plan.SkippedOfflineCount++
		} else if _, err := dirs.indexedLocalFile(r); err != nil {
			cand.Action = "skip_unverified"
			cand.Reason = "无法核实本地暂存文件"
			if err == errPhotoLibrary || err == errSequenceFrame {
				cand.Reason = err.Error()
			}
			plan.SkippedOfflineCount++
		} else {
			cand.Action = "move_to_trash"
			cand.KeepArchivePath = rec.DestAbsPath
			cand.Reason = "已确认归档至统一目录，可安全释放手机暂存"
			grp.ReclaimableBytes += r.SizeBytes
			plan.TrashableCount++
			plan.ReclaimableBytes += r.SizeBytes
		}
		grp.Redundant = append(grp.Redundant, cand)
	}

	for _, assetID := range groupOrder {
		grp := groupByAsset[assetID]
		if len(grp.Redundant) > 0 {
			plan.Groups = append(plan.Groups, *grp)
		}
	}
	plan.GroupCount = len(plan.Groups)
	return plan, nil
}

func isLocalTrashableURI(uri string) bool {
	return uri != "" && !strings.Contains(uri, "://")
}

func isPathInsideTarget(uri, normTarget string) bool {
	if !isLocalTrashableURI(uri) || !isLocalTrashableURI(normTarget) {
		return false
	}
	cleanTarget := filepath.Clean(strings.TrimSpace(normTarget))
	cleanURI := filepath.Clean(strings.TrimSpace(uri))
	if absTarget, err := filepath.Abs(cleanTarget); err == nil {
		cleanTarget = absTarget
	}
	if absURI, err := filepath.Abs(cleanURI); err == nil {
		cleanURI = absURI
	}
	rel, err := filepath.Rel(cleanTarget, cleanURI)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return false
	}
	return true
}

func (dirs cleanupDirs) verifyArchivedFileOnDisk(rec domain.ArchivedRecord) bool {
	return !media.IsSequenceFrame(rec.DestAbsPath) && dirs.localArchivePresent(rec)
}

func (dirs cleanupDirs) localArchivePresent(rec domain.ArchivedRecord) bool {
	if rec.TargetKind != domain.SourceLocal || !isPathInsideTarget(rec.DestAbsPath, rec.TargetLocation) || dirs.checkPath(rec.DestAbsPath) != nil {
		return false
	}
	st, err := os.Lstat(rec.DestAbsPath)
	if err != nil || !st.Mode().IsRegular() || st.Size() <= 0 {
		return false
	}
	if rec.WrittenBytes > 0 && st.Size() != rec.WrittenBytes {
		return false
	}
	return true
}

// BuildCleanupPlanWithOptions dispatches to post-alignment, discarded-tag, or dedupe/burst cleanup preview.
func BuildCleanupPlanWithOptions(db *ledger.DB, opts CleanupPreviewOptions) (CleanupPlan, error) {
	if opts.AssetID != "" && opts.Scope != "exact" {
		return CleanupPlan{}, fmt.Errorf("asset_id requires scope=exact")
	}
	if opts.Scope == "post_align" {
		return BuildPostAlignCleanupPlan(db, opts.TargetLocation, opts.KeepOneSource)
	}
	if opts.Scope == "discarded" {
		return buildDiscardedCleanupPlan(db, buildSelectedAssetSet(opts.AssetIDs))
	}
	return buildCleanupPlan(context.Background(), db, opts)
}

func buildSelectedAssetSet(assetIDs []string) map[string]bool {
	if len(assetIDs) == 0 {
		return nil
	}
	selected := make(map[string]bool, len(assetIDs))
	for _, raw := range assetIDs {
		if id := strings.TrimSpace(raw); id != "" {
			selected[id] = true
		}
	}
	if len(selected) == 0 {
		return nil
	}
	return selected
}

// BuildDiscardedCleanupPlan previews recoverable OS Trash moves for local replicas explicitly
// tagged 「待清理」 (by Mobile or Desktop triage). Read-only Apple Photos / remote replicas and
// files inside the active local archive target are safely skipped.
func BuildDiscardedCleanupPlan(db *ledger.DB) (CleanupPlan, error) {
	return buildDiscardedCleanupPlan(db, nil)
}

func buildDiscardedCleanupPlan(db *ledger.DB, selectedSet map[string]bool) (CleanupPlan, error) {
	plan := CleanupPlan{
		Scope:  "discarded",
		Groups: []CleanupGroup{},
	}
	seenAssets := make(map[string]bool)
	assets := make([]domain.Asset, 0)
	for _, tag := range []string{"待清理", "discard"} {
		found, err := db.SearchAssets(ledger.AssetQuery{
			Tag:   tag,
			Limit: 5000,
		})
		if err != nil {
			return plan, err
		}
		for _, a := range found {
			if seenAssets[a.ID] {
				continue
			}
			if len(selectedSet) > 0 && !selectedSet[a.ID] {
				continue
			}
			seenAssets[a.ID] = true
			assets = append(assets, a)
		}
	}
	if len(assets) == 0 {
		return plan, nil
	}

	cfg, _ := db.GetArchiveConfig()
	localArchiveRoot := ""
	if cfg.Configured && (cfg.TargetKind == domain.SourceLocal || cfg.TargetKind == domain.ArchiveBoth) && isLocalTrashableURI(cfg.TargetLocation) {
		localArchiveRoot = filepath.Clean(strings.TrimSpace(cfg.TargetLocation))
	}

	assetIDs := make([]string, 0, len(assets))
	for _, a := range assets {
		assetIDs = append(assetIDs, a.ID)
	}
	replicasByAsset, _, err := db.ListActiveReplicasForAssets(assetIDs)
	if err != nil {
		return plan, err
	}

	var dirs cleanupDirs
	for _, a := range assets {
		reps := replicasByAsset[a.ID]
		if len(reps) == 0 {
			continue
		}
		var groupReclaim int64
		var cands []CleanupCandidate
		for _, r := range reps {
			cand := CleanupCandidate{
				ClusterID:    a.ID,
				ClusterKind:  "discarded",
				ReplicaID:    r.ID,
				OriginalName: r.OriginalName,
				URI:          r.URI,
				Width:        r.Width,
				Height:       r.Height,
				SizeBytes:    r.SizeBytes,
			}
			switch {
			case !isLocalTrashableURI(r.URI):
				cand.Action = "skip_non_local"
				cand.Reason = "只读系统相册或云端副本，安全跳过"
				plan.SkippedRemoteCount++
			case localArchiveRoot != "" && isPathInsideTarget(r.URI, localArchiveRoot):
				cand.Action = "skip_unverified"
				cand.Reason = "归档目标目录内受保护文件，已跳过"
				plan.SkippedOfflineCount++
			default:
				if checkErr := dirs.checkPath(r.URI); checkErr != nil {
					cand.Action = "skip_unverified"
					if errors.Is(checkErr, errPhotoLibrary) {
						cand.Reason = errPhotoLibrary.Error()
					} else {
						cand.Reason = "文件所在磁盘未挂载或路径不可访问"
					}
					plan.SkippedOfflineCount++
				} else if st, sErr := os.Lstat(r.URI); sErr != nil || !st.Mode().IsRegular() {
					cand.Action = "skip_unverified"
					cand.Reason = "本地文件已不存在或非普通文件"
					plan.SkippedOfflineCount++
				} else {
					cand.Action = "move_to_trash"
					cand.Reason = "手机/桌面标记「待清理」"
					plan.TrashableCount++
					plan.ReclaimableBytes += r.SizeBytes
					groupReclaim += r.SizeBytes
				}
			}
			cands = append(cands, cand)
		}
		if len(cands) > 0 {
			plan.Groups = append(plan.Groups, CleanupGroup{
				ClusterID:        a.ID,
				ClusterKind:      "discarded",
				KeepOriginalName: a.OriginalName,
				KeepSizeBytes:    a.SizeBytes,
				ReclaimableBytes: groupReclaim,
				Redundant:        cands,
			})
		}
	}
	plan.GroupCount = len(plan.Groups)
	return plan, nil
}

// BuildPostAlignCleanupPlan computes a strictly read-only Dry-Run cleanup preview for assets already archived
// to targetLocation, honoring keep_one_source (keep 1 canonical source vs. archive-only cleanup).
func BuildPostAlignCleanupPlan(db *ledger.DB, targetLocation string, keepOneSourceOverride *bool) (CleanupPlan, error) {
	cfg, err := db.GetArchiveConfig()
	if err != nil {
		return CleanupPlan{}, err
	}

	target := strings.TrimSpace(targetLocation)
	if target == "" {
		target = strings.TrimSpace(cfg.TargetLocation)
	}
	keepOne := cfg.KeepOneSource
	if keepOneSourceOverride != nil {
		keepOne = *keepOneSourceOverride
	}

	normTarget := target
	if normTarget != "" && !strings.Contains(normTarget, "://") {
		normTarget = filepath.Clean(normTarget)
	}

	if cfg.TargetKind != domain.SourceLocal || (cfg.Configured && normTarget != cfg.TargetLocation) || strings.Contains(normTarget, "://") {
		return CleanupPlan{}, fmt.Errorf("post-alignment cleanup requires the current local archive destination")
	}
	dirs := cleanupDirs{}
	archiveOnline := false
	if isLocalTrashableURI(normTarget) && dirs.checkDir(normTarget) == nil {
		if st, statErr := os.Stat(normTarget); statErr == nil && st.IsDir() {
			archiveOnline = true
		}
	}

	keepOneVal := keepOne
	archiveOnlineVal := archiveOnline
	plan := CleanupPlan{
		Scope:          "post_align",
		TargetLocation: normTarget,
		KeepOneSource:  &keepOneVal,
		ArchiveOnline:  &archiveOnlineVal,
		Groups:         []CleanupGroup{},
	}
	if normTarget == "" {
		return plan, nil
	}

	archivedByAsset, _, err := db.ListArchivedAssetIDsForTarget(normTarget)
	if err != nil {
		return plan, err
	}
	if len(archivedByAsset) == 0 {
		return plan, nil
	}

	assetIDs := make([]string, 0, len(archivedByAsset))
	for aid := range archivedByAsset {
		assetIDs = append(assetIDs, aid)
	}
	sort.Strings(assetIDs)

	replicasByAsset, canonicalByAsset, err := db.ListActiveReplicasForAssets(assetIDs)
	if err != nil {
		return plan, err
	}

	for _, assetID := range assetIDs {
		rec := archivedByAsset[assetID]
		allReps := replicasByAsset[assetID]
		if len(allReps) == 0 {
			continue
		}

		sourceReplicas := make([]domain.Replica, 0, len(allReps))
		for _, r := range allReps {
			if isPathInsideTarget(r.URI, normTarget) {
				continue
			}
			if isLocalTrashableURI(r.URI) && isLocalTrashableURI(rec.DestAbsPath) &&
				filepath.Clean(r.URI) == filepath.Clean(rec.DestAbsPath) {
				continue
			}
			sourceReplicas = append(sourceReplicas, r)
		}
		if len(sourceReplicas) == 0 {
			continue
		}

		archiveFileOK := dirs.verifyArchivedFileOnDisk(rec)

		if keepOne {
			keepRep := sourceReplicas[0]
			canonID := canonicalByAsset[assetID]
			for _, r := range sourceReplicas {
				if _, err := dirs.indexedLocalFile(r); err != nil {
					continue
				}
				keepRep = r
				if r.ID == canonID {
					break
				}
			}
			plan.KeptSourceCount++

			grp := CleanupGroup{
				ClusterID:        assetID,
				ClusterKind:      "post_align",
				KeepReplicaID:    keepRep.ID,
				KeepArchivePath:  rec.DestAbsPath,
				KeepOriginalName: keepRep.OriginalName,
				KeepURI:          keepRep.URI,
				KeepWidth:        keepRep.Width,
				KeepHeight:       keepRep.Height,
				KeepSizeBytes:    keepRep.SizeBytes,
				Redundant:        []CleanupCandidate{},
			}

			for _, r := range sourceReplicas {
				if r.ID == keepRep.ID {
					continue
				}
				cand := CleanupCandidate{
					ClusterID:       assetID,
					ClusterKind:     "post_align",
					ReplicaID:       r.ID,
					KeepReplicaID:   keepRep.ID,
					KeepArchivePath: rec.DestAbsPath,
					OriginalName:    r.OriginalName,
					URI:             r.URI,
					Width:           r.Width,
					Height:          r.Height,
					SizeBytes:       r.SizeBytes,
				}
				plan.addCheckedCandidate(dirs, &grp, cand, r, keepRep)
			}
			if len(grp.Redundant) > 0 {
				plan.Groups = append(plan.Groups, grp)
			}
		} else {
			keepSize := rec.WrittenBytes
			if keepSize <= 0 {
				keepSize = rec.SourceBytes
			}
			grp := CleanupGroup{
				ClusterID:        assetID,
				ClusterKind:      "post_align",
				KeepArchivePath:  rec.DestAbsPath,
				KeepOriginalName: filepath.Base(rec.DestAbsPath),
				KeepURI:          rec.DestAbsPath,
				KeepSizeBytes:    keepSize,
				Redundant:        []CleanupCandidate{},
			}
			for _, r := range sourceReplicas {
				cand := CleanupCandidate{
					ClusterID:       assetID,
					ClusterKind:     "post_align",
					ReplicaID:       r.ID,
					KeepArchivePath: rec.DestAbsPath,
					OriginalName:    r.OriginalName,
					URI:             r.URI,
					Width:           r.Width,
					Height:          r.Height,
					SizeBytes:       r.SizeBytes,
				}
				if !isLocalTrashableURI(r.URI) {
					cand.Action = "skip_non_local"
					cand.Reason = "远程或苹果系统图库副本，不在本地直接移除"
					plan.SkippedRemoteCount++
				} else if _, err := dirs.indexedLocalFile(r); err != nil {
					cand.Action = "skip_unverified"
					cand.Reason = "无法核实本地源文件"
					if err == errPhotoLibrary || err == errSequenceFrame {
						cand.Reason = err.Error()
					}
					plan.SkippedOfflineCount++
				} else if !archiveFileOK {
					cand.Action = "skip_archive_unverified"
					cand.Reason = "归档盘未连接或归档副本校验未通过，安全跳过，暂不清理本地源"
					plan.SkippedOfflineCount++
				} else {
					cand.Action = "move_to_trash"
					cand.Reason = "归档盘副本已落盘校验，可安全将本地源移入废纸篓"
					grp.ReclaimableBytes += r.SizeBytes
					plan.TrashableCount++
					plan.ReclaimableBytes += r.SizeBytes
				}
				grp.Redundant = append(grp.Redundant, cand)
			}
			if len(grp.Redundant) > 0 {
				plan.Groups = append(plan.Groups, grp)
			}
		}
	}

	plan.GroupCount = len(plan.Groups)
	return plan, nil
}

// BuildCleanupPlan computes a strictly read-only Dry-Run cleanup preview across exact duplicates and/or burst stacks.
func BuildCleanupPlan(db *ledger.DB, scope string, maxDistance int, keepOverrides map[string]string) (CleanupPlan, error) {
	return BuildCleanupPlanWithWindow(db, scope, maxDistance, 8, keepOverrides)
}

// BuildCleanupPlanWithWindow computes a read-only Dry-Run cleanup preview supporting custom burst window seconds.
// "all" is exact only, "everything" adds burst stacks. The legacy "similar" scope always returns an empty plan.
func BuildCleanupPlanWithWindow(db *ledger.DB, scope string, maxDistance int, windowSeconds int, keepOverrides map[string]string) (CleanupPlan, error) {
	return buildCleanupPlan(context.Background(), db, CleanupPreviewOptions{Scope: scope, MaxDistance: maxDistance, Window: windowSeconds, KeepOverrides: keepOverrides})
}

// BuildCleanupPlanContext lets a background review cancel read-only planning.
func BuildCleanupPlanContext(ctx context.Context, db *ledger.DB, scope string, maxDistance int) (CleanupPlan, error) {
	return buildCleanupPlan(ctx, db, CleanupPreviewOptions{Scope: scope, MaxDistance: maxDistance})
}

func buildCleanupPlan(ctx context.Context, db *ledger.DB, opts CleanupPreviewOptions) (CleanupPlan, error) {
	if err := ctx.Err(); err != nil {
		return CleanupPlan{}, err
	}
	scope, maxDistance, windowSeconds, keepOverrides := opts.Scope, opts.MaxDistance, opts.Window, opts.KeepOverrides
	if scope == "" {
		scope = "all"
	}
	defaultDistance := maxDistance
	if defaultDistance <= 0 {
		defaultDistance = 8
	}
	burstDist := 14
	if scope == "bursts" && maxDistance > 0 {
		burstDist = maxDistance
	}
	if windowSeconds <= 0 {
		windowSeconds = 8
	}
	planMaxDist := defaultDistance
	if scope == "bursts" {
		planMaxDist = burstDist
	}

	plan := CleanupPlan{
		Scope:       scope,
		MaxDistance: planMaxDist,
		Groups:      []CleanupGroup{},
	}

	dirs := cleanupDirs{}
	dedupeAcrossScopes := scope == "everything"
	seenRedundant := map[string]bool{}
	exactKeeps := map[string]bool{}
	selectedSet := buildSelectedAssetSet(opts.AssetIDs)

	if scope == "all" || scope == "exact" || scope == "everything" {
		exactClusters, err := db.ListDuplicateClustersForAssetContext(ctx, opts.AssetID)
		if err != nil {
			return plan, err
		}
		for _, c := range exactClusters {
			if err := ctx.Err(); err != nil {
				return plan, err
			}
			if len(selectedSet) > 0 && !selectedSet[c.AssetID] {
				continue
			}
			keepID := c.CanonicalID
			if ov := keepOverrides[c.AssetID]; ov != "" {
				keepID = ov
			}
			var keepRep domain.Replica
			for _, r := range c.Replicas {
				if err := ctx.Err(); err != nil {
					return plan, err
				}
				if r.ID == keepID {
					keepRep = r
					break
				}
			}
			if keepRep.ID == "" {
				continue
			}
			exactKeeps[keepRep.ID] = true
			grp := CleanupGroup{
				ClusterID:        c.AssetID,
				ClusterKind:      "exact",
				KeepReplicaID:    keepRep.ID,
				KeepOriginalName: keepRep.OriginalName,
				KeepURI:          keepRep.URI,
				KeepWidth:        keepRep.Width,
				KeepHeight:       keepRep.Height,
				KeepSizeBytes:    keepRep.SizeBytes,
				Redundant:        []CleanupCandidate{},
			}
			for _, r := range c.Replicas {
				if err := ctx.Err(); err != nil {
					return plan, err
				}
				if r.ID == keepRep.ID {
					continue
				}
				if dedupeAcrossScopes && seenRedundant[r.ID] {
					continue
				}
				seenRedundant[r.ID] = true
				cand := CleanupCandidate{
					ClusterID:     c.AssetID,
					ClusterKind:   "exact",
					ReplicaID:     r.ID,
					KeepReplicaID: keepRep.ID,
					OriginalName:  r.OriginalName,
					URI:           r.URI,
					Width:         r.Width,
					Height:        r.Height,
					SizeBytes:     r.SizeBytes,
				}
				plan.addCheckedCandidate(dirs, &grp, cand, r, keepRep)
			}
			if len(grp.Redundant) > 0 {
				plan.Groups = append(plan.Groups, grp)
			}
		}
	}

	if scope == "bursts" || scope == "everything" {
		stacks, err := db.ListBurstStacksContext(ctx, windowSeconds, burstDist)
		if err != nil {
			return plan, err
		}
		var standard map[string]string
		if windowSeconds != 8 || burstDist != 14 {
			standard, err = defaultBurstMembershipContext(ctx, db)
			if err != nil {
				return plan, err
			}
		}
		for _, stack := range stacks {
			if err := ctx.Err(); err != nil {
				return plan, err
			}
			keepID := stack.CoverReplicaID
			if ov := keepOverrides[stack.StackID]; ov != "" {
				keepID = ""
				for _, a := range stack.Assets {
					if err := ctx.Err(); err != nil {
						return plan, err
					}
					if a.CanonicalReplicaID == ov {
						keepID = ov
						break
					}
				}
				if keepID == "" {
					continue
				}
			}

			if (dedupeAcrossScopes && seenRedundant[keepID]) || (standard != nil && standard[keepID] != stack.StackID) {
				continue
			}
			var keepRep domain.Replica
			if keepID != "" {
				if rep, err := db.GetReplicaByIDContext(ctx, keepID); err == nil {
					keepRep = rep
				}
			}
			if keepRep.ID == "" {
				for _, a := range stack.Assets {
					if a.CanonicalReplicaID == keepID || (keepID == "" && a.ID == stack.CoverAssetID) {
						keepRep = domain.Replica{
							ID:           a.CanonicalReplicaID,
							AssetID:      a.ID,
							OriginalName: a.OriginalName,
							URI:          a.CanonicalURI,
							Width:        a.Width,
							Height:       a.Height,
							SizeBytes:    a.SizeBytes,
						}
						break
					}
				}
			}
			if keepRep.ID == "" {
				continue
			}

			grp := CleanupGroup{
				ClusterID:        stack.StackID,
				ClusterKind:      "burst",
				KeepReplicaID:    keepRep.ID,
				KeepOriginalName: keepRep.OriginalName,
				KeepURI:          keepRep.URI,
				KeepWidth:        keepRep.Width,
				KeepHeight:       keepRep.Height,
				KeepSizeBytes:    keepRep.SizeBytes,
				Redundant:        []CleanupCandidate{},
			}
			for _, a := range stack.Assets {
				if err := ctx.Err(); err != nil {
					return plan, err
				}
				repID := a.CanonicalReplicaID
				if repID == "" || repID == keepRep.ID {
					continue
				}
				if (dedupeAcrossScopes && (seenRedundant[repID] || exactKeeps[repID])) || (standard != nil && standard[repID] != stack.StackID) {
					continue
				}
				seenRedundant[repID] = true

				candRep := domain.Replica{
					ID:           repID,
					AssetID:      a.ID,
					OriginalName: a.OriginalName,
					URI:          a.CanonicalURI,
					Width:        a.Width,
					Height:       a.Height,
					SizeBytes:    a.SizeBytes,
				}
				if lookedUp, err := db.GetReplicaByIDContext(ctx, repID); err == nil {
					candRep = lookedUp
				}

				cand := CleanupCandidate{
					ClusterID:     stack.StackID,
					ClusterKind:   "burst",
					ReplicaID:     candRep.ID,
					KeepReplicaID: keepRep.ID,
					OriginalName:  candRep.OriginalName,
					URI:           candRep.URI,
					Width:         candRep.Width,
					Height:        candRep.Height,
					SizeBytes:     candRep.SizeBytes,
				}
				plan.addCheckedCandidate(dirs, &grp, cand, candRep, keepRep)
			}
			if len(grp.Redundant) > 0 {
				plan.Groups = append(plan.Groups, grp)
			}
		}
	}

	plan.GroupCount = len(plan.Groups)
	return plan, ctx.Err()
}

func resolveTrashDirForPath(srcPath string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "", fmt.Errorf("resolve home dir: %w", err)
	}
	absSrc, err := filepath.Abs(srcPath)
	if err != nil {
		return "", err
	}
	// On macOS, external volumes (/Volumes/<Name>/...) live on a separate filesystem from ~/.Trash;
	// keep reversible trash on the same volume so rename is atomic, instant, and never copies/deletes.
	if runtime.GOOS == "darwin" && strings.HasPrefix(absSrc, "/Volumes/") {
		parts := strings.Split(strings.TrimPrefix(absSrc, "/Volumes/"), string(os.PathSeparator))
		if len(parts) >= 2 && parts[0] != "" {
			volTrash := filepath.Join("/Volumes", parts[0], ".HomeRoll-Trash", time.Now().Format("2006-01-02"))
			if mkErr := ensureCleanupDir(volTrash); mkErr == nil {
				return volTrash, nil
			}
		}
	}
	if runtime.GOOS == "darwin" {
		macTrash := filepath.Join(home, ".Trash")
		if st, sErr := os.Stat(macTrash); sErr == nil && st.IsDir() {
			return macTrash, nil
		}
	}
	fallback := filepath.Join(home, ".homeroll", "trash", time.Now().Format("2006-01-02"))
	if err := ensureCleanupDir(fallback); err != nil {
		return "", err
	}
	return fallback, nil
}

func moveToSafeTrash(srcPath string) (string, error) {
	trashDir, err := resolveTrashDirForPath(srcPath)
	if err != nil {
		return "", err
	}
	// Reserve destinations atomically. Ordinary os.Rename silently
	// overwrites on Unix, including in the sibling-directory fallback.
	move := func(dir string) (string, error) {
		base := filepath.Base(srcPath)
		dst := filepath.Join(dir, base)
		err := moveChecked(srcPath, dst)
		if os.IsExist(err) {
			ext := filepath.Ext(base)
			dst = filepath.Join(dir, strings.TrimSuffix(base, ext)+"_homeroll_"+rand.Text()+ext)
			err = moveChecked(srcPath, dst)
		}
		return dst, err
	}
	dst, err := move(trashDir)
	if err == nil {
		return dst, nil
	}
	// Use a sibling directory if the system Trash is on another volume.
	fallbackDir := filepath.Join(filepath.Dir(srcPath), ".HomeRoll-Trash")
	if mkErr := ensureCleanupDir(fallbackDir); mkErr != nil {
		return "", fmt.Errorf("move to trash failed: %w", err)
	}
	if dst, err = move(fallbackDir); err != nil {
		return "", fmt.Errorf("move to trash failed: %w", err)
	}
	return dst, nil
}

// ExecuteTrashCleanup safely moves approved redundant local replicas into macOS Trash / .HomeRoll-Trash.
// It NEVER permanently deletes files, requires confirm=true, and verifies the kept master replica or archive copy exists first.
func ExecuteTrashCleanup(db *ledger.DB, items []CleanupActionItem, confirm bool) (CleanupResult, error) {
	return ExecuteTrashCleanupWithProgress(context.Background(), db, items, confirm, 0, nil)
}

func waitWithContext(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return true
	}
	if ctx == nil {
		time.Sleep(d)
		return true
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// ExecuteTrashCleanupWithProgress safely moves approved redundant local replicas into macOS Trash / .HomeRoll-Trash
// with cancellable context, throttled progress callbacks, and optional low-impact I/O pacing.
func ExecuteTrashCleanupWithProgress(
	ctx context.Context,
	db *ledger.DB,
	items []CleanupActionItem,
	confirm bool,
	paceDelay time.Duration,
	onProgress func(CleanupProgress),
) (CleanupResult, error) {
	if !confirm {
		return CleanupResult{}, fmt.Errorf("refusing cleanup without explicit confirm=true")
	}
	if len(items) == 0 {
		return CleanupResult{}, fmt.Errorf("items list is empty")
	}

	if ctx == nil {
		ctx = context.Background()
	}
	// Sync HTTP, background jobs and MCP share this executor. Two opposite
	// cleanup requests must never both validate before either move.
	if !cleanupLock.TryLock() {
		return CleanupResult{}, fmt.Errorf("another cleanup is already running")
	}
	defer cleanupLock.Unlock()
	res := CleanupResult{Logs: []ledger.CleanupLog{}}
	guard, err := newCleanupGuard(ctx, db, items)
	if err != nil {
		return res, err
	}
	seen := map[string]bool{}
	total := len(items)
	processed := 0
	lastEmit := time.Time{}

	emitProgress := func(currentFile string, force bool) {
		if onProgress == nil {
			return
		}
		now := time.Now()
		if !force && total > 30 && now.Sub(lastEmit) < 120*time.Millisecond {
			return
		}
		lastEmit = now
		onProgress(CleanupProgress{
			TotalItems:     total,
			ProcessedItems: processed,
			TrashedCount:   res.TrashedCount,
			SkippedCount:   res.SkippedCount,
			ReclaimedBytes: res.ReclaimedByte,
			CurrentFile:    currentFile,
		})
	}

	for _, it := range items {
		if ctx != nil && ctx.Err() != nil {
			emitProgress("", true)
			return res, ctx.Err()
		}

		processed++
		currentFile := it.ReplicaID

		if it.ReplicaID == "" || seen[it.ReplicaID] {
			emitProgress(currentFile, false)
			if paceDelay > 0 && processed%8 == 0 && processed < total {
				if !waitWithContext(ctx, paceDelay) {
					emitProgress("", true)
					return res, ctx.Err()
				}
			}
			continue
		}
		seen[it.ReplicaID] = true

		if it.ClusterKind != "discarded" && it.KeepReplicaID == "" && it.KeepArchivePath == "" {
			res.SkippedCount++
			res.Errors = append(res.Errors, fmt.Sprintf("safety check: keep_replica_id or keep_archive_path required for %s", it.ReplicaID))
			emitProgress(currentFile, false)
			continue
		}
		if it.KeepReplicaID != "" && it.KeepReplicaID == it.ReplicaID {
			res.SkippedCount++
			res.Errors = append(res.Errors, fmt.Sprintf("safety check: keep_replica_id must differ from %s", it.ReplicaID))
			emitProgress(currentFile, false)
			continue
		}

		rep, err := db.GetReplicaByID(it.ReplicaID)
		if err != nil {
			res.SkippedCount++
			res.Errors = append(res.Errors, fmt.Sprintf("replica not found: %s", it.ReplicaID))
			emitProgress(currentFile, false)
			continue
		}
		if rep.OriginalName != "" {
			currentFile = rep.OriginalName
		}
		if rep.Status != "active" {
			res.SkippedCount++
			emitProgress(currentFile, false)
			continue
		}
		if !isLocalTrashableURI(rep.URI) {
			res.SkippedCount++
			res.Errors = append(res.Errors, fmt.Sprintf("non-local replica skipped: %s", rep.OriginalName))
			emitProgress(currentFile, false)
			continue
		}

		defaultReason, err := guard.verify(ctx, db, it, rep)
		if ctx.Err() != nil {
			emitProgress("", true)
			return res, ctx.Err()
		}
		if err != nil {
			res.SkippedCount++
			res.Errors = append(res.Errors, fmt.Sprintf("safety check: %s: %v", rep.OriginalName, err))
			emitProgress(currentFile, false)
			continue
		}

		trashedPath, err := moveToSafeTrash(rep.URI)
		if err != nil {
			res.SkippedCount++
			res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", rep.OriginalName, err))
			emitProgress(currentFile, false)
			continue
		}
		reason := it.Reason
		if reason == "" {
			reason = defaultReason
		}
		logEntry, err := db.MarkReplicaTrashed(rep, trashedPath, reason)
		if err != nil {
			// Roll back file move if DB update failed
			if rollbackErr := moveChecked(trashedPath, rep.URI); rollbackErr != nil {
				res.Errors = append(res.Errors, fmt.Sprintf("rollback refused, recover file from %s: %v", trashedPath, rollbackErr))
			}
			res.SkippedCount++
			res.Errors = append(res.Errors, fmt.Sprintf("ledger update failed for %s: %v", rep.OriginalName, err))
			emitProgress(currentFile, false)
			continue
		}
		res.TrashedCount++
		res.ReclaimedByte += rep.SizeBytes
		res.Logs = append(res.Logs, logEntry)
		emitProgress(currentFile, false)

		if paceDelay > 0 && processed%8 == 0 && processed < total {
			if !waitWithContext(ctx, paceDelay) {
				emitProgress("", true)
				return res, ctx.Err()
			}
		}
	}
	emitProgress("", true)
	return res, nil
}

// RestoreTrashedItem moves a previously trashed file back to its exact original path and reactivates it in SQLite.
func RestoreTrashedItem(db *ledger.DB, logID string) (ledger.CleanupLog, error) {
	if !cleanupLock.TryLock() {
		return ledger.CleanupLog{}, fmt.Errorf("another cleanup is already running")
	}
	defer cleanupLock.Unlock()
	entry, err := db.GetCleanupLogByID(logID)
	if err != nil {
		return ledger.CleanupLog{}, fmt.Errorf("cleanup log not found: %w", err)
	}
	if entry.Status == "restored" {
		return entry, nil
	}
	var dirs cleanupDirs
	if err := dirs.checkPath(entry.TrashedURI); err != nil {
		return ledger.CleanupLog{}, err
	}
	if st, err := os.Lstat(entry.TrashedURI); err != nil || !st.Mode().IsRegular() {
		return ledger.CleanupLog{}, fmt.Errorf("trashed file missing or invalid at %s", entry.TrashedURI)
	}
	if err := ensureCleanupDir(filepath.Dir(entry.OriginalURI)); err != nil {
		return ledger.CleanupLog{}, err
	}
	if err := moveChecked(entry.TrashedURI, entry.OriginalURI); err != nil {
		return ledger.CleanupLog{}, fmt.Errorf("restore file failed: %w", err)
	}
	return db.MarkCleanupLogRestored(logID)
}
