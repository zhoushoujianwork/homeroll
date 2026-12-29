package planner

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
	"github.com/zhoushoujianwork/homeroll/core/internal/media"
)

// TierFile is assembled by Core from a confirmed layout. Copy includes transit
// targets in order. Release includes only the final peer destinations.
type TierFile struct {
	Action, ReplicaID, Source, SourceRoot, SHA256 string
	Size                                          int64
	Targets, Roots                                []string
}

var errTierPeers = errors.New("释放前需要至少两个位于不同文件系统的独立归档副本")

func tierDirectory(path string) error {
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	// /tmp and /var are system aliases on macOS.
	if real != path && !(runtime.GOOS == "darwin" && real == "/private"+path && (strings.HasPrefix(path, "/var/") || strings.HasPrefix(path, "/tmp/"))) {
		return errors.New("分层存储目录不能包含符号链接")
	}
	info, err := os.Lstat(real)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return media.ErrCopyUnverified
	}
	return nil
}

func tierPath(root, path string, missingOK bool) error {
	if !filepath.IsAbs(root) || filepath.Clean(root) != root || !filepath.IsAbs(path) || filepath.Clean(path) != path || !isPathInsideTarget(path, root) || root == path {
		return errors.New("文件必须位于所选存储目录中")
	}
	if media.IsPhotoLibraryPath(path) {
		return errPhotoLibrary
	}
	for part := range strings.SplitSeq(strings.ToLower(filepath.ToSlash(path)), "/") {
		switch part {
		case ".trash", ".trashes", ".homeroll-trash", ".homeroll", "$recycle.bin":
			return errors.New("受保护的存储目录")
		}
	}
	if err := tierDirectory(root); err != nil {
		return err
	}
	for dir := filepath.Dir(path); dir != root; dir = filepath.Dir(dir) {
		if !isPathInsideTarget(dir, root) || dir == filepath.Dir(dir) {
			return media.ErrCopyUnverified
		}
		if _, err := os.Lstat(dir); missingOK && os.IsNotExist(err) {
			continue
		}
		return tierDirectory(dir)
	}
	return nil
}

func (op TierFile) validate(release bool) error {
	if op.Size <= 0 || len(op.Roots) == 0 || len(op.Targets) != len(op.Roots) {
		return media.ErrCopyUnverified
	}
	if release && len(op.Targets) < 2 {
		return errTierPeers
	}
	if err := tierPath(op.SourceRoot, op.Source, false); err != nil {
		return err
	}
	if release && media.IsSequenceFrame(op.Source) {
		return errSequenceFrame
	}
	sourceRoot, err := filepath.EvalSymlinks(op.SourceRoot)
	if err != nil {
		return err
	}
	roots := []string{strings.ToLower(sourceRoot)}
	for i, p := range op.Targets {
		if release && media.IsSequenceFrame(p) {
			return errSequenceFrame
		}
		root := op.Roots[i]
		if err := tierPath(root, p, !release); err != nil {
			return err
		}
		resolved, err := filepath.EvalSymlinks(root)
		if err != nil {
			return err
		}
		resolved = strings.ToLower(resolved)
		for _, prior := range roots {
			if isPathInsideTarget(resolved, prior) || isPathInsideTarget(prior, resolved) {
				return errors.New("分层存储目录不能重叠")
			}
		}
		roots = append(roots, resolved)
	}
	return nil
}

// CheckTierTargets performs the same content and volume checks as release
// without any writes. Execution always verifies again under cleanupLock.
func CheckTierTargets(op TierFile) error {
	if err := op.validate(true); err != nil {
		return err
	}
	return op.verifyPeers(context.Background())
}

func (op TierFile) verifyPeers(ctx context.Context) error {
	src, err := os.Lstat(op.Source)
	if err != nil || !src.Mode().IsRegular() || src.Size() != op.Size {
		return media.ErrCopyChanged
	}
	seen := map[uint64]bool{}
	infos := make([]os.FileInfo, len(op.Targets))
	for i, p := range op.Targets {
		info, err := os.Lstat(p)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || os.SameFile(src, info) {
			return media.ErrCopyUnverified
		}
		dev, err := tierVolume(p, info)
		if err != nil {
			return err
		}
		if seen[dev] {
			return errTierPeers
		}
		seen[dev] = true
		infos[i] = info
	}
	for i, p := range op.Targets {
		info, err := media.VerifyLocalCopy(ctx, p, op.Size, op.SHA256)
		if err != nil {
			return err
		}
		if !os.SameFile(info, infos[i]) {
			return media.ErrCopyChanged
		}
	}
	for i, p := range op.Targets {
		if tierPath(op.Roots[i], p, false) != nil || !stillVerified(p, infos[i]) {
			return media.ErrCopyChanged
		}
	}
	return nil
}

