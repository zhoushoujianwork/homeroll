package planner

import (
	"fmt"
	"golang.org/x/sys/windows"
)

func autoVolume(base, target string) (string, error) {
	src, err := windows.UTF16PtrFromString(base)
	if err != nil {
		return "", ErrAutoOffline
	}
	root := make([]uint16, windows.MAX_PATH+1)
	var serial uint32
	if windows.GetVolumePathName(src, &root[0], uint32(len(root))) != nil || windows.GetVolumeInformation(&root[0], nil, 0, &serial, nil, nil, nil, 0) != nil || serial == 0 {
		return "", ErrAutoOffline
	}
	return fmt.Sprintf("%d", serial), nil
}
