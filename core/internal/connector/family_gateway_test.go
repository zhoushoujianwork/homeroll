package connector

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestFamilyGateway(t *testing.T) {
	const family = "fam_default"
	admin, phone, viewer := sha256Hex("admin"), sha256Hex("phone"), sha256Hex("viewer")
	scope := "folder/mobile-inbox/mem_1/mob_1/"
	media := "2026/01/" + sha256Hex("orig") + "_照片 1+.jpg"
	original := scope + media
	desk := "folder/.homeroll/sync-v1/" + sha256Hex(family) + "/"
	receipt := desk + "receipts/mem_1/mob_1/" + sha256Hex("orig") + ".json"
	objects := map[string]string{desk + "desktop.json": "{}", "folder/homeroll-archive/img.jpg": "orig", "folder/homeroll-thumbs/thumb.jpg": "jpg"}
	var mu sync.Mutex
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=test/") || r.Header.Get("X-Amz-Copy-Source") != "" {
			t.Error("client headers forwarded or request not signed")
		}
		if !strings.HasPrefix(r.URL.Path, "/photos/") {
			t.Errorf("bad bucket: %s", r.URL.Path)
		}
		key := strings.TrimPrefix(r.URL.Path, "/photos/")
		if key == "" {
			if r.Method != "GET" || r.URL.Query().Get("prefix") != scope || r.URL.Query().Get("continuation-token") != "a+/b" {
				t.Error("bad list")
			}
			io.WriteString(w, "<ListBucketResult/>")
			return
		}
		if r.URL.RawQuery != "" {
			t.Error("unexpected storage query")
		}
		if key == scope+"redirect" {
			http.Redirect(w, r, "/leaked", 302)
			return
		}
		obj, exists := objects[key]
		switch r.Method {
		case "PUT":
			content, err := io.ReadAll(r.Body)
			if err != nil || r.Header.Get("If-None-Match") != "*" || r.Header.Get("X-Amz-Content-Sha256") != sha256Hex(string(content)) || r.Header.Get("Content-MD5") == "" {
				t.Error("missing write precondition")
			}
			if exists {
				t.Error("unexpected overwrite")
				w.WriteHeader(412)
				return
			}
			if key != original && key != receipt {
				t.Errorf("unexpected write %q", key)
			}
			objects[key] = string(content)
		case "GET", "HEAD":
			if !exists {
				w.WriteHeader(404)
				return
			}
			if r.Header.Get("Range") == "bytes=0-1048575" {
				w.Header().Set("Content-Range", "bytes 0-3/4")
				w.Header().Set("Content-Length", "4")
				w.WriteHeader(206)
			}
			io.WriteString(w, obj)
		default:
			t.Errorf("unexpected %s", r.Method)
		}
	}))
	defer upstream.Close()
	cfg := CloudSyncConfig{Bucket: "photos", Region: "r", Prefix: "folder", Endpoint: upstream.URL, PathStyle: true, AccessKeyID: "test", SecretAccessKey: "test-secret"}
	dir := filepath.Join(t.TempDir(), "private")
	open := func() *FamilyGateway {
		g, err := NewFamilyGateway(cfg, family, admin, dir)
		if err != nil {
			t.Fatal(err)
		}
		return g
	}
	gw := open()
	defer func() { gw.Close() }()
	request := func(method, route, token, body, hash string, expected int) string {
		t.Helper()
		r := httptest.NewRequest(method, route, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("X-Amz-Copy-Source", "private")
		if hash != "" {
			r.Header.Set("X-Content-SHA256", hash)
		}
		w := httptest.NewRecorder()
		gw.ServeHTTP(w, r)
		if w.Code != expected {
			t.Errorf("%s %s expected %d, got %d", method, route, expected, w.Code)
		}
		if w.Header().Get("Location") != "" || strings.Contains(w.Body.String(), "test-secret") {
			t.Error("untrusted upstream response leaked")
		}
		return w.Body.String()
	}
	grant := familyGrant{Family: family, Member: "mem_1", Device: "mob_1", Writable: true, Endpoint: cfg.Endpoint, Region: cfg.Region, Bucket: cfg.Bucket, Prefix: cfg.Prefix, PathStyle: true, Digest: sha256Hex(phone)}
	manage := func(token string, want int) {
		t.Helper()
		b, err := json.Marshal(grant)
		if err != nil {
			t.Fatal(err)
		}
		request("POST", "/v1/grant", token, string(b), "", want)
	}
	object := func(key string) string { return "/v1/object?key=" + url.QueryEscape(key) }
	manage(phone, 403)
	grant.Family = "fam_other"
	manage(admin, 400)
	grant.Family = family
	grant.Prefix = "foreign"
	manage(admin, 400)
	grant.Prefix = cfg.Prefix
	grant.Member = "../"
	manage(admin, 400)
	grant.Member = "mem_1"
	manage(admin, 204)
	gw.Close()
	gw = open()
	if other, err := NewFamilyGateway(cfg, "fam_other", admin, dir); err == nil {
		other.Close()
		t.Fatal("accepted cross-family reuse")
	}
	request("GET", object(desk+"desktop.json"), phone, "", "", 200)
	request("GET", object("folder/homeroll-archive/img.jpg"), phone, "", "", 200)
	request("GET", object("folder/homeroll-thumbs/thumb.jpg"), phone, "", "", 200)
	request("GET", object(scope+"redirect"), phone, "", "", 502)
	request("GET", object(original), phone, "", "", 404)
	request("GET", object(original)+"&key=other", phone, "", "", 400)
	request("GET", object(scope+"../mob_2/x"), phone, "", "", 400)
	request("GET", object(scope+"x\\y"), phone, "", "", 400)
	request("GET", "/v1/list?list-type=2&prefix="+url.QueryEscape(scope)+"&continuation-token=a%2B%2Fb&max-keys=30", phone, "", "", 200)
	for _, p := range []string{"folder/", "folder/mobile-inbox/", "folder/mobile-inbox/mem_2/mob_1/", scope + "&acl=1"} {
		request("GET", "/v1/list?list-type=2&prefix="+p, phone, "", "", 403)
	}
	for _, k := range []string{strings.Replace(original, "mob_1", "mob_10", 1), strings.Replace(original, "mem_1", "mem_2", 1), strings.Replace(receipt, "mob_1", "mob_2", 1), "folder/.homeroll/mobile-manifest.json"} {
		request("GET", object(k), phone, "", "", 403)
		request("PUT", object(k), phone, "orig", sha256Hex("orig"), 403)
	}
	for _, k := range []string{desk + "desktop.json", "folder/homeroll-archive/img.jpg", "folder/homeroll-thumbs/thumb.jpg", scope + "x.jpg", strings.Replace(original, "/01/", "/13/", 1)} {
		request("PUT", object(k), phone, "orig", sha256Hex("orig"), 403)
	}
	request("DELETE", object(original), phone, "", "", 405)
	request("PUT", object(original), phone, "bad", sha256Hex("orig"), 400)
	request("PUT", object(original), phone, "orig", "", 403)
	request("PUT", object(original), phone, "other", sha256Hex("other"), 409)
	request("PUT", object(original+".txt"), phone, "orig", sha256Hex("orig"), 415)
	oversized := strings.Repeat("a", 16385)
	request("PUT", object(receipt), phone, oversized, sha256Hex(oversized), 413)
	// Revoke while the upload is reading to check that pre-staged content
	// cannot be committed by credentials that are no longer current.
	req := httptest.NewRequest("PUT", object(original), strings.NewReader("orig"))
	req.Header.Set("Authorization", "Bearer "+phone)
	req.Header.Set("X-Content-SHA256", sha256Hex("orig"))
	req.Body = io.NopCloser(io.TeeReader(req.Body, revokeHook(func() {
		request("POST", "/v1/revoke", admin, `{"device_id":"mob_1"}`, "", 204)
	})))
	pendingResponse := httptest.NewRecorder()
	gw.ServeHTTP(pendingResponse, req)
	if pendingResponse.Code != 401 {
		t.Errorf("revoked upload returned %d", pendingResponse.Code)
	}
	manage(admin, 204)
	var pending sync.WaitGroup
	for range 3 {
		pending.Go(func() {
			request("PUT", object(original), phone, "orig", sha256Hex("orig"), 200)
			request("PUT", object(receipt), phone, "{}", sha256Hex("{}"), 200)
		})
	}
	pending.Wait()
	request("HEAD", object(original), phone, "", "", 200)
	preview := httptest.NewRequest("GET", object(original), nil)
	preview.Header.Set("Authorization", "Bearer "+phone)
	preview.Header.Set("Range", "bytes=0-1048575")
	res := httptest.NewRecorder()
	gw.ServeHTTP(res, preview)
	if res.Code != 206 || res.Body.String() != "orig" {
		t.Error("missing RAW preview range")
	}
	request("PUT", object(receipt), phone, "[]", sha256Hex("[]"), 409)
	if got := request("GET", object(receipt), phone, "", "", 200); got != "{}" {
		t.Error("receipt changed")
	}
	grant.Writable = false
	grant.Digest = sha256Hex(viewer)
	manage(admin, 204)
	request("GET", object(original), phone, "", "", 401)
	request("GET", object(original), viewer, "", "", 200)
	request("PUT", object(original), viewer, "orig", sha256Hex("orig"), 403)
	for i := 0; i < 2; i++ {
		request("POST", "/v1/revoke", admin, `{"device_id":"mob_1"}`, "", 204)
	}
	gw.Close()
	gw = open()
	request("GET", object(original), viewer, "", "", 401)
	list, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range list {
		if strings.HasPrefix(entry.Name(), ".upload-") {
			t.Error("upload temp file left behind")
		}
	}
}

