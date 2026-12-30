package planner

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	"github.com/zhoushoujianwork/rollmori/core/internal/media"
)

type RestorePlan struct {
	Log               ledger.CleanupLog `json:"log"`
	Blocked           string            `json:"blocked"`
	digest            string
	file, destination os.FileInfo
}

// Refuse to recreate a missing volume or follow a substituted parent directory.
// tierDirectory allows the macOS /var and /tmp aliases, but no user links.
func restorePaths(e ledger.CleanupLog) (os.FileInfo, string) {
	var dirs cleanupDirs
	for _, path := range []string{e.OriginalURI, e.TrashedURI} {
		if !filepath.IsAbs(path) || media.IsPhotoLibraryPath(path) || filepath.Clean(path) != path || !isLocalTrashableURI(path) {
			return nil, "unsafe"
		}
		if err := dirs.checkPath(path); err != nil {
			if path == e.TrashedURI && os.IsNotExist(err) {
				return nil, "missing"
			}
			return nil, "unsafe"
		}
		if tierDirectory(filepath.Dir(path)) != nil {
			return nil, "unsafe"
		}
	}
	if st, err := os.Lstat(e.OriginalURI); err == nil {
		if st.Mode()&os.ModeSymlink != 0 {
			return nil, "unsafe"
		}
		return nil, "occupied"
	} else if !os.IsNotExist(err) {
		return nil, "unsafe"
	}
	dst, err := os.Stat(filepath.Dir(e.OriginalURI))
	if err != nil || !dst.IsDir() {
		return nil, "unsafe"
	}
	return dst, ""
}

func PreviewRestore(ctx context.Context, db *ledger.DB, logID string) (RestorePlan, error) {
	var p RestorePlan
	e, err := db.GetCleanupLogByID(logID)
	if err != nil {
		return p, err
	}
	if err = db.DeletionMetadata(&e); err != nil {
		return p, err
	}
	if err = db.ArchiveTrashMetadata(&e); err != nil {
		return p, err
	}
	p.Log = e
	switch {
	case e.Status == "restored":
		p.Blocked = "restored"
	case e.ArchiveTrashed:
		p.Blocked = "archive_trashed"
	case e.Status != "trashed":
		p.Blocked = "unsafe"
	}
	if p.Blocked != "" {
		return p, nil
	}
	p.destination, p.Blocked = restorePaths(e)
	if p.Blocked != "" {
		return p, nil
	}
	rep, err := db.GetReplicaByIDContext(ctx, e.ReplicaID)
	if err != nil || rep.Status != "trashed" || rep.URI != e.OriginalURI || rep.AssetID != e.AssetID || rep.SizeBytes != e.SizeBytes || rep.SizeBytes <= 0 {
		p.Blocked = "changed"
		return p, nil
	}
	p.digest = rep.SHA256
	p.file, err = media.VerifyLocalCopy(ctx, e.TrashedURI, e.SizeBytes, p.digest)
	switch {
	case ctx.Err() != nil:
		return p, ctx.Err()
	case os.IsNotExist(err):
		p.Blocked = "missing"
	case errors.Is(err, media.ErrCopyChanged):
		p.Blocked = "changed"
	case err != nil:
		p.Blocked = "unsafe"
	}
	return p, nil
}

var errRestoreChanged = errors.New("文件、目录或清理记录已变化，请重新预览")

// ApplyRestore never trusts client-supplied paths. The reviewed plan is held in
// Core and consumed once. The final rename is exclusive even after rechecking.
func ApplyRestore(ctx context.Context, db *ledger.DB, reviewed RestorePlan, confirm bool) (ledger.CleanupLog, error) {
	var empty ledger.CleanupLog
	if !confirm {
		return empty, errRestoreChanged
	}
	if !cleanupLock.TryLock() {
		return empty, errors.New("其他清理任务正在进行，请稍后重试")
	}
	defer cleanupLock.Unlock()
	restored, _, err := applyRestoreLocked(ctx, db, reviewed)
	return restored, err
}

