package version

import (
	"strconv"
	"strings"
)

var (
	Version  = "0.11.0"
	Build    = "11" // string so -ldflags -X works easily; provide BuildNumber() int helper returning 9
	Channel  = "release"
	MinMacOS = "13.0"
)

var ReleaseNotes = []string{
	"新增照片打印，支持离线纸面预览、文字排版和调色，可连接 Canon SELPHY CP1500 打印本地 JPEG。",
	"改善同时广播 IPP 和 IPPS 的打印机发现，优先使用可连接的 IPv4 地址。",
	"待处理照片优先使用自动识别的外置 SSD，可手动更换或关闭。",
	"macOS 桌面版内置本地引擎、照片访问和智能标签组件。",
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
