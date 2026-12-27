package connector

import (
	"os"
	"syscall"
)

// SF_DATALESS means a read could hydrate an online-only iCloud file.
func dataless(info os.FileInfo) bool {
	s, ok := info.Sys().(*syscall.Stat_t)
	return ok && s.Flags&0x40000000 != 0
}
