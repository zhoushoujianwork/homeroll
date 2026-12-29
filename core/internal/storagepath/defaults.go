// Package storagepath selects local defaults without creating or moving data.
package storagepath

import (
	"os"
	"path/filepath"
	"strings"
)

// DefaultDir keeps an existing legacy directory, even when both names exist.
// Explicit paths bypass this function. Do not redirect an unavailable legacy
// directory to a fresh destination just because access was temporarily denied.
func DefaultDir(parent, suffix string) string {
	legacy := filepath.Join(parent, "HomeRoll"+suffix)
	if info, err := os.Stat(legacy); err == nil && info.IsDir() || err != nil && !os.IsNotExist(err) {
		return legacy
	}
	return filepath.Join(parent, "RollMori"+suffix)
}

func PicturesDir(suffix string) string {
	parent := "."
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		parent = filepath.Join(home, "Pictures")
	}
	return DefaultDir(parent, suffix)
}
