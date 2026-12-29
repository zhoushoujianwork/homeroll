package connector_test

import (
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/zhoushoujianwork/rollmori/core/internal/connector"
	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	"github.com/zhoushoujianwork/rollmori/core/internal/planner"
)

func TestS3StorageClassHelpers(t *testing.T) {
	for _, sc := range []string{"Archive", "archive", "ColdArchive", "COLDARCHIVE", "DeepColdArchive", "GLACIER", "DEEP_ARCHIVE", "GLACIER_IR"} {
		if !connector.IsColdStorageClass(sc) {
			t.Errorf("expected IsColdStorageClass(%q) = true", sc)
		}
	}
	for _, sc := range []string{"", "Standard", "STANDARD", "IA", "STANDARD_IA"} {
		if connector.IsColdStorageClass(sc) {
			t.Errorf("expected IsColdStorageClass(%q) = false", sc)
		}
	}

	if !connector.IsRestoredInfo(`ongoing-request="false", expiry-date="Fri, 21 Dec 2026 00:00:00 GMT"`) {
		t.Errorf("expected IsRestoredInfo = true for completed restore")
	}
	if connector.IsRestoredInfo(`ongoing-request="true"`) || connector.IsRestoredInfo("") {
		t.Errorf("expected IsRestoredInfo = false for ongoing or empty restore")
	}

	if got, ok := connector.IsSinglePartMD5ETag(`"D41D8CD98F00B204E9800998ECF8427E"`); !ok || got != "d41d8cd98f00b204e9800998ecf8427e" {
		t.Errorf("expected valid lowercase MD5, got %q ok=%v", got, ok)
	}
	for _, bad := range []string{`"d41d8cd98f00b204e9800998ecf8427e-2"`, `"abc123"`, `"zzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzz"`, ""} {
		if _, ok := connector.IsSinglePartMD5ETag(bad); ok {
			t.Errorf("expected IsSinglePartMD5ETag(%q) = false", bad)
		}
	}
}

func TestArchiveToS3ColdArchiveNeverIssuesGET(t *testing.T) {
	payload := []byte("cold-archive-existing-frame")
	sum := sha256.Sum256(payload)
	checksumB64 := base64.StdEncoding.EncodeToString(sum[:])

	t.Run("unrestored_cold_archive_blocks_get_fallback", func(t *testing.T) {
		var getCalls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodHead:
				w.Header().Set("Content-Length", fmt.Sprint(len(payload)))
				w.Header().Set("ETag", `"opaque-multipart-1"`)
				w.Header().Set("x-oss-storage-class", "ColdArchive")
				w.WriteHeader(http.StatusOK)
			case http.MethodGet:
				getCalls.Add(1)
				w.WriteHeader(http.StatusForbidden)
			default:
				t.Errorf("unexpected method %s", r.Method)
			}
		}))
		defer srv.Close()

		db, plan, cfg := archiveFixture(t, srv, payload)
		_, err := connector.ArchiveToS3(context.Background(), db, plan, cfg, true, nil)
		if err == nil || !strings.Contains(err.Error(), "ColdArchive") {
			t.Fatalf("expected cold storage error, got %v", err)
		}
		if getCalls.Load() != 0 {
			t.Fatalf("expected zero GET requests for un-restored ColdArchive object, got %d", getCalls.Load())
		}
	})

	t.Run("unrestored_archive_verifies_via_head_checksum_without_get", func(t *testing.T) {
		var getCalls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodHead:
				w.Header().Set("Content-Length", fmt.Sprint(len(payload)))
				w.Header().Set("x-amz-storage-class", "Archive")
				w.Header().Set("x-amz-checksum-sha256", checksumB64)
				w.WriteHeader(http.StatusOK)
			case http.MethodGet:
				getCalls.Add(1)
				w.WriteHeader(http.StatusForbidden)
			default:
				t.Errorf("unexpected method %s", r.Method)
			}
		}))
		defer srv.Close()

		db, plan, cfg := archiveFixture(t, srv, payload)
		res, err := connector.ArchiveToS3(context.Background(), db, plan, cfg, true, nil)
		if err != nil || res.SkippedExisting != 1 {
			t.Fatalf("expected HEAD checksum verification to succeed on Archive object, res=%+v err=%v", res, err)
		}
		if getCalls.Load() != 0 {
			t.Fatalf("expected zero GET requests, got %d", getCalls.Load())
		}
	})
}

