package ledger

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
)

func TestMobileOriginsPersistAndFilterLivePairs(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "test.db")
	db, err := Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if db != nil {
			db.Close()
		}
	}()
	dev, err := db.CreateMobileDevice("Phone", "", "", "", "ios", "", "test-token")
	if err != nil {
		t.Fatal(err)
	}
	phone, err := db.UpsertMobileDeviceSource(dev, filepath.Join(dir, "phone"), 65)
	if err != nil {
		t.Fatal(err)
	}
	local, err := db.UpsertSource("Library", domain.SourceLocal, filepath.Join(dir, "library"), 60)
	if err != nil {
		t.Fatal(err)
	}
	photoHash, videoHash := strings.Repeat("a", 64), strings.Repeat("b", 64)
	add := func(hash, role, name string, kind domain.MediaType) {
		t.Helper()
		_, _, _, err := db.UpsertAssetReplica(IngestItem{
			SourceID: local.ID, MediaType: kind, OriginalName: name, URI: filepath.Join(local.Location, name),
			SizeBytes: 123, SHA256: hash, PairGroup: "lp_family", PairRole: role,
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	add(photoHash, "primary", "still.jpg", domain.MediaPhoto)
	add(videoHash, "live_video", "video.mov", domain.MediaVideo)
	query := AssetQuery{MobileSourceIDs: []string{phone.ID}, CollapseLive: true, FamilyID: dev.FamilyID}
	if n, err := db.RecordMobileOrigins(dev, []string{videoHash}); err != nil || n != 1 {
		t.Fatalf("video origin: %d %v", n, err)
	}
	page, err := db.SearchAssets(query)
	if err != nil || len(page) != 1 || page[0].PrimarySHA256 != videoHash {
		t.Fatalf("video hidden by unrelated source: %+v %v", page, err)
	}
	if n, err := db.RecordMobileOrigins(dev, []string{photoHash}); err != nil || n != 1 {
		t.Fatalf("photo origin: %d %v", n, err)
	}
	db.Close()
	db, err = Open(file)
	if err != nil {
		t.Fatal(err)
	}
	page, err = db.SearchAssets(query)
	if err != nil || len(page) != 1 || page[0].PrimarySHA256 != photoHash || page[0].LiveVideoID == "" {
		t.Fatalf("live pair: %+v %v", page, err)
	}
	query.FamilyID = "another_family"
	if n, err := db.CountAssets(query); err != nil || n != 0 {
		t.Fatalf("wrong family: %d %v", n, err)
	}
}