type gatewayRoundTrip func(*http.Request) (*http.Response, error)

func (f gatewayRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestFamilyGatewayOSS(t *testing.T) {
	cfg := CloudSyncConfig{Endpoint: "https://oss-cn-hangzhou.aliyuncs.com", Bucket: "photos", AccessKeyID: "test", SecretAccessKey: "test-secret"}
	cfg.HTTPClient = &http.Client{Transport: gatewayRoundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "photos.oss-cn-hangzhou.aliyuncs.com" || r.Header.Get("x-oss-forbid-overwrite") != "true" || !strings.HasPrefix(r.Header.Get("Authorization"), "OSS4-HMAC-SHA256 Credential=test/") {
			t.Error("missing OSS signature or create-only condition")
		}
		return &http.Response{StatusCode: 200, Body: http.NoBody}, nil
	})}
	dir := filepath.Join(t.TempDir(), "state")
	if _, err := NewFamilyGateway(cfg, "fam_default", "short", dir); err == nil {
		t.Fatal("weak admin token accepted")
	}
	gw, err := NewFamilyGateway(cfg, "fam_default", sha256Hex("admin"), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer gw.Close()
	resp, err := gw.storage(t.Context(), "PUT", "mobile-inbox/m/d/key", nil, "", &familyUpload{strings.NewReader("a"), 1, sha256Hex("a"), "DMF1ucDxtqgxw5niaXcmYQ=="})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
}

type revokeHook func()

func (f revokeHook) Write(b []byte) (int, error) { f(); return len(b), nil }
