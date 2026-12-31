package version

import (
	"strconv"
	"strings"
)

var (
	Version  = "0.10.0"
	Build    = "11" // string so -ldflags -X works easily; provide BuildNumber() int helper returning 9
	Channel  = "release"
	MinMacOS = "13.0"
)

var ReleaseNotes = []string{
	"在归档概览中识别已有备份，支持暂停和继续大文件核验，优先补齐未登记的文件。",
	"拖动磁盘设置分层存储，底层磁盘各保留一份原件。释放前逐项核验，移入废纸篓后可批量恢复。",
	"Mac 安装包内置照片引擎、苹果相册和图像识别助手。",
}

// Info describes the single-source version metadata compiled into homeroll-core.
type Info struct {
	Version      string   `json:"version"`
	Build        int      `json:"build"`
	Channel      string   `json:"channel"`
	MinMacOS     string   `json:"min_macos"`
	ReleaseNotes []string `json:"release_notes"`
}

// BuildNumber parses Build as a positive integer, falling back to 9.
func BuildNumber() int {
	n, err := strconv.Atoi(strings.TrimSpace(Build))
	if err != nil || n <= 0 {
		return 9
	}
	return n
}

// IsPrerelease reports whether the given SemVer or release channel represents a prerelease build.
func IsPrerelease(v, channel string) bool {
	ch := strings.ToLower(strings.TrimSpace(channel))
	if ch != "" && ch != "release" && ch != "stable" {
		return true
	}
	trimmed := strings.TrimPrefix(strings.TrimSpace(v), "v")
	if idx := strings.IndexByte(trimmed, '+'); idx >= 0 {
		trimmed = trimmed[:idx]
	}
	return strings.Contains(trimmed, "-")
}

// Current returns a snapshot of the compiled version metadata.
func Current() Info {
	notes := make([]string, len(ReleaseNotes))
	copy(notes, ReleaseNotes)
	return Info{
		Version:      Version,
		Build:        BuildNumber(),
		Channel:      Channel,
		MinMacOS:     MinMacOS,
		ReleaseNotes: notes,
	}
}
