//go:build !darwin && !windows

package planner

import "os"

func existingPlaceholder(os.FileInfo) bool { return false }
