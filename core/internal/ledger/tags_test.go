package ledger_test

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
)

func TestTagGroupFor(t *testing.T) {
	cases := map[string]string{
		"证件":     "document",
		"票据账单":   "document",
		"聊天截图":   "document",
		"文档白板":   "document",
		"快递物流":   "document",
		"人像":     "scene",
		"美食":     "scene",
		"风景":     "scene",
		"宠物动物":   "scene",
		"交通出行":   "scene",
		"花草自然":   "scene",
		"建筑城市":   "scene",
		"运动休闲":   "scene",
		"截图":     "media",
		"视频":     "media",
		"RAW 原片": "media",
		"全景":     "media",
		"毕业旅行":   "custom",
	}
	for tag, want := range cases {
		if got := ledger.TagGroupFor(tag); got != want {
			t.Errorf("TagGroupFor(%q) = %q, want %q", tag, got, want)
		}
	}
}

func TestTagsOCRSummariesAndSearch(t *testing.T) {
	tmp := t.TempDir()
	db, err := ledger.Open(filepath.Join(tmp, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	localSrc, err := db.UpsertSource("Local", domain.SourceLocal, tmp, 60)
	if err != nil {
		t.Fatal(err)
	}
	appleSrc, err := db.UpsertSource("Apple", domain.SourceApplePhotos, "apple-photos://system-library", 80)
	if err != nil {
		t.Fatal(err)
	}

	t1 := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 4, 15, 12, 0, 0, 0, time.UTC)
	t3 := time.Date(2026, 5, 2, 8, 30, 0, 0, time.UTC)

	idAsset, idRep, _, err := db.UpsertAssetReplica(ledger.IngestItem{
		SourceID:     localSrc.ID,
		URI:          filepath.Join(tmp, "docs", "护照首页.jpg"),
		OriginalName: "护照首页.jpg",
		SizeBytes:    2048,
		SHA256:       "sha_passport_1",
		MediaType:    domain.MediaPhoto,
		CaptureTime:  t1,
		DateSource:   domain.DateSourceEXIF,
		DateReliable: true,
		Category:     domain.CategoryFamily,
		QualityScore: 80,
	})
	if err != nil {
		t.Fatal(err)
	}

	ssAsset, _, _, err := db.UpsertAssetReplica(ledger.IngestItem{
		SourceID:     localSrc.ID,
		URI:          filepath.Join(tmp, "Screenshot_20260415_发票.png"),
		OriginalName: "Screenshot_20260415_发票.png",
		SizeBytes:    4096,
		SHA256:       "sha_invoice_2",
		MediaType:    domain.MediaPhoto,
		CaptureTime:  t2,
		DateSource:   domain.DateSourceFilename,
		DateReliable: true,
		Category:     domain.CategoryScreenshot,
		QualityScore: 70,
	})
	if err != nil {
		t.Fatal(err)
	}

	appleAsset, _, _, err := db.UpsertAssetReplica(ledger.IngestItem{
		SourceID:     appleSrc.ID,
		URI:          "apple-photos://UUID-1234",
		OriginalName: "IMG_9999.HEIC",
		SizeBytes:    8192,
		SHA256:       "sha_apple_3",
		MediaType:    domain.MediaPhoto,
		CaptureTime:  t3,
		DateSource:   domain.DateSourceEXIF,
		DateReliable: true,
		Category:     domain.CategoryFamily,
		QualityScore: 90,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Verify automatic rule tagging on ingest
	tagMap, err := db.GetTagsForAssets([]string{idAsset, ssAsset, appleAsset})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(tagMap[idAsset], []string{"证件"}) {
		t.Fatalf("expected auto rule tag [证件] on passport, got %v", tagMap[idAsset])
	}
	if !reflect.DeepEqual(tagMap[ssAsset], []string{"截图", "票据账单"}) {
		t.Fatalf("expected auto rule tags [截图 票据账单], got %v", tagMap[ssAsset])
	}
	if len(tagMap[appleAsset]) != 0 {
		t.Fatalf("expected no auto rule tags on plain apple photo, got %v", tagMap[appleAsset])
	}

	// SetAssetTags add/remove normalization
	curTags, err := db.SetAssetTags(idAsset, []string{" 重要 ", "人像", "", "人像"}, nil, "user", 1.0)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(curTags, []string{"人像", "证件", "重要"}) {
		t.Fatalf("unexpected tags after add: %v", curTags)
	}
	curTags, err = db.SetAssetTags(idAsset, nil, []string{"重要"}, "user", 1.0)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(curTags, []string{"人像", "证件"}) {
		t.Fatalf("unexpected tags after remove: %v", curTags)
	}

	// SetAssetOCRSnippet with >400 rune truncation
	longOCR := "中华人民共和国护照 PASSPORT G12345678 " + strings.Repeat("甲", 420)
	if err := db.SetAssetOCRSnippet(idAsset, longOCR); err != nil {
		t.Fatal(err)
	}
	if err := db.SetAssetOCRSnippet(ssAsset, "电子普通发票 金额 388.50 元 星巴克咖啡"); err != nil {
		t.Fatal(err)
	}

	// Verify SearchAssets by OCR substring (case-insensitive)
	found, err := db.SearchAssets(ledger.AssetQuery{Query: "g12345678"})
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 1 || found[0].ID != idAsset {
		t.Fatalf("expected OCR search to match passport asset, got %+v", found)
	}
	if len([]rune(found[0].OCRSnippet)) != 400 {
		t.Fatalf("expected OCR snippet truncated to 400 runes, got %d", len([]rune(found[0].OCRSnippet)))
	}
	if !reflect.DeepEqual(found[0].Tags, []string{"人像", "证件"}) {
		t.Fatalf("expected attached tags on SearchAssets result, got %v", found[0].Tags)
	}

	// Verify SearchAssets by tag + excludeClutter
	byTag, err := db.SearchAssets(ledger.AssetQuery{Tag: "票据账单"})
	if err != nil {
		t.Fatal(err)
	}
	if len(byTag) != 1 || byTag[0].ID != ssAsset {
		t.Fatalf("expected exact tag filter to return screenshot invoice, got %+v", byTag)
	}
	noClutter, err := db.SearchAssets(ledger.AssetQuery{Tag: "票据账单", ExcludeClutter: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(noClutter) != 0 {
		t.Fatalf("expected ExcludeClutter=true to filter screenshot asset, got %d", len(noClutter))
	}

	// Verify ListAssetsFiltered also attaches Tags & OCRSnippet
	allAssets, err := db.ListAssetsFiltered("", "", 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(allAssets) != 3 {
		t.Fatalf("expected 3 assets, got %d", len(allAssets))
	}

	// Verify ListTagSummaries (excludeClutter=false vs true)
	summaries, totalTagged, untaggedLocal, err := db.ListTagSummaries(false)
	if err != nil {
		t.Fatal(err)
	}
	if totalTagged != 2 {
		t.Fatalf("expected totalTagged=2, got %d", totalTagged)
	}
	// Both local photos already have non-empty ocr_text, while appleAsset has apple-photos:// URI
	if untaggedLocal != 0 {
		t.Fatalf("expected untaggedLocal=0 after OCR set on both local photos, got %d", untaggedLocal)
	}
	var foundIDSummary *domain.TagSummary
	for i := range summaries {
		if summaries[i].Tag == "证件" {
			foundIDSummary = &summaries[i]
		}
	}
	if foundIDSummary == nil || foundIDSummary.Group != "document" || foundIDSummary.Count != 1 || foundIDSummary.CoverReplicaID != idRep {
		t.Fatalf("unexpected 证件 tag summary: %+v", foundIDSummary)
	}

	// Add a brand-new local untagged photo and verify ListLocalPhotosForVision
	newLocalAsset, _, _, err := db.UpsertAssetReplica(ledger.IngestItem{
		SourceID:     localSrc.ID,
		URI:          filepath.Join(tmp, "IMG_dinner.jpg"),
		OriginalName: "IMG_dinner.jpg",
		SizeBytes:    5000,
		SHA256:       "sha_dinner_4",
		MediaType:    domain.MediaPhoto,
		CaptureTime:  t3,
		DateSource:   domain.DateSourceEXIF,
		DateReliable: true,
		Category:     domain.CategoryFamily,
		QualityScore: 85,
	})
	if err != nil {
		t.Fatal(err)
	}

	_, _, untaggedLocal, err = db.ListTagSummaries(false)
	if err != nil {
		t.Fatal(err)
	}
	if untaggedLocal != 1 {
		t.Fatalf("expected untaggedLocal=1 for new local photo, got %d", untaggedLocal)
	}

	visionItems, err := db.ListLocalPhotosForVision(10, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(visionItems) != 1 || visionItems[0].AssetID != newLocalAsset {
		t.Fatalf("expected only newLocalAsset for vision, got %+v", visionItems)
	}

	reprocessItems, err := db.ListLocalPhotosForVision(10, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(reprocessItems) != 3 {
		t.Fatalf("expected 3 local photos when reprocess=true (excluding apple-photos://), got %d", len(reprocessItems))
	}

	// Mark vision tag and verify untaggedLocal drops to 0
	if err := db.AddVisionTags(newLocalAsset, []string{"美食"}, 0.92); err != nil {
		t.Fatal(err)
	}
	visionItemsAfter, err := db.ListLocalPhotosForVision(10, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(visionItemsAfter) != 0 {
		t.Fatalf("expected 0 remaining vision items after AddVisionTags, got %+v", visionItemsAfter)
	}
}

func TestVisionEmptyResultsAndReviewProvenance(t *testing.T) {
	db, err := ledger.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	dir := t.TempDir()
	src, err := db.UpsertSource("local", domain.SourceLocal, dir, 60)
	if err != nil {
		t.Fatal(err)
	}
	item := ledger.IngestItem{SourceID: src.ID, URI: filepath.Join(dir, "test.jpg"), MediaType: domain.MediaPhoto, Category: domain.CategoryFamily, SizeBytes: 20, SHA256: "photo"}
	id, _, _, err := db.UpsertAssetReplica(item)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.SetAssetTags(id, []string{"人像"}, nil, "user", 1); err != nil {
		t.Fatal(err)
	}
	c, err := db.PhotoCandidates(t.Context(), []string{id}, 1)
	if err != nil || len(c) != 1 {
		t.Fatal(err, c)
	}
	n, err := db.ApplyReviewedTags(t.Context(), []ledger.ReviewedTags{{PhotoCandidate: c[0], Tags: []string{"人像", "多人"}}})
	if err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if todo, err := db.ListLocalPhotosForVision(1, false); err != nil || len(todo) != 1 {
		t.Fatalf("confirmed tags must not skip OCR: %+v %v", todo, err)
	}
	if err := db.MarkVisionIndexed(id); err != nil {
		t.Fatal(err)
	}
	if todo, err := db.ListLocalPhotosForVision(1, false); err != nil || len(todo) != 0 {
		t.Fatalf("repeat after empty analysis: %+v %v", todo, err)
	}
	if todo, err := db.ListLocalPhotosForVision(1, true); err != nil || len(todo) != 1 {
		t.Fatal(todo, err)
	}
	if _, _, todo, err := db.ListTagSummaries(false); err != nil || todo != 0 {
		t.Fatal(todo, err)
	}
}

func TestBatchCanonicalOnFreshDuplicateAndChangedContent(t *testing.T) {
	db, err := ledger.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	dir := t.TempDir()
	src, err := db.UpsertSource("camera", domain.SourceLocal, dir, 60)
	if err != nil {
		t.Fatal(err)
	}
	item := ledger.IngestItem{SourceID: src.ID, URI: filepath.Join(dir, "p.jpg"), MediaType: domain.MediaPhoto, Category: domain.CategoryFamily, SizeBytes: 20, SHA256: "one", QualityScore: 45}
	ingest := func() string {
		t.Helper()
		var rep string
		err := db.WithIngestBatch(func(add ledger.IngestFunc) error {
			var err error
			_, rep, _, err = add(item)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return rep
	}
	first := ingest()
	if again := ingest(); again != first {
		t.Fatal("URI changed replica")
	}
	item.URI = filepath.Join(dir, "duplicate.jpg")
	item.QualityScore = 90
	best := ingest()
	if list, err := db.ListDuplicateClusters(); err != nil || len(list) != 1 || list[0].CanonicalID != best {
		t.Fatal(list, err)
	}
	item.URI = filepath.Join(dir, "p.jpg")
	item.SHA256 = "two"
	if changed := ingest(); changed != first {
		t.Fatal("replacement lost replica ID")
	}
	list, err := db.ListAssetsFiltered("", "", 10)
	if err != nil || len(list) != 2 {
		t.Fatal(list, err)
	}
	for _, a := range list {
		if a.CanonicalReplicaID != map[string]string{"one": best, "two": first}[a.PrimarySHA256] {
			t.Fatal("invalid master", a)
		}
	}
}

func TestBatchUpdateAssetTagsAndCategory(t *testing.T) {
	db, err := ledger.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	dir := t.TempDir()
	src, err := db.UpsertSource("Local", domain.SourceLocal, dir, 60)
	if err != nil {
		t.Fatal(err)
	}
	aid1, _, _, err := db.UpsertAssetReplica(ledger.IngestItem{
		SourceID:     src.ID,
		URI:          filepath.Join(dir, "a1.jpg"),
		OriginalName: "a1.jpg",
		SizeBytes:    100,
		SHA256:       "sha_batch_1",
		MediaType:    domain.MediaPhoto,
		DateSource:   domain.DateSourceMTime,
		Category:     domain.CategoryFamily,
	})
	if err != nil {
		t.Fatal(err)
	}
	aid2, _, _, err := db.UpsertAssetReplica(ledger.IngestItem{
		SourceID:     src.ID,
		URI:          filepath.Join(dir, "a2.jpg"),
		OriginalName: "a2.jpg",
		SizeBytes:    200,
		SHA256:       "sha_batch_2",
		MediaType:    domain.MediaPhoto,
		DateSource:   domain.DateSourceMTime,
		Category:     domain.CategoryUnclassified,
	})
	if err != nil {
		t.Fatal(err)
	}

	// BatchUpdateAssetTags dedupes IDs, ignores blanks & unknown IDs, normalizes tags & source.
	updated, err := db.BatchUpdateAssetTags([]string{aid1, aid2, aid1, " ", "ast_unknown"}, []string{" 待清理 ", "收藏", "收藏", ""}, nil, "")
	if err != nil {
		t.Fatalf("BatchUpdateAssetTags add: %v", err)
	}
	if updated != 2 {
		t.Fatalf("expected 2 updated assets, got %d", updated)
	}
	tagMap, err := db.GetTagsForAssets([]string{aid1, aid2})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(tagMap[aid1], []string{"待清理", "收藏"}) || !reflect.DeepEqual(tagMap[aid2], []string{"待清理", "收藏"}) {
		t.Fatalf("unexpected tags after batch add: %+v", tagMap)
	}

	// Batch remove tag
	updated, err = db.BatchUpdateAssetTags([]string{aid1}, nil, []string{"收藏"}, "user")
	if err != nil {
		t.Fatalf("BatchUpdateAssetTags remove: %v", err)
	}
	if updated != 1 {
		t.Fatalf("expected 1 updated asset, got %d", updated)
	}
	tagMap, _ = db.GetTagsForAssets([]string{aid1, aid2})
	if !reflect.DeepEqual(tagMap[aid1], []string{"待清理"}) || !reflect.DeepEqual(tagMap[aid2], []string{"待清理", "收藏"}) {
		t.Fatalf("unexpected tags after batch remove: %+v", tagMap)
	}

	// BatchSetAssetCategory rejects invalid categories
	if _, err := db.BatchSetAssetCategory([]string{aid1}, domain.AssetCategory("invalid")); err == nil {
		t.Fatalf("expected error for invalid category")
	}
	updated, err = db.BatchSetAssetCategory([]string{aid1, aid2, aid1, "", "ast_unknown"}, domain.CategoryScreenshot)
	if err != nil {
		t.Fatalf("BatchSetAssetCategory: %v", err)
	}
	if updated != 2 {
		t.Fatalf("expected 2 updated rows, got %d", updated)
	}
	meta, err := db.GetAssetTriageMeta([]string{aid1, aid2})
	if err != nil {
		t.Fatal(err)
	}
	if meta[aid1].Category != domain.CategoryScreenshot || meta[aid2].Category != domain.CategoryScreenshot {
		t.Fatalf("unexpected categories after batch update: %+v", meta)
	}
}
