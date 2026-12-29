package planner

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	"github.com/zhoushoujianwork/rollmori/core/internal/media"
)

type MarkedTrashPlan struct {
	Path            string `json:"path"`
	Bytes           int64  `json:"bytes"`
	ticket          ledger.ArchiveTrashTicket
	scope, markedAt string
	keep            domain.Replica
	restore         bool
	reindex         bool
}

var (
	errMarkChanged     = errors.New("删除标记、归档文件或目录已更改，请重新预览")
	errNoArchiveMaster = errors.New("没有可校验的独立本地主副本，已保护归档文件")
	errArchiveTrash    = errors.New("本地归档回收位置不可用或存在路径冲突")
)

// Accept the system /var -> /private/var alias, but never a nested link,
// Photos package, or a path belonging to a different archive destination.
func safeArchiveParent(root, filename string) bool {
	if !filepath.IsAbs(root) || root != filepath.Clean(root) || filename != filepath.Clean(filename) || !isPathInsideTarget(filename, root) || filename == root {
		return false
	}
	st, err := os.Lstat(root)
	if err != nil || !st.IsDir() {
		return false
	}
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil || media.IsPhotoLibraryPath(resolved) || media.IsPhotoLibraryPath(filename) {
		return false
	}
	if resolved != root && !(resolved == "/private"+root && (strings.HasPrefix(root, "/var/") || strings.HasPrefix(root, "/tmp/"))) {
		return false
	}
	rel, err := filepath.Rel(root, filepath.Dir(filename))
	if err != nil || !filepath.IsLocal(rel) {
		return false
	}
	if rel != "." {
		for part := range strings.SplitSeq(rel, string(filepath.Separator)) {
			root = filepath.Join(root, part)
			st, err = os.Lstat(root)
			if err != nil || !st.IsDir() {
				return false
			}
		}
	}
	return true
}

func PreviewMarkedTrash(db *ledger.DB, logID string, restore bool) (MarkedTrashPlan, error) {
	var p MarkedTrashPlan
	entry, err := db.GetCleanupLogByID(logID)
	if err != nil || entry.Status != "trashed" || db.DeletionMetadata(&entry) != nil || (entry.DeletionScope != "local_archive" && entry.DeletionScope != "all_archives") {
		return p, errMarkChanged
	}
	t, active, err := db.ArchiveTrash(logID)
	if err != nil || active != restore {
		return p, errMarkChanged
	}
	cfg, err := db.GetArchiveConfig()
	if err != nil || !cfg.Configured || (cfg.TargetKind != domain.SourceLocal && cfg.TargetKind != domain.ArchiveBoth) {
		return p, errMarkChanged
	}
	root := cfg.TargetLocation
	if !restore {
		t = ledger.ArchiveTrashTicket{LogID: logID}
		t.Record, err = db.MarkedTrashRecord(entry.AssetID, root)
		if err != nil {
			return p, errors.New("当前归档没有符合条件的独立未压缩原件")
		}
	}
	a := t.Record
	if a.AssetID != entry.AssetID || a.TargetLocation != root || a.TargetKind != domain.SourceLocal || a.Compressed || a.SourceBytes <= 0 || a.WrittenBytes != a.SourceBytes || !filepath.IsLocal(a.DestRelPath) || filepath.Join(root, a.DestRelPath) != a.DestAbsPath || !safeArchiveParent(root, a.DestAbsPath) || media.IsSequenceFrame(a.DestAbsPath) {
		return p, errMarkChanged
	}
	p = MarkedTrashPlan{Path: a.DestAbsPath, Bytes: a.WrittenBytes, ticket: t, scope: entry.DeletionScope, markedAt: entry.MarkedAt, restore: restore}
	dir := filepath.Join(root, ".HomeRoll-Trash")
	if restore {
		if filepath.Dir(t.TrashPath) != dir || !safeArchiveParent(root, t.TrashPath) {
			return p, errArchiveTrash
		}
		// A restart after undo renamed the file but before its SQL commit
		// can leave only the original path. Confirm and hash it before reindexing.
		if _, e := os.Lstat(t.TrashPath); t.Moved && os.IsNotExist(e) {
			if st, e := os.Lstat(a.DestAbsPath); e == nil && st.Mode().IsRegular() && st.Size() == a.WrittenBytes {
				p.reindex = true
				return p, nil
			}
		}
		if _, err = os.Lstat(a.DestAbsPath); !os.IsNotExist(err) {
			return p, errors.New("原路径已存在或无法访问，禁止覆盖")
		}
		if st, e := os.Lstat(t.TrashPath); e != nil || !st.Mode().IsRegular() || st.Size() != a.WrittenBytes {
			return p, errArchiveTrash
		}
		return p, nil
	}
	if st, e := os.Lstat(dir); e == nil && !st.IsDir() || e != nil && !os.IsNotExist(e) {
		return p, errArchiveTrash
	}
	if !ledger.ArchiveOriginalPath(root, a.DestAbsPath) {
		return p, errMarkChanged
	}
	candidates, _, err := db.ListActiveReplicasForAssets([]string{a.AssetID})
	if err != nil {
		return p, errNoArchiveMaster
	}
	source := domain.Replica{AssetID: a.AssetID, URI: a.DestAbsPath, SizeBytes: a.WrittenBytes, SHA256: a.PrimarySHA256, Status: "active"}
	for _, keep := range candidates[a.AssetID] {
		if !safeArchiveParent(filepath.Dir(keep.URI), keep.URI) || isPathInsideTarget(keep.URI, root) || !ledger.ArchiveOriginalPath(filepath.Dir(keep.URI), keep.URI) {
			continue
		}
		if _, e := (cleanupDirs{}).checkPair(source, keep, false); e == nil {
			p.keep = keep
			return p, nil
		}
	}
	return p, errNoArchiveMaster
}

