package planner

import (
	"fmt"
	"os"
	"syscall"
)

func existingPlaceholder(st os.FileInfo) bool {
	s, ok := st.Sys().(*syscall.Stat_t)
	return !ok || s.Flags&0x40000000 != 0 // SF_DATALESS
}

func existingIdentity(info os.FileInfo) string {
	s, ok := info.Sys().(*syscall.Stat_t)
	if !ok || s.Dev == 0 || s.Ino == 0 || s.Ctimespec.Sec <= 0 {
		return ""
	}
	return fmt.Sprintf("%d:%d:%d:%d:%d", s.Dev, s.Ino, s.Gen, s.Ctimespec.Sec, s.Ctimespec.Nsec)
}
