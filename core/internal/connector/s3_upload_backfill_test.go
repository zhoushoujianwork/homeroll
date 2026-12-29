package connector_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/zhoushoujianwork/rollmori/core/internal/connector"
	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	"github.com/zhoushoujianwork/rollmori/core/internal/planner"
)

func TestBackfillLocalArchiveToCloud(t *testing.T) {
	payload := []byte("original")
	sha := sha256.Sum256(payload)
	var requests, puts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		switch r.Method {
		case "HEAD":
			if puts.Load() == 0 {
				w.WriteHeader(404)
				return
			}
			w.Header().Set("Content-Length", fmt.Sprint(len(payload)))
			w.Header().Set("x-amz-checksum-sha256", base64.StdEncoding.EncodeToString(sha[:]))
		case "PUT":
			b, err := io.ReadAll(r.Body)
			if err != nil || !bytes.Equal(b, payload) || r.Header.Get("If-None-Match") != "*" {
				t.Error("unverified or overwriting upload")
			}
			puts.Add(1)
		default:
			t.Errorf("unexpected %s", r.Method)
		}
	}))
	defer srv.Close()
	db, plan, cloud := archiveFixture(t, srv, payload)
	cfg, err := db.SaveArchiveConfig(domain.ArchiveConfig{TargetKind: domain.ArchiveBoth, TargetLocation: t.TempDir(), CloudLocation: plan.TargetLocation, Cloud: &domain.ArchiveCloud{Endpoint: srv.URL, Bucket: cloud.Bucket, Prefix: cloud.Prefix, PathStyle: true}})
	if err != nil {
		t.Fatal(err)
	}
	asset := plan.Items[0].AssetID
	replica, err := db.GetReplicaByID(plan.Items[0].ReplicaID)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(cfg.TargetLocation, "archived.png")
	if err := os.WriteFile(path, payload, 0600); err != nil {
		t.Fatal(err)
	}
	rec := domain.ArchivedRecord{AssetID: asset, ReplicaID: replica.ID, PrimarySHA256: replica.SHA256, TargetKind: domain.SourceLocal, TargetLocation: cfg.TargetLocation, DestAbsPath: path, DestRelPath: filepath.Base(path), SourceBytes: replica.SizeBytes, WrittenBytes: replica.SizeBytes}
	save := func() {
		t.Helper()
		if err := db.UpsertArchivedRecord(rec); err != nil {
			t.Fatal(err)
		}
	}
	save()
	preview := func() domain.SyncPlan {
		t.Helper()
		plans, err := planner.BuildArchiveTargets(db, cfg)
		if err != nil || len(plans) != 2 {
			t.Fatal(plans, err)
		}
		return plans[1]
	}
	check := func() domain.SyncPlan {
		t.Helper()
		p := preview()
		if p.CopyCount != 1 || len(p.Items) != 1 || p.Items[0].Reason != "local_archive_backfill" || p.Items[0].SourceURI != path {
			t.Fatal(p)
		}
		return p
	}
	check()
	if _, err := db.MarkReplicaTrashed(replica, replica.URI+".trashed", "released"); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(replica.URI, replica.URI+".trashed"); err != nil {
		t.Fatal(err)
	}
	p := check()
	reject := func() {
		t.Helper()
		if _, err := connector.ArchiveToS3(context.Background(), db, p, cloud, true, nil); err == nil || requests.Load() != 0 {
			t.Fatalf("expected rejection before network, got %v", err)
		}
	}
	rec.Compressed = true
	save()
	reject()
	if preview().CopyCount != 0 {
		t.Fatal("derivative became original")
	}
	rec.Compressed = false
	save()
	if err := os.WriteFile(path, []byte("tampered"), 0600); err != nil {
		t.Fatal(err)
	}
	reject()
	if err := os.WriteFile(path, payload, 0600); err != nil {
		t.Fatal(err)
	}
	if err := db.SetAssetCategory(asset, domain.CategoryScreenshot); err != nil {
		t.Fatal(err)
	}
	cfg.ScreenshotMode = "skip"
	if skipped := preview(); skipped.CopyCount != 0 || skipped.SkipCount != 1 {
		t.Fatal(skipped)
	}
	if err := db.SetAssetCategory(asset, domain.CategoryFamily); err != nil {
		t.Fatal(err)
	}
	cfg.ScreenshotMode = "compress"
	p = check()
	if _, err := connector.ArchiveToS3(context.Background(), db, p, cloud, true, nil); err != nil || puts.Load() != 1 {
		t.Fatal(puts.Load(), err)
	}
	if again := preview(); again.AlreadyArchivedCount != 1 || again.CopyCount != 0 {
		t.Fatal(again)
	}
}

func TestArchiveReleasedBurstAndPaths(t *testing.T) {
	db, err := ledger.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	root := t.TempDir()
	source, err := db.UpsertSource("Cam", domain.SourceLocal, t.TempDir(), 50)
	if err != nil {
		t.Fatal(err)
	}
	cfg := domain.ArchiveConfig{TargetKind: domain.ArchiveBoth, TargetLocation: root, CloudLocation: "s3+https://example/path/photos/homeroll-archive", BurstMode: "best_only", ScreenshotMode: "skip"}
	for i := 0; i < 2; i++ {
		name := fmt.Sprintf("frame%d.jpg", i)
		data := []byte(name)
		digest := fmt.Sprintf("%x", sha256.Sum256(data))
		asset, rep, _, err := db.UpsertAssetReplica(ledger.IngestItem{SourceID: source.ID, URI: filepath.Join(source.Location, name), OriginalName: name, SizeBytes: int64(len(data)), SHA256: digest, MediaType: domain.MediaPhoto, Category: domain.CategoryFamily, BurstID: "shared", QualityScore: 10 + i})
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(root, name)
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		if err := db.UpsertArchivedRecord(domain.ArchivedRecord{AssetID: asset, ReplicaID: rep, PrimarySHA256: digest, TargetKind: domain.SourceLocal, TargetLocation: root, DestAbsPath: path, SourceBytes: int64(len(data)), WrittenBytes: int64(len(data))}); err != nil {
			t.Fatal(err)
		}
		r, err := db.GetReplicaByID(rep)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.MarkReplicaTrashed(r, r.URI+".trashed", "released"); err != nil {
			t.Fatal(err)
		}
	}
	plans, err := planner.BuildArchiveTargets(db, cfg)
	if err != nil || plans[1].CopyCount != 1 || plans[1].BurstSkippedCount != 1 {
		t.Fatal(plans, err)
	}
	for _, dir := range []string{".HomeRoll-Trash", "private.photoslibrary"} {
		path := filepath.Join(root, dir, "frame.jpg")
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
		if ledger.ArchiveOriginalPath(root, path) {
			t.Fatal("unsafe path", path)
		}
	}
	link := filepath.Join(root, "link")
	if os.Symlink(filepath.Join(root, "frame1.jpg"), link) == nil && ledger.ArchiveOriginalPath(root, link) {
		t.Fatal("symlink accepted")
	}
}
