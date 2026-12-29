package server

import (
	"context"
	"crypto/md5"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zhoushoujianwork/homeroll/core/internal/connector"
	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
	hruntime "github.com/zhoushoujianwork/homeroll/core/internal/runtime"
)

const librarySample = "original video"

type libraryExample struct {
	db             *ledger.DB
	store          *connector.S3SecretStore
	rep            domain.Replica
	heads, gets    atomic.Int32
	ready, corrupt atomic.Bool
	unavailable    atomic.Bool
	started        chan struct{}
}

func setupLibraryExample(t *testing.T, block bool) *libraryExample {
	t.Helper()
	f := &libraryExample{started: make(chan struct{})}
	md := fmt.Sprintf("%x", md5.Sum([]byte(librarySample)))
	cloud := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/example-bucket/家庭.mp4" {
			t.Errorf("wrong key: %s", r.URL.Path)
			w.WriteHeader(404)
			return
		}
		w.Header().Set("ETag", `"`+md+`"`)
		w.Header().Set("Content-Length", fmt.Sprint(len(librarySample)))
		switch r.Method {
		case "HEAD":
			f.heads.Add(1)
			if f.unavailable.Load() {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			w.Header().Set("x-oss-restore", `ongoing-request="true"`)
			if f.ready.Load() {
				w.Header().Set("x-oss-restore", `ongoing-request="false", expiry-date="`+time.Now().UTC().Add(time.Hour).Format(http.TimeFormat)+`"`)
			}
		case "GET":
			f.gets.Add(1)
			if r.Header.Get("If-Match") != `"`+md+`"` {
				t.Error("missing object condition")
			}
			if block {
				close(f.started)
				select {
				case <-r.Context().Done():
				case <-time.After(5 * time.Second):
					t.Error("GET was not cancelled")
				}
				return
			}
			if f.corrupt.Load() {
				fmt.Fprint(w, strings.Repeat("x", len(librarySample)))
				return
			}
			fmt.Fprint(w, librarySample)
		default:
			t.Errorf("unexpected cloud mutation: %s", r.Method)
			w.WriteHeader(405)
		}
	}))
	t.Cleanup(cloud.Close)
	dir := t.TempDir()
	db, err := ledger.Open(filepath.Join(dir, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	f.db = db
	f.store = &connector.S3SecretStore{StorePath: filepath.Join(dir, "vault", "saved")}
	_, err = f.store.Save(connector.S3StoredCredential{Endpoint: cloud.URL, Region: "us-east-1", PathStyle: true, Bucket: "example-bucket", AccessKeyID: "never-store-ak", SecretAccessKey: "never-store-sk", PermissionMode: "backup_full"})
	if err != nil {
		t.Fatal(err)
	}
	src, err := db.UpsertSource("OSS", domain.SourceS3OSS, "s3://example-bucket/", 90)
	if err != nil {
		t.Fatal(err)
	}
	placeholder := fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("s3-etag:%s:%d", md, len(librarySample)))))
	_, repID, _, err := db.UpsertAssetReplica(ledger.IngestItem{SourceID: src.ID, URI: "s3://example-bucket/家庭.mp4", OriginalName: "家庭.mp4", MediaType: domain.MediaVideo, StorageClass: "DeepColdArchive", SizeBytes: int64(len(librarySample)), SHA256: placeholder, MD5: md, RestoreStatus: `ongoing-request="true"`})
	if err != nil {
		t.Fatal(err)
	}
	f.rep, err = db.GetReplicaByID(repID)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *libraryExample) server() *Server {
	return &Server{db: f.db, hub: hruntime.NewHub(), s3SecretStore: f.store}
}

func (f *libraryExample) queue(t *testing.T, s *Server) {
	t.Helper()
	cfg, err := s.libraryConfig(f.rep)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.queueLibrary(f.rep, cfg); err != nil {
		t.Fatal(err)
	}
}

func TestLibraryWorkerRestartsAndKeepsOneOriginal(t *testing.T) {
	f := setupLibraryExample(t, false)
	s := f.server()
	f.queue(t, s)
	s.runLibraryQueue(t.Context())
	id := f.rep.AssetID
	if st := s.libraryStatus(id); st.Status != "waiting" || !strings.Contains(st.Message, "已查询云端") || f.heads.Load() != 1 || f.gets.Load() != 0 {
		t.Fatalf("unexpected status %+v", st)
	}
	data, ok, err := f.db.GetSetting(libraryQueueKey)
	if err != nil || !ok || strings.Contains(data, "never-store") {
		t.Fatal("unsafe queue persistence")
	}
	root, err := f.db.LibraryRoot()
	if err != nil {
		t.Fatal(err)
	}
	if files, _ := os.ReadDir(root); len(files) > 0 {
		t.Fatal("waiting restore created a file")
	}

	s = f.server()
	f.ready.Store(true)
	s.runLibraryQueue(t.Context())
	st := s.libraryStatus(id)
	if st.Status != "saved" || filepath.Dir(st.Path) != root || f.gets.Load() != 1 {
		t.Fatalf("unexpected status %+v (GET %d)", st, f.gets.Load())
	}
	raw, err := os.ReadFile(st.Path)
	if err != nil || string(raw) != librarySample {
		t.Fatal("wrong saved data", err)
	}
	if local, _ := f.db.AssetHasSourceKind(id, domain.SourceLocal); !local {
		t.Fatal("asset lacks a local original")
	}
	s = f.server()
	f.queue(t, s)
	s.runLibraryQueue(t.Context())
	if s.libraryStatus(id).Status != "saved" || f.gets.Load() != 1 {
		t.Fatal("confirmed object was downloaded twice")
	}
}

