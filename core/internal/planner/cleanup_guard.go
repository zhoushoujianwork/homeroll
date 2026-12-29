package planner

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sync"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	"github.com/zhoushoujianwork/rollmori/core/internal/media"
)

var cleanupLock sync.Mutex
var errSequenceFrame = errors.New("序列帧受保护，不能清理或作为保留副本")

// A preview must not read the entire library. Check indexed digests and
// filesystem metadata here, then re-hash both files on confirmed execution.
func (dirs cleanupDirs) indexedLocalFile(rep domain.Replica) (os.FileInfo, error) {
	if media.IsSequenceFrame(rep.URI) || media.IsSequenceFrame(rep.OriginalName) {
		return nil, errSequenceFrame
	}
	return dirs.archiveSource(rep)
}

// Archiving is read-only on the source. A protected frame may be backed up
// even though it cannot participate in cleanup.
func (dirs cleanupDirs) archiveSource(rep domain.Replica) (os.FileInfo, error) {
	if err := dirs.checkPath(rep.URI); err != nil {
		return nil, err
	}
	if rep.Status != "active" || !isLocalTrashableURI(rep.URI) || !filepath.IsAbs(rep.URI) || rep.SizeBytes <= 0 || len(rep.SHA256) != 64 {
		return nil, media.ErrCopyUnverified
	}
	if _, err := hex.DecodeString(rep.SHA256); err != nil {
		return nil, media.ErrCopyUnverified
	}
	info, err := os.Lstat(rep.URI)
	if err != nil || !info.Mode().IsRegular() || info.Size() != rep.SizeBytes {
		return nil, media.ErrCopyChanged
	}
	return info, nil
}

func (dirs cleanupDirs) checkPair(rep, keep domain.Replica, burst bool) (os.FileInfo, error) {
	if !burst && (rep.AssetID == "" || rep.AssetID != keep.AssetID || rep.SHA256 != keep.SHA256 || rep.SizeBytes != keep.SizeBytes) {
		return nil, errors.New("different indexed assets or digests")
	}
	src, err := dirs.indexedLocalFile(rep)
	if err != nil {
		return nil, err
	}
	dst, err := dirs.indexedLocalFile(keep)
	if err != nil {
		return nil, fmt.Errorf("kept file: %w", err)
	}
	if os.SameFile(src, dst) {
		return nil, errors.New("candidate and kept copy refer to the same file")
	}
	return dst, nil
}

func (plan *CleanupPlan) addCheckedCandidate(dirs cleanupDirs, grp *CleanupGroup, cand CleanupCandidate, rep, keep domain.Replica) {
	if !isLocalTrashableURI(rep.URI) {
		cand.Action = "skip_non_local"
		cand.Reason = "远程或苹果系统图库副本，不直接移除"
		plan.SkippedRemoteCount++
	} else if _, err := dirs.checkPair(rep, keep, grp.ClusterKind == "burst"); err != nil {
		cand.Action = "skip_unverified"
		cand.Reason = "无法核实两份独立的本地文件，请检查文件位置或重新扫描"
		switch {
		case errors.Is(err, errPhotoLibrary):
			cand.Reason = errPhotoLibrary.Error()
		case errors.Is(err, errSequenceFrame):
			cand.Reason = errSequenceFrame.Error()
		}
		plan.SkippedOfflineCount++
	} else {
		cand.Action = "move_to_trash"
		cand.Reason = "索引中 SHA-256 一致，移入废纸篓前将复核两份文件的内容"
		if grp.ClusterKind == "burst" {
			cand.Reason = "连拍非选中帧，请确认保留的封面和待移入废纸篓的其他画面"
		}
		grp.ReclaimableBytes += rep.SizeBytes
		plan.TrashableCount++
		plan.ReclaimableBytes += rep.SizeBytes
	}
	grp.Redundant = append(grp.Redundant, cand)
}

type verifiedKeep struct {
	info   os.FileInfo
	digest string
	uri    string
}

type cleanupGuard struct {
	keptIDs         map[string]bool
	targets         map[string]bool
	protectedBySize map[int64][]os.FileInfo
	verified        map[string]verifiedKeep
	burstByReplica  map[string]string
}

