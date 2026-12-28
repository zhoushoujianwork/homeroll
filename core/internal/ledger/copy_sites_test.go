package ledger

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
)

func TestExactCopySites(t *testing.T) {
	db := testPhotoDB(t, ":memory:")
	a := photoSource(t, db, domain.SourceLocal, "/private")
	b := photoSource(t, db, domain.SourceLocal, "/private/foo")
	c := photoSource(t, db, domain.SourceS3OSS, "s3://archive")
	mobile := photoSource(t, db, domain.SourceLocal, "/private/HomeRoll Mobile Inbox/phone")
	item := IngestItem{SourceID: a, OriginalName: "test.jpg", URI: "/private/foo/test.jpg", SHA256: "one", MediaType: domain.MediaPhoto, SizeBytes: 101, QualityScore: 90, BurstID: "burst", CaptureTime: time.Now(), Category: domain.CategoryFamily}
	id := putPhoto(t, db, item)
	item.SourceID = b
	item.QualityScore = 50
	putPhoto(t, db, item)
	if err := db.RecordAssetOrigin(id, mobile, "old", "test.jpg"); err != nil {
		t.Fatal(err)
	}
	archive := func(kind domain.SourceKind, path, sha string, compressed bool) {
		t.Helper()
		if err := db.UpsertArchivedRecord(domain.ArchivedRecord{AssetID: id, PrimarySHA256: sha, TargetKind: kind, TargetLocation: path, DestAbsPath: path, Compressed: compressed}); err != nil {
			t.Fatal(err)
		}
	}
	archive(domain.SourceLocal, "/private/compressed.jpg", "one", true)
	archive(domain.SourceLocal, "/private/stale.jpg", "other", false)
	check := func(n int) []domain.CopySite {
		t.Helper()
		assets, err := db.SearchAssets(AssetQuery{Query: "test.jpg", SourceID: a})
		if err != nil || len(assets) != 1 {
			t.Fatalf("search: %v, %v", assets, err)
		}
		sites := assets[0].CopyLocations
		if len(sites) != n {
			t.Fatalf("want %d sites, got %+v", n, sites)
		}
		if n == 0 {
			data, _ := json.Marshal(assets[0])
			if strings.Contains(string(data), "copy_locations") {
				t.Fatal("single copy field must be omitted")
			}
		} else {
			data, _ := json.Marshal(sites)
			if strings.Contains(string(data), "private") || strings.Contains(string(data), "test.jpg") {
				t.Fatal("site summary contains path")
			}
		}
		return sites
	}
	check(0)
	item.SourceID = c
	item.URI = "s3://archive/test.jpg"
	_, rid, _, err := db.UpsertAssetReplica(item)
	if err != nil {
		t.Fatal(err)
	}
	archive(domain.SourceS3OSS, item.URI, "one", false)
	sites := check(2)
	if sites[0].SourceKind != domain.SourceLocal || sites[1].SourceKind != domain.SourceS3OSS || sites[1].Archive {
		t.Fatal(sites)
	}
	if _, err := db.MarkReplicaTrashed(domain.Replica{ID: rid, AssetID: id, URI: item.URI}, "/trash", "test"); err != nil {
		t.Fatal(err)
	}
	check(0)
	item.SourceID = mobile
	item.URI = "/private/HomeRoll Mobile Inbox/phone/test.jpg"
	putPhoto(t, db, item)
	archive(domain.SourceLocal, "/private/archive.jpg", "one", false)
	sites = check(3)
	if !sites[1].IsMobile || !sites[2].Archive || sites[2].SourceKind != domain.SourceLocal {
		t.Fatal(sites)
	}
	item.SHA256 = "two"
	item.URI = "/private/HomeRoll Mobile Inbox/phone/burst.jpg"
	item.OriginalName = "burst.jpg"
	putPhoto(t, db, item)
	stacks, err := db.ListBurstStacks(8, 14)
	if err != nil || len(stacks) != 1 || len(stacks[0].Assets) != 2 {
		t.Fatalf("stacks: %+v, %v", stacks, err)
	}
	for _, asset := range stacks[0].Assets {
		if (asset.ID == id && len(asset.CopyLocations) != 3) || (asset.ID != id && len(asset.CopyLocations) != 0) {
			t.Fatalf("burst frame %s: %+v", asset.ID, asset.CopyLocations)
		}
	}
}
