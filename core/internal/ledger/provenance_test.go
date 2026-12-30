package ledger_test

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
)

func TestNormalizeOriginDir(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{name: "empty", raw: "", want: ""},
		{name: "whitespace", raw: "   \t\n ", want: ""},
		{name: "dot", raw: ".", want: ""},
		{name: "dotdot", raw: "..", want: ""},
		{name: "slashes_only", raw: "///\\\\", want: ""},
		{name: "windows_backslashes", raw: `DCIM\100APPLE\Trips`, want: "DCIM/100APPLE/Trips"},
		{name: "traversal_stripping", raw: "/../../DCIM/./2025/../夏威夷/", want: "DCIM/2025/夏威夷"},
		{name: "chinese_folders", raw: "  /家庭相册/2025 暑假/三亚海滩/  ", want: "家庭相册/2025 暑假/三亚海滩"},
		{name: "leading_trailing_slashes", raw: "///Trips/Japan///", want: "Trips/Japan"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ledger.NormalizeOriginDir(tc.raw)
			if got != tc.want {
				t.Fatalf("NormalizeOriginDir(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}

	// Verify >512 bytes Chinese string is truncated safely on valid UTF-8 rune boundaries.
	longChinese := strings.Repeat("相册/", 100) // each "相册/" is 7 bytes -> 700 bytes
	gotLong := ledger.NormalizeOriginDir(longChinese)
	if len(gotLong) > 512 {
		t.Fatalf("expected length <= 512 bytes, got %d", len(gotLong))
	}
	if !utf8.ValidString(gotLong) {
		t.Fatalf("expected valid UTF-8 after truncation, got %q", gotLong)
	}
	if strings.HasSuffix(gotLong, "/") {
		t.Fatalf("expected no trailing slash after truncation, got %q", gotLong)
	}
}

func TestProvenanceFallbackPreExistingLedger(t *testing.T) {
	db, err := ledger.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	// 1. Pre-existing local replica with empty origin_dir -> derives relative dir.
	localRoot := filepath.Join(t.TempDir(), "PhotosRoot")
	localSrc, err := db.UpsertSource("Mac Mini 相册", domain.SourceLocal, localRoot, 60)
	if err != nil {
		t.Fatal(err)
	}
	localURI := filepath.Join(localRoot, "2025", "京都赏樱", "IMG_001.jpg")
	localAssetID, _, _, err := db.UpsertAssetReplica(ledger.IngestItem{
		SourceID:     localSrc.ID,
		URI:          localURI,
		OriginalName: "IMG_001.jpg",
		SizeBytes:    100,
		SHA256:       strings.Repeat("a", 64),
		MediaType:    domain.MediaPhoto,
		DateSource:   domain.DateSourceMTime,
		Category:     domain.CategoryFamily,
	})
	if err != nil {
		t.Fatal(err)
	}

	// 2. Pre-existing S3 replica with empty origin_dir -> derives relative prefix dir.
	s3Src, err := db.UpsertSource("Aliyun OSS", domain.SourceS3OSS, "s3://family-bucket/archive/", 50)
	if err != nil {
		t.Fatal(err)
	}
	s3AssetID, _, _, err := db.UpsertAssetReplica(ledger.IngestItem{
		SourceID:     s3Src.ID,
		URI:          "s3://family-bucket/archive/2024/winter/snow.jpg",
		OriginalName: "snow.jpg",
		SizeBytes:    200,
		SHA256:       strings.Repeat("b", 64),
		MediaType:    domain.MediaPhoto,
		DateSource:   domain.DateSourceMTime,
		Category:     domain.CategoryFamily,
	})
	if err != nil {
		t.Fatal(err)
	}

	// 3. Pre-existing mobile inbox replica with empty origin_dir -> MUST NOT derive YYYY-MM.
	mobDev, err := db.CreateMobileDevice("Mika iPhone", "iPhone 15 Pro", "iPhone16,1", "iOS 18", "ios", "1.0", "tok-fallback-1")
	if err != nil {
		t.Fatal(err)
	}
	mobRoot := filepath.Join(t.TempDir(), "HomeRoll Mobile Inbox", "Mika iPhone")
	mobSrc, err := db.UpsertMobileDeviceSource(mobDev, mobRoot, 65)
	if err != nil {
		t.Fatal(err)
	}
	mobURI := filepath.Join(mobRoot, "2026-04", "IMG_9999.HEIC")
	mobAssetID, _, _, err := db.UpsertAssetReplica(ledger.IngestItem{
		SourceID:     mobSrc.ID,
		URI:          mobURI,
		OriginalName: "IMG_9999.HEIC",
		SizeBytes:    300,
		SHA256:       strings.Repeat("c", 64),
		MediaType:    domain.MediaPhoto,
		DateSource:   domain.DateSourceMTime,
		Category:     domain.CategoryFamily,
	})
	if err != nil {
		t.Fatal(err)
	}

	prov, err := db.GetProvenanceForAssets([]string{localAssetID, s3AssetID, mobAssetID})
	if err != nil {
		t.Fatal(err)
	}

	if got := prov[localAssetID]; len(got) != 1 || got[0].OriginDir != "2025/京都赏樱" || got[0].IsMobile {
		t.Fatalf("unexpected local fallback provenance: %+v", got)
	}
	if got := prov[s3AssetID]; len(got) != 1 || got[0].OriginDir != "2024/winter" || got[0].SourceKind != domain.SourceS3OSS {
		t.Fatalf("unexpected s3 fallback provenance: %+v", got)
	}
	if got := prov[mobAssetID]; len(got) != 1 || got[0].OriginDir != "" || !got[0].IsMobile || got[0].DeviceName != "Mika iPhone" || got[0].DeviceModel != "iPhone 15 Pro" {
		t.Fatalf("mobile inbox must not derive synthetic YYYY-MM folder: %+v", got)
	}

	// CopyLocations must also respect the same fallback rules.
	localTrace, err := db.CopyLocations(context.Background(), localAssetID)
	if err != nil {
		t.Fatal(err)
	}
	if len(localTrace.Copies) != 1 || localTrace.Copies[0].OriginDir != "2025/京都赏樱" || localTrace.Copies[0].SourceKind != domain.SourceLocal {
		t.Fatalf("unexpected local copy trace: %+v", localTrace)
	}
	mobTrace, err := db.CopyLocations(context.Background(), mobAssetID)
	if err != nil {
		t.Fatal(err)
	}
	if len(mobTrace.Copies) != 1 || mobTrace.Copies[0].OriginDir != "" {
		t.Fatalf("mobile copy trace must not derive YYYY-MM: %+v", mobTrace)
	}
}

func TestProvenanceMultiDeviceDeduplicationAndFiltering(t *testing.T) {
	db, err := ledger.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	dev1, err := db.CreateMobileDevice("Alice Phone", "iPhone 16 Pro", "iPhone17,1", "iOS 18", "ios", "1.0", "tok-dev-1")
	if err != nil {
		t.Fatal(err)
	}
	dev2, err := db.CreateMobileDevice("Bob Phone", "Pixel 9", "tokay", "Android 15", "android", "1.0", "tok-dev-2")
	if err != nil {
		t.Fatal(err)
	}
	src1, err := db.UpsertMobileDeviceSource(dev1, filepath.Join(t.TempDir(), "Alice"), 65)
	if err != nil {
		t.Fatal(err)
	}
	src2, err := db.UpsertMobileDeviceSource(dev2, filepath.Join(t.TempDir(), "Bob"), 65)
	if err != nil {
		t.Fatal(err)
	}

	// Ingest initially from Device 1 with empty origin_dir, then record richer origin_dir for Device 1 and Device 2.
	assetID, _, _, err := db.UpsertAssetReplica(ledger.IngestItem{
		SourceID:     src1.ID,
		URI:          filepath.Join(src1.Location, "2026-04", "IMG_100.JPG"),
		OriginalName: "IMG_100.JPG",
		SizeBytes:    512,
		SHA256:       strings.Repeat("d", 64),
		MediaType:    domain.MediaPhoto,
		DateSource:   domain.DateSourceMTime,
		Category:     domain.CategoryFamily,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.RecordAssetOrigin(assetID, src2.ID, `DCIM\Camera\Vacation`, "PXL_100.jpg"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		changed bool
	}{{"PXL_100.jpg", false}, {"", false}, {"PXL_200.jpg", true}, {"PXL_100.jpg", true}} {
		if changed, err := db.RecordAssetOriginChange(assetID, src2.ID, "DCIM/Camera/Vacation", tc.name); err != nil || changed != tc.changed {
			t.Fatalf("origin update %q: changed=%v err=%v", tc.name, changed, err)
		}
	}
	if err := db.RecordAssetOrigin(assetID, src1.ID, "Recents/SpringTrip", "IMG_100.JPG"); err != nil {
		t.Fatal(err)
	}

	assets, err := db.SearchAssets(ledger.AssetQuery{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(assets) != 1 {
		t.Fatalf("expected 1 asset, got %d", len(assets))
	}
	a := assets[0]
	// Canonical source (src1) must appear first with its non-empty origin_dir, and redundant empty dir for src1 must be dropped.
	if len(a.Origins) != 2 {
		t.Fatalf("expected 2 deduplicated origins, got %+v", a.Origins)
	}
	if a.SourceID != src1.ID || a.OriginDir != "Recents/SpringTrip" {
		t.Fatalf("expected canonical src1 first with Recents/SpringTrip, got source_id=%q origin_dir=%q origins=%+v", a.SourceID, a.OriginDir, a.Origins)
	}
	if a.Origins[1].SourceID != src2.ID || a.Origins[1].OriginDir != "DCIM/Camera/Vacation" || a.Origins[1].DeviceModel != "Pixel 9" {
		t.Fatalf("unexpected second origin: %+v", a.Origins[1])
	}

	// Filtering by second device's source_id must find the asset via asset_origins.
	bySrc2, err := db.SearchAssets(ledger.AssetQuery{SourceID: src2.ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(bySrc2) != 1 || bySrc2[0].ID != assetID {
		t.Fatalf("expected source_id=%s to match via asset_origins, got %+v", src2.ID, bySrc2)
	}

	// Query matching second device's source name or origin_dir must find the asset.
	for _, q := range []string{"Bob Phone", "Vacation", "SpringTrip", "Alice"} {
		found, err := db.SearchAssets(ledger.AssetQuery{Query: q})
		if err != nil {
			t.Fatal(err)
		}
		if len(found) != 1 || found[0].ID != assetID {
			t.Fatalf("expected query %q to match asset, got %d results", q, len(found))
		}
	}
}

func TestProvenanceBatchChunking(t *testing.T) {
	db, err := ledger.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	src, err := db.UpsertSource("Big Drive", domain.SourceLocal, "/tmp/big", 60)
	if err != nil {
		t.Fatal(err)
	}
	const count = 520
	ids := make([]string, 0, count)
	err = db.WithIngestBatch(func(ingest ledger.IngestFunc) error {
		for i := 0; i < count; i++ {
			id, _, _, iErr := ingest(ledger.IngestItem{
				SourceID:     src.ID,
				URI:          fmt.Sprintf("/tmp/big/batch_%02d/img_%04d.jpg", i%10, i),
				OriginDir:    fmt.Sprintf("batch_%02d", i%10),
				OriginalName: fmt.Sprintf("img_%04d.jpg", i),
				SizeBytes:    100,
				SHA256:       fmt.Sprintf("%064x", i+1),
				MediaType:    domain.MediaPhoto,
				DateSource:   domain.DateSourceMTime,
				Category:     domain.CategoryFamily,
			})
			if iErr != nil {
				return iErr
			}
			ids = append(ids, id)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	prov, err := db.GetProvenanceForAssets(ids)
	if err != nil {
		t.Fatal(err)
	}
	if len(prov) != count {
		t.Fatalf("expected provenance for %d assets, got %d", count, len(prov))
	}
	if prov[ids[519]][0].OriginDir != "batch_09" {
		t.Fatalf("unexpected origin_dir for chunked item: %+v", prov[ids[519]])
	}
}

func TestLegacyMobileSourceSkipsSyntheticInboxMonthAndBurstHydratesProvenance(t *testing.T) {
	db, err := ledger.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	// Legacy mobile source with empty config_json ("{}")
	legacyMob, err := db.UpsertSource("手机直传 · iPhone", domain.SourceLocal, "/Users/test/Pictures/HomeRoll Mobile Inbox/iPhone", 65)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	id1, _, _, err := db.UpsertAssetReplica(ledger.IngestItem{
		SourceID:     legacyMob.ID,
		URI:          "/Users/test/Pictures/HomeRoll Mobile Inbox/iPhone/2026-12/IMG_0001.JPG",
		OriginalName: "IMG_0001.JPG",
		SizeBytes:    2048,
		SHA256:       strings.Repeat("1", 64),
		MediaType:    domain.MediaPhoto,
		CaptureTime:  now,
		DateSource:   domain.DateSourceEXIF,
		DateReliable: true,
		BurstID:      "burst_legacy_mob",
		Category:     domain.CategoryFamily,
		QualityScore: 80,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, err = db.UpsertAssetReplica(ledger.IngestItem{
		SourceID:     legacyMob.ID,
		URI:          "/Users/test/Pictures/HomeRoll Mobile Inbox/iPhone/2026-12/IMG_0002.JPG",
		OriginalName: "IMG_0002.JPG",
		SizeBytes:    2048,
		SHA256:       strings.Repeat("2", 64),
		MediaType:    domain.MediaPhoto,
		CaptureTime:  now.Add(time.Second),
		DateSource:   domain.DateSourceEXIF,
		DateReliable: true,
		BurstID:      "burst_legacy_mob",
		Category:     domain.CategoryFamily,
		QualityScore: 80,
	})
	if err != nil {
		t.Fatal(err)
	}

	prov, err := db.GetProvenanceForAssets([]string{id1})
	if err != nil {
		t.Fatal(err)
	}
	if len(prov[id1]) != 1 {
		t.Fatalf("expected 1 origin, got %+v", prov[id1])
	}
	if !prov[id1][0].IsMobile {
		t.Fatalf("expected legacy mobile source to be flagged is_mobile=true, got %+v", prov[id1][0])
	}
	if prov[id1][0].OriginDir != "" {
		t.Fatalf("expected legacy mobile source to skip synthetic 2026-12 inbox folder, got %q", prov[id1][0].OriginDir)
	}

	stacks, err := db.ListBurstStacks(8, 14)
	if err != nil {
		t.Fatal(err)
	}
	if len(stacks) != 1 || len(stacks[0].Assets) != 2 {
		t.Fatalf("expected 1 burst stack with 2 assets, got %+v", stacks)
	}
	for _, a := range stacks[0].Assets {
		if a.SourceID != legacyMob.ID || a.SourceName != "手机直传 · iPhone" || len(a.Origins) != 1 {
			t.Fatalf("expected burst asset to have hydrated provenance, got %+v", a)
		}
	}
}
