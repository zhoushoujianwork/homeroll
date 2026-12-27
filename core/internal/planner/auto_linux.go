package planner

import (
	"fmt"
	"strings"
	"syscall"
)

func autoVolume(base, target string) (string, error) {
	var st syscall.Statfs_t
	if syscall.Statfs(base, &st) != nil {
		return "", ErrAutoOffline
	}
	for _, prefix := range []string{"/mnt/", "/media/", "/run/media/"} {
		if strings.HasPrefix(target, prefix) {
			var parent syscall.Statfs_t
			if syscall.Statfs(prefix, &parent) != nil || parent.Fsid == st.Fsid {
				return "", ErrAutoOffline
			}
		}
	}
	return fmt.Sprintf("%v:%d", st.Fsid, st.Type), nil
}
