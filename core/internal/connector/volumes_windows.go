//go:build windows

package connector

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/storagepath"
)

var (
	modKernel32          = syscall.NewLazyDLL("kernel32.dll")
	procGetDiskFreeSpace = modKernel32.NewProc("GetDiskFreeSpaceExW")
)

func winDiskSpace(path string) (freeBytes int64, totalBytes int64, ok bool) {
	ptr, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return 0, 0, false
	}
	var freeAvail, total, totalFree uint64
	r1, _, _ := procGetDiskFreeSpace.Call(
		uintptr(unsafe.Pointer(ptr)),
		uintptr(unsafe.Pointer(&freeAvail)),
		uintptr(unsafe.Pointer(&total)),
		uintptr(unsafe.Pointer(&totalFree)),
	)
	if r1 == 0 {
		return 0, 0, false
	}
	return int64(freeAvail), int64(total), true
}

func detectStorageVolumesPlatform(configuredTarget string) []domain.StorageVolume {
	var out []domain.StorageVolume
	for letter := 'D'; letter <= 'Z'; letter++ {
		drive := fmt.Sprintf("%c:\\", letter)
		info, err := os.Stat(drive)
		if err != nil || !info.IsDir() {
			continue
		}
		freeBytes, totalBytes, _ := winDiskSpace(drive)
		usedBytes := totalBytes - freeBytes
		if usedBytes < 0 {
			usedBytes = 0
		}
		out = append(out, domain.StorageVolume{
			Name:              fmt.Sprintf("%c:", letter),
			MountPath:         drive,
			SuggestedPath:     storagepath.DefaultDir(drive, "-Archive"),
			TotalBytes:        totalBytes,
			FreeBytes:         freeBytes,
			UsedBytes:         usedBytes,
			Writable:          true,
			IsExternal:        true,
			AlreadyConfigured: isPathUnderMount(configuredTarget, drive),
		})
	}
	return out
}

func volumeSpaceForPathPlatform(targetPath string) (online bool, freeBytes int64, totalBytes int64) {
	cleaned := strings.TrimSpace(targetPath)
	if cleaned == "" {
		return false, 0, 0
	}
	cleaned = filepath.Clean(cleaned)
	if vol := filepath.VolumeName(cleaned); vol != "" {
		root := vol + `\`
		if info, err := os.Stat(root); err != nil || !info.IsDir() {
			return false, 0, 0
		}
		free, total, _ := winDiskSpace(root)
		return true, free, total
	}
	cur := cleaned
	for {
		if info, err := os.Stat(cur); err == nil && info.IsDir() {
			free, total, _ := winDiskSpace(cur)
			return true, free, total
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return false, 0, 0
		}
		cur = parent
	}
}
