package connector

import (
	"os"

	"golang.org/x/sys/unix"
)

// RENAME_EXCL also works on removable volumes that do not support hard
// links. Pin the directory while publishing to avoid following a moved path.
func publishPull(root *os.Root, stage, name string) error {
	dir, err := root.Open(".")
	if err != nil {
		return err
	}
	defer dir.Close()
	return unix.RenameatxNp(int(dir.Fd()), stage, int(dir.Fd()), name, unix.RENAME_EXCL)
}