func TestLibraryWorkerRejectsCorruptionAndDoesNotReplay(t *testing.T) {
	f := setupLibraryExample(t, false)
	f.corrupt.Store(true)
	f.ready.Store(true)
	s := f.server()
	f.queue(t, s)
	s.runLibraryQueue(t.Context())
	s = f.server()
	s.runLibraryQueue(t.Context())
	if s.libraryStatus(f.rep.AssetID).Status != "failed" || f.gets.Load() != 1 {
		t.Fatal("corrupt download retried or published")
	}
	root, _ := s.db.LibraryRoot()
	if files, _ := os.ReadDir(root); len(files) != 0 {
		t.Fatal("failed transfer left files")
	}
}

func TestLibraryWorkerCancellation(t *testing.T) {
	f := setupLibraryExample(t, true)
	f.ready.Store(true)
	s := f.server()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s.StartLibraryWorker(ctx)
	f.queue(t, s)
	select {
	case <-f.started:
	case <-time.After(5 * time.Second):
		t.Fatal("queue did not start")
	}
	if s.libraryStatus(f.rep.AssetID).Status != "downloading" {
		t.Fatal("missing downloading state")
	}
	// Simulate recovery from the state immediately before the billable request.
	if f.server().libraryStatus(f.rep.AssetID).Status != "failed" {
		t.Fatal("interrupted GET should not restart automatically")
	}
	if err := s.cancelLibrary(f.rep.AssetID); err != nil {
		t.Fatal(err)
	}
	cancel()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		s.library.mu.Lock()
		done := s.library.wake == nil
		s.library.mu.Unlock()
		if done {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("worker did not stop")
		}
	}
	if f.server().libraryStatus(f.rep.AssetID).Status != "cancelled" {
		t.Fatal("cancellation lost")
	}
	root, _ := s.db.LibraryRoot()
	if files, _ := os.ReadDir(root); len(files) != 0 {
		t.Fatal("cancel left files")
	}
}

func TestLibraryWorkerRejectsChangedTargets(t *testing.T) {
	for _, scenario := range []string{"collision", "symlink", "credentials"} {
		t.Run(scenario, func(t *testing.T) {
			f := setupLibraryExample(t, false)
			s := f.server()
			f.ready.Store(true)
			f.queue(t, s)
			root, _ := s.db.LibraryRoot()
			var original string
			switch scenario {
			case "collision":
				if err := os.MkdirAll(root, 0700); err != nil {
					t.Fatal(err)
				}
				original = filepath.Join(root, libraryFileName(f.rep.OriginalName, s.library.tasks[f.rep.AssetID].Identity))
				if err := os.WriteFile(original, []byte("existing"), 0600); err != nil {
					t.Fatal(err)
				}
			case "symlink":
				if err := os.Symlink(t.TempDir(), root); err != nil {
					t.Skip(err)
				}
			case "credentials":
				if err := f.store.Clear(); err != nil {
					t.Fatal(err)
				}
			}
			s.runLibraryQueue(t.Context())
			if state := s.libraryStatus(f.rep.AssetID); state.Status != "failed" || f.gets.Load() != 0 {
				t.Fatalf("unsafe transfer: %+v", state)
			}
			if original != "" {
				if raw, err := os.ReadFile(original); err != nil || string(raw) != "existing" {
					t.Fatal("existing file was overwritten")
				}
			}
		})
	}
}

func TestLibraryWorkerRetriesOnlyReadinessProbes(t *testing.T) {
	f := setupLibraryExample(t, false)
	f.unavailable.Store(true)
	s := f.server()
	f.queue(t, s)
	s.runLibraryQueue(t.Context())
	if st := s.libraryStatus(f.rep.AssetID); st.Status != "waiting" || !strings.Contains(st.Message, "稍后重试") {
		t.Fatalf("temporary HEAD error should stay queued: %+v", st)
	}
	s.runLibraryQueue(t.Context())
	if f.heads.Load() != 1 || f.gets.Load() != 0 {
		t.Fatal("must wait before probing again")
	}
	f.unavailable.Store(false)
	f.ready.Store(true)
	s.library.tasks[f.rep.AssetID].next = time.Time{}
	s.runLibraryQueue(t.Context())
	if st := s.libraryStatus(f.rep.AssetID); st.Status != "saved" || f.gets.Load() != 1 {
		t.Fatalf("probe did not recover: %+v", st)
	}
}