func TestS3ArchiveAlignmentZeroDownloadAndPlannerSkip(t *testing.T) {
	tmp := t.TempDir()
	db, err := ledger.Open(filepath.Join(tmp, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	localDir := filepath.Join(tmp, "MacPhotos")
	if err := os.MkdirAll(localDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// 4 local photos:
	// 1. exact_md5 match (ColdArchive)
	// 2. homeroll_sha16 match (Archive, with opaque multipart ETag)
	// 3. multipart_name_size match (DeepColdArchive, multipart ETag)
	// 4. local_only (NOT in OSS, should be the ONLY item left for planner.BuildArchiveTargets!)
	b1 := []byte("photo-one-exact-md5-payload")
	b2 := []byte("photo-two-homeroll-sha16-payload")
	b3 := []byte("photo-three-multipart-video-payload")
	b4 := []byte("photo-four-local-only-needs-upload")

	mustWrite := func(name string, data []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(localDir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite("IMG_20250101_0001.jpg", b1)
	mustWrite("IMG_20250102_0002.jpg", b2)
	mustWrite("VID_20250103_0003.mp4", b3)
	mustWrite("IMG_20250104_0004.jpg", b4)

	if _, err := connector.ScanLocalDirectory(db, "MacPhotos", domain.SourceLocal, localDir); err != nil {
		t.Fatal(err)
	}

	md5b1 := md5.Sum(b1)
	md5b1Hex := hex.EncodeToString(md5b1[:])
	sha2 := sha256.Sum256(b2)
	sha2Hex16 := hex.EncodeToString(sha2[:])[:16]

	var nonListRequests atomic.Int32
	ossSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Query().Get("list-type") != "2" {
			nonListRequests.Add(1)
			t.Errorf("alignment issued forbidden non-ListObjectsV2 request: %s %s", r.Method, r.URL.String())
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "application/xml")
		_, _ = fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?>
<ListBucketResult>
  <IsTruncated>false</IsTruncated>
  <Contents>
    <Key>family/2025/renamed_on_oss.jpg</Key>
    <LastModified>2025-01-01T10:00:00Z</LastModified>
    <ETag>"%s"</ETag>
    <Size>%d</Size>
    <StorageClass>ColdArchive</StorageClass>
  </Contents>
  <Contents>
    <Key>family/homeroll-archive/FamilyArchive/2025/01/IMG_20250102_0002_%s.jpg</Key>
    <LastModified>2025-01-02T10:00:00Z</LastModified>
    <ETag>"opaque-etag-2"</ETag>
    <Size>%d</Size>
    <StorageClass>Archive</StorageClass>
    <RestoreInfo>ongoing-request="false", expiry-date="Sat, 01 Jan 2028 00:00:00 GMT"</RestoreInfo>
  </Contents>
  <Contents>
    <Key>family/videos/VID_20250103_0003.mp4</Key>
    <LastModified>2025-01-03T10:00:00Z</LastModified>
    <ETag>"0123456789abcdef0123456789abcdef-4"</ETag>
    <Size>%d</Size>
    <StorageClass>DeepColdArchive</StorageClass>
  </Contents>
  <Contents>
    <Key>family/old_cloud/OLD_2020.jpg</Key>
    <LastModified>2020-06-01T00:00:00Z</LastModified>
    <ETag>"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"</ETag>
    <Size>9876</Size>
    <StorageClass>Standard</StorageClass>
  </Contents>
  <Contents>
    <Key>family/homeroll-sync/devices/mac.json</Key>
    <LastModified>2025-01-04T00:00:00Z</LastModified>
    <ETag>"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"</ETag>
    <Size>512</Size>
    <StorageClass>Standard</StorageClass>
  </Contents>
</ListBucketResult>`, md5b1Hex, len(b1), sha2Hex16, len(b2), len(b3))
	}))
	defer ossSrv.Close()

	cfg := connector.S3AlignConfig{
		CloudSyncConfig: connector.CloudSyncConfig{
			Endpoint:        ossSrv.URL,
			Region:          "oss-cn-hangzhou",
			Bucket:          "family-oss",
			Prefix:          "family",
			AccessKeyID:     "ak",
			SecretAccessKey: "sk",
			PathStyle:       true,
			HTTPClient:      ossSrv.Client(),
		},
		SourceName: "Aliyun OSS Cold Backup",
	}

	preview, items, err := connector.PreviewS3ArchiveAlignment(context.Background(), db, cfg)
	if err != nil {
		t.Fatalf("PreviewS3ArchiveAlignment: %v", err)
	}
	if nonListRequests.Load() != 0 {
		t.Fatalf("expected 0 non-list requests, got %d", nonListRequests.Load())
	}
	if preview.Applied || preview.TotalObjects != 5 || preview.MediaObjects != 4 || preview.SkippedNonMedia != 1 {
		t.Fatalf("unexpected object counts: %+v", preview)
	}
	if preview.ColdArchiveObjects != 3 ||
		preview.StorageClasses["ColdArchive"] != 1 ||
		preview.StorageClasses["Archive"] != 1 ||
		preview.StorageClasses["DeepColdArchive"] != 1 ||
		preview.StorageClasses["Standard"] != 2 {
		t.Fatalf("unexpected storage classes: %+v", preview)
	}
	if preview.MatchedExactMD5 != 1 || preview.MatchedHomeRollKey != 1 || preview.MatchedMultipartName != 1 ||
		preview.TotalMatched != 3 || preview.CloudOnlyCount != 1 || preview.LocalNotInCloudCount != 1 {
		t.Fatalf("unexpected match breakdown: %+v", preview)
	}

	// Verify MD5 was persisted on the local replica for instant subsequent previews.
	repsBySize, err := db.ListLocalReplicasBySizes([]int64{int64(len(b1))})
	if err != nil || len(repsBySize) != 1 || repsBySize[0].MD5 != md5b1Hex {
		t.Fatalf("expected persisted md5 %q on local replica, got %+v (%v)", md5b1Hex, repsBySize, err)
	}

	// Apply alignment including multipart_name_size and cloud_only indexing.
	applied, err := connector.ApplyS3ArchiveAlignment(db, cfg, preview.TargetLocation, items, true, true)
	if err != nil {
		t.Fatalf("ApplyS3ArchiveAlignment: %v", err)
	}
	if !applied.Applied || applied.ArchivedRecordsAdded != 3 || applied.ReplicasIndexed != 4 || applied.LocalNotInCloudCount != 1 {
		t.Fatalf("unexpected applied report: %+v", applied)
	}

	// Verify storage_class persisted on archived_records.
	recs, err := db.ListArchivedRecords(preview.TargetLocation, 20)
	if err != nil || len(recs) != 3 {
		t.Fatalf("expected 3 archived_records, got %d (%v)", len(recs), err)
	}
	seenClasses := map[string]bool{}
	for _, r := range recs {
		seenClasses[r.StorageClass] = true
	}
	if !seenClasses["ColdArchive"] || !seenClasses["Archive"] || !seenClasses["DeepColdArchive"] {
		t.Fatalf("expected ColdArchive/Archive/DeepColdArchive in archived_records, got %+v", seenClasses)
	}

	// Verify planner.BuildArchiveTargets skips ALL 3 aligned assets and schedules ONLY photo 4!
	archiveCfg := domain.ArchiveConfig{
		TargetKind:    domain.SourceS3OSS,
		CloudLocation: preview.TargetLocation,
		Cloud: &domain.ArchiveCloud{
			Endpoint:  cfg.Endpoint,
			Region:    cfg.Region,
			Bucket:    cfg.Bucket,
			Prefix:    cfg.Prefix,
			PathStyle: cfg.PathStyle,
		},
		ScreenshotMode: "original",
		BurstMode:      "all",
	}
	plans, err := planner.BuildArchiveTargets(db, archiveCfg)
	if err != nil || len(plans) != 1 {
		t.Fatalf("BuildArchiveTargets: err=%v len=%d", err, len(plans))
	}
	if plans[0].AlreadyArchivedCount != 3 || plans[0].CopyCount != 1 {
		t.Fatalf("expected planner to skip 3 aligned assets and copy 1 remaining, got already=%d copy=%d nonLocal=%d",
			plans[0].AlreadyArchivedCount, plans[0].CopyCount, plans[0].NonLocalCount)
	}
}

func TestScanS3LazyLocalMD5DeduplicationAndStorageClass(t *testing.T) {
	tmp := t.TempDir()
	db, err := ledger.Open(filepath.Join(tmp, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	payload := []byte("shared-photo-local-and-oss")
	if err := os.WriteFile(filepath.Join(tmp, "local_orig.jpg"), payload, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := connector.ScanLocalDirectory(db, "Local", domain.SourceLocal, tmp); err != nil {
		t.Fatal(err)
	}
	md5Sum := md5.Sum(payload)
	md5Hex := hex.EncodeToString(md5Sum[:])

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/xml")
		_, _ = fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?>
<ListBucketResult>
  <IsTruncated>false</IsTruncated>
  <Contents>
    <Key>2025/oss_copy.jpg</Key>
    <LastModified>2025-05-01T00:00:00Z</LastModified>
    <ETag>"%s"</ETag>
    <Size>%d</Size>
    <StorageClass>Archive</StorageClass>
    <RestoreInfo>ongoing-request="true"</RestoreInfo>
  </Contents>
</ListBucketResult>`, md5Hex, len(payload))
	}))
	defer srv.Close()

	stats, err := connector.ScanS3CompatibleBucket(context.Background(), db, connector.S3ScanConfig{
		Endpoint:   srv.URL,
		Bucket:     "oss-dedupe",
		PathStyle:  true,
		HTTPClient: srv.Client(),
	})
	if err != nil {
		t.Fatalf("ScanS3CompatibleBucket: %v", err)
	}
	if stats.MediaIndexed != 1 || stats.DuplicateHits != 1 || stats.NewAssets != 0 {
		t.Fatalf("expected S3 scan to merge into existing local asset via MD5, got %+v", stats)
	}
	assets, err := db.ListAssets(10)
	if err != nil || len(assets) != 1 {
		t.Fatalf("expected 1 merged asset, got %d (%v)", len(assets), err)
	}
	repsByAsset, _, err := db.ListActiveReplicasForAssets([]string{assets[0].ID})
	if err != nil || len(repsByAsset[assets[0].ID]) != 2 {
		t.Fatalf("expected 2 replicas under same asset, got %+v (%v)", repsByAsset, err)
	}
	foundArchive := false
	for _, r := range repsByAsset[assets[0].ID] {
		if r.StorageClass == "Archive" && strings.Contains(r.RestoreStatus, `ongoing-request="true"`) {
			foundArchive = true
		}
	}
	if !foundArchive {
		t.Fatalf("expected S3 replica with StorageClass=Archive and RestoreStatus, got %+v", repsByAsset[assets[0].ID])
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestAliyunOSSV4SigningAndDeepColdArchiveParsing(t *testing.T) {
	db, err := ledger.Open(filepath.Join(t.TempDir(), "ledger.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	var capturedAuth, capturedOSSDate, capturedHost string
	client := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			capturedAuth = r.Header.Get("Authorization")
			capturedOSSDate = r.Header.Get("x-oss-date")
			capturedHost = r.URL.Host
			body := `<?xml version="1.0" encoding="UTF-8"?>
<ListBucketResult>
  <IsTruncated>false</IsTruncated>
  <Contents>
    <Key>cold/IMG_0001.arw</Key>
    <LastModified>2026-06-10T16:12:22.000Z</LastModified>
    <ETag>"99970EB061D00D9AD6DD53DC44112422"</ETag>
    <Size>25001984</Size>
    <StorageClass>DeepColdArchive</StorageClass>
    <TransitionTime>2026-09-30T00:38:58.000Z</TransitionTime>
  </Contents>
  <Contents>
    <Key>cold/IMG_0002.jpg</Key>
    <LastModified>2026-06-10T16:12:22.000Z</LastModified>
    <ETag>"3F1AE605BE01FC6F34A76B7325EEA321"</ETag>
    <Size>5472256</Size>
    <StorageClass></StorageClass>
    <TransitionTime>2026-09-30T00:38:58.000Z</TransitionTime>
  </Contents>
</ListBucketResult>`
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/xml"}},
				Body:       io.NopCloser(strings.NewReader(body)),
			}, nil
		}),
	}

	report, _, err := connector.PreviewS3ArchiveAlignment(context.Background(), db, connector.S3AlignConfig{
		CloudSyncConfig: connector.CloudSyncConfig{
			Endpoint:        "https://oss-cn-shanghai.aliyuncs.com",
			Region:          "oss-cn-shanghai",
			Bucket:          "demo-archive-bucket",
			AccessKeyID:     "LTAI5tDemoKey",
			SecretAccessKey: "DemoSecretKey",
			HTTPClient:      client,
		},
	})
	if err != nil {
		t.Fatalf("PreviewS3ArchiveAlignment: %v", err)
	}
	if capturedHost != "demo-archive-bucket.oss-cn-shanghai.aliyuncs.com" {
		t.Fatalf("unexpected host: %s", capturedHost)
	}
	if !strings.HasPrefix(capturedAuth, "OSS4-HMAC-SHA256 Credential=LTAI5tDemoKey/") || !strings.Contains(capturedAuth, "/cn-shanghai/oss/aliyun_v4_request,Signature=") {
		t.Fatalf("expected OSS4-HMAC-SHA256 signing for Aliyun OSS, got %q", capturedAuth)
	}
	if capturedOSSDate == "" {
		t.Fatalf("expected x-oss-date header for OSS4 signing")
	}
	if report.StorageClasses["DeepColdArchive"] != 1 || report.StorageClasses["Archive"] != 1 {
		t.Fatalf("expected DeepColdArchive=1 and Archive(TransitionTime fallback)=1, got %+v", report.StorageClasses)
	}
	if report.ColdArchiveObjects != 2 {
		t.Fatalf("expected ColdArchiveObjects=2, got %d", report.ColdArchiveObjects)
	}
}
