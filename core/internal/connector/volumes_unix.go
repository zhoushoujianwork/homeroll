//go:build unix

package connector

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
)

func statfsSpace(path string) (freeBytes int64, totalBytes int64, ok bool) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, 0, false
	}
	bsize := uint64(st.Bsize)
	total := uint64(st.Blocks) * bsize
	free := uint64(st.Bavail) * bsize
	return int64(free), int64(total), true
}

func isWritableZeroWrite(path string) bool {
	// W_OK == 2 on POSIX (macOS + Linux)
	return syscall.Access(path, 2) == nil
}

func inspectUnixMountDir(baseDir string, configuredTarget string) []domain.StorageVolume {
	entries, err := os.ReadDir(baseDir)
	if err != nil {
		return nil
	}
	var out []domain.StorageVolume
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") || skipVolumeNames[strings.ToLower(name)] {
			continue
		}
		mountPath := filepath.Join(baseDir, name)
		// Use Lstat to skip symlinks (e.g. /Volumes/Macintosh HD -> /)
		linfo, lerr := os.Lstat(mountPath)
		if lerr != nil || linfo.Mode()&os.ModeSymlink != 0 || !linfo.IsDir() {
			continue
		}
		freeBytes, totalBytes, ok := statfsSpace(mountPath)
		if !ok || totalBytes <= 0 {
			continue
		}
		usedBytes := totalBytes - freeBytes
		if usedBytes < 0 {
			usedBytes = 0
		}
		out = append(out, domain.StorageVolume{
			Name:              name,
			MountPath:         mountPath,
			SuggestedPath:     filepath.Join(mountPath, "HomeRoll-Archive"),
			TotalBytes:        totalBytes,
			FreeBytes:         freeBytes,
			UsedBytes:         usedBytes,
			Writable:          isWritableZeroWrite(mountPath),
			IsExternal:        true,
			AlreadyConfigured: isPathUnderMount(configuredTarget, mountPath),
		})
	}
	return out
}

func detectStorageVolumesPlatform(configuredTarget string) []domain.StorageVolume {
	if runtime.GOOS == "darwin" {
		return inspectUnixMountDir("/Volumes", configuredTarget)
	}
	var out []domain.StorageVolume
	if user := os.Getenv("USER"); user != "" {
		out = append(out, inspectUnixMountDir(filepath.Join("/media", user), configuredTarget)...)
	}
	out = append(out, inspectUnixMountDir("/mnt", configuredTarget)...)
	return out
}

func volumeSpaceForPathPlatform(targetPath string) (online bool, freeBytes int64, totalBytes int64) {
	cleaned := strings.TrimSpace(targetPath)
	if cleaned == "" {
		return false, 0, 0
	}
	cleaned = filepath.Clean(cleaned)

	// Guard against unplugged external volumes: if the path targets /Volumes/<Name>/...
	// on macOS and /Volumes/<Name> itself is missing, do NOT fall back to the root filesystem.
	if runtime.GOOS == "darwin" && strings.HasPrefix(cleaned, "/Volumes/") {
		parts := strings.Split(strings.TrimPrefix(cleaned, "/Volumes/"), "/")
		if len(parts) > 0 && parts[0] != "" {
			volRoot := filepath.Join("/Volumes", parts[0])
			if info, err := os.Stat(volRoot); err != nil || !info.IsDir() {
				return false, 0, 0
			}
		}
	}
	if runtime.GOOS == "linux" {
		if strings.HasPrefix(cleaned, "/mnt/") {
			parts := strings.Split(strings.TrimPrefix(cleaned, "/mnt/"), "/")
			if len(parts) > 0 && parts[0] != "" {
				volRoot := filepath.Join("/mnt", parts[0])
				if info, err := os.Stat(volRoot); err != nil || !info.IsDir() {
					return false, 0, 0
				}
			}
		} else if strings.HasPrefix(cleaned, "/media/") {
			parts := strings.Split(strings.TrimPrefix(cleaned, "/media/"), "/")
			if len(parts) >= 2 && parts[0] != "" && parts[1] != "" {
				volRoot := filepath.Join("/media", parts[0], parts[1])
				if info, err := os.Stat(volRoot); err != nil || !info.IsDir() {
					return false, 0, 0
				}
			}
		}
	}

	// Walk up to the nearest existing ancestor directory
	cur := cleaned
	for {
		if info, err := os.Stat(cur); err == nil && info.IsDir() {
			free, total, ok := statfsSpace(cur)
			if !ok {
				return false, 0, 0
			}
			return true, free, total
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return false, 0, 0
		}
		cur = parent
	}
}
