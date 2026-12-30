package planner

import (
	"os"
	"syscall"
)

func existingPlaceholder(st os.FileInfo) bool {
	s, ok := st.Sys().(*syscall.Win32FileAttributeData)
	// Reparse points, offline files and recall-on-open/data-access placeholders.
	return !ok || s.FileAttributes&(0x400|0x1000|0x40000|0x400000) != 0
}
