package planner

import (
	"os"
	"syscall"
)

func existingPlaceholder(st os.FileInfo) bool {
	s, ok := st.Sys().(*syscall.Stat_t)
	return !ok || s.Flags&0x40000000 != 0 // SF_DATALESS
}
