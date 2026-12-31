package server

import (
	"context"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	"github.com/zhoushoujianwork/rollmori/core/internal/planner"
)

func TestArchiveAdvice(t *testing.T) {
	f := dualFixture(t, 1)
	camera := f.coverage()[0].SourceID
	phoneDir := t.TempDir()
	dev, err := f.db.CreateMobileDevice("Example", "phone", "", "", "ios", "1", "example")
	if err != nil {
		t.Fatal(err)
	}
	phone, err := f.db.UpsertMobileDeviceSource(dev, phoneDir, 65)
	if err != nil {
		t.Fatal(err)
	}
	add := func(id, path, content string, kind domain.MediaType) (string, string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		a, r, _, err := f.db.UpsertAssetReplica(ledger.IngestItem{SourceID: id, URI: path, OriginalName: filepath.Base(path), SizeBytes: int64(len(content)), SHA256: sha256Hex([]byte(content)), MediaType: kind})
		if err != nil {
			t.Fatal(err)
		}
		return a, r
	}
	// A copy on the phone outranks another source, even for panoramas.
	add(camera, filepath.Join(f.source, "also.jpg"), "shared", domain.MediaPanorama360)
	phonePath := filepath.Join(phoneDir, "shared.jpg")
	add(phone.ID, phonePath, "shared", domain.MediaPanorama360)
	add(camera, filepath.Join(f.source, "wide.jpg"), "wide", domain.MediaPanorama360)
	add(camera, filepath.Join(f.source, "frame_001.jpg"), "frame", domain.MediaPhoto)
	add(camera, filepath.Join(f.source, "frame_002.jpg"), "frame", domain.MediaPhoto)
	bad := filepath.Join(f.source, "bad.jpg")
	add(camera, bad, "bad", domain.MediaPhoto)
	if err := os.Truncate(bad, 1); err != nil {
		t.Fatal(err)
	}
	remote := filepath.Join(f.source, "cloud.jpg")
	a, r := add(camera, remote, "cloud", domain.MediaPhoto)
	if err := f.db.UpsertArchivedRecord(domain.ArchivedRecord{AssetID: a, ReplicaID: r, TargetKind: domain.SourceS3OSS, TargetLocation: f.cfg.CloudLocation}); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(remote); err != nil {
		t.Fatal(err)
	}
	var got planner.BackupAdvice
	f.call("archive/advice", nil, 200, &got)
	if got.Missing.Count != 3 || got.Missing.Bytes != 20 || got.Mobile.Bytes != 6 || got.Panorama.Bytes != 4 || got.Other.Bytes != 10 || got.Sequence.Count != 1 || got.Unavailable.Count != 1 || got.CloudOnly.Count != 1 || len(got.Actions) != 3 {
		t.Fatal(got)
	}
	for i, g := range []string{domain.AdviceMobile, domain.AdvicePanorama, domain.AdviceOther} {
		action := got.Actions[i]
		if action.Group != g || action.Count != 1 {
			t.Fatal(action)
		}
		p := f.repair(action.SourceID, g)
		if p.ID == "" || p.Plans[0].CopyCount != 1 || p.Plans[0].Items[0].SizeBytes != action.Bytes {
			t.Fatal(p)
		}
	}
	if p := f.repair(camera, domain.AdviceMobile); p.ID != "" {
		t.Fatal("expanded empty advice scope")
	}
	p := f.repair(phone.ID, domain.AdviceMobile)
	if p.Plans[0].Items[0].SourceURI != phonePath {
		t.Fatal(p)
	}
	if err := os.Remove(phonePath); err != nil {
		t.Fatal(err)
	}
	f.call("jobs/archive", autoBody{"preview_id": p.ID, "confirm": true}, 409, nil)
	f.call("archive/advice", nil, 200, &got)
	if got.Mobile.Count != 0 || got.Panorama.Count != 2 || got.Missing.Count != 3 {
		t.Fatal(got)
	}
	req := httptest.NewRequest("GET", "/api/archive/advice", nil)
	req.RemoteAddr = "192.0.2.1:1234"
	w := httptest.NewRecorder()
	f.Handler().ServeHTTP(w, req)
	if w.Code != 403 {
		t.Fatal(w.Code)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := planner.ArchiveAdvice(ctx, f.db, nil, "", ""); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestAdviceExcludesSymlinkAndProtectedPackage(t *testing.T) {
	f := newAutoFixture(t, 2)
	for i, dir := range []string{"copies", "Test.photoslibrary"} {
		path := f.photo(i)
		parent := filepath.Join(f.source, dir)
		if err := os.Mkdir(parent, 0700); err != nil {
			t.Fatal(err)
		}
		moved := filepath.Join(parent, "copy.jpg")
		if err := os.Rename(path, moved); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			if err := os.Symlink(moved, path); err != nil {
				t.Skip("symlink creation unavailable")
			}
		} else {
			src := f.coverage()[0].SourceID
			// Model an old import which indexed a package entry before protection.
			if _, _, _, err := f.db.UpsertAssetReplica(ledger.IngestItem{SourceID: src, URI: moved, OriginalName: "copy.jpg", SHA256: sha256Hex([]byte("original 1")), MediaType: domain.MediaPhoto, SizeBytes: 10}); err != nil {
				t.Fatal(err)
			}
		}
	}
	var got planner.BackupAdvice
	f.call("archive/advice", nil, 200, &got)
	if got.Unavailable.Count != 2 || got.Missing.Count != 0 || got.Actions == nil || len(got.Actions) != 0 {
		t.Fatal(got)
	}
	if _, err := os.Stat(f.cfg.TargetLocation); !os.IsNotExist(err) {
		t.Fatal("overview wrote a destination", err)
	}
}