func ApplyMarkedTrash(ctx context.Context, db *ledger.DB, p MarkedTrashPlan, confirm bool) error {
	if !confirm || !cleanupLock.TryLock() {
		return errors.New("需要确认且其他清理任务已结束")
	}
	defer cleanupLock.Unlock()
	fresh, err := PreviewMarkedTrash(db, p.ticket.LogID, p.restore)
	if err != nil || fresh != p {
		return errMarkChanged
	}
	t := p.ticket
	a := t.Record
	from := a.DestAbsPath
	if p.restore && !p.reindex {
		from = t.TrashPath
	}
	source, err := media.VerifyLocalCopy(ctx, from, p.Bytes, a.PrimarySHA256)
	if err != nil {
		return errMarkChanged
	}
	var master os.FileInfo
	if !p.restore {
		master, err = media.VerifyLocalCopy(ctx, p.keep.URI, p.Bytes, a.PrimarySHA256)
		if err != nil || os.SameFile(source, master) {
			return errNoArchiveMaster
		}
	}
	fresh, err = PreviewMarkedTrash(db, t.LogID, p.restore)
	if err != nil || fresh != p {
		return errMarkChanged
	}
	if p.reindex {
		if ctx.Err() != nil || !stillVerified(from, source) || db.FinishArchiveTrash(t, true) != nil {
			return errMarkChanged
		}
		return nil
	}
	to := a.DestAbsPath
	if !p.restore {
		dir := filepath.Join(a.TargetLocation, ".HomeRoll-Trash")
		if err = os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
			return errArchiveTrash
		}
		to = filepath.Join(dir, rand.Text()+filepath.Ext(from))
		if !safeArchiveParent(a.TargetLocation, to) {
			return errArchiveTrash
		}
		t.TrashPath = to
		if db.ReserveArchiveTrash(t) != nil {
			return errors.New("无法保存恢复记录，已取消移动")
		}
	}
	if ctx.Err() != nil || !stillVerified(from, source) || !safeArchiveParent(a.TargetLocation, from) || !safeArchiveParent(a.TargetLocation, to) {
		return errMarkChanged
	}
	if !p.restore && !stillVerified(p.keep.URI, master) {
		return errNoArchiveMaster
	}
	if err = moveChecked(from, to); err != nil {
		return errArchiveTrash
	}
	if !stillVerified(to, source) || (!p.restore && !stillVerified(p.keep.URI, master)) || db.FinishArchiveTrash(t, p.restore) != nil {
		if moveChecked(to, from) != nil {
			return errors.New("归档位置发生变化，已保留恢复记录，请检查归档盘")
		}
		return errors.New("归档状态已更改，文件已放回原处")
	}
	return nil
}
