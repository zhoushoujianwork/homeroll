package server_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/zhoushoujianwork/homeroll/core/internal/connector"
	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
	hruntime "github.com/zhoushoujianwork/homeroll/core/internal/runtime"
	"github.com/zhoushoujianwork/homeroll/core/internal/server"
)

func encodeTestJPEG(t *testing.T, r, g, b uint8) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 16, 12))
	for y := 0; y < 12; y++ {
		for x := 0; x < 16; x++ {
			img.Set(x, y, color.RGBA{R: r, G: g, B: b, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func sumSHA256(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

func TestLocalScanPreservesOriginDirAndHTTPFiltering(t *testing.T) {
	db, err := ledger.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	rootA := t.TempDir()
	nestedDir := filepath.Join(rootA, "2025", "京都赏樱")
	if err := os.MkdirAll(nestedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nestedDir, "sakura.jpg"), encodeTestJPEG(t, 240, 180, 200), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rootA, "top.jpg"), encodeTestJPEG(t, 40, 90, 140), 0o644); err != nil {
		t.Fatal(err)
	}

	rootB := t.TempDir()
	if err := os.WriteFile(filepath.Join(rootB, "other.jpg"), encodeTestJPEG(t, 10, 200, 30), 0o644); err != nil {
		t.Fatal(err)
	}

	statsA, err := connector.ScanLocalDirectory(db, "家用 SSD 相册", domain.SourceLocal, rootA)
	if err != nil {
		t.Fatal(err)
	}
	statsB, err := connector.ScanLocalDirectory(db, "备用移动硬盘", domain.SourceLocal, rootB)
	if err != nil {
		t.Fatal(err)
	}

	handler := server.New(db, hruntime.NewHub()).Handler()
	getAssets := func(rawQuery string) []domain.Asset {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/assets"+rawQuery, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/assets%s returned %d: %s", rawQuery, rec.Code, rec.Body.String())
		}
		var out struct {
			Assets []domain.Asset `json:"assets"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out.Assets
	}

	// All assets include provenance fields.
	all := getAssets("")
	if len(all) != 3 {
		t.Fatalf("expected 3 assets, got %d", len(all))
	}
	var sakuraAsset domain.Asset
	for _, a := range all {
		if a.OriginalName == "sakura.jpg" {
			sakuraAsset = a
		}
		if a.OriginalName == "top.jpg" && a.OriginDir != "" {
			t.Fatalf("root file should have empty origin_dir, got %q", a.OriginDir)
		}
	}
	if sakuraAsset.ID == "" {
		t.Fatal("sakura.jpg not found")
	}
	if sakuraAsset.SourceID != statsA.SourceID || sakuraAsset.SourceName != "家用 SSD 相册" || sakuraAsset.SourceKind != domain.SourceLocal || sakuraAsset.OriginDir != "2025/京都赏樱" {
		t.Fatalf("unexpected sakura provenance: %+v", sakuraAsset)
	}
	if len(sakuraAsset.Origins) != 1 || sakuraAsset.Origins[0].OriginDir != "2025/京都赏樱" {
		t.Fatalf("unexpected sakura origins: %+v", sakuraAsset.Origins)
	}

	// Filter by source_id.
	onlyB := getAssets("?source_id=" + url.QueryEscape(statsB.SourceID))
	if len(onlyB) != 1 || onlyB[0].OriginalName != "other.jpg" {
		t.Fatalf("expected only other.jpg for source B, got %+v", onlyB)
	}

	// Search by origin_dir and source_name via q=.
	byDir := getAssets("?q=" + url.QueryEscape("京都赏樱"))
	if len(byDir) != 1 || byDir[0].ID != sakuraAsset.ID {
		t.Fatalf("expected q=京都赏樱 to match sakura.jpg, got %+v", byDir)
	}
	bySourceName := getAssets("?q=" + url.QueryEscape("备用移动硬盘"))
	if len(bySourceName) != 1 || bySourceName[0].OriginalName != "other.jpg" {
		t.Fatalf("expected q=备用移动硬盘 to match other.jpg, got %+v", bySourceName)
	}

	// Verify GET /api/assets/{id}/copies exposes source_kind, origin_dir, and origins.
	req := httptest.NewRequest(http.MethodGet, "/api/assets/"+sakuraAsset.ID+"/copies", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("copies status=%d body=%s", rec.Code, rec.Body.String())
	}
	var trace ledger.CopyTrace
	if err := json.Unmarshal(rec.Body.Bytes(), &trace); err != nil {
		t.Fatal(err)
	}
	if len(trace.Copies) != 1 || trace.Copies[0].OriginDir != "2025/京都赏樱" || trace.Copies[0].SourceKind != domain.SourceLocal {
		t.Fatalf("unexpected copy trace copies: %+v", trace.Copies)
	}
	if len(trace.Origins) != 1 || trace.Origins[0].OriginDir != "2025/京都赏樱" {
		t.Fatalf("unexpected copy trace origins: %+v", trace.Origins)
	}
}

func TestMobileIngestOriginHeadersAndCrossDeviceDuplicateProvenance(t *testing.T) {
	db, err := ledger.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	inboxDir := t.TempDir()
	srv := server.New(db, hruntime.NewHub())
	srv.SetMobileInboxDir(inboxDir)
	defer srv.Close()

	tok1 := "mobile-token-device-one"
	tok2 := "mobile-token-device-two"
	dev1, err := db.CreateMobileDevice("Mika iPhone", "iPhone 15 Pro", "iPhone16,1", "iOS 18", "ios", "1.2", tok1)
	if err != nil {
		t.Fatal(err)
	}
	dev2, err := db.CreateMobileDevice("Backup Android", "Pixel 9 Pro", "caiman", "Android 15", "android", "1.2", tok2)
	if err != nil {
		t.Fatal(err)
	}

	photoBytes := encodeTestJPEG(t, 120, 180, 220)
	photoSHA := sumSHA256(photoBytes)
	mobileHandler := srv.MobileHandler()
	desktopHandler := srv.Handler()

	// 1. Device 1 ingests photo with X-HomeRoll-Origin-Dir (URL-encoded Chinese path).
	req1 := httptest.NewRequest(http.MethodPost, "/api/v1/mobile/ingest", bytes.NewReader(photoBytes))
	req1.Header.Set("Authorization", "Bearer "+tok1)
	req1.Header.Set("X-HomeRoll-Filename", "IMG_20250501.jpg")
	req1.Header.Set("X-HomeRoll-SHA256", photoSHA)
	req1.Header.Set("X-HomeRoll-Origin-Dir", url.PathEscape("旅行/2025 三亚"))
	rec1 := httptest.NewRecorder()
	mobileHandler.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusCreated {
		t.Fatalf("ingest 1 status=%d body=%s", rec1.Code, rec1.Body.String())
	}
	var resp1 struct {
		Status    string `json:"status"`
		AssetID   string `json:"asset_id"`
		OriginDir string `json:"origin_dir"`
	}
	if err := json.Unmarshal(rec1.Body.Bytes(), &resp1); err != nil {
		t.Fatal(err)
	}
	if resp1.Status != "ingested" || resp1.AssetID == "" || resp1.OriginDir != "旅行/2025 三亚" {
		t.Fatalf("unexpected ingest 1 response: %+v", resp1)
	}

	// 2. Device 2 ingests the SAME SHA-256 with X-HomeRoll-Origin-Album fallback header -> duplicate_skipped,
	//    but records cross-device provenance in asset_origins without duplicating the file on disk.
	req2 := httptest.NewRequest(http.MethodPost, "/api/v1/mobile/ingest", bytes.NewReader(photoBytes))
	req2.Header.Set("Authorization", "Bearer "+tok2)
	req2.Header.Set("X-HomeRoll-Filename", "PXL_20250501.jpg")
	req2.Header.Set("X-HomeRoll-SHA256", photoSHA)
	req2.Header.Set("X-HomeRoll-Origin-Album", "DCIM/Camera/Favorites")
	rec2 := httptest.NewRecorder()
	mobileHandler.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("ingest 2 status=%d body=%s", rec2.Code, rec2.Body.String())
	}
	var resp2 struct {
		Status    string `json:"status"`
		AssetID   string `json:"asset_id"`
		OriginDir string `json:"origin_dir"`
	}
	if err := json.Unmarshal(rec2.Body.Bytes(), &resp2); err != nil {
		t.Fatal(err)
	}
	if resp2.Status != "duplicate_skipped" || resp2.AssetID != resp1.AssetID || resp2.OriginDir != "DCIM/Camera/Favorites" {
		t.Fatalf("unexpected ingest 2 response: %+v", resp2)
	}

	// 3. Verify GET /api/assets exposes both origins in order (canonical Device 1 first, Device 2 second).
	reqList := httptest.NewRequest(http.MethodGet, "/api/assets", nil)
	recList := httptest.NewRecorder()
	desktopHandler.ServeHTTP(recList, reqList)
	if recList.Code != http.StatusOK {
		t.Fatalf("GET /api/assets status=%d body=%s", recList.Code, recList.Body.String())
	}
	var listResp struct {
		Assets []domain.Asset `json:"assets"`
	}
	if err := json.Unmarshal(recList.Body.Bytes(), &listResp); err != nil {
		t.Fatal(err)
	}
	if len(listResp.Assets) != 1 {
		t.Fatalf("expected 1 deduplicated asset, got %d", len(listResp.Assets))
	}
	asset := listResp.Assets[0]
	if asset.OriginDir != "旅行/2025 三亚" || len(asset.Origins) != 2 {
		t.Fatalf("expected 2 origins with primary '旅行/2025 三亚', got origin_dir=%q origins=%+v", asset.OriginDir, asset.Origins)
	}
	if !asset.Origins[0].IsMobile || asset.Origins[0].DeviceName != dev1.Name || asset.Origins[0].OriginDir != "旅行/2025 三亚" {
		t.Fatalf("unexpected first origin: %+v", asset.Origins[0])
	}
	if !asset.Origins[1].IsMobile || asset.Origins[1].DeviceName != dev2.Name || asset.Origins[1].DeviceModel != dev2.DeviceModel || asset.Origins[1].OriginDir != "DCIM/Camera/Favorites" {
		t.Fatalf("unexpected second origin: %+v", asset.Origins[1])
	}

	// 4. Verify filtering by Device 2's source_id and searching by Device 2's name/album both find the asset.
	dev2SourceID := asset.Origins[1].SourceID
	for _, query := range []string{
		"?source_id=" + url.QueryEscape(dev2SourceID),
		"?q=" + url.QueryEscape("Favorites"),
		"?q=" + url.QueryEscape("Backup Android"),
		"?q=" + url.QueryEscape("2025 三亚"),
	} {
		req := httptest.NewRequest(http.MethodGet, "/api/assets"+query, nil)
		rec := httptest.NewRecorder()
		desktopHandler.ServeHTTP(rec, req)
		var r struct {
			Assets []domain.Asset `json:"assets"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &r); err != nil {
			t.Fatal(err)
		}
		if len(r.Assets) != 1 || r.Assets[0].ID != resp1.AssetID {
			t.Fatalf("GET /api/assets%s expected asset %s, got %+v", query, resp1.AssetID, r.Assets)
		}
	}

	// 5. Verify GET /api/assets/{id}/copies returns both device origins even though only 1 physical copy exists.
	reqCopies := httptest.NewRequest(http.MethodGet, "/api/assets/"+resp1.AssetID+"/copies", nil)
	recCopies := httptest.NewRecorder()
	desktopHandler.ServeHTTP(recCopies, reqCopies)
	if recCopies.Code != http.StatusOK {
		t.Fatalf("copies status=%d body=%s", recCopies.Code, recCopies.Body.String())
	}
	var trace ledger.CopyTrace
	if err := json.Unmarshal(recCopies.Body.Bytes(), &trace); err != nil {
		t.Fatal(err)
	}
	if len(trace.Copies) != 1 || trace.Copies[0].OriginDir != "旅行/2025 三亚" {
		t.Fatalf("unexpected copies: %+v", trace.Copies)
	}
	if len(trace.Origins) != 2 {
		t.Fatalf("expected 2 origins in copy trace, got %+v", trace.Origins)
	}

	// 6. Verify GET /api/v1/mobile/photos includes origin_dir.
	reqMobList := httptest.NewRequest(http.MethodGet, "/api/v1/mobile/photos", nil)
	reqMobList.Header.Set("Authorization", "Bearer "+tok1)
	recMobList := httptest.NewRecorder()
	mobileHandler.ServeHTTP(recMobList, reqMobList)
	if recMobList.Code != http.StatusOK {
		t.Fatalf("mobile photos status=%d body=%s", recMobList.Code, recMobList.Body.String())
	}
	var mobList struct {
		Photos []struct {
			ID        string `json:"id"`
			OriginDir string `json:"origin_dir"`
		} `json:"photos"`
	}
	if err := json.Unmarshal(recMobList.Body.Bytes(), &mobList); err != nil {
		t.Fatal(err)
	}
	if len(mobList.Photos) != 1 || mobList.Photos[0].OriginDir != "旅行/2025 三亚" {
		t.Fatalf("expected mobile photo origin_dir '旅行/2025 三亚', got %+v", mobList.Photos)
	}
}

func TestConnectorsPreserveOriginDir(t *testing.T) {
	db, err := ledger.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	// 1. Apple Photos albumName -> origin_dir.
	if _, err := connector.IngestApplePhotosRecords(db, "Mac Photos", []connector.ApplePhotoRecord{
		{
			LocalIdentifier:  "ap-1",
			MediaType:        "image",
			CreationDate:     "2025-06-01T10:00:00Z",
			PixelWidth:       1200,
			PixelHeight:      800,
			OriginalFilename: "IMG_AP1.HEIC",
			AlbumName:        "2025 家庭旅行",
		},
	}); err != nil {
		t.Fatal(err)
	}

	// 2. Google Takeout subfolder -> origin_dir.
	takeoutDir := t.TempDir()
	albumDir := filepath.Join(takeoutDir, "Photos from 2024")
	if err := os.MkdirAll(albumDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(albumDir, "takeout.jpg"), encodeTestJPEG(t, 99, 88, 77), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := connector.ScanGoogleTakeoutDirectory(db, "Takeout 2024", takeoutDir); err != nil {
		t.Fatal(err)
	}

	// 3. S3 scan relative prefix -> origin_dir.
	s3Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/xml")
		_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?>
<ListBucketResult>
  <IsTruncated>false</IsTruncated>
  <Contents>
    <Key>family/2025/beach/sun.jpg</Key>
    <LastModified>2025-07-01T12:00:00Z</LastModified>
    <ETag>"abc123"</ETag>
    <Size>4096</Size>
  </Contents>
</ListBucketResult>`))
	}))
	defer s3Srv.Close()

	if _, err := connector.ScanS3CompatibleBucket(context.Background(), db, connector.S3ScanConfig{
		SourceName: "OSS Family",
		Endpoint:   s3Srv.URL,
		Bucket:     "photos",
		Prefix:     "family/",
		PathStyle:  true,
		HTTPClient: s3Srv.Client(),
	}); err != nil {
		t.Fatal(err)
	}

	assets, err := db.SearchAssets(ledger.AssetQuery{Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	gotByName := map[string]string{}
	for _, a := range assets {
		gotByName[a.OriginalName] = a.OriginDir
	}
	if gotByName["IMG_AP1.HEIC"] != "2025 家庭旅行" {
		t.Fatalf("apple photos origin_dir=%q", gotByName["IMG_AP1.HEIC"])
	}
	if gotByName["takeout.jpg"] != "Photos from 2024" {
		t.Fatalf("takeout origin_dir=%q", gotByName["takeout.jpg"])
	}
	if gotByName["sun.jpg"] != "2025/beach" {
		t.Fatalf("s3 origin_dir=%q", gotByName["sun.jpg"])
	}
}
