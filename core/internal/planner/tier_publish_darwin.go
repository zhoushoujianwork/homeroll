package planner

import (
	"os"

	"golang.org/x/sys/unix"
)

// exFAT can publish exclusively but does not support hard links.
func tierPublish(root *os.Root, stage, name string) error {
	dir, err := root.Open(".")
	if err != nil {
		return err
	}
	defer dir.Close()
	return unix.RenameatxNp(int(dir.Fd()), stage, int(dir.Fd()), name, unix.RENAME_EXCL)
}
