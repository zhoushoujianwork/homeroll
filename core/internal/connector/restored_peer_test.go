package connector

import (
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/crc64"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestFetchRestoredPeer(t *testing.T) {
	const body = "123456789"
	const tag = "ABCDEF1234567890ABCDEF1234567890-4"
	const key = "family/班级活动_20101225.mp4"
	const n = int64(len(body))
	full := sha256.Sum256([]byte(body))
	checksum := base64.StdEncoding.EncodeToString(full[:])
	crc := strconv.FormatUint(0x995dc9bbdf1939fa, 10) // CRC-64/XZ check vector
	ready := func(offset time.Duration) string {
		return `ongoing-request="false", expiry-date="` + time.Now().UTC().Add(offset).Format(http.TimeFormat) + `"`
	}
	for _, tc := range []struct {
		name string
		want error
		gets int32
	}{
		{"multipart", nil, 1}, {"real-sha", nil, 1}, {"single", nil, 1}, {"single-real", nil, 1},
		{"pending", ErrPeerWaiting, 0}, {"missing", ErrPeerWaiting, 0}, {"expired", ErrPeerExpired, 0},
		{"invalid-time", ErrPeerChanged, 0}, {"ambiguous", ErrPeerChanged, 0}, {"redirect", nil, 0},
		{"wrong-size", ErrPeerChanged, 0}, {"changed-etag", ErrPeerChanged, 0}, {"invalid-etag", ErrPeerChanged, 0},
		{"missing-checksum", ErrPeerChanged, 0}, {"malformed-crc", ErrPeerChanged, 0},
		{"mismatch-md5", ErrPeerChanged, 0}, {"precondition", ErrPeerChanged, 1},
		{"corrupt", ErrPeerChanged, 1}, {"changed-get", ErrPeerChanged, 1},
		{"wrong-crc", ErrPeerChanged, 1}, {"wrong-sha", ErrPeerChanged, 1},
		{"conflict-checksum", ErrPeerChanged, 1}, {"get-redirect", ErrPeerDownload, 1},
		{"truncated", ErrPeerDownload, 1}, {"outside-prefix", ErrPeerChanged, 0},
		{"writer-failed", ErrPeerDownload, 1}, {"canceled", context.Canceled, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			etag := tag
			obj := PeerObject{Key: key, Size: n}
			switch tc.name {
			case "single", "single-real", "wrong-sha", "mismatch-md5":
				obj.MD5 = fmt.Sprintf("%x", md5.Sum([]byte(body)))
				etag = strings.ToUpper(obj.MD5)
			case "outside-prefix":
				obj.Key = "family2/file.mp4"
			}
			obj.SHA256 = sha256Hex(fmt.Sprintf("s3-etag:%s:%d", strings.ToLower(etag), n))
			switch tc.name {
			case "single-real", "real-sha":
				obj.SHA256 = sha256Hex(body)
			case "wrong-sha":
				obj.SHA256 = sha256Hex("incorrect")
			case "mismatch-md5":
				obj.MD5 = strings.Repeat("0", 32)
			}

			var heads, gets atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/photos/"+key || r.URL.RawQuery != "" || r.Header.Get("Authorization") == "" ||
					r.Header.Get("Accept-Encoding") != "identity" {
					t.Errorf("unexpected request %s %s", r.Method, r.URL)
				}
				h := w.Header()
				h.Set("ETag", `"`+etag+`"`)
				h.Set("Content-Length", fmt.Sprint(n))
				switch r.Method {
				case http.MethodHead:
					heads.Add(1)
					h.Set("X-Oss-Restore", ready(time.Hour))
					if etag == tag {
						h.Set("X-Oss-Hash-Crc64ecma", crc)
					}
					switch tc.name {
					case "pending":
						h.Set("X-Oss-Restore", `ongoing-request="true"`)
					case "missing":
						h.Del("X-Oss-Restore")
					case "expired":
						h.Set("X-Oss-Restore", ready(-time.Hour))
					case "invalid-time":
						h.Set("X-Oss-Restore", `ongoing-request="false", expiry-date="unknown"`)
					case "ambiguous":
						h.Set("X-Amz-Restore", ready(time.Hour))
					case "redirect":
						http.Redirect(w, r, "/forbidden", 302)
					case "wrong-size":
						h.Set("Content-Length", "10")
					case "changed-etag":
						h.Set("ETag", `"123456789012345678901234567890AB-8"`)
					case "invalid-etag":
						h.Add("ETag", `"ambiguous"`)
					case "missing-checksum":
						h.Del("X-Oss-Hash-Crc64ecma")
					case "malformed-crc":
						h.Set("X-Oss-Hash-Crc64ecma", "bad")
					case "wrong-crc":
						h.Set("X-Oss-Hash-Crc64ecma", "0")
					case "real-sha":
						h.Del("X-Oss-Hash-Crc64ecma")
						h.Set("X-Amz-Checksum-Sha256", checksum)
					}
				case http.MethodGet:
					gets.Add(1)
					if r.Header.Get("If-Match") != `"`+etag+`"` {
						t.Error("missing exact If-Match")
					}
					switch tc.name {
					case "precondition":
						w.WriteHeader(http.StatusPreconditionFailed)
						return
					case "changed-get":
						h.Set("ETag", `"different"`)
					case "corrupt":
						fmt.Fprint(w, "987654321")
						return
					case "truncated":
						fmt.Fprint(w, "short")
						return
					case "conflict-checksum":
						h.Set("X-Oss-Hash-Crc64ecma", "0")
					case "get-redirect":
						http.Redirect(w, r, "/forbidden", 302)
						return
					}
					fmt.Fprint(w, body)
				default:
					t.Errorf("unexpected method %s", r.Method)
				}
			}))
			defer server.Close()
			cfg := CloudSyncConfig{Endpoint: server.URL, Region: "test", Bucket: "photos", Prefix: "family", PathStyle: true, AccessKeyID: "test", SecretAccessKey: "test", HTTPClient: server.Client()}
			var out strings.Builder
			var dst io.Writer = &out
			if tc.name == "writer-failed" {
				dst = peerFailWriter{}
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tc.name == "canceled" {
				cancel()
			}
			got, err := FetchRestoredPeer(ctx, cfg, obj, dst)
			if tc.name == "redirect" {
				if err == nil {
					t.Fatal("redirect accepted")
				}
			} else if !errors.Is(err, tc.want) {
				t.Fatalf("got %v want %v", err, tc.want)
			}
			if err != nil && (got != "" || errors.Is(err, ErrPeerDownload) != (tc.gets > 0)) {
				t.Fatalf("unsafe result %q %v", got, err)
			}
			if err == nil && (got != sha256Hex(body) || out.String() != body) {
				t.Fatal("incorrect contents or digest")
			}
			if gets.Load() != tc.gets || heads.Load() > 1 {
				t.Fatalf("HEAD=%d GET=%d", heads.Load(), gets.Load())
			}
		})
	}
}

