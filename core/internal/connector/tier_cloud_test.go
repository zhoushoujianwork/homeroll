package connector

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const tierKey = "album/照片.mp4"
const tierTag = `"AbCd-23"`

func tierMock(t *testing.T, serve func(int, http.ResponseWriter, *http.Request)) (CloudSyncConfig, *atomic.Int32) {
	t.Helper()
	calls := new(atomic.Int32)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := int(calls.Add(1))
		if r.URL.Path != "/home/"+tierKey || r.URL.RawQuery != "" || r.Header.Get("Authorization") == "" {
			t.Error("unexpected path or unsigned request")
		}
		switch r.Method {
		case "HEAD":
			if r.Header.Get("If-Match") != "" {
				t.Error("unexpected precondition on HEAD")
			}
		case "GET":
			if n != 3 || r.Header.Get("If-Match") != tierTag {
				t.Error("unexpected GET or missing version binding")
			}
		default:
			t.Errorf("unexpected method %s", r.Method)
		}
		w.Header().Set("X-Oss-Storage-Class", "Standard")
		w.Header().Set("ETag", tierTag)
		w.Header().Set("Content-Length", "4")
		serve(n, w, r)
	}))
	t.Cleanup(srv.Close)
	return CloudSyncConfig{Endpoint: srv.URL, Bucket: "home", Prefix: "album", PathStyle: true, AccessKeyID: "test-id", SecretAccessKey: "test-secret"}, calls
}
func tierRestore(expiry time.Time) string {
	return `ongoing-request="false", expiry-date="` + expiry.UTC().Format(http.TimeFormat) + `"`
}
func TestTierCloudConfirmedRead(t *testing.T) {
	for _, class := range []string{"Standard", "DeepColdArchive"} {
		t.Run(class, func(t *testing.T) {
			expires := time.Now().Add(time.Hour)
			cfg, calls := tierMock(t, func(n int, w http.ResponseWriter, r *http.Request) {
				w.Header().Set("X-Oss-Storage-Class", class)
				if class != "Standard" {
					w.Header().Set("X-Oss-Restore", tierRestore(expires))
				}
				if r.Method == "GET" {
					fmt.Fprint(w, "data")
				}
			})
			proof, err := InspectTierCloud(t.Context(), cfg, tierKey, 4)
			if err != nil || proof.StorageClass != class || proof.ETag != tierTag || proof.Key != tierKey || proof.Size != 4 || proof.Expires.IsZero() != (class == "Standard") {
				t.Fatal(proof, err)
			}
			sha := fmt.Sprintf("%x", sha256.Sum256([]byte("data")))
			if err = VerifyTierCloud(t.Context(), cfg, proof, sha, false); err == nil || calls.Load() != 1 {
				t.Fatal("download before confirmation")
			}
			wrong := cfg
			wrong.Bucket = "another"
			if err = VerifyTierCloud(t.Context(), wrong, proof, sha, true); err == nil || calls.Load() != 1 {
				t.Fatal("changed bucket accepted")
			}
			if err = VerifyTierCloud(t.Context(), cfg, proof, sha, true); err != nil || calls.Load() != 3 {
				t.Fatal(err, calls.Load())
			}
		})
	}
}
func TestTierCloudDeniedBeforeDownload(t *testing.T) {
	for _, scenario := range []string{"redirect", "permission", "missing", "weak", "duplicateTag", "missingClass", "unknown", "size", "expired", "pending", "cold", "ambiguous", "badDate"} {
		t.Run(scenario, func(t *testing.T) {
			cfg, calls := tierMock(t, func(n int, w http.ResponseWriter, r *http.Request) {
				h := w.Header()
				switch scenario {
				case "redirect":
					h.Set("Location", "/redirected")
					w.WriteHeader(302)
				case "permission":
					w.WriteHeader(403)
				case "missing":
					w.WriteHeader(404)
				case "weak":
					h.Set("ETag", "W/"+tierTag)
				case "duplicateTag":
					h.Add("ETag", tierTag)
				case "missingClass":
					h.Del("X-Oss-Storage-Class")
				case "unknown":
					h.Set("X-Oss-Storage-Class", "custom")
				case "size":
					h.Set("Content-Length", "5")
				default:
					h.Set("X-Oss-Storage-Class", "Archive")
					switch scenario {
					case "expired":
						h.Set("X-Oss-Restore", tierRestore(time.Now().Add(-time.Minute)))
					case "pending":
						h.Set("X-Oss-Restore", `ongoing-request="true"`)
					case "ambiguous":
						h.Set("X-Oss-Restore", tierRestore(time.Now().Add(time.Hour)))
						h.Set("X-Amz-Restore", tierRestore(time.Now().Add(time.Hour)))
					case "badDate":
						h.Set("X-Oss-Restore", `ongoing-request="false", expiry-date="bad"`)
					}
				}
			})
			_, err := InspectTierCloud(t.Context(), cfg, tierKey, 4)
			if err == nil || calls.Load() != 1 || strings.Contains(err.Error(), "test-secret") || strings.Contains(err.Error(), tierKey) {
				t.Fatal(err, calls.Load())
			}
		})
	}
}
func TestTierCloudRevalidatesVersionAndBody(t *testing.T) {
	for _, scenario := range []string{"newHead", "newClass", "expired", "newGet", "corrupt", "truncated", "redirect", "precondition"} {
		t.Run(scenario, func(t *testing.T) {
			expiry := time.Now().Add(time.Hour)
			cfg, calls := tierMock(t, func(n int, w http.ResponseWriter, r *http.Request) {
				h := w.Header()
				if scenario == "expired" {
					h.Set("X-Oss-Storage-Class", "ColdArchive")
					if n > 1 {
						h.Set("X-Oss-Restore", tierRestore(time.Now().Add(-time.Hour)))
					} else {
						h.Set("X-Oss-Restore", tierRestore(expiry))
					}
				}
				if n == 2 {
					if scenario == "newHead" {
						h.Set("ETag", `"changed"`)
					}
					if scenario == "newClass" {
						h.Set("X-Oss-Storage-Class", "Archive")
						h.Set("X-Oss-Restore", tierRestore(expiry))
					}
				}
				if r.Method != "GET" {
					return
				}
				switch scenario {
				case "newGet":
					h.Set("ETag", `"changed"`)
					fmt.Fprint(w, "data")
				case "corrupt":
					fmt.Fprint(w, "fail")
				case "truncated":
					fmt.Fprint(w, "no")
				case "redirect":
					h.Set("Location", "/redirected")
					w.WriteHeader(302)
				case "precondition":
					w.WriteHeader(http.StatusPreconditionFailed)
				}
			})
			proof, e := InspectTierCloud(t.Context(), cfg, tierKey, 4)
			if e != nil {
				t.Fatal(e)
			}
			sha := fmt.Sprintf("%x", sha256.Sum256([]byte("data")))
			want := int32(3)
			if scenario == "newHead" || scenario == "newClass" || scenario == "expired" {
				want = 2
			}
			if err := VerifyTierCloud(t.Context(), cfg, proof, sha, true); err == nil || calls.Load() != want {
				t.Fatal(err, calls.Load())
			}
		})
	}
}
func TestTierCloudRejectScope(t *testing.T) {
	cfg, calls := tierMock(t, func(int, http.ResponseWriter, *http.Request) {})
	for _, key := range []string{"album2/x", "album/../other", "/album/x", "album/homeroll-thumbs/x", "album/homeroll-sync/devices/x", "album/./x", "album/x\n"} {
		if _, err := InspectTierCloud(t.Context(), cfg, key, 4); err == nil {
			t.Fatal(key)
		}
	}
	for _, u := range []string{"http://example.invalid", "https://username@example.invalid", "https://example.invalid?query"} {
		if _, e := ArchiveS3Location(CloudSyncConfig{Endpoint: u, Bucket: "home", PathStyle: true}); e == nil {
			t.Fatal("unsafe endpoint accepted")
		}
	}
	cfg.AccessKeyID = ""
	if _, e := InspectTierCloud(t.Context(), cfg, tierKey, 4); e == nil || calls.Load() != 0 {
		t.Fatal("missing credentials or invalid request sent")
	}
}
