// Package source indexes media from read-only sources into a local SQLite catalog.
// Open a separate catalog for your application. Never point Open at untrusted
// input, a photo directory, or another running application's database.
package source

import (
	"context"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/scancatalog"
)

type Kind = domain.SourceKind

const (
	Local        = domain.SourceLocal
	YiKeImport   = domain.SourceYiKeImport
	GooglePhotos = domain.SourceGooglePhotos
	ApplePhotos  = domain.SourceApplePhotos
	S3OSS        = domain.SourceS3OSS
)

// Progress summarizes an in-progress scan. CurrentFile may contain private paths.
type Progress struct {
	ScannedFiles     int    `json:"scanned_files"`
	MediaIndexed     int    `json:"media_indexed"`
	NewAssets        int    `json:"new_assets"`
	DuplicateHits    int    `json:"duplicate_hits"`
	SkippedUnchanged int    `json:"skipped_unchanged"`
	BytesHashed      int64  `json:"bytes_hashed"`
	CurrentFile      string `json:"current_file"`
}

// Stats summarizes a scan, including partial results when a scan stops.
type Stats struct {
	SourceID         string `json:"source_id"`
	SourceName       string `json:"source_name"`
	Kind             string `json:"kind"`
	ScannedFiles     int    `json:"scanned_files"`
	MediaIndexed     int    `json:"media_indexed"`
	NewAssets        int    `json:"new_assets"`
	DuplicateHits    int    `json:"duplicate_hits"`
	SkippedUnchanged int    `json:"skipped_unchanged"`
	SkippedNonMedia  int    `json:"skipped_non_media"`
	TotalBytesHashed int64  `json:"total_bytes_hashed"`
}

type Source = domain.Source
type Asset = domain.Asset

// Catalog supports Sources, Assets and Close. It does not expose the write APIs of the ledger.
type Catalog = scancatalog.Catalog

// Open opens or creates a catalog. Use ":memory:" for a temporary catalog.
func Open(path string) (*Catalog, error) { return scancatalog.Open(path) }

// Scanner reads source media and updates only the catalog. Implementations may
// report progress synchronously. A nil callback disables progress reporting.
// Cancellation may leave already indexed items in the catalog.
type Scanner interface {
	Kind() Kind
	Scan(context.Context, *Catalog, func(Progress)) (Stats, error)
}
