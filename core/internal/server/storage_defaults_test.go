package server

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/zhoushoujianwork/rollmori/core/internal/connector"
)

func TestPicturesDefaultsPreserveExistingDirectories(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOMEROLL_MOBILE_INBOX", "")
	parent := filepath.Join(home, "Pictures")
	for suffix, resolve := range map[string]func() string{
		" Mobile Inbox":  defaultMobileInboxDir,
		" Google Photos": connector.DefaultGooglePhotosDownloadDir,
	} {
		current, legacy := filepath.Join(parent, "RollMori"+suffix), filepath.Join(parent, "HomeRoll"+suffix)
		if got := resolve(); got != current {
			t.Fatalf("new location = %q, want %q", got, current)
		}
		if _, err := os.Stat(current); !os.IsNotExist(err) {
			t.Fatal("default lookup created a directory", err)
		}
		for _, dir := range []string{legacy, current} {
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			if got := resolve(); got != legacy {
				t.Fatalf("upgrade location = %q, want %q", got, legacy)
			}
		}
	}
	custom := filepath.Join(home, "custom-inbox")
	t.Setenv("HOMEROLL_MOBILE_INBOX", custom)
	if got := defaultMobileInboxDir(); got != custom {
		t.Fatalf("configured inbox changed to %q", got)
	}
}
