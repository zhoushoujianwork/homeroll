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

func TestMobileLANDestinationCoverage(t *testing.T) {
	db, err := ledger.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	srv := New(db, hruntime.NewHub())
	defer srv.Close()
	srv.SetMobileInboxDir(t.TempDir())
	const token = "paired-coverage"
	if _, err := db.CreateMobileDevice("phone", "", "", "", "ios", "1", token); err != nil {
		t.Fatal(err)
	}
	const content = "opaque mobile test photo"
	sha := sha256Hex([]byte(content))
	src, err := db.UpsertSource("Cloud", domain.SourceS3OSS, "s3://photos/family", 50)
	if err != nil {
		t.Fatal(err)
	}
	asset, rep, _, err := db.UpsertAssetReplica(ledger.IngestItem{SourceID: src.ID, URI: "s3://photos/family/existing.jpg", OriginalName: "existing.jpg", SHA256: sha, SizeBytes: int64(len(content)), MediaType: domain.MediaPhoto})
	if err != nil {
		t.Fatal(err)
	}
	cfg := domain.ArchiveConfig{TargetLocation: t.TempDir(), Cloud: &domain.ArchiveCloud{Bucket: "photos", Region: "region", Endpoint: "https://cloud.example"}, CloudLocation: "s3+https://cloud.example/virtual/photos/family"}
	if err := db.UpsertArchivedRecord(domain.ArchivedRecord{AssetID: asset, ReplicaID: rep, PrimarySHA256: sha, TargetKind: domain.SourceS3OSS, TargetLocation: cfg.CloudLocation, DestAbsPath: "s3://photos/family/existing.jpg"}); err != nil {
		t.Fatal(err)
	}
	save := func(mode domain.SourceKind) {
		t.Helper()
		cfg.TargetKind = mode
		if _, err := db.SaveArchiveConfig(cfg); err != nil {
			t.Fatal(err)
		}
	}
	manifest := func(want string) {
		t.Helper()
		req := httptest.NewRequest("GET", "/api/v1/mobile/manifest", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		srv.MobileHandler().ServeHTTP(w, req)
		var fields map[string]json.RawMessage
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &fields) != nil || string(fields["local_sha256_hashes"]) != want || string(fields["asset_count"]) != "1" || string(fields["sha256_hashes"]) != `["`+sha+`"]` {
			t.Fatalf("want local=%q got %d %s", want, w.Code, w.Body.String())
		}
	}
	ingest := func(status string) string {
		t.Helper()
		req := httptest.NewRequest("POST", "/api/v1/mobile/ingest", strings.NewReader(content))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("X-HomeRoll-Filename", "ph.jpg")
		req.Header.Set("X-HomeRoll-SHA256", sha)
		w := httptest.NewRecorder()
		srv.MobileHandler().ServeHTTP(w, req)
		var result struct {
			Status  string
			Asset   string `json:"asset_id"`
			Replica string `json:"replica_id"`
		}
		wantCode := 200
		if status == "ingested" {
			wantCode = 201
		}
		if w.Code != wantCode || json.Unmarshal(w.Body.Bytes(), &result) != nil || result.Status != status || result.Asset != asset {
			t.Fatalf("want %s for %s got %d %s", status, asset, w.Code, w.Body.String())
		}
		return result.Replica
	}
	manifest("")
	ingest("duplicate_skipped")
	save(domain.SourceS3OSS)
	manifest("")
	ingest("duplicate_skipped")
	save(domain.SourceLocal)
	manifest("[]")
	save(domain.ArchiveBoth)
	manifest("[]")
	local := ingest("ingested")
	manifest(`["` + sha + `"]`)
	ingest("duplicate_skipped")
	obj, err := db.GetReplicaByID(local)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.MarkReplicaTrashed(obj, "trash", "test"); err != nil {
		t.Fatal(err)
	}
	manifest("[]")
	if err := db.UpsertArchivedRecord(domain.ArchivedRecord{AssetID: asset, ReplicaID: local, PrimarySHA256: sha, TargetKind: domain.SourceLocal, TargetLocation: cfg.TargetLocation, DestAbsPath: cfg.TargetLocation + "/photo.jpg"}); err != nil {
		t.Fatal(err)
	}
	manifest(`["` + sha + `"]`)
	ingest("duplicate_skipped")
	save(domain.SourceLocal)
	manifest(`["` + sha + `"]`)
	ingest("duplicate_skipped")
}

func TestMobileIngestSpace(t *testing.T) {
	db, err := ledger.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	srv := New(db, hruntime.NewHub())
	defer srv.Close()
	srv.SetMobileInboxDir(t.TempDir())
	const token = "space-check"
	if _, err := db.CreateMobileDevice("phone", "", "", "", "ios", "1", token); err != nil {
		t.Fatal(err)
	}
	const content = "test"
	const big = defaultReserve * 100
	for _, tc := range []struct {
		name              string
		total, free, size int64
		code              int
	}{
		{"low", big, defaultReserve + 3, 4, 507},
		{"chunked", big, defaultReserve + maxMobileIngestBytes - 1, -1, 507},
		{"small volume low", 1000, 103, 4, 507},
		{"small volume boundary", 1000, 104, 4, 201},
		{"boundary", big, defaultReserve + 4, 4, 200},
		{"unknown space", 0, 0, 4, 200},
		{"too large", big, defaultReserve, maxMobileIngestBytes + 1, 413},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv.mobileSpace = func(string) (bool, int64, int64) { return true, tc.free, tc.total }
			req := httptest.NewRequest("POST", "/api/v1/mobile/ingest", strings.NewReader(content))
			req.ContentLength = tc.size
			req.Header.Set("Authorization", "Bearer "+token)
			req.Header.Set("X-HomeRoll-Filename", "ph.jpg")
			req.Header.Set("X-HomeRoll-SHA256", sha256Hex([]byte(content)))
			w := httptest.NewRecorder()
			srv.MobileHandler().ServeHTTP(w, req)
			if w.Code != tc.code || (w.Code == 507 && !strings.Contains(w.Body.String(), "桌面暂存盘空间不足，已暂停局域网备份。")) || srv.mobileReservedBytes != 0 {
				t.Fatalf("status %d, reserved %d, body %s", w.Code, srv.mobileReservedBytes, w.Body.String())
			}
		})
	}
}
