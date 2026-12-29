package connector_test

import (
	"bytes"
	"image"
	"image/jpeg"
	"net/http"
	"strings"
	"testing"

	"github.com/zhoushoujianwork/rollmori/core/internal/connector"
)

func TestColdPreviewOSSConditionalWrite(t *testing.T) {
	var data bytes.Buffer
	if err := jpeg.Encode(&data, image.NewRGBA(image.Rect(0, 0, 5, 5)), nil); err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("a", 64)
	cfg := connector.CloudSyncConfig{Endpoint: "https://oss-cn-hangzhou.aliyuncs.com", Region: "cn-hangzhou", Bucket: "photos", Prefix: "family", AccessKeyID: "fixture", SecretAccessKey: "fixture-secret"}
	for _, code := range []int{200, 403, 307, 404} {
		calls := 0
		cfg.HTTPClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			calls++
			if r.URL.Host != "photos.oss-cn-hangzhou.aliyuncs.com" || r.URL.Path != "/family/homeroll-thumbs/by-key-v1/"+id+".jpg" || !strings.HasPrefix(r.Header.Get("Authorization"), "OSS4-") {
				t.Fatal("invalid destination or signature")
			}
			if calls == 1 && r.Method == "HEAD" {
				return &http.Response{StatusCode: code, Header: http.Header{"Location": []string{"https://unexpected.invalid/"}}, Body: http.NoBody}, nil
			}
			if calls != 2 || r.Method != "PUT" || r.Header.Get("If-None-Match") != "" || r.Header.Get("x-oss-forbid-overwrite") != "true" || r.Header.Get("x-oss-storage-class") != "Standard" || r.Header.Get("Content-MD5") == "" {
				t.Fatal("unsafe request")
			}
			return &http.Response{StatusCode: 200, Body: http.NoBody}, nil
		})}
		err := connector.PublishColdPreview(t.Context(), cfg, id, data.Bytes())
		if (err == nil) != (code == 200 || code == 404) || (calls == 2) != (code == 404) {
			t.Fatalf("HEAD %d: %d calls, error %v", code, calls, err)
		}
	}
}
