package ledger

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
)

func TestMobileDevicesLifecycleAndQueries(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	famID, famName, err := db.DefaultFamilyInfo()
	if err != nil {
		t.Fatalf("DefaultFamilyInfo: %v", err)
	}
	if famID == "" || famName == "" {
		t.Fatalf("expected non-empty default family info, got id=%q name=%q", famID, famName)
	}

	rawToken := "hr_mob_super_secret_token_value_1234567890"
	dev, err := db.CreateMobileDevice("Mikas iPhone 16 Pro", "iPhone 16 Pro", "iPhone17,1", "iOS 26.3", "ios", "0.1.0", rawToken)
	if err != nil {
		t.Fatalf("CreateMobileDevice: %v", err)
	}
	if dev.ID == "" || dev.FamilyID != famID || dev.Revoked || dev.DeviceModel != "iPhone 16 Pro" || dev.OSVersion != "iOS 26.3" {
		t.Fatalf("unexpected device: %+v", dev)
	}

	// Verify raw token is not stored in plaintext in SQLite.
	var storedHash string
	if err := db.sql.QueryRow(`SELECT token_hash FROM mobile_devices WHERE id = ?`, dev.ID).Scan(&storedHash); err != nil {
		t.Fatalf("query token_hash: %v", err)
	}
	if storedHash == rawToken || len(storedHash) != 64 {
		t.Fatalf("expected 64-char sha256 hex token_hash, got %q", storedHash)
	}

	// Authenticate valid token.
	authed, ok, err := db.AuthenticateMobileToken(rawToken)
	if err != nil || !ok {
		t.Fatalf("expected valid auth, ok=%v err=%v", ok, err)
	}
	if authed.ID != dev.ID || authed.Name != "Mikas iPhone 16 Pro" {
		t.Fatalf("unexpected authed device: %+v", authed)
	}

	// Reject wrong token.
	if _, ok, err := db.AuthenticateMobileToken("wrong-token"); err != nil || ok {
		t.Fatalf("expected invalid token rejected, ok=%v err=%v", ok, err)
	}

	// Increment upload counter.
	if err := db.TouchMobileDeviceUpload(dev.ID, 3); err != nil {
		t.Fatalf("TouchMobileDeviceUpload: %v", err)
	}
	authed, ok, err = db.AuthenticateMobileToken(rawToken)
	if err != nil || !ok || authed.UploadedCount != 3 {
		t.Fatalf("expected uploaded_count=3, got %+v ok=%v err=%v", authed, ok, err)
	}

	// Count active devices.
	cnt, err := db.CountActiveMobileDevices()
	if err != nil || cnt != 1 {
		t.Fatalf("expected 1 active device, got %d err=%v", cnt, err)
	}

	// Revoke device and verify immediate token rejection.
	if err := db.RevokeMobileDevice(dev.ID); err != nil {
		t.Fatalf("RevokeMobileDevice: %v", err)
	}
	if _, ok, err := db.AuthenticateMobileToken(rawToken); err != nil || ok {
		t.Fatalf("expected revoked token rejected, ok=%v err=%v", ok, err)
	}
	cnt, err = db.CountActiveMobileDevices()
	if err != nil || cnt != 0 {
		t.Fatalf("expected 0 active devices after revoke, got %d err=%v", cnt, err)
	}

	devices, err := db.ListMobileDevices()
	if err != nil || len(devices) != 1 || !devices[0].Revoked || devices[0].RevokedAt == "" {
		t.Fatalf("unexpected ListMobileDevices result: %+v err=%v", devices, err)
	}

	// Asset SHA-256 manifest & lookup queries.
	src, err := db.UpsertSource("手机直传 · Test", domain.SourceLocal, "/tmp/mobile-test", 60)
	if err != nil {
		t.Fatalf("UpsertSource: %v", err)
	}
	shaA := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	shaB := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	assetA, _, _, err := db.UpsertAssetReplica(IngestItem{
		SourceID:     src.ID,
		URI:          "/tmp/mobile-test/a.jpg",
		OriginalName: "a.jpg",
		SizeBytes:    100,
		SHA256:       shaA,
		MediaType:    domain.MediaPhoto,
		CaptureTime:  time.Now().UTC(),
		DateSource:   domain.DateSourceEXIF,
		DateReliable: true,
		Category:     domain.CategoryUnclassified,
	})
	if err != nil {
		t.Fatalf("UpsertAssetReplica A: %v", err)
	}
	if _, _, _, err := db.UpsertAssetReplica(IngestItem{
		SourceID:     src.ID,
		URI:          "/tmp/mobile-test/b.jpg",
		OriginalName: "b.jpg",
		SizeBytes:    200,
		SHA256:       shaB,
		MediaType:    domain.MediaPhoto,
		CaptureTime:  time.Now().UTC(),
		DateSource:   domain.DateSourceEXIF,
		DateReliable: true,
		Category:     domain.CategoryUnclassified,
	}); err != nil {
		t.Fatalf("UpsertAssetReplica B: %v", err)
	}

	shas, err := db.ListActiveAssetSHA256s()
	if err != nil {
		t.Fatalf("ListActiveAssetSHA256s: %v", err)
	}
	if len(shas) != 2 || shas[0] != shaA || shas[1] != shaB {
		t.Fatalf("unexpected shas: %v", shas)
	}

	foundID, found, err := db.FindAssetBySHA256(shaA)
	if err != nil || !found || foundID != assetA {
		t.Fatalf("FindAssetBySHA256(shaA) got id=%q found=%v err=%v", foundID, found, err)
	}
	if _, found, err := db.FindAssetBySHA256("cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"); err != nil || found {
		t.Fatalf("expected not found for unknown sha, found=%v err=%v", found, err)
	}
}

