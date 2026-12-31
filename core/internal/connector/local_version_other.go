//go:build !darwin && !linux

package connector

import (
	"io/fs"
	"strconv"
)

func localFileVersion(info fs.FileInfo) string {
	return "mtime:" + strconv.FormatInt(info.ModTime().UnixNano(), 10)
}
