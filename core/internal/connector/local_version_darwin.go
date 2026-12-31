package connector

import (
	"fmt"
	"io/fs"
	"syscall"
)

// Include identity and change time to catch replacements preserving mtime.
func localFileVersion(info fs.FileInfo) string {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st == nil {
		return ""
	}
	return fmt.Sprintf("darwin:%d:%d:%d:%d", info.ModTime().UnixNano(), st.Dev, st.Ino, st.Ctimespec.Nano())
}