type peerFailWriter struct{}

func (peerFailWriter) Write([]byte) (int, error) { return 0, errors.New("disk full") }

type peerZeroReader struct{}

func (peerZeroReader) Read(b []byte) (int, error) { clear(b); return len(b), nil }

func TestFetchRestoredPeerVideo(t *testing.T) {
	const size = int64(153358211) // Exceeds the thumbnail path's 128 MiB ceiling
	h, crc := sha256.New(), crc64.New(crc64.MakeTable(crc64.ECMA))
	if _, err := io.CopyN(io.MultiWriter(h, crc), peerZeroReader{}, size); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := w.Header()
		header.Set("Content-Length", fmt.Sprint(size))
		header.Set("ETag", `"LARGE-4"`)
		header.Set("X-Oss-Hash-Crc64ecma", fmt.Sprint(crc.Sum64()))
		header.Set("X-Oss-Restore", `ongoing-request="false", expiry-date="`+time.Now().UTC().Add(time.Hour).Format(http.TimeFormat)+`"`)
		if r.Method == http.MethodGet {
			if _, err := io.CopyN(w, peerZeroReader{}, size); err != nil {
				t.Error(err)
			}
		}
	}))
	defer server.Close()
	cfg := CloudSyncConfig{Endpoint: server.URL, Bucket: "photos", Region: "test", PathStyle: true, AccessKeyID: "ak", SecretAccessKey: "sk"}
	got, err := FetchRestoredPeer(context.Background(), cfg, PeerObject{Key: "large.mp4", Size: size, SHA256: sha256Hex(fmt.Sprintf("s3-etag:LARGE-4:%d", size))}, io.Discard)
	if err != nil || got != hex.EncodeToString(h.Sum(nil)) {
		t.Fatalf("video retrieval failed: %v", err)
	}
}
