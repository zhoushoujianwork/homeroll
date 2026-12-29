package connector

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"math"
	"net/http"
	"strings"
	"time"
	"unicode"
)

// TierCloudProof is held in memory between preview and confirmation. ETag
// is a quoted opaque version token, including for multipart uploads.
type TierCloudProof struct {
	ETag         string
	StorageClass string
	Size         int64
	Key          string
	Expires      time.Time
	destination  string
}

var (
	errTierChanged = errors.New("云端原件已变化或校验信息不完整，请重新预览")
	errTierExpired = errors.New("云端原件解冻已过期，保留上层文件")
	errTierClass   = errors.New("无法确认云端原件的存储类型，保留上层文件")
)

func tierCloudETag(h http.Header) string {
	tags := h.Values("ETag")
	if len(tags) != 1 {
		return ""
	}
	t := tags[0]
	if len(t) < 3 || t[0] != '"' || t[len(t)-1] != '"' {
		return ""
	}
	for _, b := range []byte(t[1 : len(t)-1]) {
		if b <= 0x20 || b == 0x7f || b == '"' {
			return ""
		}
	}
	return t
}

func tierCloudClass(h http.Header) (string, error) {
	classes := append(h.Values("X-Oss-Storage-Class"), h.Values("X-Amz-Storage-Class")...)
	if len(classes) != 1 || strings.TrimSpace(classes[0]) == "" {
		return "", errTierClass
	}
	sc, ok := CanonicalStorageClass(classes[0])
	if !ok {
		sc = strings.ToUpper(strings.TrimSpace(classes[0]))
	}
	if sc != "Standard" && !IsColdStorageClass(sc) {
		return "", errTierClass
	}
	return sc, nil
}

func tierCloudExpiry(h http.Header, class string, now time.Time) (time.Time, error) {
	restores := append(h.Values("X-Oss-Restore"), h.Values("X-Amz-Restore")...)
	if class == "Standard" {
		if len(restores) > 0 {
			return time.Time{}, errTierChanged
		}
		return time.Time{}, nil
	}
	if len(restores) == 0 {
		return time.Time{}, errors.New("云端原件尚未解冻，保留上层文件")
	}
	if len(restores) != 1 {
		return time.Time{}, errTierChanged
	}
	val := strings.TrimSpace(restores[0])
	if strings.EqualFold(val, `ongoing-request="true"`) {
		return time.Time{}, errors.New("云端原件正在解冻，保留上层文件")
	}
	match := completedRestore.FindStringSubmatch(val)
	if len(match) != 2 {
		return time.Time{}, errTierChanged
	}
	expiry, e := http.ParseTime(match[1])
	if e != nil {
		return time.Time{}, errTierChanged
	}
	if !expiry.After(now) {
		return time.Time{}, errTierExpired
	}
	return expiry, nil
}

// One fresh connection per operation avoids transparent replays on a stale
// pooled socket. Neither credentials nor provider error bodies reach callers.
func tierCloudRequest(ctx context.Context, cfg CloudSyncConfig, key, match string) (*http.Response, error) {
	method, timeout := http.MethodHead, 15*time.Second
	if match != "" {
		method, timeout = http.MethodGet, 30*time.Minute
	}
	u, e := buildS3ObjectURL(cfg, key)
	if e != nil {
		return nil, errTierChanged
	}
	req, e := http.NewRequestWithContext(ctx, method, u, nil)
	if e != nil {
		return nil, errTierChanged
	}
	req.Header.Set("Accept-Encoding", "identity")
	if match != "" {
		req.Header.Set("If-Match", match)
	}
	DefaultCloudRegion(&cfg)
	signCloudGetRequest(req, cfg, time.Now().UTC())
	transport := http.DefaultTransport
	if cfg.HTTPClient != nil && cfg.HTTPClient.Transport != nil {
		transport = cfg.HTTPClient.Transport
	}
	if t, ok := transport.(*http.Transport); ok {
		fresh := t.Clone()
		fresh.DisableKeepAlives = true
		// HTTP/2 may automatically replay a refused stream.
		fresh.Protocols = new(http.Protocols)
		fresh.Protocols.SetHTTP1(true)
		transport = fresh
	}
	client := http.Client{Transport: transport, Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, e := client.Do(req)
	if e != nil {
		return nil, errors.New("云端原件核验请求失败，请检查网络和权限")
	}
	if res.StatusCode != http.StatusOK {
		res.Body.Close()
		switch res.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden:
			return nil, errors.New("没有云端原件读取权限，请检查云端授权")
		case http.StatusNotFound:
			return nil, errors.New("未找到云端原件，请重新核对归档")
		default:
			return nil, errTierChanged
		}
	}
	return res, nil
}