// Protect all requested keep paths, including aliases in other sources, for
// the entire batch. Derive burst membership once, before any frame moves.
func newCleanupGuard(ctx context.Context, db *ledger.DB, items []CleanupActionItem) (*cleanupGuard, error) {
	g := &cleanupGuard{
		keptIDs:         map[string]bool{},
		targets:         map[string]bool{},
		protectedBySize: map[int64][]os.FileInfo{},
		verified:        map[string]verifiedKeep{},
	}
	dirs := cleanupDirs{}
	protect := func(path string) {
		if dirs.checkPath(path) != nil {
			return
		}
		if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() {
			g.protectedBySize[info.Size()] = append(g.protectedBySize[info.Size()], info)
		}
	}
	needsBursts := false
	for _, it := range items {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		g.targets[it.ReplicaID] = true
		if it.KeepReplicaID != "" && !g.keptIDs[it.KeepReplicaID] {
			g.keptIDs[it.KeepReplicaID] = true
			if keep, err := db.GetReplicaByID(it.KeepReplicaID); err == nil {
				protect(keep.URI)
			}
		}
		if it.KeepArchivePath != "" {
			protect(it.KeepArchivePath)
		}
		needsBursts = needsBursts || it.ClusterKind == "burst"
	}
	if needsBursts {
		var err error
		g.burstByReplica, err = defaultBurstMembership(db)
		if err != nil {
			return nil, err
		}
	}
	return g, nil
}

// A custom, looser preview must never permit cleanup of unrelated images.
func defaultBurstMembership(db *ledger.DB) (map[string]string, error) {
	return defaultBurstMembershipContext(context.Background(), db)
}

func defaultBurstMembershipContext(ctx context.Context, db *ledger.DB) (map[string]string, error) {
	stacks, err := db.ListBurstStacksContext(ctx, 8, 14)
	if err != nil {
		return nil, err
	}
	ids := map[string]string{}
	for _, stack := range stacks {
		for _, asset := range stack.Assets {
			ids[asset.CanonicalReplicaID] = stack.StackID
		}
	}
	return ids, nil
}

func stillVerified(path string, before os.FileInfo) bool {
	now, err := os.Lstat(path)
	return err == nil && now.Mode().IsRegular() && os.SameFile(now, before) &&
		now.Size() == before.Size() && now.ModTime().Equal(before.ModTime())
}

func (g *cleanupGuard) verifyKeep(ctx context.Context, keep domain.Replica, current os.FileInfo) (os.FileInfo, error) {
	// Keep the cache local to this execution. Re-read if any metadata
	// (including the change timestamp on Unix) differs between candidates.
	if old, ok := g.verified[keep.ID]; ok && old.digest == keep.SHA256 && old.uri == keep.URI &&
		os.SameFile(current, old.info) && current.ModTime().Equal(old.info.ModTime()) &&
		reflect.DeepEqual(current.Sys(), old.info.Sys()) {
		return old.info, nil
	}
	info, err := media.VerifyLocalCopy(ctx, keep.URI, keep.SizeBytes, keep.SHA256)
	if err == nil {
		g.verified[keep.ID] = verifiedKeep{info, keep.SHA256, keep.URI}
	}
	return info, err
}

