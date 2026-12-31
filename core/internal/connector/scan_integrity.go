package connector

import (
	"context"
	"fmt"
	"io/fs"
	"os"
)

// WalkDir does not follow a symlink at the root. Lstat the final component
// both times so a link cannot turn a missing drive into a successful empty scan.
// Ancestor aliases such as macOS /tmp remain usable.
func scanRootInfo(path string) (fs.FileInfo, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, fmt.Errorf("stat scan path: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("scan path is not a directory: %s", path)
	}
	// Windows loads file IDs lazily. Resolve this one before a drive swap.
	if !os.SameFile(info, info) {
		return nil, fmt.Errorf("cannot identify scan directory: %s", path)
	}
	return info, nil
}

func checkScanRoot(ctx context.Context, path string, before fs.FileInfo) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	after, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("recheck scan directory: %w", err)
	}
	if !after.IsDir() || !os.SameFile(before, after) {
		return fmt.Errorf("scan directory changed during scan: %s", path)
	}
	return nil
}

// Metadata, fingerprints and content hashes are read separately. Do not commit
// a replica if they could have come from different versions of the file.
func checkScanFile(ctx context.Context, path string, before fs.FileInfo) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	after, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("recheck scanned file: %w", err)
	}
	if !after.Mode().IsRegular() || dataless(after) || !os.SameFile(before, after) ||
		before.Size() != after.Size() || localFileVersion(before) != localFileVersion(after) {
		return fmt.Errorf("file changed during scan: %s", path)
	}
	return nil
}
