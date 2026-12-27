package media

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

var (
	ErrCopyChanged    = errors.New("file no longer matches the indexed copy")
	ErrCopyUnverified = errors.New("a local regular file and a valid SHA-256 are required")
)

// VerifyLocalCopy checks the bytes on disk, never a cached thumbnail or a
// remote identifier. The caller can use the returned identity to detect
// aliases or replacements immediately before moving a file.
func VerifyLocalCopy(ctx context.Context, path string, expectedSize int64, expectedSHA256 string) (os.FileInfo, error) {
	if !filepath.IsAbs(path) || len(expectedSHA256) != sha256.Size*2 {
		return nil, ErrCopyUnverified
	}
	if _, err := hex.DecodeString(expectedSHA256); err != nil {
		return nil, ErrCopyUnverified
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	before, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, ErrCopyUnverified
	}
	if expectedSize > 0 && before.Size() != expectedSize {
		return nil, ErrCopyChanged
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	same := func(st os.FileInfo, err error) bool {
		return err == nil && st.Mode().IsRegular() && os.SameFile(before, st) &&
			st.Size() == before.Size() && st.ModTime().Equal(before.ModTime())
	}
	if !same(f.Stat()) {
		return nil, ErrCopyChanged
	}
	h := sha256.New()
	buf := make([]byte, 128*1024)
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		n, readErr := f.Read(buf)
		h.Write(buf[:n])
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return nil, readErr
		}
	}
	if !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), expectedSHA256) || !same(f.Stat()) || !same(os.Lstat(path)) {
		return nil, ErrCopyChanged
	}
	return before, nil
}
