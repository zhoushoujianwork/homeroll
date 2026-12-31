package planner

import (
	"fmt"
	"os"
	"syscall"
)

func existingIdentity(info os.FileInfo) string {
	s, ok := info.Sys().(*syscall.Stat_t)
	if !ok || s.Dev == 0 || s.Ino == 0 || s.Ctim.Sec <= 0 {
		return ""
	}
	return fmt.Sprintf("%d:%d:%d:%d", s.Dev, s.Ino, s.Ctim.Sec, s.Ctim.Nsec)
}
