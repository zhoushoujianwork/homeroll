package connector

import "github.com/zhoushoujianwork/rollmori/core/internal/domain"

type Capability string

const (
	CapReadOnlyScan Capability = "read_only_scan"
	CapArchiveWrite Capability = "archive_write"
	CapEXIFRecovery Capability = "exif_recovery"
	CapCloudSync    Capability = "cloud_sync"
)

type ConnectorSpec struct {
	Kind         domain.SourceKind `json:"kind"`
	DisplayName  string            `json:"display_name"`
	Status       string            `json:"status"` // ready | adapter_ready | planned
	Platforms    []string          `json:"platforms"`
	Capabilities []Capability      `json:"capabilities"`
	Description  string            `json:"description"`
}

func BuiltinSpecs() []ConnectorSpec {
	return []ConnectorSpec{
		{
			Kind:         domain.SourceLocal,
			DisplayName:  "本地目录 / 外接移动硬盘",
			Status:       "ready",
			Platforms:    []string{"macos", "windows", "linux"},
			Capabilities: []Capability{CapReadOnlyScan, CapArchiveWrite, CapEXIFRecovery},
			Description:  "只读扫描任意本地文件夹或旧硬盘，流式 SHA-256 去重并生成 YYYY/MM 归档计划。",
		},
		{
			Kind:         domain.SourceApplePhotos,
			DisplayName:  "Mac 本地 Apple Photos 图库",
			Status:       "adapter_ready",
			Platforms:    []string{"macos"},
			Capabilities: []Capability{CapReadOnlyScan},
			Description:  "通过原生 Swift PhotoKit Helper 安全读取图库元数据与按需原件，不触碰私有数据库。",
		},
		{
			Kind:         domain.SourceS3OSS,
			DisplayName:  "阿里云 OSS / 腾讯云 COS / S3 对象存储",
			Status:       "ready",
			Platforms:    []string{"macos", "windows", "linux"},
			Capabilities: []Capability{CapReadOnlyScan, CapArchiveWrite, CapCloudSync},
			Description:  "原生纯 Go S3 SigV4 协议只读扫描对象存储桶（兼容阿里云 OSS / 腾讯云 COS / R2 / MinIO），支持断点冷备与 BYOS 台账同步。",
		},
		{
			Kind:         domain.SourceGooglePhotos,
			DisplayName:  "Google Photos",
			Status:       "ready",
			Platforms:    []string{"macos", "windows", "linux"},
			Capabilities: []Capability{CapReadOnlyScan, CapArchiveWrite, CapCloudSync},
			Description:  "通过 Google OAuth 登录，在 Picker 选择照片和视频后确认下载。归档上传需要另行授权。",
		},
		{
			Kind:         domain.SourceYiKeImport,
			DisplayName:  "一刻相册",
			Status:       "ready",
			Platforms:    []string{"macos", "windows", "linux"},
			Capabilities: []Capability{CapReadOnlyScan, CapEXIFRecovery},
			Description:  "Mac 上可在临时窗口登录一刻官网并选图下载。确认后只读扫描下载目录，不自动同步全库。",
		},
	}
}
