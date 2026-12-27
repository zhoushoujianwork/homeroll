//go:build !darwin

package connector

import "os"

func dataless(os.FileInfo) bool { return false }
