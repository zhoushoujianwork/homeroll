package connector

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
)

const maxRestoredPreviewBytes = 128 << 20

var completedRestore = regexp.MustCompile(`(?i)^ongoing-request="false",\s*expiry-date="([^"]+)"$`)

func restoredUntil(header http.Header, now time.Time) bool {
	headers := append(header.Values("X-Oss-Restore"), header.Values("X-Amz-Restore")...)
	if len(headers) != 1 {
		return false
	}
	match := completedRestore.FindStringSubmatch(strings.TrimSpace(headers[0]))
	if len(match) != 2 {
		return false
	}
	expiry, err := http.ParseTime(match[1])
	return err == nil && expiry.After(now)
}

// DownloadRestoredPreviewSource never issues a restore. Only a positive,
// unexpired HEAD permits one GET bound to that exact object version's ETag.
func DownloadRestoredPreviewSource(ctx context.Context, cfg CloudSyncConfig, src ledger.ColdPreviewSource, dst io.Writer) error {
	failed := errors.New("解冻原片校验失败，请检查云归档索引和权限")
	if _, e := ArchiveS3Location(cfg); e != nil || cfg.AccessKeyID == "" || cfg.SecretAccessKey == "" || src.Size <= 0 || src.Size > maxRestoredPreviewBytes {
		return failed
	}
	endpoint, e := buildS3ObjectURL(cfg, src.Key)
	if e != nil {
		return failed
	}
	client := http.Client{Timeout: 2 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if cfg.HTTPClient != nil {
		client.Transport = cfg.HTTPClient.Transport
	}
	request := func(method, match string) (*http.Response, error) {
		req, e := http.NewRequestWithContext(ctx, method, endpoint, nil)
		if e != nil {
			return nil, failed
		}
		req.Header.Set("Accept-Encoding", "identity")
		if match != "" {
			req.Header.Set("If-Match", match)
		}
		signCloudGetRequest(req, cfg, time.Now().UTC())
		res, e := client.Do(req)
		if e != nil {
			return nil, failed
		}
		tag, valid := IsSinglePartMD5ETag(res.Header.Get("ETag"))
		if res.StatusCode != http.StatusOK || res.ContentLength != src.Size || !valid || tag != src.Etag {
			res.Body.Close()
			return nil, failed
		}
		return res, nil
	}
	head, e := request(http.MethodHead, "")
	if e != nil {
		return e
	}
	head.Body.Close()
	if !restoredUntil(head.Header, time.Now()) {
		return errors.New("该原片尚未解冻或解冻已过期，未下载")
	}
	res, e := request(http.MethodGet, `"`+strings.Trim(head.Header.Get("ETag"), `"`)+`"`)
	if e != nil {
		return e
	}
	defer res.Body.Close()
	digest := md5.New()
	n, e := io.Copy(io.MultiWriter(dst, digest), io.LimitReader(res.Body, src.Size+1))
	if e != nil || n != src.Size || hex.EncodeToString(digest.Sum(nil)) != src.Etag {
		return failed
	}
	return ctx.Err()
}
