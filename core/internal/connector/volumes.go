package connector

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
)

func isPathUnderMount(targetPath, mountPath string) bool {
	t := strings.TrimSpace(targetPath)
	m := strings.TrimSpace(mountPath)
	if t == "" || m == "" {
		return false
	}
	t = filepath.Clean(t)
	m = filepath.Clean(m)
	if t == m {
		return true
	}
	sep := string(os.PathSeparator)
	if strings.HasSuffix(m, sep) {
		return strings.HasPrefix(t, m)
	}
	return strings.HasPrefix(t, m+sep)
}

// DetectStorageVolumes discovers mounted external/removable storage volumes on macOS, Linux, and Windows.
func DetectStorageVolumes(configuredTarget string) []domain.StorageVolume {
	vols := detectStorageVolumesPlatform(configuredTarget)
	if vols == nil {
		return []domain.StorageVolume{}
	}
	sort.Slice(vols, func(i, j int) bool {
		if vols[i].FreeBytes != vols[j].FreeBytes {
			return vols[i].FreeBytes > vols[j].FreeBytes
		}
		return vols[i].Name < vols[j].Name
	})
	return vols
}

// VolumeSpaceForPath checks whether the storage volume hosting targetPath is currently mounted/online
// and returns its free and total bytes. If targetPath itself does not exist yet, it checks the nearest
// existing ancestor directory within the same volume/mount root.
func VolumeSpaceForPath(targetPath string) (online bool, freeBytes int64, totalBytes int64) {
	return volumeSpaceForPathPlatform(targetPath)
}
