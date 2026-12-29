package server

import (
	"errors"
	"io/fs"
	"strings"

	"github.com/zhoushoujianwork/rollmori/core/internal/connector"
	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
)

// Background work must be repeatable without the UI or an archive plan. Do not
// use transient request credentials or redirect a stored key to a caller URL.
func (s *Server) libraryConfig(rep domain.Replica) (connector.CloudSyncConfig, error) {
	var empty connector.CloudSyncConfig
	bucket, key, ok := parseS3URI(rep.URI)
	if !ok || !fs.ValidPath(key) || key == "." || strings.ContainsAny(key, "\\\x00") || rep.Status != "active" || rep.SizeBytes <= 0 || len(rep.SHA256) != 64 {
		return empty, errors.New("原片记录不完整，请重新扫描云端来源")
	}
	src, err := s.db.GetSourceByID(rep.SourceID)
	if err != nil || src.Kind != domain.SourceS3OSS {
		return empty, errors.New("云端来源已变化")
	}
	cred, saved, _, err := s.s3Store().Load()
	if err != nil || !saved || cred.AccessKeyID == "" || cred.SecretAccessKey == "" || cred.PermissionMode == "readonly" {
		return empty, errors.New("请在输入源保存可读取原片的云端凭据")
	}
	cfg := connector.CloudSyncConfig{Endpoint: cred.Endpoint, Region: cred.Region, Bucket: cred.Bucket, Prefix: cred.Prefix, PathStyle: cred.PathStyle, AccessKeyID: cred.AccessKeyID, SecretAccessKey: cred.SecretAccessKey, HTTPClient: s.s3PreviewHTTPClient}
	loc, err := connector.ArchiveS3Location(cfg)
	prefix := strings.TrimSuffix(cfg.Prefix, "/")
	source := strings.TrimSuffix("s3://"+bucket+"/"+prefix, "/")
	if err != nil || bucket != cfg.Bucket || (prefix != "" && !strings.HasPrefix(key, prefix+"/")) || (strings.TrimSuffix(src.Location, "/") != source && src.Location != loc) || (cred.DestinationKey != "" && cred.DestinationKey != loc) {
		return empty, errors.New("已保存凭据与云端来源不匹配")
	}
	return cfg, nil
}