func applyRestoreLocked(ctx context.Context, db *ledger.DB, reviewed RestorePlan) (ledger.CleanupLog, string, error) {
	var empty ledger.CleanupLog
	if reviewed.Blocked != "" || reviewed.file == nil || reviewed.destination == nil {
		return empty, "changed", errRestoreChanged
	}
	current, err := PreviewRestore(ctx, db, reviewed.Log.ID)
	if current.Blocked != "" {
		return empty, current.Blocked, errRestoreChanged
	}
	if err != nil || current.Log != reviewed.Log || current.digest != reviewed.digest ||
		!os.SameFile(current.file, reviewed.file) || !current.file.ModTime().Equal(reviewed.file.ModTime()) {
		return empty, "changed", errRestoreChanged
	}
	e := current.Log
	dst, blocked := restorePaths(e)
	if blocked != "" || !os.SameFile(dst, reviewed.destination) || !stillVerified(e.TrashedURI, current.file) || ctx.Err() != nil {
		return empty, "changed", errRestoreChanged
	}
	if err = moveChecked(e.TrashedURI, e.OriginalURI); err != nil {
		return empty, "changed", errRestoreChanged
	}
	restored, err := db.MarkCleanupLogRestored(e.ID)
	if err != nil {
		if !stillVerified(e.OriginalURI, current.file) || moveChecked(e.OriginalURI, e.TrashedURI) != nil {
			return empty, "changed", errors.New("恢复记录写入失败，请检查原目录和废纸篓")
		}
		return empty, "changed", errors.New("恢复记录写入失败，文件已退回废纸篓")
	}
	return restored, "", nil
}

func PreviewBatchRestore(ctx context.Context, db *ledger.DB, batchID string) ([]RestorePlan, error) {
	if !cleanupLock.TryLock() {
		return nil, errors.New("其他清理任务正在进行，请稍后重试")
	}
	defer cleanupLock.Unlock()
	ids, err := db.PendingCleanupIDs(ctx, batchID)
	if err != nil {
		return nil, err
	}
	items := make([]RestorePlan, 0, len(ids))
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		p, err := PreviewRestore(ctx, db, id)
		if err != nil || p.Log.BatchID != batchID {
			return nil, errRestoreChanged
		}
		items = append(items, p)
	}
	return items, nil
}

type RestoreSkip struct {
	LogID   string `json:"log_id"`
	Blocked string `json:"blocked"`
}
type BatchRestoreResult struct {
	BatchID     string        `json:"batch_id"`
	RestoredIDs []string      `json:"restored_ids"`
	Skipped     []RestoreSkip `json:"skipped"`
}

// Only attempt previously eligible items. A conflict must never undo a
// successful sibling or expand the reviewed set.
func ApplyBatchRestore(ctx context.Context, db *ledger.DB, batchID string, items []RestorePlan, confirm bool) (BatchRestoreResult, error) {
	result := BatchRestoreResult{BatchID: batchID, RestoredIDs: []string{}, Skipped: []RestoreSkip{}}
	if !confirm || batchID == "" {
		return result, errRestoreChanged
	}
	if !cleanupLock.TryLock() {
		return result, errors.New("其他清理任务正在进行，请稍后重试")
	}
	defer cleanupLock.Unlock()
	for _, item := range items {
		blocked := item.Blocked
		if blocked == "" {
			blocked = "changed"
			if item.Log.BatchID == batchID && ctx.Err() == nil {
				_, reason, err := applyRestoreLocked(ctx, db, item)
				if err == nil {
					result.RestoredIDs = append(result.RestoredIDs, item.Log.ID)
					continue
				}
				if !errors.Is(err, errRestoreChanged) {
					return result, err
				}
				blocked = reason
			}
		}
		result.Skipped = append(result.Skipped, RestoreSkip{LogID: item.Log.ID, Blocked: blocked})
	}
	return result, nil
}