func (g *cleanupGuard) verify(ctx context.Context, db *ledger.DB, it CleanupActionItem, rep domain.Replica) (string, error) {
	var dirs cleanupDirs // Bypass the preview cache.
	if g.keptIDs[it.ReplicaID] || (it.KeepReplicaID != "" && g.targets[it.KeepReplicaID]) {
		return "", errors.New("a kept replica is also scheduled for removal")
	}
	switch it.ClusterKind {
	case "", "exact", "post_align", "mobile_inbox":
		if it.ClusterID != "" && it.ClusterID != rep.AssetID {
			return "", errors.New("mismatched asset")
		}
	case "burst":
		if it.ClusterID == "" || it.ClusterID != g.burstByReplica[it.ReplicaID] ||
			it.ClusterID != g.burstByReplica[it.KeepReplicaID] || it.KeepArchivePath != "" {
			return "", errors.New("both frames must be in the specified current burst stack")
		}
	case "discarded":
		if it.ClusterID != "" && it.ClusterID != rep.AssetID {
			return "", errors.New("mismatched discarded asset")
		}
		tagsMap, err := db.GetTagsForAssets([]string{rep.AssetID})
		if err != nil {
			return "", fmt.Errorf("read asset tags: %w", err)
		}
		hasDiscardTag := false
		for _, t := range tagsMap[rep.AssetID] {
			if t == "待清理" || t == "discard" {
				hasDiscardTag = true
				break
			}
		}
		if !hasDiscardTag {
			return "", errors.New("asset is no longer marked 「待清理」")
		}
		if cfg, err := db.GetArchiveConfig(); err == nil && cfg.Configured && cfg.TargetKind == domain.SourceLocal && isPathInsideTarget(rep.URI, cfg.TargetLocation) {
			return "", errors.New("candidate is inside protected local archive target")
		}
		if err := dirs.checkPath(rep.URI); err != nil {
			return "", err
		}
		if st, err := os.Lstat(rep.URI); err != nil || !st.Mode().IsRegular() {
			return "", errors.New("discarded candidate file missing or not regular")
		}
		return "手机/桌面标记「待清理」", nil
	default:
		return "", errors.New("visual similarity is review-only or cleanup type is unsupported")
	}

	var rec domain.ArchivedRecord
	if it.ClusterKind == "post_align" || it.ClusterKind == "mobile_inbox" || it.KeepArchivePath != "" {
		var err error
		rec, err = db.GetArchivedRecordForAssetAndPath(rep.AssetID, it.KeepArchivePath)
		if err != nil || !dirs.verifyArchivedFileOnDisk(rec) || isPathInsideTarget(rep.URI, rec.TargetLocation) {
			return "", errors.New("unverified archive or candidate inside archive target")
		}
		if it.ClusterKind == "mobile_inbox" {
			cfg, cfgErr := db.GetArchiveConfig()
			normTarget, hasLocalTarget := resolveLocalArchiveTargetForMobileInbox(cfg)
			if cfgErr != nil || !hasLocalTarget || filepath.Clean(rec.TargetLocation) != normTarget {
				return "", errors.New("archive destination changed, preview cleanup again")
			}
		} else {
			ok, err := db.IsCurrentLocalArchive(rec.TargetLocation)
			if err != nil || !ok {
				return "", errors.New("archive destination changed, preview cleanup again")
			}
		}
	}
	var reason string
	var kept os.FileInfo
	var path string
	if it.KeepReplicaID != "" {
		keep, err := db.GetReplicaByID(it.KeepReplicaID)
		if err != nil {
			return "", fmt.Errorf("kept replica not found: %w", err)
		}
		current, err := dirs.checkPair(rep, keep, it.ClusterKind == "burst")
		if err != nil {
			return "", err
		}
		kept, err = g.verifyKeep(ctx, keep, current)
		if err != nil {
			return "", fmt.Errorf("kept file: %w", err)
		}
		path = keep.URI
		reason = "保留选定文件 " + keep.OriginalName
	} else {
		if it.ClusterKind == "exact" || it.KeepArchivePath == "" {
			return "", errors.New("missing keep replica")
		}
		if _, err := dirs.indexedLocalFile(rep); err != nil {
			return "", err
		}
		path = rec.DestAbsPath
		var err error
		if rec.Compressed {
			// Compressed screenshots have different bytes. Preserve the
			// archive-only policy with the recorded output size check.
			kept, err = os.Lstat(path)
		} else {
			kept, err = media.VerifyLocalCopy(ctx, path, rep.SizeBytes, rep.SHA256)
		}
		if err != nil || !kept.Mode().IsRegular() {
			return "", errors.New("archive file is missing or changed")
		}
		reason = "归档盘已校验落盘 " + filepath.Base(path)
	}
	src, err := media.VerifyLocalCopy(ctx, rep.URI, rep.SizeBytes, rep.SHA256)
	if err != nil {
		return "", fmt.Errorf("candidate file: %w", err)
	}
	for _, info := range g.protectedBySize[src.Size()] {
		if os.SameFile(info, src) {
			return "", errors.New("candidate aliases a kept file")
		}
	}
	if err := dirs.checkPath(path); err != nil {
		return "", err
	}
	if os.SameFile(src, kept) || !stillVerified(path, kept) || !stillVerified(rep.URI, src) {
		return "", errors.New("kept or candidate file changed or points to the same location")
	}
	return reason, nil
}
