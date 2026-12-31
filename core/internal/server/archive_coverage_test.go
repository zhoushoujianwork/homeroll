package server

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/connector"
	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	hruntime "github.com/zhoushoujianwork/rollmori/core/internal/runtime"
)

func (f *autoFixture) coverage() []domain.SourceCoverage {
	f.t.Helper()
	var response struct {
		Sources []domain.SourceCoverage `json:"sources"`
	}
	f.call("archive/coverage", nil, 200, &response)
	return response.Sources
}

func (f *autoFixture) repair(id, group string) archivePreview {
	f.t.Helper()
	var p archivePreview
	f.call("archive/preview", autoBody{"config": f.cfg, "repair_source_id": id, "repair_group": group}, 200, &p)
	if p.RepairSourceID != id || p.RepairGroup != group || p.AutoID != "" || p.Trial || p.Pull != nil || len(p.Plans) != 1 || p.Plans[0].TargetKind != domain.SourceLocal || p.Plans[0].TargetLocation != f.cfg.TargetLocation {
		f.t.Fatal(p)
	}
	return p
}

func TestArchiveCoverageRepairDual(t *testing.T) {
	f := dualFixture(t, 4)
	assets, err := f.db.ListAssets(100)
	if err != nil || len(assets) != 4 {
		t.Fatal(err, len(assets))
	}
	record := func(n int, kind domain.SourceKind, location string) {
		t.Helper()
		a := assets[n]
		if err := f.db.UpsertArchivedRecord(domain.ArchivedRecord{AssetID: a.ID, ReplicaID: a.CanonicalReplicaID, PrimarySHA256: a.PrimarySHA256, TargetKind: kind, TargetLocation: location}); err != nil {
			t.Fatal(err)
		}
	}
	record(0, domain.SourceLocal, "other")
	record(1, domain.SourceS3OSS, f.cfg.CloudLocation)
	record(2, domain.SourceLocal, f.cfg.TargetLocation)
	record(3, domain.SourceLocal, f.cfg.TargetLocation)
	record(3, domain.SourceS3OSS, f.cfg.CloudLocation)
	sources := f.coverage()
	if len(sources) != 1 {
		t.Fatal(sources)
	}
	src := sources[0]
	c := src.Coverage
	if c.Missing.Count != 1 || c.CloudOnly.Count != 1 || c.LocalOnly.Count != 1 || c.Both.Count != 1 || c.CloudOnly.Bytes != assets[1].SizeBytes {
		t.Fatal(c)
	}
	for _, b := range []autoBody{{"repair_source_id": src.SourceID}, {"repair_group": "missing"}, {"repair_source_id": nil, "repair_group": nil}, {"repair_source_id": src.SourceID, "repair_group": "both"}, {"repair_source_id": src.SourceID, "repair_group": "missing", "trial": true}} {
		b["config"] = f.cfg
		f.call("archive/preview", b, 400, nil)
	}
	missing := f.repair(src.SourceID, "missing")
	if missing.ID == "" || len(missing.Plans[0].Items) != 1 || missing.Plans[0].Items[0].AssetID != assets[0].ID {
		t.Fatal(missing)
	}
	p := f.repair(src.SourceID, "cloud_only")
	if p.ID == "" || len(p.Plans[0].Items) != 1 || p.Plans[0].Items[0].AssetID != assets[1].ID {
		t.Fatal(p)
	}
	f.call("jobs/archive", autoBody{"preview_id": missing.ID, "confirm": true}, 409, nil)
	f.call("jobs/archive", autoBody{"preview_id": p.ID}, 400, nil)
	f.call("jobs/archive", autoBody{"preview_id": p.ID, "confirm": true, "confirm_downloads": true}, 400, nil)
	if ls, err := os.ReadDir(f.cfg.TargetLocation); err != nil || len(ls) > 0 {
		t.Fatal("unexpected preview write", err)
	}
	var job hruntime.ScanJob
	body := autoBody{"preview_id": p.ID, "confirm": true}
	f.call("jobs/archive", body, 202, &job)
	if job.ArchiveRepairSourceID != src.SourceID || job.ArchiveRepairGroup != "cloud_only" || len(job.ArchiveTargets) != 1 || job.ArchiveTargets[0].TargetKind != "local" {
		t.Fatal(job)
	}
	f.call("jobs/archive", body, 409, nil)
	deadline := time.Now().Add(5 * time.Second)
	for job.Status == hruntime.JobRunning && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
		job = f.hub.ListJobs()[0]
	}
	if job.Status != hruntime.JobCompleted || job.CopiedCount != 1 {
		t.Fatal(job)
	}
	after := f.coverage()[0].Coverage
	if after.Missing != c.Missing || after.LocalOnly != c.LocalOnly || after.Both.Count != 2 || after.CloudOnly.Count != 0 {
		t.Fatal(after)
	}
	cfg, err := f.db.GetArchiveConfig()
	if err != nil || !sameArchiveSettings(cfg, f.cfg) || cfg.LastAlignedAt != nil || cfg.LastPlanID != "" {
		t.Fatal(cfg, err)
	}
	if _, err := os.Stat(assets[1].CanonicalURI); err != nil {
		t.Fatal(err)
	}
}

