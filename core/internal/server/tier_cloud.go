package server

import (
	"context"
	"errors"
	"io/fs"
	"strings"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/connector"
	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
)

// These counts are for one bounded preview, not an assertion that the entire
// destination is recoverable. Ready means a conditional read can be attempted.
type tierCloudSummary struct {
	LocalMissing  int   `json:"local_missing"`
	Unmapped      int   `json:"unmapped"`
	Blocked       int   `json:"blocked"`
	Checked       int   `json:"checked"`
	Ready         int   `json:"ready"`
	DownloadBytes int64 `json:"download_bytes"`
}

type tierCloudRoute struct {
	location string
	cfg      connector.CloudSyncConfig
	records  map[string]domain.ArchivedRecord
	resolved bool
}

func (s *Server) tierCloudDestination(location string) (connector.CloudSyncConfig, error) {
	cfg, e := s.db.GetArchiveConfig()
	if e != nil || cfg.Cloud == nil || cfg.CloudLocation != location || !cfg.Configured ||
		(cfg.TargetKind != domain.ArchiveBoth && cfg.TargetKind != domain.SourceS3OSS) {
		return connector.CloudSyncConfig{}, errors.New("云端目标已变化，请重新检查归档设置")
	}
	dest := cloudConnection(cfg.Cloud, "", "")
	if actual, e := connector.ArchiveS3Location(dest); e != nil || actual != location {
		return connector.CloudSyncConfig{}, errors.New("无法核对云端存储位置")
	}
	return dest, nil
}

func tierCloudKey(dest connector.CloudSyncConfig, location string, r domain.ArchivedRecord, item tierRunItem) (string, bool) {
	if r.TargetKind != domain.SourceS3OSS || r.TargetLocation != location || r.AssetID != item.asset ||
		r.Compressed || r.PrimarySHA256 != item.op.SHA256 || r.SourceBytes != item.Bytes || r.WrittenBytes != item.Bytes {
		return "", false
	}
	key, ok := strings.CutPrefix(r.DestAbsPath, "s3://"+dest.Bucket+"/")
	if !ok || !fs.ValidPath(key) || key == "." || strings.ContainsAny(key, "?#\\") {
		return "", false
	}
	// Alignment, cloud pulls and native uploads use distinct relative paths.
	rel := strings.TrimPrefix(key, strings.TrimSuffix(dest.Prefix, "/")+"/")
	if dest.Prefix != "" && rel == key {
		return "", false
	}
	if key != r.DestRelPath && rel != r.DestRelPath && key != connector.ArchivePrefix(dest)+"/"+r.DestRelPath {
		return "", false
	}
	return key, true
}

func (b *tierBatch) cloudBlock(reason string) {
	b.Cloud.Blocked++
	for _, w := range b.Warnings {
		if w == reason {
			return
		}
	}
	b.Warnings = append(b.Warnings, reason)
}

func (s *Server) inspectTierItem(ctx context.Context, b *tierBatch, route *tierCloudRoute, item *tierRunItem, marked bool) bool {
	rec := route.records[item.asset]
	key, ok := tierCloudKey(route.cfg, route.location, rec, *item)
	if !ok || marked {
		b.Cloud.Unmapped++
		return false
	}
	if !route.resolved {
		route.resolved = true
		route.cfg.AccessKeyID, route.cfg.SecretAccessKey, _ = s.s3Store().ResolveForDestination(route.cfg)
	}
	if route.cfg.AccessKeyID == "" || route.cfg.SecretAccessKey == "" {
		b.cloudBlock("未找到匹配的云端凭据，请检查归档设置。")
		return false
	}
	b.Cloud.Checked++
	proof, e := connector.InspectTierCloud(ctx, route.cfg, key, item.Bytes)
	if e != nil {
		b.cloudBlock(e.Error())
		return false
	}
	item.proof = &proof
	item.cloudLocation = route.location
	item.CloudURI = rec.DestAbsPath
	item.StorageClass = proof.StorageClass
	if !proof.Expires.IsZero() {
		item.RestoreExpires = proof.Expires.UTC().Format(time.RFC3339)
	}
	b.Cloud.Ready++
	b.Cloud.DownloadBytes += item.Bytes
	return true
}

// Never retain credentials in a pending preview. Re-read the exact mapping
// before each paid read, and after it before allowing the local move.
func (s *Server) verifyTierItem(ctx context.Context, item tierRunItem, confirmed bool) error {
	if !confirmed || item.proof == nil {
		return errors.New("需要明确确认下载核验")
	}
	cfg, err := s.tierCloudDestination(item.cloudLocation)
	if err != nil {
		return err
	}
	current := func() error {
		r, e := s.db.GetArchivedRecordForAssetAndPath(item.asset, item.CloudURI)
		key, ok := tierCloudKey(cfg, item.cloudLocation, r, item)
		if e != nil || !ok || key != item.proof.Key {
			return errors.New("云端归档记录已变化，请重新预览")
		}
		return nil
	}
	if err = current(); err != nil {
		return err
	}
	var ok bool
	cfg.AccessKeyID, cfg.SecretAccessKey, ok = s.s3Store().ResolveForDestination(cfg)
	if !ok {
		return errors.New("云端凭据不可用，未执行释放")
	}
	if err = connector.VerifyTierCloud(ctx, cfg, *item.proof, item.op.SHA256, confirmed); err != nil {
		return err
	}
	if _, err = s.tierCloudDestination(item.cloudLocation); err != nil {
		return err
	}
	return current()
}
