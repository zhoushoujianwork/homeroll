package connector

import (
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"io"
	"net/http"
	"net/url"
	"os"
	"time"
)

type familyUpload struct {
	body             io.Reader
	size             int64
	digest, checksum string
}

// Build an entirely new request. A phone must never be able to pass through
// storage subresources, copy-source headers, ACLs, or redirect instructions.
func (g *FamilyGateway) storage(ctx context.Context, method, key string, q url.Values, byteRange string, payload *familyUpload) (*http.Response, error) {
	cfg := g.cfg
	dst, err := buildS3ObjectURL(cfg, key)
	if err != nil {
		return nil, err
	}
	var body io.Reader
	if payload != nil {
		body = payload.body
	}
	req, err := http.NewRequestWithContext(ctx, method, dst, body)
	if err != nil {
		return nil, err
	}
	req.URL.RawQuery = canonicalizeQuery(q)
	req.Header.Set("Accept-Encoding", "identity")
	oss := isAliyunOSSEndpoint(cfg.Endpoint) && !cfg.PathStyle
	if byteRange != "" {
		req.Header.Set("Range", byteRange)
	}
	if payload != nil {
		req.ContentLength = payload.size
		req.Header.Set("Content-Type", "application/octet-stream")
		req.Header.Set("Content-MD5", payload.checksum)
		req.Header.Set("If-None-Match", "*")
		if oss {
			req.Header.Set("x-oss-forbid-overwrite", "true")
		}
	}
	now := time.Now().UTC()
	if oss {
		signAliyunOSSV4(req, cfg.Bucket, normalizeAliyunOSSRegion(cfg.Endpoint, cfg.Region), cfg.AccessKeyID, cfg.SecretAccessKey, now)
	} else if method == "PUT" {
		signS3V4WithDigest(req, cfg.Region, cfg.AccessKeyID, cfg.SecretAccessKey, payload.digest, now)
	} else {
		signS3V4(req, cfg.Region, cfg.AccessKeyID, cfg.SecretAccessKey, now)
	}
	return cfg.HTTPClient.Do(req)
}

func (g *FamilyGateway) read(w http.ResponseWriter, r *http.Request, key string, q url.Values) {
	// Only the bounded embedded JPEG preview request is supported.
	byteRange := r.Header.Get("Range")
	if byteRange != "" && (r.Method != "GET" || key == "" || byteRange != "bytes=0-1048575") {
		w.WriteHeader(416)
		return
	}
	resp, err := g.storage(r.Context(), r.Method, key, q, byteRange, nil)
	if err != nil {
		w.WriteHeader(502)
		return
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case 404:
		w.WriteHeader(404)
		return
	case 200:
		if byteRange != "" {
			w.WriteHeader(416)
			return
		}
	case 206:
		if byteRange == "" || resp.ContentLength < 0 || resp.ContentLength > 1<<20 {
			w.WriteHeader(502)
			return
		}
		w.Header().Set("Content-Range", resp.Header.Get("Content-Range"))
	default:
		w.WriteHeader(502)
		return
	}
	if v := resp.Header.Get("Content-Length"); v != "" {
		w.Header().Set("Content-Length", v)
	}
	if q != nil {
		w.Header().Set("Content-Type", "application/xml")
	} else {
		w.Header().Set("Content-Type", "application/octet-stream")
	}
	w.WriteHeader(resp.StatusCode)
	if r.Method != "HEAD" {
		_, _ = io.Copy(w, resp.Body)
	}
}

// Check existing bytes, not just a caller-controlled name, size, or ETag.
// A missing object is only permission to try a conditional create.
func (g *FamilyGateway) existing(ctx context.Context, key, digest string, size int64) int {
	resp, err := g.storage(ctx, "GET", key, nil, "", nil)
	if err != nil {
		return 502
	}
	defer resp.Body.Close()
	if resp.StatusCode == 404 {
		return 404
	}
	if resp.StatusCode != 200 {
		return 502
	}
	if resp.ContentLength >= 0 && resp.ContentLength != size {
		return 409
	}
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(resp.Body, size+1))
	if err != nil {
		return 502
	}
	if n != size || hex.EncodeToString(h.Sum(nil)) != digest {
		return 409
	}
	return 200
}

// Spool only while the request is alive, verifying the complete payload before
// any upload. Recheck authorization after potentially slow mobile uploads.
func (g *FamilyGateway) write(w http.ResponseWriter, r *http.Request, grant familyGrant, key, hash string, receipt bool) int {
	select {
	case g.uploads <- struct{}{}:
		defer func() { <-g.uploads }()
	default:
		return 429
	}
	limit := int64(4 << 30)
	if receipt {
		limit = 16 << 10
	}
	if r.ContentLength > limit {
		return 413
	}
	if len(r.Header.Values("X-Content-SHA256")) != 1 || r.Header.Get("Content-Encoding") != "" {
		return 400
	}
	f, err := os.CreateTemp(g.stateDir, ".upload-*")
	if err != nil {
		return 507
	}
	defer os.Remove(f.Name())
	defer f.Close()
	h := sha256.New()
	// MD5 is required by OSS for transport integrity; identity uses SHA-256.
	checksum := md5.New()
	n, err := io.Copy(io.MultiWriter(f, h, checksum), http.MaxBytesReader(w, r.Body, limit))
	if _, ok := err.(*http.MaxBytesError); ok {
		return 413
	}
	if err != nil || n == 0 || hex.EncodeToString(h.Sum(nil)) != hash {
		return 400
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return 507
	}
	// Serialize competing writes for the same object in this deployment.
	// The provider condition covers races with independent storage writers.
	slot := sha256.Sum256([]byte(key))
	lock := &g.locks[slot[0]]
	lock.Lock()
	defer lock.Unlock()
	ctx := r.Context()
	if current, ok := g.lookup(ctx, grant.Digest); !ok || current != grant {
		return 401
	}
	if status := g.existing(ctx, key, hash, n); status != 404 {
		return status
	}
	if current, ok := g.lookup(ctx, grant.Digest); !ok || current != grant {
		return 401
	}
	resp, err := g.storage(ctx, "PUT", key, nil, "", &familyUpload{io.LimitReader(f, n), n, hash, base64.StdEncoding.EncodeToString(checksum.Sum(nil))})
	if err != nil {
		return 502
	}
	resp.Body.Close()
	switch resp.StatusCode {
	case 200, 201, 204:
		return 200
	case 409, 412:
		if status := g.existing(ctx, key, hash, n); status != 404 {
			return status
		}
		return 409
	default:
		return 502
	}
}
