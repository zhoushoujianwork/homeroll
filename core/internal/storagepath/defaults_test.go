package storagepath

import (
	"os"
	"path/filepath"
	"testing"
)

func TestArchiveDefaultDoesNotMoveOrCreateData(t *testing.T) {
	root := t.TempDir()
	old, current := filepath.Join(root, "HomeRoll-Archive"), filepath.Join(root, "RollMori-Archive")
	if got := DefaultDir(root, "-Archive"); got != current {
		t.Fatal(got)
	}
	if _, err := os.Stat(current); !os.IsNotExist(err) {
		t.Fatal("unexpected archive directory", err)
	}
	for _, dir := range []string{old, current} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if got := DefaultDir(root, "-Archive"); got != old {
			t.Fatal(got)
		}
	}
}
