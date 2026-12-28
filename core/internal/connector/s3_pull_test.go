package connector

import (
	"context"
	"crypto/md5"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
)

func TestPullArchiveObject(t *testing.T) {
	for _, mode := range []string{"pseudo", "real", "cold", "cold-head", "wrong-md5", "wrong-sha", "no-checksum", "wrong-size", "redirect", "stale-index", "changed", "wrong-target", "traversal", "outside-prefix", "thumb", "internal", "conflict", "symlink", "dir-link", "cancel", "race"} {
		t.Run(mode, func(t *testing.T) {
			db, err := ledger.Open(":memory:")
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			root := t.TempDir()
			const body = "photo-payload"
			size := int64(len(body))
			etag := fmt.Sprintf("%x", md5.Sum([]byte(body)))
			sha := sha256Hex(body)
			indexed := sha256Hex(fmt.Sprintf("s3-etag:%s:%d", strings.ToUpper(etag), size))
			key := "family/mobile-inbox/device/photo.jpg"
			tier := "Standard"
			switch mode {
			case "real":
				indexed = sha
			case "wrong-sha":
				indexed = sha256Hex(body + "wrong")
			case "cold":
				tier = "ColdArchive"
			case "outside-prefix":
				key = "family2/p.jpg"
			case "traversal":
				key = "family/../a.jpg"
			case "thumb":
				key = "family/homeroll-thumbs/a.jpg"
			case "internal":
				key = "family/.homeroll/a.jpg"
			}
			var heads, gets atomic.Int32
			var dest string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/photos/"+key || r.Header.Get("Authorization") == "" || (r.Method == "GET" && r.Header.Get("If-Match") != `"`+strings.ToUpper(etag)+`"`) {
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
				}
				switch r.Method {
				case "HEAD":
					heads.Add(1)
				case "GET":
					gets.Add(1)
				default:
					t.Errorf("unexpected method %s", r.Method)
				}
				if mode == "redirect" {
					http.Redirect(w, r, "/forbidden", 302)
					return
				}
				w.Header().Set("ETag", `"`+strings.ToUpper(etag)+`"`)
				w.Header().Set("Content-Length", fmt.Sprint(size))
				if mode == "wrong-size" {
					w.Header().Set("Content-Length", "8")
				}
				if mode == "cold-head" {
					w.Header().Set("x-oss-storage-class", "DeepColdArchive")
				}
				if r.Method == "GET" {
					if mode == "race" {
						if err := os.WriteFile(dest, []byte("keep me"), 0600); err != nil {
							t.Error(err)
						}
					}
					if mode == "wrong-md5" {
						fmt.Fprint(w, strings.ToUpper(body))
						return
					}
					fmt.Fprint(w, body)
				}
			}))
			defer server.Close()
			cfg := CloudSyncConfig{Endpoint: server.URL, Region: "test", Bucket: "photos", Prefix: "family", PathStyle: true, AccessKeyID: "test", SecretAccessKey: "test", HTTPClient: server.Client()}
			target, err := ArchiveS3Location(cfg)
			if err != nil {
				t.Fatal(err)
			}
			src, err := db.UpsertSource("S3", domain.SourceS3OSS, "s3://photos/family", 50)
			if err != nil {
				t.Fatal(err)
			}
			if mode == "no-checksum" {
				etag = ""
			}
			asset, id, _, err := db.UpsertAssetReplica(ledger.IngestItem{SourceID: src.ID, URI: "s3://photos/" + key, OriginalName: "photo.jpg", SizeBytes: size, MediaType: domain.MediaPhoto, StorageClass: tier, SHA256: indexed, MD5: etag})
			if err != nil {
				t.Fatal(err)
			}
			rep, err := db.GetReplicaByID(id)
			if err != nil {
				t.Fatal(err)
			}
			start := time.Now().Add(-time.Minute)
			if mode == "stale-index" {
				start = time.Now().Add(time.Hour)
			}
			if mode == "wrong-target" {
				target += "-other"
			}
			if err := db.MarkS3Index(src.ID, target, start, domain.ArchiveCloud{}); err != nil {
				t.Fatal(err)
			}
			if mode == "changed" {
				rep.SizeBytes++
			}
			dest = filepath.Join(root, PullArchiveRelativePath(rep))
			if mode == "symlink" || mode == "conflict" {
				if err := os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
					t.Fatal(err)
				}
				if mode == "symlink" {
					if err := os.Symlink(filepath.Join(root, "missing"), dest); err != nil {
						t.Skip(err)
					}
				} else if err := os.WriteFile(dest, []byte("keep me"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "dir-link" {
				if err := os.Symlink(t.TempDir(), filepath.Dir(dest)); err != nil {
					t.Skip(err)
				}
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if mode == "cancel" {
				cancel()
			}
			n, err := PullArchiveObject(ctx, db, cfg, root, "confirmed", rep)
			if mode == "real" || mode == "pseudo" {
				if err != nil || n != size {
					t.Fatalf("pull %d: %v", n, err)
				}
				if data, err := os.ReadFile(dest); err != nil || string(data) != body {
					t.Fatalf("contents: %v", err)
				}
				if n, err := PullArchiveObject(ctx, db, cfg, root, "retry", rep); err != nil || n != 0 {
					t.Fatalf("retry %d: %v", n, err)
				}
				if gets.Load() != 1 {
					t.Fatalf("GET count %d", gets.Load())
				}
				for _, loc := range []string{root, target} {
					byID, bySHA, err := db.ListArchivedAssetIDsForTarget(loc)
					if err != nil || byID[asset].PrimarySHA256 != sha || bySHA[sha].AssetID != asset {
						t.Fatal("missing verified archive", err)
					}
				}
				return
			}
			if err == nil || n != 0 {
				t.Fatalf("unexpected success %d: %v", n, err)
			}
			if n, err := db.CountArchivedAssets(); err != nil || n != 0 {
				t.Fatalf("recorded failed download %d: %v", n, err)
			}
			switch mode {
			case "wrong-md5", "wrong-sha", "race":
				if gets.Load() != 1 {
					t.Fatal("expected one GET")
				}
			case "wrong-size", "cold-head", "redirect":
				if gets.Load() != 0 || heads.Load() != 1 {
					t.Fatal("must refuse after HEAD")
				}
			default:
				if gets.Load()+heads.Load() != 0 {
					t.Fatal("must refuse before accessing cloud")
				}
			}
			if mode == "conflict" || mode == "race" {
				if data, err := os.ReadFile(dest); err != nil || string(data) != "keep me" {
					t.Error("overwritten destination")
				}
			} else if mode != "symlink" {
				if _, err := os.Lstat(dest); err == nil {
					t.Error("published unverified file")
				}
			}
		})
	}
}
