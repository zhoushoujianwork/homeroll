package planner

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/zhoushoujianwork/rollmori/core/internal/media"
)

var errPhotoLibrary = errors.New("系统图库受保护，不能移动其中的文件或将它们作为保留副本")

// Cache directory resolutions only during the read-only preview. Never reuse
// a resolved path across a confirmation, a long hash check or an undo.
type cleanupDirs map[string]error

func (dirs cleanupDirs) checkDir(dir string) error {
	if media.IsPhotoLibraryPath(dir) {
		return errPhotoLibrary
	}
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir {
		return media.ErrCopyUnverified
	}
	if err, ok := dirs[dir]; ok {
		return err
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err == nil && media.IsPhotoLibraryPath(resolved) {
		err = errPhotoLibrary
	}
	if dirs != nil {
		dirs[dir] = err
	}
	return err
}

func (dirs cleanupDirs) checkPath(path string) error {
	if media.IsPhotoLibraryPath(path) {
		return errPhotoLibrary
	}
	if !isLocalTrashableURI(path) || filepath.Clean(path) != path {
		return media.ErrCopyUnverified
	}
	return dirs.checkDir(filepath.Dir(path))
}

// Check the nearest existing ancestor before creating missing parent folders.
// A symlink below an existing directory may point inside a protected library.
func ensureCleanupDir(dir string) error {
	var dirs cleanupDirs
	if media.IsPhotoLibraryPath(dir) {
		return errPhotoLibrary
	}
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir {
		return media.ErrCopyUnverified
	}
	for probe := dir; ; probe = filepath.Dir(probe) {
		if _, err := os.Lstat(probe); err == nil {
			if err := dirs.checkDir(probe); err != nil {
				return err
			}
			break
		} else if !os.IsNotExist(err) || filepath.Dir(probe) == probe {
			return err
		}
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	return dirs.checkDir(dir)
}

func moveChecked(from, to string) error {
	var dirs cleanupDirs
	if err := dirs.checkPath(from); err != nil {
		return err
	}
	if err := dirs.checkPath(to); err != nil {
		return err
	}
	return renameNoReplace(from, to)
}
