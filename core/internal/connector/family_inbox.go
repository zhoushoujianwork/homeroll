package connector

import (
	"context"
	"errors"
	"io"
	"net/http"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/media"
)

type FamilyObject struct {
	Key, SHA, Name, ETag string
	Size                 int64
}

var inboxName = regexp.MustCompile(`^[0-9]{4}/(0[1-9]|1[0-2])/([a-f0-9]{64})_([^/\\[:cntrl:]]+)$`)
var inboxID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,128}$`)

func familyReader(cfg CloudSyncConfig) *http.Client {
	c := &http.Client{Timeout: 30 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if cfg.HTTPClient != nil {
		c.Transport = cfg.HTTPClient.Transport
	}
	return c
}

// Only list server-selected device directories. Never infer ownership from
// the uploader-provided filename or an untrusted XML prefix.
func ListFamilyInbox(ctx context.Context, cfg CloudSyncConfig, member, device string, visit func(FamilyObject) error) error {
	if !inboxID.MatchString(member) || !inboxID.MatchString(device) {
		return errors.New("invalid mobile identity")
	}
	if _, err := ArchiveS3Location(cfg); err != nil {
		return err
	}
	prefix := path.Join(cfg.Prefix, "mobile-inbox", member, device) + "/"
	scan := S3ScanConfig{Endpoint: cfg.Endpoint, Bucket: cfg.Bucket, Prefix: prefix, Region: cfg.Region, PathStyle: cfg.PathStyle, AccessKeyID: cfg.AccessKeyID, SecretAccessKey: cfg.SecretAccessKey}
	client := familyReader(cfg)
	seen := map[string]bool{}
	for token := ""; ; {
		page, err := listS3Page(ctx, client, scan, token)
		if err != nil {
			return err
		}
		for _, o := range page.Contents {
			if !strings.HasPrefix(o.Key, prefix) || o.Size <= 0 || o.Size > 4<<30 || len(o.Key) > 1024 || IsColdStorageClass(o.StorageClass) {
				continue
			}
			parts := inboxName.FindStringSubmatch(o.Key[len(prefix):])
			if parts == nil {
				continue
			}
			if _, ok := media.ClassifyMedia(parts[3]); !ok {
				continue
			}
			if err := visit(FamilyObject{o.Key, parts[2], parts[3], o.ETag, o.Size}); err != nil {
				return err
			}
		}
		if !page.IsTruncated {
			return nil
		}
		token = page.NextContinuationToken
		if token == "" || seen[token] {
			return errors.New("invalid family listing pagination")
		}
		seen[token] = true
	}
}

func OpenFamilyObject(ctx context.Context, cfg CloudSyncConfig, obj FamilyObject) (io.ReadCloser, error) {
	addr, err := buildS3ObjectURL(cfg, obj.Key)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, "GET", addr, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept-Encoding", "identity")
	if obj.ETag != "" {
		req.Header.Set("If-Match", obj.ETag)
	}
	signCloudGetRequest(req, cfg, time.Now().UTC())
	resp, err := familyReader(cfg).Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != 200 || resp.ContentLength != obj.Size {
		resp.Body.Close()
		return nil, errors.New("family object changed")
	}
	return resp.Body, nil
}
