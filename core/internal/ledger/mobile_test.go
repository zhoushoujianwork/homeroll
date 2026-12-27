package ledger

import (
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