// InspectTierCloud performs a signed HEAD only. No restore or object download.
func InspectTierCloud(ctx context.Context, cfg CloudSyncConfig, key string, size int64) (TierCloudProof, error) {
	location, err := ArchiveS3Location(cfg)
	if err != nil || strings.TrimSpace(cfg.AccessKeyID) == "" || strings.TrimSpace(cfg.SecretAccessKey) == "" {
		return TierCloudProof{}, errors.New("请检查云端归档目标和凭据")
	}
	if size <= 0 || size == math.MaxInt64 || !fs.ValidPath(key) || key == "." || strings.Contains(key, "\\") || strings.IndexFunc(key, unicode.IsControl) >= 0 ||
		(cfg.Prefix != "" && !strings.HasPrefix(key, strings.TrimSuffix(cfg.Prefix, "/")+"/")) || isHomeRollSyncMetadataKey(key) {
		return TierCloudProof{}, errTierChanged
	}
	head, err := tierCloudRequest(ctx, cfg, key, "")
	if err != nil {
		return TierCloudProof{}, err
	}
	head.Body.Close()
	h := head.Header
	etag := tierCloudETag(h)
	if head.ContentLength != size || etag == "" {
		return TierCloudProof{}, errTierChanged
	}
	class, err := tierCloudClass(h)
	if err != nil {
		return TierCloudProof{}, err
	}
	expires, err := tierCloudExpiry(h, class, time.Now())
	if err != nil {
		return TierCloudProof{}, err
	}
	return TierCloudProof{ETag: etag, StorageClass: class, Size: size, Key: key, Expires: expires, destination: location}, nil
}

// VerifyTierCloud rechecks metadata before issuing one conditional GET.
// The actual original's SHA-256 is required, not a listing-derived digest.
func VerifyTierCloud(ctx context.Context, cfg CloudSyncConfig, proof TierCloudProof, sha string, confirmDownloads bool) error {
	if !confirmDownloads {
		return errors.New("请先确认下载云端原件进行核验")
	}
	location, err := ArchiveS3Location(cfg)
	if err != nil || location != proof.destination {
		return errTierChanged
	}
	if b, e := hex.DecodeString(sha); e != nil || len(b) != sha256.Size {
		return errTierChanged
	}
	if !proof.Expires.IsZero() && !proof.Expires.After(time.Now()) {
		return errTierExpired
	}
	latest, err := InspectTierCloud(ctx, cfg, proof.Key, proof.Size)
	if err != nil {
		return err
	}
	if latest != proof {
		return errTierChanged
	}
	if !proof.Expires.IsZero() {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, proof.Expires)
		defer cancel()
	}
	res, err := tierCloudRequest(ctx, cfg, proof.Key, proof.ETag)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	h := res.Header
	if res.ContentLength != proof.Size || tierCloudETag(h) != proof.ETag || res.Uncompressed || h.Get("Content-Range") != "" {
		return errTierChanged
	}
	// Some providers omit storage and restore metadata on GET. If present,
	// both must remain consistent with the HEAD immediately preceding it.
	if h.Values("X-Oss-Storage-Class") != nil || h.Values("X-Amz-Storage-Class") != nil {
		if class, e := tierCloudClass(h); e != nil || class != proof.StorageClass {
			return errTierChanged
		}
	}
	if h.Values("X-Oss-Restore") != nil || h.Values("X-Amz-Restore") != nil {
		if exp, e := tierCloudExpiry(h, proof.StorageClass, time.Now()); e != nil || !exp.Equal(proof.Expires) {
			return errTierChanged
		}
	}
	digest := sha256.New()
	n, e := io.Copy(digest, io.LimitReader(res.Body, proof.Size+1))
	if !proof.Expires.IsZero() && !proof.Expires.After(time.Now()) {
		return errTierExpired
	}
	if e != nil || n != proof.Size || !strings.EqualFold(hex.EncodeToString(digest.Sum(nil)), sha) {
		return errors.New("云端原件内容校验失败，保留上层文件")
	}
	return ctx.Err()
}
