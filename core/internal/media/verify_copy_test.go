package media

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVerifyLocalCopy(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "photo")
	if err := os.WriteFile(path, []byte("source"), 0600); err != nil {
		t.Fatal(err)
	}
	sha, err := HashFileSHA256(path)
	if err != nil {
		t.Fatal(err)
	}
	st, err := VerifyLocalCopy(t.Context(), path, 6, strings.ToUpper(sha))
	if err != nil || st.Size() != 6 {
		t.Fatal(st, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := VerifyLocalCopy(ctx, path, 6, sha); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		path, sha string
		size      int64
		err       error
	}{
		{dir, sha, 6, ErrCopyUnverified},
		{path, "invalid", 6, ErrCopyUnverified},
		{path, sha, 5, ErrCopyChanged},
		{path, strings.Repeat("b", 64), 6, ErrCopyChanged},
		{"relative", sha, 6, ErrCopyUnverified},
	} {
		if _, err := VerifyLocalCopy(t.Context(), tc.path, tc.size, tc.sha); !errors.Is(err, tc.err) {
			t.Fatalf("%+v: %v", tc, err)
		}
	}
	link := filepath.Join(dir, "link")
	if os.Symlink(path, link) == nil {
		if _, err := VerifyLocalCopy(t.Context(), link, 6, sha); !errors.Is(err, ErrCopyUnverified) {
			t.Fatalf("followed symlink: %v", err)
		}
	}
}
