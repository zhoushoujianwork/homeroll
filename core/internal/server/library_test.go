package server

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/connector"
	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
)

func TestOriginalLibraryWithoutArchive(t *testing.T) {
	for _, status := range []string{"", `ongoing-request="true"`, `ongoing-request="false"`} {
		t.Run("restore-"+status, func(t *testing.T) {
			root, rootErr := filepath.EvalSymlinks(t.TempDir())
			if rootErr != nil {
				t.Fatal(rootErr)
			}
			db, e := ledger.Open(filepath.Join(root, "ledger.db"))
			if e != nil {
				t.Fatal(e)
			}
			defer db.Close()
			body := []byte("simulated original video bytes")
			tag := fmt.Sprintf("%x", md5.Sum(body))
			var posts, gets atomic.Int32
			cloud := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/family/视频.mp4" {
					t.Errorf("bad key %s", r.URL.Path)
					w.WriteHeader(404)
					return
				}
				if r.Method == "POST" {
					posts.Add(1)
					w.WriteHeader(202)
					return
				}
				w.Header().Set("ETag", `"`+tag+`"`)
				w.Header().Set("Content-Length", fmt.Sprint(len(body)))
				w.Header().Set("x-oss-restore", `ongoing-request="false", expiry-date="`+time.Now().UTC().Add(time.Hour).Format(http.TimeFormat)+`"`)
				if r.Method == "GET" {
					gets.Add(1)
					if r.Header.Get("If-Match") != `"`+tag+`"` {
						t.Error("missing pinned version")
					}
					w.Write(body)
				}
			}))
			defer cloud.Close()
			store := &connector.S3SecretStore{StorePath: filepath.Join(root, "vault", "test.json")}
			cred := connector.S3StoredCredential{Endpoint: cloud.URL, Bucket: "family", PathStyle: true, Region: "test", AccessKeyID: "test-id", SecretAccessKey: "test-secret"}
			if _, e = store.Save(cred); e != nil {
				t.Fatal(e)
			}
			src, e := db.UpsertSource("test", domain.SourceS3OSS, "s3://family/", 50)
			if e != nil {
				t.Fatal(e)
			}
			asset, _, _, e := db.UpsertAssetReplica(ledger.IngestItem{SourceID: src.ID, URI: "s3://family/视频.mp4", OriginalName: "视频.mp4", SizeBytes: int64(len(body)), SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("s3-etag:%s:%d", tag, len(body))))), MD5: tag, StorageClass: "DeepColdArchive", RestoreStatus: status, MediaType: domain.MediaVideo})
			if e != nil {
				t.Fatal(e)
			}
			s := New(db, nil)
			defer s.Close()
			s.SetS3SecretStoreForTest(store)
			before, e := s.loadTierState()
			if e != nil {
				t.Fatal(e)
			}
			request := func(path string, payload any, code int) map[string]any {
				t.Helper()
				raw, _ := json.Marshal(payload)
				method := "POST"
				if payload == nil {
					method = "GET"
				}
				req := httptest.NewRequest(method, path, bytes.NewReader(raw))
				req.RemoteAddr = "127.0.0.1:55000"
				req.Header.Set("Content-Type", "application/json")
				rec := httptest.NewRecorder()
				s.Handler().ServeHTTP(rec, req)
				if rec.Code != code || strings.Contains(rec.Body.String(), "test-secret") {
					t.Fatalf("unexpected %s: %d %s", path, rec.Code, rec.Body)
				}
				var result map[string]any
				if e := json.Unmarshal(rec.Body.Bytes(), &result); e != nil {
					t.Fatal(e)
				}
				return result
			}
			input := map[string]any{"asset_ids": []string{asset}, "save_to_library": true, "days": 1}
			const preview = "/api/s3/restore/preview"
			const apply = "/api/s3/restore/apply"
			pre := request(preview, input, 200)
			if pre["library_path"] != filepath.Join(root, "Originals") || (pre["library_only"] == true) != (status != "") || posts.Load()+gets.Load() != 0 {
				t.Fatalf("invalid dry run %v", pre)
			}
			args := map[string]any{"preview_id": pre["preview_id"], "save_to_library": true}
			request(apply, args, 400)
			args["confirm"] = true
			if status != "" {
				request(apply, map[string]any{"preview_id": pre["preview_id"], "confirm": true}, 409)
			}
			cred.Bucket = "another"
			store.Save(cred)
			request(apply, args, 409)
			cred.Bucket = "family"
			store.Save(cred)
			if request(apply, args, 200)["library_queued"] != true {
				t.Fatal("not queued")
			}
			if gets.Load() != 0 || (status != "" && posts.Load() != 0) || (status == "" && posts.Load() != 1) {
				t.Fatalf("POST %d GET %d", posts.Load(), gets.Load())
			}
			s.runLibraryQueue(context.Background())
			result := request("/api/library/original?asset_id="+asset, nil, 200)
			if result["status"] != "saved" || gets.Load() != 1 {
				t.Fatalf("result %v GET %d", result, gets.Load())
			}
			got, e := os.ReadFile(result["path"].(string))
			if e != nil || !bytes.Equal(got, body) {
				t.Fatal("file mismatch", e)
			}
			after, e := s.loadTierState()
			if e != nil || before.Revision != after.Revision {
				t.Fatal("changed storage layout", e)
			}
			if got := request(preview, input, 200); got["library_path"] != nil {
				t.Fatal("duplicate retrieval allowed", got)
			}
		})
	}
}
