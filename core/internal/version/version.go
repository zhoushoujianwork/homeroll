package version

import (
	"strconv"
	"strings"
)

var (
	Version  = "0.9.0"
	Build    = "9" // string so -ldflags -X works easily; provide BuildNumber() int helper returning 9
	Channel  = "release"
	MinMacOS = "13.0"
)

var ReleaseNotes = []string{
	"工具栏新增紧凑版本徽章与更新弹窗，展示安装版本、Build、通道与发行说明",
	"支持应用内静默后台检查、手动检查更新、下载进度追踪、立即重启安装与退出时安装",
	"支持 Ed25519 签名与 SHA-256 校验、跨通道/低版本/不兼容系统拦截与单一版本真源对齐",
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
