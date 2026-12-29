package connector

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
)

// Match both the configured path (even while offline) and the live directory
// identity. SameFile handles aliases, case-insensitive volumes and /var on macOS.
type folderSet map[string]os.FileInfo

func (set folderSet) add(path string) {
	if path == "" || strings.Contains(path, "://") {
		return
	}
	if abs, err := filepath.Abs(path); err == nil {
		info, _ := os.Stat(abs)
		set[abs] = info
	}
}

func (set folderSet) matches(path string, info func() (fs.FileInfo, error)) bool {
	if _, ok := set[path]; ok {
		return true
	}
	if len(set) == 0 {
		return false
	}
	current, err := info()
	if err != nil {
		return false
	}
	for _, root := range set {
		if root != nil && os.SameFile(current, root) {
			return true
		}
	}
	return false
}

// Only entry points need ancestor checks. During the walk, an excluded
// directory is pruned before any files or subfolders are examined.
func (set folderSet) contains(path string, archives bool) bool {
	if !filepath.IsAbs(path) {
		return false
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		real = ""
	}
	for _, dir := range []string{path, real} {
		for dir != "" {
			if (archives && archiveFolder(filepath.Base(dir))) || set.matches(dir, func() (fs.FileInfo, error) { return os.Stat(dir) }) {
				return true
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
		if path == real {
			break
		}
	}
	return false
}

func archiveFolder(name string) bool {
	switch strings.ToLower(name) {
	case "homeroll-archive", "rollmori-archive", "familyarchive", "homeroll-originals", "rollmori-originals":
		return true
	}
	return false
}

func libraryFolders(db *ledger.DB) folderSet {
	roots := folderSet{}
	if db != nil {
		if root, err := db.LibraryRoot(); err == nil {
			roots.add(root)
		}
	}
	return roots
}

func (set folderSet) addArchive(db *ledger.DB) error {
	cfg, err := db.GetArchiveConfig()
	if err != nil {
		return err
	}
	if cfg.TargetKind == domain.SourceLocal || cfg.TargetKind == domain.ArchiveBoth {
		set.add(cfg.TargetLocation)
	}
	return nil
}

// An explicit scan of an archive target has historically been allowed to
// verify duplicates against that destination. Preserve that choice while
// excluding managed subtrees when scanning its parent or discovering folders.
func (set folderSet) skipChild(root, path string, entry fs.DirEntry) bool {
	if set.matches(path, entry.Info) {
		return true
	}
	if strings.EqualFold(entry.Name(), "FamilyArchive") && filepath.Dir(path) == root && set.matches(root, func() (fs.FileInfo, error) { return os.Stat(root) }) {
		return false
	}
	return archiveFolder(entry.Name())
}

// A library original must only be registered after verified retrieval. The
// normal local/YiKe/Takeout entry points must not adopt that directory, even
// before its first file has been registered as a managed source.
func scanExclusions(db *ledger.DB, root string) (folderSet, error) {
	skip := libraryFolders(db)
	if skip.contains(root, false) {
		return nil, errors.New("原片库由 RollMori 管理，不能作为普通目录接入")
	}
	if err := skip.addArchive(db); err != nil {
		return nil, err
	}
	return skip, nil
}
