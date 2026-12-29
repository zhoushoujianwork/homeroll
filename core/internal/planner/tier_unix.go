//go:build !windows

package planner

import (
	"os"
	"syscall"
)

func tierVolume(_ string, info os.FileInfo) (uint64, error) {
	return uint64(info.Sys().(*syscall.Stat_t).Dev), nil
}
