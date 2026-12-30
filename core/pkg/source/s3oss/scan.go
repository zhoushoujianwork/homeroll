// Package s3oss indexes S3-compatible objects via read-only ListObjectsV2.
package s3oss

import (
	"context"
	"net/http"

	"github.com/zhoushoujianwork/rollmori/core/internal/connector"
	"github.com/zhoushoujianwork/rollmori/core/internal/scancatalog"
	"github.com/zhoushoujianwork/rollmori/core/pkg/source"
)

// Bucket configures read-only scanning of Aliyun OSS (S3-compatible endpoint),
// Tencent COS (S3-compatible endpoint), AWS S3, Cloudflare R2, or MinIO.
type Bucket struct {
	OnlyMissing     bool // Backfill new keys without reassigning existing archive replicas.
	SourceName      string
	Endpoint        string // e.g. https://oss-cn-hangzhou.aliyuncs.com or https://s3.amazonaws.com
	Region          string // e.g. oss-cn-hangzhou or us-east-1
	Bucket          string
	Prefix          string
	AccessKeyID     string `json:"-"`
	SecretAccessKey string `json:"-"`
	PathStyle       bool   // true for MinIO / test servers / custom path-style endpoints
	MaxKeys         int
	HTTPClient      *http.Client `json:"-"`
}

func (Bucket) Kind() source.Kind { return source.S3OSS }
func (s Bucket) Scan(ctx context.Context, c *source.Catalog, progress func(source.Progress)) (source.Stats, error) {
	db, err := scancatalog.DB(ctx, c)
	if err != nil {
		return source.Stats{}, err
	}
	return connector.ScanS3CompatibleBucketWithProgress(ctx, db, connector.S3ScanConfig(s), progress)
}
