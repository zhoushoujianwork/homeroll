package ledger

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
)

func TestLibraryRoot(t *testing.T) {
	for _, name := range []string{"ledger.db", "test.db", ":memory:"} {
		t.Run(name, func(t *testing.T) {
			path := name
			if name != ":memory:" {
				path = filepath.Join(t.TempDir(), name)
			}
			db, err := Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			got, err := db.LibraryRoot()
			if name == ":memory:" {
				if err == nil || got != "" {
					t.Fatal("in-memory DB acquired a persistent root")
				}
				return
			}
			// SQLite resolves macOS's /var alias in pragma_database_list.
			path, e := filepath.EvalSymlinks(path)
			if e != nil {
				t.Fatal(e)
			}
			want := path + ".originals"
			if name == "ledger.db" {
				want = filepath.Join(filepath.Dir(path), "Originals")
			}
			if err != nil || got != want {
				t.Fatalf("root=%q want=%q err=%v", got, want, err)
			}
			if _, err = os.Stat(got); !os.IsNotExist(err) {
				t.Fatal("lookup created library")
			}
		})
	}
}

func libraryFixture(t *testing.T) (*DB, domain.Replica, IngestItem, string, string) {
	t.Helper()
	db, err := Open(filepath.Join(t.TempDir(), "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	src, err := db.UpsertSource("Cloud", domain.SourceS3OSS, "s3://family/videos/", 50)
	if err != nil {
		t.Fatal(err)
	}
	body := []byte("original video")
	item := IngestItem{SourceID: src.ID, URI: "s3://family/videos/班级.mp4", OriginalName: "班级.mp4", SizeBytes: int64(len(body)), SHA256: strings.Repeat("a", 64), MediaType: domain.MediaVideo, StorageClass: "DeepColdArchive", QualityScore: 80}
	id, rid, _, err := db.UpsertAssetReplica(item)
	if err != nil {
		t.Fatal(err)
	}
	rep, err := db.GetReplicaByID(rid)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.SetAssetTags(id, []string{"同学"}, nil, "user", 1); err != nil {
		t.Fatal(err)
	}
	root, err := db.LibraryRoot()
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "abc_班级.mp4")
	if err = os.WriteFile(path, body, 0600); err != nil {
		t.Fatal(err)
	}
	return db, rep, item, path, fmt.Sprintf("%x", sha256.Sum256(body))
}

func TestRegisterLibraryOriginal(t *testing.T) {
	db, rep, item, path, digest := libraryFixture(t)
	for range 2 {
		if err := db.RegisterLibraryOriginal(rep, path, digest); err != nil {
			t.Fatal(err)
		}
	}
	var localID, sourceID string
	err := db.sql.QueryRow(`SELECT r.id,r.source_id FROM replicas r JOIN sources s ON r.source_id=s.id
		WHERE r.asset_id=? AND r.uri=? AND r.sha256=? AND r.original_name=? AND r.status='active'
		AND s.kind='local' AND s.name='RollMori 原片库' AND s.location=?`, rep.AssetID, path, digest, rep.OriginalName, filepath.Dir(path)).Scan(&localID, &sourceID)
	if err != nil {
		t.Fatal(err)
	}
	// Both a local rescan and an unchanged multipart listing must keep the same asset.
	err = db.WithIngestBatch(func(ingest IngestFunc) error {
		for _, i := range []IngestItem{{SourceID: sourceID, URI: path, OriginalName: filepath.Base(path), SHA256: digest, SizeBytes: rep.SizeBytes, MediaType: domain.MediaVideo}, item} {
			id, _, _, e := ingest(i)
			if e != nil {
				return e
			}
			if id != rep.AssetID {
				return fmt.Errorf("rescan created %s", id)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	cloud, err := db.GetReplicaByID(rep.ID)
	if err != nil || cloud.SHA256 != rep.SHA256 || cloud.URI != rep.URI || cloud.AssetID != rep.AssetID {
		t.Fatalf("lost remote identity: %+v %v", cloud, err)
	}
	var canonical, sha string
	var assets, replicas, archives, origins int
	err = db.sql.QueryRow(`SELECT canonical_replica_id,primary_sha256,(SELECT count(*) FROM assets),
		(SELECT count(*) FROM replicas),(SELECT count(*) FROM archived_records),(SELECT count(*) FROM asset_origins)
		FROM assets WHERE id=?`, rep.AssetID).Scan(&canonical, &sha, &assets, &replicas, &archives, &origins)
	if err != nil || canonical != localID || sha != digest || assets != 1 || replicas != 2 || archives != 0 || origins != 2 {
		t.Fatalf("canonical=%s sha=%s assets=%d replicas=%d archives=%d origins=%d err=%v", canonical, sha, assets, replicas, archives, origins, err)
	}
	tags, err := db.GetTagsForAssets([]string{rep.AssetID})
	if err != nil || !slices.Contains(tags[rep.AssetID], "同学") {
		t.Fatal("lost user tags")
	}
	item.SHA256 = strings.Repeat("b", 64)
	if id, _, _, err := db.UpsertAssetReplica(item); err != nil || id == rep.AssetID {
		t.Fatal("changed object still linked")
	}
	if r, err := db.GetReplicaByID(localID); err != nil || r.AssetID != rep.AssetID || r.SHA256 != digest {
		t.Fatal("changed cloud object replaced local file")
	}
}

func TestLibraryRegistrationRejectsConflicts(t *testing.T) {
	for _, mode := range []string{"source", "uri", "sha", "size", "repointed", "changed-file", "outside-root", "symlink", "occupied", "digest-conflict", "source-conflict"} {
		t.Run(mode, func(t *testing.T) {
			db, rep, _, path, digest := libraryFixture(t)
			var err error
			switch mode {
			case "source":
				rep.SourceID = "changed"
			case "uri":
				rep.URI += "2"
			case "sha":
				rep.SHA256 = digest
			case "size":
				rep.SizeBytes++
			case "repointed":
				_, err = db.sql.Exec("UPDATE sources SET location='s3://other/' WHERE id=?", rep.SourceID)
			case "changed-file":
				err = os.WriteFile(path, []byte("modified video"), 0600)
			case "outside-root":
				old := path
				path = filepath.Join(t.TempDir(), "other.mp4")
				err = os.Rename(old, path)
			case "symlink":
				orig := path
				path = orig + "2"
				if err = os.Symlink(orig, path); err != nil {
					t.Skip(err)
				}
			case "source-conflict":
				_, err = db.UpsertSource("Other", domain.SourceLocal, filepath.Dir(path), 10)
			case "occupied", "digest-conflict":
				src, e := db.UpsertSource("Other", domain.SourceLocal, filepath.Dir(filepath.Dir(path)), 10)
				if e != nil {
					t.Fatal(e)
				}
				i := IngestItem{SourceID: src.ID, URI: path, SizeBytes: rep.SizeBytes, SHA256: strings.Repeat("f", 64)}
				if mode == "digest-conflict" {
					i.URI += "2"
					i.SHA256 = digest
				}
				_, _, _, err = db.UpsertAssetReplica(i)
			}
			if err != nil {
				t.Fatal(err)
			}
			if err = db.RegisterLibraryOriginal(rep, path, digest); err == nil {
				t.Fatal("unsafe registration")
			}
			var created int
			if err = db.sql.QueryRow("SELECT count(*) FROM sources WHERE name='RollMori 原片库'").Scan(&created); err != nil || created != 0 {
				t.Fatal("partial registration")
			}
		})
	}
}

func TestLibrarySourceAddresses(t *testing.T) {
	for _, tc := range []struct {
		location string
		want     bool
	}{
		{"s3://family/videos/", true},
		{"s3+https://oss-cn-shanghai.aliyuncs.com/virtual/family/homeroll-archive", true},
		{"s3+https://oss-cn-shanghai.aliyuncs.com/virtual/family/videos/homeroll-archive", true},
		{"s3+http://127.0.0.1:9000/path/family/videos/homeroll-archive", true},
		{"s3+https://oss-cn-shanghai.aliyuncs.com/virtual/family/video/homeroll-archive", false},
		{"s3+https://oss-cn-shanghai.aliyuncs.com/virtual/another/videos/homeroll-archive", false},
		{"s3+https://oss-cn-shanghai.aliyuncs.com/virtual/family/../homeroll-archive", false},
	} {
		if got := libraryCloudSource(tc.location, "s3://family/videos/班级.mp4"); got != tc.want {
			t.Errorf("%q got %t", tc.location, got)
		}
	}
}
