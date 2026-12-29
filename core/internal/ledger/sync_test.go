package ledger_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/zhoushoujianwork/rollmori/core/internal/connector"
	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
)

func TestFamilyMembersAndCrossDeviceBYOSSnapshotMerge(t *testing.T) {
	tmp := t.TempDir()

	// Device A: Dad's Mac
	dbDad, err := ledger.Open(filepath.Join(tmp, "dad.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer dbDad.Close()

	dadPhotos := filepath.Join(tmp, "dad_photos")
	_ = os.MkdirAll(dadPhotos, 0o755)
	shared := []byte("shared-baby-birthday-photo-2025")
	_ = os.WriteFile(filepath.Join(dadPhotos, "IMG_20250412_100000.HEIC"), shared, 0o644)
	_ = os.WriteFile(filepath.Join(dadPhotos, "IMG_20250413_dad_only.HEIC"), []byte("dad-unique-photo"), 0o644)

	if _, err := connector.ScanLocalDirectory(dbDad, "Dad Mac", domain.SourceLocal, dadPhotos); err != nil {
		t.Fatal(err)
	}

	// Device B: Mom's Windows PC
	dbMom, err := ledger.Open(filepath.Join(tmp, "mom.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer dbMom.Close()

	if _, err := dbMom.AddMember("妈妈", "member"); err != nil {
		t.Fatal(err)
	}
	momPhotos := filepath.Join(tmp, "mom_yike")
	_ = os.MkdirAll(momPhotos, 0o755)
	_ = os.WriteFile(filepath.Join(momPhotos, "yike_birthday.jpg"), shared, 0o644)
	_ = os.WriteFile(filepath.Join(momPhotos, "IMG_20250414_mom_only.jpg"), []byte("mom-unique-photo"), 0o644)

	if _, err := connector.ScanLocalDirectory(dbMom, "Mom YiKe", domain.SourceYiKeImport, momPhotos); err != nil {
		t.Fatal(err)
	}

	// Export BYOS snapshot from Mom's PC and merge into Dad's Mac
	snapFile := filepath.Join(tmp, "byos_bucket", "mom-win-snapshot.json")
	if _, err := dbMom.ExportSnapshotToFile("mom-windows-pc", snapFile); err != nil {
		t.Fatalf("export snapshot: %v", err)
	}

	merge1, err := dbDad.ImportSnapshotFromFile(snapFile)
	if err != nil {
		t.Fatalf("import snapshot: %v", err)
	}
	if merge1.CrossDeviceDupes != 1 || merge1.NewFamilyAssets != 1 {
		t.Fatalf("expected 1 cross-device dupe + 1 new family asset, got %+v", merge1)
	}

	sum, err := dbDad.Summary()
	if err != nil {
		t.Fatal(err)
	}
	if sum.MembersCount != 2 || sum.AssetsCount != 3 || sum.ReplicasCount != 4 || sum.DuplicateGroups != 1 {
		t.Fatalf("unexpected merged family summary: members=%d assets=%d replicas=%d dupes=%d",
			sum.MembersCount, sum.AssetsCount, sum.ReplicasCount, sum.DuplicateGroups)
	}

	if sum.LocalDuplicateGroups != 0 || sum.ReclaimableByte != 0 {
		t.Fatal("a copy on a different device must not count toward local cleanup")
	}

	// Second import of same snapshot must be 100% idempotent
	if _, err := dbDad.ImportSnapshotFromFile(snapFile); err != nil {
		t.Fatalf("idempotent re-import failed: %v", err)
	}
	sum2, _ := dbDad.Summary()
	if sum2.AssetsCount != 3 || sum2.ReplicasCount != 4 || sum2.MembersCount != 2 {
		t.Fatalf("expected idempotent counts after re-import, got %+v", sum2)
	}
}
