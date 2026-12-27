package connector

import "github.com/zhoushoujianwork/homeroll/core/internal/domain"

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
			DisplayName:  "Google Photos（官方合规双通道）",
			Status:       "ready",
			Platforms:    []string{"macos", "windows", "linux"},
			Capabilities: []Capability{CapReadOnlyScan, CapArchiveWrite, CapCloudSync},
			Description:  "存量对齐走 Google Takeout sidecar 索引导入；归档推送走官方 photoslibrary.appendonly + 建相册 API（自动防重传）。",
		},
		{
			Kind:         domain.SourceYiKeImport,
			DisplayName:  "一刻相册（导出包导入对齐）",
			Status:       "ready",
			Platforms:    []string{"macos", "windows", "linux"},
			Capabilities: []Capability{CapReadOnlyScan, CapEXIFRecovery},
			Description:  "按低优先级导入一刻导出目录，自动识别压缩副本并从文件名补全缺失拍摄日期。",
		},
	}
}
