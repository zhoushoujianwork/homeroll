package connector_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhoushoujianwork/rollmori/core/internal/connector"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
)

func TestScanS3CompatibleBucketPaginatedAndSigned(t *testing.T) {
	var authHeaderSeen bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 ") {
			authHeaderSeen = true
		}
		w.Header().Set("Content-Type", "application/xml")
		if r.URL.Query().Get("continuation-token") == "" {
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?>
<ListBucketResult>
  <IsTruncated>true</IsTruncated>
  <NextContinuationToken>page2</NextContinuationToken>
  <Contents>
    <Key>2025/IMG_20250601_090000.HEIC</Key>
    <LastModified>2025-06-01T09:00:00Z</LastModified>
    <ETag>"abc123"</ETag>
    <Size>4194304</Size>
  </Contents>
  <Contents>
    <Key>2025/notes.txt</Key>
    <LastModified>2025-06-01T09:00:00Z</LastModified>
    <ETag>"txt999"</ETag>
    <Size>120</Size>
  </Contents>
</ListBucketResult>`))
			return
		}
		_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?>
<ListBucketResult>
  <IsTruncated>false</IsTruncated>
  <Contents>
    <Key>2025/backup_copy/IMG_copy.heic</Key>
    <LastModified>2025-06-02T09:00:00Z</LastModified>
    <ETag>"abc123"</ETag>
    <Size>4194304</Size>
  </Contents>
</ListBucketResult>`))
	}))
	defer srv.Close()

	db, err := ledger.Open(filepath.Join(t.TempDir(), "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	stats, err := connector.ScanS3CompatibleBucket(context.Background(), db, connector.S3ScanConfig{
		SourceName:      "Aliyun OSS Family",
		Endpoint:        srv.URL,
		Region:          "oss-cn-hangzhou",
		Bucket:          "family-photos",
		Prefix:          "2025/",
		AccessKeyID:     "test-ak",
		SecretAccessKey: "test-sk",
		PathStyle:       true,
		HTTPClient:      srv.Client(),
	})
	if err != nil {
		t.Fatalf("ScanS3CompatibleBucket failed: %v", err)
	}
	src, err := db.GetSourceByID(stats.SourceID)
	if err != nil || !strings.Contains(src.ConfigJSON, "s3_cloud") || !strings.Contains(src.ConfigJSON, "family-photos") || strings.Contains(src.ConfigJSON, "test-ak") || strings.Contains(src.ConfigJSON, "test-sk") {
		t.Fatal("source must expose only public storage configuration", err)
	}
	if !authHeaderSeen {
		t.Fatalf("expected SigV4 Authorization header")
	}
	if stats.MediaIndexed != 2 || stats.NewAssets != 1 || stats.DuplicateHits != 1 || stats.SkippedNonMedia != 1 {
		t.Fatalf("unexpected S3 stats: %+v", stats)
	}
}

func TestIngestApplePhotosRecords(t *testing.T) {
	db, err := ledger.Open(filepath.Join(t.TempDir(), "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	stats, err := connector.IngestApplePhotosRecords(db, "Mac System Library", []connector.ApplePhotoRecord{
		{
			LocalIdentifier:  "UUID-1/L0/001",
			MediaType:        "photo",
			CreationDate:     "2025-05-01T12:00:00Z",
			PixelWidth:       4032,
			PixelHeight:      3024,
			OriginalFilename: "IMG_1001.HEIC",
		},
		{
			LocalIdentifier:  "UUID-2/L0/001",
			MediaType:        "video",
			CreationDate:     "2025-05-02T15:30:00Z",
			PixelWidth:       3840,
			PixelHeight:      2160,
			OriginalFilename: "VID_1002.MOV",
		},
	})
	if err != nil {
		t.Fatalf("IngestApplePhotosRecords failed: %v", err)
	}
	if stats.MediaIndexed != 2 || stats.NewAssets != 2 {
		t.Fatalf("unexpected apple-photos stats: %+v", stats)
	}
}

func TestS3ColdCameraFormatsListOnly(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Query().Get("list-type") != "2" || r.URL.Path != "/photos" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
			w.WriteHeader(400)
			return
		}
		_, _ = w.Write([]byte(`<ListBucketResult>
 <Contents><Key>a.MTS</Key><Size>123</Size><ETag>abc-2</ETag><StorageClass>DeepColdArchive</StorageClass></Contents>
 <Contents><Key>b.WMV</Key><Size>456</Size><ETag>def</ETag><StorageClass>DeepColdArchive</StorageClass></Contents>
 <Contents><Key>c.insp</Key><Size>789</Size><ETag>ghi</ETag><StorageClass>DeepColdArchive</StorageClass></Contents>
 <Contents><Key>c.aae</Key><Size>50</Size></Contents>
 </ListBucketResult>`))
	}))
	defer srv.Close()
	db, err := ledger.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, want := range []int{3, 0} {
		stats, err := connector.ScanS3CompatibleBucket(context.Background(), db, connector.S3ScanConfig{Endpoint: srv.URL, PathStyle: true, Bucket: "photos"})
		if err != nil || stats.MediaIndexed != 3 || stats.SkippedNonMedia != 1 || int(stats.NewAssets) != want {
			t.Fatalf("stats=%+v error=%v", stats, err)
		}
	}
	stats, err := connector.ScanS3CompatibleBucket(context.Background(), db, connector.S3ScanConfig{Endpoint: srv.URL, PathStyle: true, Bucket: "photos", OnlyMissing: true})
	if err != nil || stats.MediaIndexed != 0 || stats.SkippedUnchanged != 3 || stats.SkippedNonMedia != 1 {
		t.Fatalf("backfill stats=%+v error=%v", stats, err)
	}

}
