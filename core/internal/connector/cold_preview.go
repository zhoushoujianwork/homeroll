package connector

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"image/jpeg"
	"net/http"
	"strings"
	"time"
)

// PublishColdPreview never requests the original object. Both requests target
// the reserved preview namespace and refuse redirects, even for signed HEADs.
func PublishColdPreview(ctx context.Context, cfg CloudSyncConfig, id string, b []byte) error {
	bad := errors.New("缩略图发布失败")
	if _, e := hex.DecodeString(id); e != nil || len(id) != 64 || id != strings.ToLower(id) || len(b) > 512<<10 {
		return bad
	}
	dims, e := jpeg.DecodeConfig(bytes.NewReader(b))
	if e != nil || max(dims.Width, dims.Height) > 560 {
		return bad
	}
	endpoint, e := buildS3ObjectURL(cfg, ThumbPrefix(cfg)+"/by-key-v1/"+id+".jpg")
	if e != nil {
		return bad
	}
	client := http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if cfg.HTTPClient != nil {
		client.Transport = cfg.HTTPClient.Transport
	}
	req, e := http.NewRequestWithContext(ctx, http.MethodHead, endpoint, nil)
	if e != nil {
		return bad
	}
	signCloudGetRequest(req, cfg, time.Now().UTC())
	res, e := client.Do(req)
	if e != nil {
		return bad
	}
	res.Body.Close()
	if res.StatusCode == http.StatusOK {
		return nil
	}
	if res.StatusCode != http.StatusNotFound {
		return bad
	}
	req, e = http.NewRequestWithContext(ctx, http.MethodPut, endpoint, bytes.NewReader(b))
	if e != nil {
		return bad
	}
	sum := md5.Sum(b)
	req.Header.Set("Content-MD5", base64.StdEncoding.EncodeToString(sum[:]))
	req.Header.Set("Content-Type", "image/jpeg")
	if isAliyunOSSEndpoint(cfg.Endpoint) && !cfg.PathStyle {
		// Native OSS rejects S3's If-None-Match on PutObject (400 NotImplemented).
		req.Header.Set("x-oss-forbid-overwrite", "true")
		req.Header.Set("x-oss-storage-class", "Standard")
		signAliyunOSSV4WithHeaders(req, cfg.Bucket, normalizeAliyunOSSRegion(cfg.Endpoint, cfg.Region), cfg.AccessKeyID, cfg.SecretAccessKey, "UNSIGNED-PAYLOAD", time.Now().UTC())
	} else {
		req.Header.Set("If-None-Match", "*")
		req.Header.Set("x-amz-storage-class", "STANDARD")
		signS3V4WithPayload(req, cfg.Region, cfg.AccessKeyID, cfg.SecretAccessKey, b, time.Now().UTC())
	}
	res, e = client.Do(req)
	if e != nil {
		return bad
	}
	res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return bad
	}
	return nil
}
