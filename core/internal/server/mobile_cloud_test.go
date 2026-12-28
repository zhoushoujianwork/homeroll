package server

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
	hruntime "github.com/zhoushoujianwork/homeroll/core/internal/runtime"
)

func TestMobileCloudIndexManifest(t *testing.T) {
	db, err := ledger.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	srv := New(db, hruntime.NewHub())
	defer srv.Close()
	const token = "paired-token"
	if _, err := db.CreateMobileDevice("phone", "", "", "", "ios", "1", token); err != nil {
		t.Fatal(err)
	}
	cfg := domain.ArchiveConfig{TargetKind: domain.ArchiveBoth, TargetLocation: t.TempDir(), Cloud: &domain.ArchiveCloud{Endpoint: "https://cloud.example", Bucket: "photos", Prefix: "family", Region: "region"}, CloudLocation: "s3+https://cloud.example/virtual/photos/family/homeroll-archive"}
	save := func() {
		t.Helper()
		if _, err := db.SaveArchiveConfig(cfg); err != nil {
			t.Fatal(err)
		}
	}
	save()
	src, err := db.UpsertSource("S3", domain.SourceS3OSS, "s3://photos/family", 50)
	if err != nil {
		t.Fatal(err)
	}
	check := func(want string) {
		t.Helper()
		req := httptest.NewRequest("GET", "/api/v1/mobile/manifest", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		srv.MobileHandler().ServeHTTP(w, req)
		var result MobileManifestResponse
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || strings.Join(result.CloudMD5Sizes, ",") != want || strings.Contains(w.Body.String(), "private.jpg") || len(result.SHA256Hashes) == 0 {
			t.Fatalf("want %q got %d %s", want, w.Code, w.Body.String())
		}
	}
	start := time.Now()
	put := func(key, md5 string, size int64) (string, string) {
		t.Helper()
		a, r, _, err := db.UpsertAssetReplica(ledger.IngestItem{SourceID: src.ID, URI: "s3://photos/" + key, OriginalName: "private.jpg", SizeBytes: size, SHA256: sha256Hex([]byte(key)), MD5: md5, MediaType: domain.MediaPhoto})
		if err != nil {
			t.Fatal(err)
		}
		return a, r
	}
	const digest = "abcdef0123456789abcdef0123456789"
	const expected = digest + ":12"
	a, r := put("family/private.jpg", strings.ToUpper(digest), 12)
	put("family/copy.heic", digest, 12)
	put("family/other.mp4", digest+"-3", 42)
	put("family/homeroll-thumbs/thumb.jpg", digest, 9)
	put("family/.homeroll/photo.jpg", digest, 8)
	put("family/note.txt", digest, 7)
	put("family2/wrong.jpg", digest, 6)
	put("family/bad.jpg", strings.Repeat("x", 32), 5)
	if err := db.MarkSourceScanned(src.ID); err != nil {
		t.Fatal(err)
	}
	check("")
	if err := db.UpsertArchivedRecord(domain.ArchivedRecord{AssetID: a, ReplicaID: r, TargetKind: domain.SourceS3OSS, TargetLocation: cfg.CloudLocation, DestAbsPath: "s3://photos/family/private.jpg"}); err != nil {
		t.Fatal(err)
	}
	check(expected)
	cfg.TargetKind = domain.SourceLocal
	save()
	check("")
	cfg.TargetKind = domain.SourceS3OSS
	save()
	if err := db.MarkS3Index(src.ID, "different-endpoint", start, *cfg.Cloud); err != nil {
		t.Fatal(err)
	}
	check("")
	if err := db.MarkS3Index(src.ID, cfg.CloudLocation, start, *cfg.Cloud); err != nil {
		t.Fatal(err)
	}
	check(expected)
	put("family/private.jpg", "", 12)
	put("family/copy.heic", "", 12)
	check("")
}
