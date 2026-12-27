package media

import (
	"regexp"
	"strings"
)

var sequenceFrame = regexp.MustCompile(`(?i)^frame[-_]?[0-9]{3,}`)

// IsSequenceFrame identifies filenames used by numbered video frame sequences.
// The directory and extension do not affect the match.
func IsSequenceFrame(path string) bool {
	return sequenceFrame.MatchString(path[strings.LastIndexAny(path, `/\`)+1:])
}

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
