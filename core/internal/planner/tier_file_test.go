package planner

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
	"github.com/zhoushoujianwork/homeroll/core/internal/media"
)

const tierData = "original bytes"

func tierFixture(t *testing.T) (*ledger.DB, TierFile) {
	t.Helper()
	db, err := ledger.Open(filepath.Join(t.TempDir(), "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	src, err := db.UpsertSource("Local", domain.SourceLocal, t.TempDir(), 80)
	if err != nil {
		t.Fatal(err)
	}
	op := TierFile{Action: "copy", Source: filepath.Join(src.Location, "photo.jpg"), SourceRoot: src.Location, Size: int64(len(tierData)), Roots: []string{t.TempDir(), t.TempDir()}}
	if err = os.WriteFile(op.Source, []byte(tierData), 0600); err != nil {
		t.Fatal(err)
	}
	op.SHA256, err = media.HashFileSHA256(op.Source)
	if err != nil {
		t.Fatal(err)
	}
	_, op.ReplicaID, _, err = db.UpsertAssetReplica(ledger.IngestItem{SourceID: src.ID, URI: op.Source, OriginalName: "photo.jpg", SizeBytes: op.Size, SHA256: op.SHA256, MediaType: domain.MediaPhoto, Category: domain.CategoryFamily, DateSource: domain.DateSourceMTime})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range op.Roots {
		op.Targets = append(op.Targets, filepath.Join(r, "year", "photo.jpg"))
	}
	return db, op
}

func tierExpect(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil || string(got) != want {
		t.Fatalf("unexpected file %q: %q %v", path, got, err)
	}
}

func TestTierCopyAndRefuseSameVolume(t *testing.T) {
	db, op := tierFixture(t)
	if err := ApplyTierFile(t.Context(), db, op, false); err == nil {
		t.Fatal("no confirmation")
	}
	for _, p := range op.Targets {
		if _, err := os.Stat(filepath.Dir(p)); !os.IsNotExist(err) {
			t.Fatal("wrote without confirmation")
		}
	}
	for range 2 {
		if err := ApplyTierFile(t.Context(), db, op, true); err != nil {
			t.Fatal(err)
		}
		for _, p := range op.Targets {
			tierExpect(t, p, tierData)
		}
	}
	op.Action = "release"
	if err := CheckTierTargets(op); !errors.Is(err, errTierPeers) {
		t.Fatalf("same disk preview %v", err)
	}
	if err := ApplyTierFile(t.Context(), db, op, true); !errors.Is(err, errTierPeers) {
		t.Fatalf("same disk release %v", err)
	}
	tierExpect(t, op.Source, tierData)
}

func TestTierRefuseChanges(t *testing.T) {
	for _, test := range []string{"outside", "protected", "overlap", "symlink", "hardlink", "collision", "stale", "wrong-replica", "unmounted", "unknown"} {
		t.Run(test, func(t *testing.T) {
			db, op := tierFixture(t)
			root := op.Roots[0]
			op.Targets[0] = filepath.Join(root, "photo.jpg")
			other := "different data"
			switch test {
			case "outside":
				op.Targets[0] = filepath.Join(t.TempDir(), "photo.jpg")
			case "protected":
				op.Targets[0] = filepath.Join(root, "Apple.photoslibrary", "photo.jpg")
			case "overlap":
				op.Roots[0] = op.SourceRoot
				op.Targets[0] = filepath.Join(op.SourceRoot, "archive", "photo.jpg")
			case "symlink":
				if err := os.Symlink(t.TempDir(), filepath.Join(root, "linked")); err != nil {
					t.Skip(err)
				}
				op.Targets[0] = filepath.Join(root, "linked", "folder", "photo.jpg")
			case "hardlink":
				op.Targets[1] = filepath.Join(op.Roots[1], "photo.jpg")
				if err := os.Link(op.Source, op.Targets[0]); err != nil {
					t.Skip(err)
				}
				if err := CheckTierTargets(op); !errors.Is(err, media.ErrCopyUnverified) {
					t.Fatalf("source alias accepted: %v", err)
				}
			case "collision":
				if err := os.WriteFile(op.Targets[0], []byte(other), 0600); err != nil {
					t.Fatal(err)
				}
			case "stale":
				if err := os.WriteFile(op.Source, []byte(other), 0600); err != nil {
					t.Fatal(err)
				}
			case "wrong-replica":
				op.ReplicaID = "gone"
			case "unmounted":
				op.Roots[0] = filepath.Join(root, "missing")
				op.Targets[0] = filepath.Join(op.Roots[0], "photo.jpg")
			case "unknown":
				op.Action = "delete"
			}
			if err := ApplyTierFile(t.Context(), db, op, true); err == nil {
				t.Fatal("unsafe operation accepted")
			}
			if test == "collision" {
				tierExpect(t, op.Targets[0], other)
			}
			if test == "stale" {
				tierExpect(t, op.Source, other)
			} else {
				tierExpect(t, op.Source, tierData)
			}
			if _, err := os.Stat(op.Targets[1]); !os.IsNotExist(err) {
				t.Fatal("unexpected write")
			}
		})
	}
}

func TestTierReleaseAndUndo(t *testing.T) {
	// A fixture on a second filesystem is optional in single-volume CI.
	second := os.Getenv("HOMEROLL_TEST_SECOND_VOLUME")
	if second == "" {
		t.Skip("set HOMEROLL_TEST_SECOND_VOLUME to a disposable directory on another filesystem")
	}
	dir, err := os.MkdirTemp(second, "tier-copy-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	db, op := tierFixture(t)
	op.Roots[1] = dir
	op.Targets[1] = filepath.Join(dir, "photo.jpg")
	if err = ApplyTierFile(t.Context(), db, op, true); err != nil {
		t.Fatal(err)
	}
	op.Action = "release"
	if err = CheckTierTargets(op); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(op.Targets[1], []byte("different data"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = ApplyTierFile(t.Context(), db, op, true); err == nil {
		t.Fatal("accepted changed peer")
	}
	tierExpect(t, op.Source, tierData)
	if err = os.WriteFile(op.Targets[1], []byte(tierData), 0600); err != nil {
		t.Fatal(err)
	}
	if err = ApplyTierFile(t.Context(), db, op, true); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(op.Source); !os.IsNotExist(err) {
		t.Fatal("source still present")
	}
	logs, err := db.ListCleanupLogs(10)
	if err != nil || len(logs) != 1 || logs[0].ReplicaID != op.ReplicaID {
		t.Fatalf("missing trash log %v", err)
	}
	tierExpect(t, logs[0].TrashedURI, tierData)
	if _, err = RestoreTrashedItem(db, logs[0].ID); err != nil {
		t.Fatal(err)
	}
	tierExpect(t, op.Source, tierData)
	for _, p := range op.Targets {
		tierExpect(t, p, tierData)
	}
}
