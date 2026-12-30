//go:build !darwin && !linux

package planner

import "os"

// No reliable change-time and file identity pair. Always read both files.
func existingIdentity(os.FileInfo) string { return "" }
