package media

import "strings"

// IsPhotoLibraryPath checks path components without touching disk. Callers
// performing file I/O must also check the resolved path for directory aliases.
func IsPhotoLibraryPath(path string) bool {
	for part := range strings.SplitSeq(strings.ToLower(strings.ReplaceAll(path, "\\", "/")), "/") {
		if strings.HasSuffix(part, ".photoslibrary") || strings.HasSuffix(part, ".photolibrary") ||
			strings.HasSuffix(part, ".aplibrary") || strings.HasSuffix(part, ".migratedphotolibrary") {
			return true
		}
	}
	return false
}