// ApplyTierFile never removes a source on a copy request, even after all
// targets succeeded. A later failure leaves completed copies safe for retry.
func ApplyTierFile(ctx context.Context, db *ledger.DB, op TierFile, confirm bool) error {
	if !confirm {
		return errors.New("需要确认分层存储操作")
	}
	if op.Action != "release" && op.Action != "copy" {
		return errors.New("未知分层存储操作")
	}
	if !cleanupLock.TryLock() {
		return errors.New("正在执行其他清理任务")
	}
	defer cleanupLock.Unlock()
	release := op.Action == "release"
	rep, err := db.GetReplicaByIDContext(ctx, op.ReplicaID)
	if err != nil {
		return err
	}
	if rep.Status != "active" || rep.URI != op.Source || rep.SizeBytes != op.Size || rep.SHA256 != op.SHA256 {
		return media.ErrCopyChanged
	}
	src, err := db.GetSourceByID(rep.SourceID)
	if err != nil {
		return err
	}
	if src.Kind != domain.SourceLocal || filepath.Clean(src.Location) != op.SourceRoot {
		return media.ErrCopyUnverified
	}
	if err = op.validate(release); err != nil {
		return err
	}
	if release {
		if media.IsSequenceFrame(rep.OriginalName) {
			return errSequenceFrame
		}
		cfg, err := db.GetArchiveConfig()
		if err != nil {
			return err
		}
		if isPathInsideTarget(op.Source, cfg.TargetLocation) {
			return errors.New("请保留现有归档目录中的文件")
		}
		if _, err = db.GetArchivedRecordForAssetAndPath(rep.AssetID, op.Source); !errors.Is(err, sql.ErrNoRows) {
			return errors.New("无法排除已有归档副本")
		}
	}
	source, err := media.VerifyLocalCopy(ctx, op.Source, op.Size, op.SHA256)
	if err != nil {
		return err
	}
	if !release {
		for i, p := range op.Targets {
			if err := op.copyOne(ctx, i, source); err != nil {
				return fmt.Errorf("归档至 %s 失败: %w", p, err)
			}
		}
		return nil
	}
	if err := op.verifyPeers(ctx); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	latest, err := db.GetReplicaByIDContext(ctx, op.ReplicaID)
	if err != nil || latest.Status != "active" || latest.URI != rep.URI || latest.AssetID != rep.AssetID || latest.SourceID != rep.SourceID || latest.SHA256 != rep.SHA256 || latest.SizeBytes != rep.SizeBytes {
		return media.ErrCopyChanged
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if tierPath(op.SourceRoot, op.Source, false) != nil || !stillVerified(op.Source, source) {
		return media.ErrCopyChanged
	}
	trash, err := moveToSafeTrash(op.Source)
	if err != nil {
		return err
	}
	if !stillVerified(trash, source) {
		err = media.ErrCopyChanged
	} else {
		_, err = db.MarkReplicaTrashed(rep, trash, "分层归档已逐份核对原件，释放上层副本")
	}
	if err != nil {
		if undoErr := moveChecked(trash, op.Source); undoErr != nil {
			return fmt.Errorf("%w；请从 %s 恢复: %v", err, trash, undoErr)
		}
	}
	return err
}

func (op TierFile) copyOne(ctx context.Context, i int, src os.FileInfo) error {
	path, root := op.Targets[i], op.Roots[i]
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := tierPath(root, path, true); err != nil {
		return err
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		dst, err := media.VerifyLocalCopy(ctx, path, op.Size, op.SHA256)
		if err != nil {
			return err
		}
		if os.SameFile(src, dst) {
			return errors.New("目标与来源是同一文件")
		}
		return nil
	}

	base, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer base.Close()
	sub, err := filepath.Rel(root, filepath.Dir(path))
	if err != nil {
		return err
	}
	if err = base.MkdirAll(sub, 0755); err != nil {
		return err
	}
	if err = tierPath(root, path, false); err != nil {
		return err
	}
	dir, err := base.OpenRoot(sub)
	if err != nil {
		return err
	}
	defer dir.Close()

	input, err := os.Open(op.Source)
	if err != nil {
		return err
	}
	defer input.Close()
	now, err := input.Stat()
	if err != nil || !os.SameFile(src, now) {
		return media.ErrCopyChanged
	}
	stage := ".homeroll-" + rand.Text() + ".tmp"
	tmp, err := dir.OpenFile(stage, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer dir.Remove(stage) // Only this call's unpublished staging file.
	_, err = io.Copy(tmp, tierReader{ctx, io.LimitReader(input, op.Size)})
	if err == nil {
		err = tmp.Sync()
	}
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	stagePath := filepath.Join(filepath.Dir(path), stage)
	info, err := media.VerifyLocalCopy(ctx, stagePath, op.Size, op.SHA256)
	if err != nil {
		return err
	}
	if !stillVerified(op.Source, src) || !stillVerified(stagePath, info) {
		return media.ErrCopyChanged
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = tierPublish(dir, stage, filepath.Base(path)); err != nil {
		return err
	}
	if err = tierPath(root, path, false); err != nil {
		return err
	}
	if !stillVerified(path, info) {
		return media.ErrCopyChanged
	}
	return nil
}

type tierReader struct {
	ctx context.Context
	r   io.Reader
}

func (r tierReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}
