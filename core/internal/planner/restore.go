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
	if !confirm || reviewed.Blocked != "" || reviewed.file == nil || reviewed.destination == nil {
		return empty, errRestoreChanged
	}
	if !cleanupLock.TryLock() {
		return empty, errors.New("其他清理任务正在进行，请稍后重试")
	}
	defer cleanupLock.Unlock()
	current, err := PreviewRestore(ctx, db, reviewed.Log.ID)
	if err != nil || current.Blocked != "" || current.Log != reviewed.Log || current.digest != reviewed.digest ||
		!os.SameFile(current.file, reviewed.file) || !current.file.ModTime().Equal(reviewed.file.ModTime()) {
		return empty, errRestoreChanged
	}
	e := current.Log
	dst, blocked := restorePaths(e)
	if blocked != "" || !os.SameFile(dst, reviewed.destination) || !stillVerified(e.TrashedURI, current.file) || ctx.Err() != nil {
		return empty, errRestoreChanged
	}
	if err = moveChecked(e.TrashedURI, e.OriginalURI); err != nil {
		return empty, errRestoreChanged
	}
	restored, err := db.MarkCleanupLogRestored(e.ID)
	if err != nil {
		if !stillVerified(e.OriginalURI, current.file) || moveChecked(e.OriginalURI, e.TrashedURI) != nil {
			return empty, errors.New("恢复记录写入失败，请检查原目录和废纸篓")
		}
		return empty, errors.New("恢复记录写入失败，文件已退回废纸篓")
	}
	return restored, nil
}