func TestArchiveCoverageScopedDuplicate(t *testing.T) {
	f := newAutoFixture(t, 1)
	dir := t.TempDir()
	for _, name := range []string{"first.jpg", "second.jpg"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("original 0"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := connector.ScanLocalDirectory(f.db, "Other", domain.SourceLocal, dir); err != nil {
		t.Fatal(err)
	}
	for _, src := range f.coverage() {
		p := f.repair(src.SourceID, "missing")
		if p.ID == "" || p.Plans[0].CopyCount != 1 || len(p.Plans[0].Items) != 1 {
			t.Fatal(p)
		}
		rep, err := f.db.GetReplicaByID(p.Plans[0].Items[0].ReplicaID)
		if err != nil || rep.SourceID != src.SourceID {
			t.Fatal(rep, err)
		}
	}
	src := f.coverage()[0]
	p := f.repair(src.SourceID, "missing")
	if err := f.db.UpsertArchivedRecord(domain.ArchivedRecord{AssetID: p.Plans[0].Items[0].AssetID, TargetKind: domain.SourceS3OSS, TargetLocation: "s3://example"}); err != nil {
		t.Fatal(err)
	}
	f.call("jobs/archive", autoBody{"preview_id": p.ID, "confirm": true}, 409, nil)
	if p := f.repair(src.SourceID, "missing"); p.ID != "" {
		t.Fatal(p)
	}
	if p := f.repair("unknown", "missing"); p.ID != "" {
		t.Fatal(p)
	}
}

func TestArchiveCoverageDeviceIsolation(t *testing.T) {
	f := newAutoFixture(t, 1)
	root := t.TempDir()
	f.SetMobileInboxDir(root)
	if f.buildMobileSyncConfig(nil).ArchiveCoverage != nil {
		t.Fatal("unscoped coverage")
	}
	expected := map[string]string{}
	for _, name := range []string{"Alice", "Bob"} {
		dev, err := f.db.CreateMobileDevice("iPhone", "phone", "", "", "ios", "1", name)
		if err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(root, name)
		src, err := f.db.UpsertMobileDeviceSource(dev, dir, 65)
		if err != nil {
			t.Fatal(err)
		}
		expected[src.ID] = strings.ToUpper(dev.ID[len(dev.ID)-8:]) + " · " + src.Name
		for _, path := range []string{filepath.Join(dir, "photo.jpg"), filepath.Join(t.TempDir(), "outside.jpg")} {
			if _, _, _, err := f.db.UpsertAssetReplica(ledger.IngestItem{SourceID: src.ID, URI: path, OriginalName: "photo.jpg", SHA256: sha256Hex([]byte(path)), MediaType: domain.MediaPhoto, SizeBytes: int64(len(name))}); err != nil {
				t.Fatal(err)
			}
		}
		cfg := f.buildMobileSyncConfig(&dev)
		if cfg.ArchiveCoverage == nil || *cfg.ArchiveCoverage != (domain.ArchiveCoverage{Missing: domain.CoverageTotal{Count: 1, Bytes: int64(len(name))}}) {
			t.Fatal(cfg.ArchiveCoverage)
		}
	}
	sources := f.coverage()
	if len(sources) != 3 || len(expected) != 2 {
		t.Fatal("expected two phones and an ordinary folder", sources)
	}
	for _, src := range sources {
		want, phone := expected[src.SourceID]
		if !phone {
			want = "Photos"
		}
		if src.Name != want {
			t.Fatalf("coverage label %q, want %q", src.Name, want)
		}
	}
	stored, err := f.db.ListSources()
	if err != nil {
		t.Fatal(err)
	}
	for _, src := range stored {
		if _, phone := expected[src.ID]; phone && src.Name != ledger.FormatMobileSourceName("iPhone", "phone") {
			t.Fatalf("coverage changed persisted name %q", src.Name)
		}
	}

	req := httptest.NewRequest("GET", "/api/archive/coverage", nil)
	req.RemoteAddr = "192.0.2.1:1234"
	w := httptest.NewRecorder()
	f.Handler().ServeHTTP(w, req)
	if w.Code != 403 {
		t.Fatal(w.Code)
	}
}

func TestUnregisteredRepairScope(t *testing.T) {
	f := dualFixture(t, 4)
	id := f.coverage()[0].SourceID
	assets, err := f.db.ListAssets(100)
	if err != nil || len(assets) != 4 {
		t.Fatal(err, len(assets))
	}
	for _, a := range assets {
		rec := domain.ArchivedRecord{AssetID: a.ID, ReplicaID: a.CanonicalReplicaID, PrimarySHA256: a.PrimarySHA256}
		switch a.CanonicalURI {
		case f.photo(1):
			rec.TargetKind, rec.TargetLocation = domain.SourceS3OSS, f.cfg.CloudLocation
		case f.photo(2):
			rec.TargetKind, rec.TargetLocation = domain.SourceLocal, f.cfg.TargetLocation
		default:
			continue
		}
		if err := f.db.UpsertArchivedRecord(rec); err != nil {
			t.Fatal(err)
		}
	}
	before := f.coverage()[0].Coverage
	stale := f.repair(id, "unregistered")
	if stale.Plans[0].CopyCount != 3 {
		t.Fatal(stale)
	}
	root := t.TempDir()
	writeExisting(t, filepath.Join(root, "copy.jpg"), "original 0")
	var preview existingPreview
	f.call(existingRoute+"/preview", autoBody{"source_id": id, "root": root}, 200, &preview)
	f.call(existingRoute+"/apply", autoBody{"preview_id": preview.ID, "confirm": true}, 200, nil)
	f.call("jobs/archive", autoBody{"preview_id": stale.ID, "confirm": true}, 409, nil)
	if f.coverage()[0].Coverage != before || f.repair(id, "missing").Plans[0].CopyCount != 2 {
		t.Fatal("history changed ordinary coverage or repair")
	}
	p := f.repair(id, "unregistered")
	items := p.Plans[0].Items
	if len(items) != 2 || p.Plans[0].CopyCount != 2 {
		t.Fatal(p)
	}
	want := map[string]bool{f.photo(1): true, f.photo(3): true}
	for _, item := range items {
		rep, err := f.db.GetReplicaByID(item.ReplicaID)
		if err != nil || rep.SourceID != id || !want[rep.URI] {
			t.Fatal(rep, err)
		}
		delete(want, rep.URI)
	}
	f.call("jobs/archive", autoBody{"preview_id": p.ID}, 400, nil)
	if ls, err := os.ReadDir(f.cfg.TargetLocation); err != nil || len(ls) != 0 {
		t.Fatal("unexpected preview write", err)
	}
	// An identical file under a new path or another source has no registration.
	other := t.TempDir()
	writeExisting(t, filepath.Join(other, "other.jpg"), "original 0")
	if _, err := connector.ScanLocalDirectory(f.db, "Other", domain.SourceLocal, other); err != nil {
		t.Fatal(err)
	}
	writeExisting(t, filepath.Join(f.source, "new.jpg"), "original 0")
	f.scan()
	sources := f.coverage()
	if len(sources) != 2 {
		t.Fatal(sources)
	}
	for _, src := range sources {
		count := 1
		if src.SourceID == id {
			count = 3
		}
		if p := f.repair(src.SourceID, "unregistered"); p.Plans[0].CopyCount != count {
			t.Fatal(p)
		}
	}
}

func TestQueuedRepairRejectsReplacedDirectory(t *testing.T) {
	f := dualFixture(t, 1)
	p := f.repair(f.coverage()[0].SourceID, "missing")
	var job hruntime.ScanJob
	func() {
		f.ioSem <- struct{}{}
		defer func() { <-f.ioSem }()
		f.call("jobs/archive", autoBody{"preview_id": p.ID, "confirm": true}, 202, &job)
		target := f.cfg.TargetLocation
		if err := os.Rename(target, target+".old"); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(target, 0700); err != nil {
			t.Fatal(err)
		}
	}()
	for deadline := time.Now().Add(5 * time.Second); job.Status == hruntime.JobRunning && time.Now().Before(deadline); {
		time.Sleep(5 * time.Millisecond)
		job = f.hub.ListJobs()[0]
	}
	if job.Status != hruntime.JobFailed || job.CopiedCount != 0 {
		t.Fatal(job)
	}
	for _, dir := range []string{f.cfg.TargetLocation, f.cfg.TargetLocation + ".old"} {
		if ls, err := os.ReadDir(dir); err != nil || len(ls) != 0 {
			t.Fatal("unexpected repair write", ls, err)
		}
	}
}
