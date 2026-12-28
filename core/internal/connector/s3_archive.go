package connector

import (
	"errors"
	"io/fs"
	"net"
	"net/url"
	"regexp"
	"strings"
	"unicode"
)

var (
	bucketLabel = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]*[a-z0-9])?$`)
	regionName  = regexp.MustCompile(`^[a-zA-Z0-9-]*$`)
)

// ArchiveS3Location identifies a destination in the ledger. This is not a
// download URL. Credentials and signing region never form part of its identity.
func ArchiveS3Location(cfg CloudSyncConfig) (string, error) {
	u, err := url.Parse(cfg.Endpoint)
	if err != nil || u.Hostname() == "" || u.User != nil || strings.Trim(u.EscapedPath(), "/") != "" ||
		strings.ContainsAny(cfg.Endpoint, "?#%") || strings.HasSuffix(u.Host, ":") {
		return "", errors.New("invalid S3 endpoint: use the service origin without credentials or path")
	}
	u.Host = strings.ToLower(u.Host)
	ip := net.ParseIP(u.Hostname())
	loopback := ip.IsLoopback() || u.Hostname() == "localhost"
	if u.Scheme != "https" && !(cfg.PathStyle && loopback && u.Scheme == "http") {
		return "", errors.New("S3 requires HTTPS except for path-style loopback testing")
	}
	if ip != nil && !cfg.PathStyle {
		return "", errors.New("an S3 IP endpoint requires path-style addressing")
	}
	if cfg.Bucket == "" || len(cfg.Bucket) > 63 || net.ParseIP(cfg.Bucket) != nil {
		return "", errors.New("invalid S3 bucket name")
	}
	for _, label := range strings.Split(cfg.Bucket, ".") {
		if !bucketLabel.MatchString(label) {
			return "", errors.New("invalid S3 bucket name")
		}
	}
	if !regionName.MatchString(cfg.Region) {
		return "", errors.New("invalid S3 region")
	}
	prefix := strings.TrimSuffix(cfg.Prefix, "/")
	if cfg.Prefix != "" && (prefix == "." || !fs.ValidPath(prefix) || strings.ContainsAny(prefix, "\\%?#") ||
		strings.TrimSpace(prefix) != prefix || strings.IndexFunc(prefix, unicode.IsControl) >= 0) {
		return "", errors.New("invalid S3 prefix: use a relative folder path")
	}
	mode := "virtual"
	if cfg.PathStyle {
		mode = "path"
	}
	u.Scheme = "s3+" + u.Scheme
	u.Path = "/" + mode + "/" + cfg.Bucket + "/" + archiveRoot(cfg)
	return u.String(), nil
}

func archiveRoot(cfg CloudSyncConfig) string {
	if cfg.Prefix == "" {
		return "homeroll-archive"
	}
	return strings.TrimSuffix(cfg.Prefix, "/") + "/homeroll-archive"
}

// ArchivePrefix returns the archive object root prefix (without trailing slash) for cfg.
func ArchivePrefix(cfg CloudSyncConfig) string {
	return strings.Trim(archiveRoot(cfg), "/")
}

// ThumbPrefix returns the Standard-tier thumbnail prefix (without trailing slash) for cfg.
func ThumbPrefix(cfg CloudSyncConfig) string {
	p := strings.Trim(strings.TrimSpace(cfg.Prefix), "/")
	if p == "" {
		return "homeroll-thumbs"
	}
	return p + "/homeroll-thumbs"
}
