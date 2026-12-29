package connector

import (
	"context"
	"crypto/md5" // Single-part ETag compatibility.
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/crc64"
	"io"
	"io/fs"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

var (
	ErrPeerWaiting  = errors.New("原片尚未解冻")
	ErrPeerExpired  = errors.New("临时解冻副本已过期")
	ErrPeerChanged  = errors.New("云端原片版本已变化或校验失败")
	ErrPeerDownload = errors.New("已尝试取回原片，请检查后再重试")
)

// PeerObject binds a confirmed retrieval to one indexed replica. SHA256 may
// represent the listing's ETag/size fingerprint rather than a content digest.
type PeerObject struct {
	Key, SHA256, MD5 string
	Size             int64
}

func peerRestoreReady(h http.Header, now time.Time) error {
	values := append(h.Values("X-Oss-Restore"), h.Values("X-Amz-Restore")...)
	if len(values) == 0 || (len(values) == 1 && strings.EqualFold(strings.TrimSpace(values[0]), `ongoing-request="true"`)) {
		return ErrPeerWaiting
	}
	if len(values) != 1 {
		return ErrPeerChanged
	}
	match := completedRestore.FindStringSubmatch(strings.TrimSpace(values[0]))
	if len(match) != 2 {
		return ErrPeerChanged
	}
	expiry, err := http.ParseTime(match[1])
	if err != nil {
		return ErrPeerChanged
	}
	if !expiry.After(now) {
		return ErrPeerExpired
	}
	return nil
}

// Never copy a provider's raw header into If-Match. Retain exact tag case.
func peerETag(h http.Header) string {
	tags := h.Values("ETag")
	if len(tags) != 1 {
		return ""
	}
	tag := strings.TrimSpace(tags[0])
	if len(tag) >= 2 && tag[0] == '"' && tag[len(tag)-1] == '"' {
		tag = tag[1 : len(tag)-1]
	}
	if strings.ContainsAny(tag, "\"\r\n\t *,") || strings.HasPrefix(tag, "W/") {
		return ""
	}
	return tag
}

// FetchRestoredPeer checks readiness with HEAD and streams at most one
// conditional GET into a private staging writer. Publish only on success.
// ErrPeerDownload marks all failures after starting GET, including corruption.
// No automatic retry, redirect or RestoreObject request is made here.
func FetchRestoredPeer(ctx context.Context, cfg CloudSyncConfig, obj PeerObject, dst io.Writer) (digest string, err error) {
	if _, e := ArchiveS3Location(cfg); e != nil || cfg.AccessKeyID == "" || cfg.SecretAccessKey == "" || dst == nil {
		return "", errors.New("请检查云端凭据和取回目标")
	}
	if obj.Size <= 0 || obj.Size == math.MaxInt64 || !fs.ValidPath(obj.Key) || obj.Key == "." ||
		strings.ContainsAny(obj.Key, "\\\x00") || (cfg.Prefix != "" && !strings.HasPrefix(obj.Key, strings.TrimSuffix(cfg.Prefix, "/")+"/")) {
		return "", ErrPeerChanged
	}
	expected, e := hex.DecodeString(obj.SHA256)
	if e != nil || len(expected) != sha256.Size {
		return "", ErrPeerChanged
	}
	DefaultCloudRegion(&cfg)
	endpoint, e := buildS3ObjectURL(cfg, obj.Key)
	if e != nil {
		return "", ErrPeerChanged
	}
	client := s3Client(cfg.HTTPClient, 2*time.Hour)
	request := func(method, tag string) (*http.Response, error) {
		req, e := http.NewRequestWithContext(ctx, method, endpoint, nil)
		if e != nil {
			return nil, ErrPeerChanged
		}
		req.Header.Set("Accept-Encoding", "identity")
		if tag != "" {
			req.Header.Set("If-Match", `"`+tag+`"`)
		}
		signCloudGetRequest(req, cfg, time.Now().UTC())
		resp, e := client.Do(req)
		if e != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, errors.New("云端连接失败")
		}
		if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusPreconditionFailed {
			resp.Body.Close()
			return nil, ErrPeerChanged
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			return nil, fmt.Errorf("云端原片请求失败 (HTTP %d)", resp.StatusCode)
		}
		return resp, nil
	}

	// Keep failed status probes bounded independently of the video transfer.
	client.Timeout = 30 * time.Second
	head, e := request(http.MethodHead, "")
	if e != nil {
		return "", e
	}
	head.Body.Close()
	if e := peerRestoreReady(head.Header, time.Now()); e != nil {
		return "", e
	}
	tag := peerETag(head.Header)
	if tag == "" || head.ContentLength != obj.Size {
		return "", ErrPeerChanged
	}
	md, single := IsSinglePartMD5ETag(tag)
	if obj.MD5 != "" && (!single || !strings.EqualFold(obj.MD5, md)) {
		return "", ErrPeerChanged
	}
	listing := false
	for _, v := range []string{tag, strings.ToLower(tag), strings.ToUpper(tag)} {
		if strings.EqualFold(sha256Hex(fmt.Sprintf("s3-etag:%s:%d", v, obj.Size)), obj.SHA256) {
			listing = true
			break
		}
	}
	// Reject stale multipart listings before a billable GET. A multipart
	// ETag is a version selector, never a checksum for the full body.
	sum := head.Header.Get("X-Amz-Checksum-Sha256")
	if !listing && obj.MD5 == "" && sum != base64.StdEncoding.EncodeToString(expected) {
		return "", ErrPeerChanged
	}
	crc := head.Header.Get("X-Oss-Hash-Crc64ecma")
	if crc != "" {
		if _, e := strconv.ParseUint(crc, 10, 64); e != nil {
			return "", ErrPeerChanged
		}
	}
	if sum != "" {
		check, e := base64.StdEncoding.DecodeString(sum)
		if e != nil || len(check) != sha256.Size || (!listing && sum != base64.StdEncoding.EncodeToString(expected)) {
			return "", ErrPeerChanged
		}
	}
	if !single && crc == "" && sum == "" {
		return "", ErrPeerChanged
	}
	if e := ctx.Err(); e != nil {
		return "", e
	}
	client = s3Client(cfg.HTTPClient, 2*time.Hour)
	defer func() {
		if err != nil {
			err = fmt.Errorf("%w：%w", ErrPeerDownload, err)
		}
	}()
	res, e := request(http.MethodGet, tag)
	if e != nil {
		return "", e
	}
	defer res.Body.Close()
	if res.ContentLength != obj.Size || peerETag(res.Header) != tag {
		return "", ErrPeerChanged
	}
	sha, m, c := sha256.New(), md5.New(), crc64.New(crc64.MakeTable(crc64.ECMA))
	n, e := io.Copy(io.MultiWriter(dst, sha, m, c), io.LimitReader(res.Body, obj.Size+1))
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if e != nil {
		return "", errors.New("原片传输或写入失败")
	}
	digest = hex.EncodeToString(sha.Sum(nil))
	if n != obj.Size || !listing && !strings.EqualFold(digest, obj.SHA256) ||
		single && hex.EncodeToString(m.Sum(nil)) != md {
		return "", ErrPeerChanged
	}
	for _, h := range []http.Header{head.Header, res.Header} {
		if v := h.Get("X-Oss-Hash-Crc64ecma"); v != "" && v != strconv.FormatUint(c.Sum64(), 10) {
			return "", ErrPeerChanged
		}
		if v := h.Get("X-Amz-Checksum-Sha256"); v != "" && v != base64.StdEncoding.EncodeToString(sha.Sum(nil)) {
			return "", ErrPeerChanged
		}
	}
	return digest, nil
}
