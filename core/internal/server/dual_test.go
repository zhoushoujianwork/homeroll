package server

import (
	"crypto/md5"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
)

func dualFixture(t *testing.T, n int) *autoFixture {
	f := newAutoFixture(t, n)
	if err := os.MkdirAll(f.cfg.TargetLocation, 0700); err != nil {
		t.Fatal(err)
	}
	f.call("archive/config", autoBody{"target_kind": "both", "target_location": f.cfg.TargetLocation, "burst_mode": "all", "screenshot_mode": "original", "cloud": autoBody{"bucket": "photos", "endpoint": "https://cloud.example", "region": "example", "prefix": "family"}}, 200, &f.cfg)
	var err error
	f.cfg, err = f.db.GetArchiveConfig()
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestDualPullPreview(t *testing.T) {
	f := dualFixture(t, 0)
	src, err := f.db.UpsertSource("cloud", domain.SourceS3OSS, "s3://photos/family", 3)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now().Add(-time.Minute)
	for _, tier := range []string{"Standard", "ColdArchive", "IA"} {
		_, _, _, err = f.db.UpsertAssetReplica(ledger.IngestItem{SourceID: src.ID, URI: "s3://photos/family/" + tier + ".jpg", OriginalName: tier + ".jpg", SHA256: sha256Hex([]byte(tier)), MD5: fmt.Sprintf("%x", md5.Sum([]byte(tier))), SizeBytes: int64(len(tier)), StorageClass: tier, MediaType: domain.MediaPhoto})
		if err != nil {
			t.Fatal(err)
		}
	}
	if err = f.db.MarkS3Index(src.ID, f.cfg.CloudLocation, start, *f.cfg.Cloud); err != nil {
		t.Fatal(err)
	}
	var p archivePreview
	f.call("archive/preview", autoBody{"config": f.cfg}, 200, &p)
	if p.ID == "" || p.Pull == nil || p.Pull.Count != 1 || p.Pull.Bytes != 8 || p.Pull.Cold != 1 || p.Pull.Unverified != 1 {
		t.Fatalf("%+v %+v", p, p.Pull)
	}
	f.call("jobs/archive", autoBody{"preview_id": p.ID, "confirm": true, "access_key_id": "fixture", "secret_access_key": "fixture"}, 400, nil)
}

func TestDeletionScopeAndUndo(t *testing.T) {
	f := dualFixture(t, 1)
	assets, err := f.db.ListAssets(100)
	if err != nil || len(assets) != 1 {
		t.Fatal(err, len(assets))
	}
	r, err := f.db.GetReplicaByID(assets[0].CanonicalReplicaID)
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, err = f.db.UpsertAssetReplica(ledger.IngestItem{SourceID: r.SourceID, URI: r.URI + ".old", OriginalName: "old.jpg", SHA256: r.SHA256, SizeBytes: r.SizeBytes, MediaType: domain.MediaPhoto})
	if err != nil {
		t.Fatal(err)
	}
	rs, _, err := f.db.ListActiveReplicasForAssets([]string{r.AssetID})
	if err != nil {
		t.Fatal(err)
	}
	var log ledger.CleanupLog
	for _, x := range rs[r.AssetID] {
		if x.ID != r.ID {
			log, err = f.db.MarkReplicaTrashed(x, "/trash", "test")
		}
	}
	if err != nil || log.ID == "" {
		t.Fatal(err)
	}
	check := func(l, c int) string {
		var p archivePreview
		f.call("archive/preview", autoBody{"config": f.cfg}, 200, &p)
		if len(p.Plans) != 2 || p.Plans[0].CopyCount != l || p.Plans[1].CopyCount != c {
			t.Fatalf("got %+v", p)
		}
		return p.ID
	}
	initial := check(1, 1)
	mark := func(scope string) {
		var p deletionPreview
		f.call("cleanup/mark/preview", autoBody{"log_id": log.ID, "scope": scope}, 200, &p)
		f.call("cleanup/mark/apply", autoBody{"preview_id": p.ID}, 400, nil)
		var e ledger.CleanupLog
		f.call("cleanup/mark/apply", autoBody{"preview_id": p.ID, "confirm": true}, 200, &e)
		if e.DeletionScope != scope {
			t.Fatal(e)
		}
		f.call("cleanup/mark/apply", autoBody{"preview_id": p.ID, "confirm": true}, 409, nil)
	}
	mark("cloud_archive")
	f.call("jobs/archive", autoBody{"preview_id": initial, "confirm": true}, 409, nil)
	check(1, 0)
	mark("local_archive")
	check(0, 1)
	if p := f.repair(r.SourceID, "missing"); p.ID != "" || p.Plans[0].CopyCount != 0 {
		t.Fatal("repair bypassed local deletion mark", p)
	}
	mark("all_archives")
	check(0, 0)
	mark("replica")
	check(1, 1)
	mark("all_archives")
	if _, err = f.db.MarkCleanupLogRestored(log.ID); err != nil {
		t.Fatal(err)
	}
	check(1, 1)
}
