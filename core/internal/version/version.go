package version

import (
	"strconv"
	"strings"
)

var (
	Version  = "0.10.0"
	Build    = "10" // string so -ldflags -X works easily; provide BuildNumber() int helper returning 9
	Channel  = "release"
	MinMacOS = "13.0"
)

var ReleaseNotes = []string{
	"最终对齐归档盘支持默认勾选「自动保留一份源」，对齐后可 Dry-Run 预览并安全将其他本地冗余副本移入可恢复废纸篓",
	"冗余清理、AI 参谋审图与 Vision 智能标签全面升级为低占用后台任务队列，支持磁盘/AI 双槽限流、进度追踪与随时取消",
	"设置页升级支持全局检索、独立快捷键页签与主题/语言实时生效预览，支持 Google 风格快捷键（/、⌘K、G+键、J/K/I、⌘⇧D）及 Esc/⌘W 优先关闭前置窗口",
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
