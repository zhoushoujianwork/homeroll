package connector

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestLocalFileVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "photo.jpg")
	version := func() string {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		return localFileVersion(info)
	}
	stamp := time.Unix(1700000000, 0)
	write := func(content string, when time.Time) {
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, when, when); err != nil {
			t.Fatal(err)
		}
	}
	write("aa", stamp)
	v := version()
	if v == "" || v != version() {
		t.Fatal("missing or unstable version")
	}
	write("bb", stamp.Add(time.Minute))
	if v == version() {
		t.Fatal("missed modification time change")
	}
	if runtime.GOOS == "darwin" || runtime.GOOS == "linux" {
		if err := os.Rename(path, path+".old"); err != nil {
			t.Fatal(err)
		}
		write("cc", stamp)
		if v == version() {
			t.Fatal("missed same-size replacement preserving timestamp")
		}
	}
}