func TestMobileArchivedContinuityAndInboxReplicaListing(t *testing.T) {
	tmp := t.TempDir()
	db, err := Open(filepath.Join(tmp, "ledger.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	inboxDir := filepath.Join(tmp, "inbox")
	archiveDir := filepath.Join(tmp, "archive")
	devDir := filepath.Join(inboxDir, "DevA", "2026-12")
	otherDir := filepath.Join(tmp, "other")
	for _, d := range []string{devDir, archiveDir, otherDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	dev, err := db.CreateMobileDevice("DevA", "iPhone 17", "iPhone18,3", "iOS 26.3", "ios", "0.2.0", "token-a")
	if err != nil {
		t.Fatal(err)
	}
	mobSrc, err := db.UpsertMobileDeviceSource(dev, filepath.Join(inboxDir, "DevA"), 65)
	if err != nil {
		t.Fatal(err)
	}
	otherSrc, err := db.UpsertSource("OtherLocal", domain.SourceLocal, otherDir, 80)
	if err != nil {
		t.Fatal(err)
	}

	stagedPath := filepath.Join(devDir, "IMG_1.jpg")
	archivedPath := filepath.Join(archiveDir, "IMG_1.jpg")
	otherPath := filepath.Join(otherDir, "IMG_2.jpg")
	for _, p := range []string{stagedPath, archivedPath, otherPath} {
		if err := os.WriteFile(p, []byte("payload-bytes"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	sha1 := "1111111111111111111111111111111111111111111111111111111111111111"
	sha2 := "2222222222222222222222222222222222222222222222222222222222222222"
	asset1, rep1, _, err := db.UpsertAssetReplica(IngestItem{
		SourceID:     mobSrc.ID,
		URI:          stagedPath,
		OriginalName: "IMG_1.jpg",
		SizeBytes:    13,
		SHA256:       sha1,
		MediaType:    domain.MediaPhoto,
		CaptureTime:  time.Now().UTC(),
		DateSource:   domain.DateSourceEXIF,
		DateReliable: true,
		Category:     domain.CategoryFamily,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := db.UpsertAssetReplica(IngestItem{
		SourceID:     otherSrc.ID,
		URI:          otherPath,
		OriginalName: "IMG_2.jpg",
		SizeBytes:    13,
		SHA256:       sha2,
		MediaType:    domain.MediaPhoto,
		CaptureTime:  time.Now().UTC(),
		DateSource:   domain.DateSourceEXIF,
		DateReliable: true,
		Category:     domain.CategoryFamily,
	}); err != nil {
		t.Fatal(err)
	}

	// ListActiveMobileInboxReplicas returns ONLY mobile inbox replicas, never non-mobile sources.
	inboxReps, err := db.ListActiveMobileInboxReplicas(inboxDir, "")
	if err != nil || len(inboxReps) != 1 || inboxReps[0].ID != rep1 {
		t.Fatalf("unexpected ListActiveMobileInboxReplicas: %+v err=%v", inboxReps, err)
	}
	if filtered, err := db.ListActiveMobileInboxReplicas(inboxDir, "mob_other"); err != nil || len(filtered) != 0 {
		t.Fatalf("expected 0 replicas for non-matching deviceID, got %+v err=%v", filtered, err)
	}

	// Record local archive and then mark the staging replica trashed.
	if err := db.UpsertArchivedRecord(domain.ArchivedRecord{
		AssetID:        asset1,
		ReplicaID:      rep1,
		PrimarySHA256:  sha1,
		TargetKind:     domain.SourceLocal,
		TargetLocation: archiveDir,
		DestRelPath:    "IMG_1.jpg",
		DestAbsPath:    archivedPath,
		SourceBytes:    13,
		WrittenBytes:   13,
	}); err != nil {
		t.Fatal(err)
	}
	repObj, err := db.GetReplicaByID(rep1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.MarkReplicaTrashed(repObj, filepath.Join(tmp, "trash_IMG_1.jpg"), "released"); err != nil {
		t.Fatal(err)
	}

	// After trashing the staging replica:
	// 1. ListActiveMobileInboxReplicas returns 0.
	if inboxReps, err := db.ListActiveMobileInboxReplicas(inboxDir, dev.ID); err != nil || len(inboxReps) != 0 {
		t.Fatalf("expected 0 active inbox replicas after trash, got %+v err=%v", inboxReps, err)
	}
	// 2. ListActiveAssetSHA256s STILL contains sha1 (from archived_records) AND sha2, sorted ASC.
	shas, err := db.ListActiveAssetSHA256s()
	if err != nil || len(shas) != 2 || shas[0] != sha1 || shas[1] != sha2 {
		t.Fatalf("expected [sha1, sha2] after staging release, got %v err=%v", shas, err)
	}
	// 3. FindAssetBySHA256 STILL finds asset1.
	if foundID, ok, err := db.FindAssetBySHA256(sha1); err != nil || !ok || foundID != asset1 {
		t.Fatalf("expected FindAssetBySHA256 fallback to return %s, got id=%q ok=%v err=%v", asset1, foundID, ok, err)
	}
	// 4. ResolveLocalReplicaForAsset falls back to archivedPath when present on disk.
	resolved, err := db.ResolveLocalReplicaForAsset(asset1)
	if err != nil || resolved.URI != archivedPath {
		t.Fatalf("expected ResolveLocalReplicaForAsset fallback to %s, got %+v err=%v", archivedPath, resolved, err)
	}
	// 5. If archived file is missing on disk, ResolveLocalReplicaForAsset returns error cleanly.
	if err := os.Remove(archivedPath); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ResolveLocalReplicaForAsset(asset1); err == nil {
		t.Fatalf("expected error when archived fallback file is missing on disk")
	}
}

func TestDeleteRevokedMobileDevices(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	activeDev, err := db.CreateMobileDevice("Active Phone", "iPhone 17", "iPhone18,3", "iOS 26.3", "ios", "0.2.0", "token-active")
	if err != nil {
		t.Fatal(err)
	}
	revoked1, err := db.CreateMobileDevice("Old Phone 1", "iPhone 15", "iPhone15,4", "iOS 18.0", "ios", "0.1.0", "token-old-1")
	if err != nil {
		t.Fatal(err)
	}
	revoked2, err := db.CreateMobileDevice("Old Phone 2", "iPhone 14", "iPhone14,7", "iOS 17.5", "ios", "0.1.0", "token-old-2")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.RevokeMobileDevice(revoked1.ID); err != nil {
		t.Fatal(err)
	}
	if err := db.RevokeMobileDevice(revoked2.ID); err != nil {
		t.Fatal(err)
	}

	if err := db.DeleteRevokedMobileDevice("   "); err == nil {
		t.Fatalf("expected error for empty device_id")
	}
	if err := db.DeleteRevokedMobileDevice("mob_nonexistent"); !errors.Is(err, ErrMobileDeviceNotFound) {
		t.Fatalf("expected ErrMobileDeviceNotFound, got %v", err)
	}
	if err := db.DeleteRevokedMobileDevice(activeDev.ID); !errors.Is(err, ErrMobileDeviceActive) {
		t.Fatalf("expected ErrMobileDeviceActive, got %v", err)
	}

	if err := db.DeleteRevokedMobileDevice(revoked1.ID); err != nil {
		t.Fatalf("DeleteRevokedMobileDevice(revoked1): %v", err)
	}
	if err := db.DeleteRevokedMobileDevice(revoked1.ID); !errors.Is(err, ErrMobileDeviceNotFound) {
		t.Fatalf("expected ErrMobileDeviceNotFound on second delete, got %v", err)
	}

	removed, err := db.DeleteAllRevokedMobileDevices()
	if err != nil || removed != 1 {
		t.Fatalf("DeleteAllRevokedMobileDevices: removed=%d err=%v", removed, err)
	}

	devices, err := db.ListMobileDevices()
	if err != nil {
		t.Fatal(err)
	}
	if len(devices) != 1 || devices[0].ID != activeDev.ID {
		t.Fatalf("expected only activeDev remaining, got %+v", devices)
	}
}

func TestMobileMemberMigrationAndPermissionChanges(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateMobileDevice("old", "", "", "", "ios", "", "old-token"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.sql.Exec("ALTER TABLE mobile_devices DROP COLUMN member_id"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	old, ok, err := db.AuthenticateMobileToken("old-token")
	if err != nil || !ok || old.MemberID != "" || !db.MobileDeviceCanWrite(old) {
		t.Fatalf("legacy pairing was changed: %+v %v", old, err)
	}
	m, err := db.AddMember("user", "member")
	if err != nil {
		t.Fatal(err)
	}
	dev, err := db.CreateMemberMobileDevice(m.ID, "new", "", "", "", "ios", "", "new-token")
	if err != nil || !db.MobileDeviceCanWrite(dev) {
		t.Fatalf("member unavailable: %v", err)
	}
	if _, err := db.sql.Exec("UPDATE members SET role='viewer' WHERE id=?", m.ID); err != nil {
		t.Fatal(err)
	}
	if db.MobileDeviceCanWrite(dev) {
		t.Fatal("still allowed after downgrade")
	}
	if _, err := db.sql.Exec("DELETE FROM members WHERE id=?", m.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := db.AuthenticateMobileToken("new-token"); err != nil || ok {
		t.Fatalf("removed member auth ok=%v, err=%v", ok, err)
	}
	if _, err := db.CreateMemberMobileDevice(m.ID, "another", "", "", "", "ios", "", "expired"); err == nil {
		t.Fatal("issued grant after member was removed")
	}
}
