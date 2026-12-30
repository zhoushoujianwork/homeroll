package source_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/zhoushoujianwork/rollmori/core/pkg/source"
	"github.com/zhoushoujianwork/rollmori/core/pkg/source/applephotos"
	"github.com/zhoushoujianwork/rollmori/core/pkg/source/builtin"
	"github.com/zhoushoujianwork/rollmori/core/pkg/source/googlephotos"
	"github.com/zhoushoujianwork/rollmori/core/pkg/source/local"
	"github.com/zhoushoujianwork/rollmori/core/pkg/source/s3oss"
	"github.com/zhoushoujianwork/rollmori/core/pkg/source/yike"
)

// Use the same image in three different folders to exercise cross-source deduplication.
func photoFolder(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "sample.png")
	var original bytes.Buffer
	if err := png.Encode(&original, image.NewRGBA(image.Rect(0, 0, 16, 16))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, original.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		files, err := os.ReadDir(dir)
		if err != nil || len(files) != 1 {
			t.Errorf("scan changed folder contents: %v, %v", files, err)
		}
		if data, err := os.ReadFile(path); err != nil || !bytes.Equal(data, original.Bytes()) {
			t.Errorf("source file removed or modified: %s, %v", path, err)
		}
	})
	return dir
}

func TestPublicSourcePackages(t *testing.T) {
	catalog, err := source.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer catalog.Close()

	var requests atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		q := r.URL.Query()
		if r.Method != http.MethodGet || r.URL.Path != "/family" || q.Get("list-type") != "2" || q.Get("prefix") != "photos/" {
			t.Errorf("unexpected bucket operation: %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusForbidden)
			return
		}
		io.WriteString(w, `<ListBucketResult><Contents><Key>photos/cloud.jpg</Key><Size>1200</Size>
			<LastModified>2025-04-01T00:00:00Z</LastModified><ETag>"test-etag"</ETag></Contents></ListBucketResult>`)
	}))
	defer server.Close()

	cases := []struct {
		kind       source.Kind
		scanner    source.Scanner
		duplicates int
	}{
		{"local", local.Directory{Name: "disk", Path: photoFolder(t)}, 0},
		{"yike-import", yike.Directory{Name: "download", Path: photoFolder(t)}, 1},
		{"google-photos", googlephotos.Takeout{Name: "export", Path: photoFolder(t)}, 1},
		{"apple-photos", applephotos.Records{Name: "library", Items: []applephotos.Record{
			{LocalIdentifier: "apple-1", OriginalFilename: "apple.jpg", PixelWidth: 400, PixelHeight: 300},
		}}, 0},
		{"s3-oss", s3oss.Bucket{SourceName: "cloud", Endpoint: server.URL, Bucket: "family", Prefix: "photos/",
			PathStyle: true, HTTPClient: server.Client()}, 0},
	}
	specs := make(map[source.Kind]bool)
	for _, spec := range source.BuiltinSpecs() {
		if specs[spec.Kind] {
			t.Fatalf("duplicate spec for %s", spec.Kind)
		}
		specs[spec.Kind] = true
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	for _, tc := range cases {
		if tc.scanner.Kind() != tc.kind || !specs[tc.kind] {
			t.Fatalf("missing or mismatched source kind %s", tc.kind)
		}
		delete(specs, tc.kind)
		if _, err := tc.scanner.Scan(cancelled, catalog, nil); !errors.Is(err, context.Canceled) {
			t.Fatalf("%s ignored cancellation: %v", tc.kind, err)
		}
	}
	if len(specs) != 0 {
		t.Fatalf("missing integration coverage for %v", specs)
	}
	if got, err := catalog.Sources(); err != nil || len(got) != 0 || requests.Load() != 0 {
		t.Fatalf("cancelled scans: %d sources, %d requests, %v", len(got), requests.Load(), err)
	}

	ids := make(map[string]source.Kind)
	for _, tc := range cases {
		var progress source.Progress
		stats, err := tc.scanner.Scan(t.Context(), catalog, func(p source.Progress) { progress = p })
		if err != nil {
			t.Fatalf("%s: %v", tc.kind, err)
		}
		if stats.SourceID == "" || stats.Kind != string(tc.kind) || stats.MediaIndexed != 1 ||
			stats.DuplicateHits != tc.duplicates || stats.NewAssets != 1-tc.duplicates {
			t.Fatalf("%s: unexpected stats %+v", tc.kind, stats)
		}
		if (tc.kind == "local" || tc.kind == "yike-import" || tc.kind == "s3-oss") && progress.MediaIndexed != 1 {
			t.Errorf("%s missing final progress: %+v", tc.kind, progress)
		}
		ids[stats.SourceID] = tc.kind
	}
	if requests.Load() != 1 {
		t.Errorf("got %d requests, want a single list", requests.Load())
	}
	got, err := catalog.Sources()
	if err != nil || len(got) != len(cases) || len(ids) != len(cases) {
		t.Fatalf("got %d sources with %d unique scan IDs: %v", len(got), len(ids), err)
	}
	for _, src := range got {
		if ids[src.ID] != src.Kind {
			t.Errorf("unexpected source %s (%s)", src.ID, src.Kind)
		}
		delete(ids, src.ID)
	}
}

func TestSourceBoundaries(t *testing.T) {
	c, err := source.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	dir := t.TempDir()
	for _, kind := range []source.Kind{source.ApplePhotos, source.S3OSS, "unknown"} {
		if _, err := builtin.ScanDirectory(t.Context(), c, "test", kind, dir, nil); err == nil {
			t.Fatalf("allowed directory of kind %s", kind)
		}
	}
	for _, scan := range []source.Scanner{local.Directory{}, googlephotos.Takeout{}, yike.Directory{}} {
		if _, err := scan.Scan(t.Context(), c, nil); err == nil {
			t.Fatalf("%s accepted an empty path", scan.Kind())
		}
	}
	var requested atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requested.Store(true) }))
	defer srv.Close()
	selection := googlephotos.Selection{Picker: googlephotos.Picker{BaseURL: srv.URL, AccessToken: "private-token"}, SessionID: "private-session", DownloadDir: filepath.Join(dir, "download")}
	for _, cfg := range []any{selection, s3oss.Bucket{AccessKeyID: "private-id", SecretAccessKey: "private-secret"}} {
		raw, err := json.Marshal(cfg)
		if err != nil || bytes.Contains(raw, []byte("private-")) {
			t.Fatal("credentials must be excluded from JSON")
		}
	}
	if _, err := selection.Import(t.Context(), c, false, nil); err == nil {
		t.Fatal("unconfirmed import")
	}
	if _, err := os.Stat(selection.DownloadDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("unconfirmed download created files")
	}
	selection.DownloadDir = ""
	if _, err := selection.Import(t.Context(), c, true, nil); err == nil {
		t.Fatal("missing destination")
	}
	if got, err := c.Sources(); err != nil || len(got) != 0 || requested.Load() {
		t.Fatal("rejected scan or import had side effects")
	}
}
