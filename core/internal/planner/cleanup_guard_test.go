package planner_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	"github.com/zhoushoujianwork/rollmori/core/internal/media"
	"github.com/zhoushoujianwork/rollmori/core/internal/planner"
)

// Two exact groups have similar, non-identical content. Keep them out of
// burst grouping, which has its own explicitly confirmed execution path.
func cleanupPairs(t *testing.T) (*ledger.DB, []domain.Replica) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	db, err := ledger.Open(filepath.Join(dir, "index.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	src, err := db.UpsertSource("Local", domain.SourceLocal, dir, 90)
	if err != nil {
		t.Fatal(err)
	}
	var reps []domain.Replica
	for i, name := range []string{"first.jpg", "copy.jpg", "second.jpg", "other.jpg"} {
		path := filepath.Join(dir, name)
		content := []byte{'A' + byte(i/2), 1, 2, 3}
		if err := os.WriteFile(path, content, 0600); err != nil {
			t.Fatal(err)
		}
		sha, err := media.HashFileSHA256(path)
		if err != nil {
			t.Fatal(err)
		}
		_, id, _, err := db.UpsertAssetReplica(ledger.IngestItem{
			URI: path, SourceID: src.ID, OriginalName: name, SizeBytes: int64(len(content)),
			SHA256: sha, PerceptualHash: []string{"5a2d49381e04bfde", "5a2d49381e04bfdf"}[i/2],
			MediaType: domain.MediaPhoto, Category: domain.CategoryScreenshot, QualityScore: 100 - i,
		})
		if err != nil {
			t.Fatal(err)
		}
		r, err := db.GetReplicaByID(id)
		if err != nil {
			t.Fatal(err)
		}
		reps = append(reps, r)
	}
	return db, reps
}

func expectSkipped(t *testing.T, db *ledger.DB, items ...planner.CleanupActionItem) {
	t.Helper()
	got, err := planner.ExecuteTrashCleanup(db, items, true)
	if err != nil || got.TrashedCount != 0 || len(got.Logs) != 0 || got.SkippedCount != len(items) {
		t.Fatalf("unsafe cleanup was not refused: %+v, err=%v", got, err)
	}
}

func TestVisualMatchesCannotBecomeCleanupTargets(t *testing.T) {
	db, r := cleanupPairs(t)
	sc, err := db.ListSimilarClusters(8)
	if err != nil || len(sc) != 1 {
		t.Fatalf("missing visual comparison: %v, err=%v", sc, err)
	}
	for scope, n := range map[string]int{"similar": 0, "all": 2, "exact": 2, "everything": 2} {
		plan, err := planner.BuildCleanupPlan(db, scope, 8, nil)
		if err != nil || plan.TrashableCount != n || plan.GroupCount != n || plan.ReclaimableBytes != int64(n*4) {
			t.Fatalf("scope %q: %+v, err=%v", scope, plan, err)
		}
		for _, g := range plan.Groups {
			if g.ClusterKind != "exact" {
				t.Fatalf("unexpected actionable group: %+v", g)
			}
		}
	}
	plan, err := planner.BuildCleanupPlanWithOptions(db, planner.CleanupPreviewOptions{
		Scope: "exact", AssetID: r[0].AssetID, KeepOverrides: map[string]string{r[0].AssetID: r[1].ID},
	})
	if err != nil || plan.GroupCount != 1 || plan.TrashableCount != 1 || plan.Groups[0].KeepReplicaID != r[1].ID {
		t.Fatalf("single-group preview: %+v, err=%v", plan, err)
	}
	expectSkipped(t, db, planner.CleanupActionItem{ReplicaID: r[2].ID, KeepReplicaID: r[0].ID, Reason: "连拍精选"})
	expectSkipped(t, db, planner.CleanupActionItem{ReplicaID: r[2].ID, KeepReplicaID: r[0].ID, ClusterKind: "burst", ClusterID: "bst_" + r[0].AssetID})
	expectSkipped(t, db, planner.CleanupActionItem{ReplicaID: r[1].ID, KeepReplicaID: r[0].ID, ClusterKind: "similar"})
	expectSkipped(t, db, planner.CleanupActionItem{ReplicaID: r[1].ID, KeepReplicaID: r[0].ID, ClusterID: r[2].AssetID})
	expectSkipped(t, db, planner.CleanupActionItem{ReplicaID: r[1].ID, KeepReplicaID: r[0].ID}, planner.CleanupActionItem{ReplicaID: r[0].ID, KeepReplicaID: r[1].ID})
}

func TestExactCleanupRechecksBothLocalFiles(t *testing.T) {
	for _, kind := range []string{"changed-keep", "changed-candidate", "hard-link", "symbolic-link", "missing", "directory", "remote-keep"} {
		t.Run(kind, func(t *testing.T) {
			db, r := cleanupPairs(t)
			item := planner.CleanupActionItem{ReplicaID: r[1].ID, KeepReplicaID: r[0].ID}
			keep, candidate := r[0].URI, r[1].URI
			var err error
			switch kind {
			case "changed-keep":
				err = os.WriteFile(keep, []byte("same"), 0600) // Same size, stale index.
			case "changed-candidate":
				err = os.WriteFile(candidate, []byte("size"), 0600)
			case "remote-keep":
				_, item.KeepReplicaID, _, err = db.UpsertAssetReplica(ledger.IngestItem{
					SourceID: r[0].SourceID, URI: "apple-photos://asset/remote",
					SHA256: r[0].SHA256, SizeBytes: r[0].SizeBytes, MediaType: domain.MediaPhoto,
				})
			default:
				if err := os.Rename(keep, keep+".old"); err != nil {
					t.Fatal(err)
				}
				switch kind {
				case "hard-link":
					err = os.Link(candidate, keep)
				case "symbolic-link":
					err = os.Symlink(candidate, keep)
				case "directory":
					err = os.Mkdir(keep, 0700)
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			if kind != "changed-keep" && kind != "changed-candidate" && kind != "remote-keep" {
				plan, err := planner.BuildCleanupPlanWithOptions(db, planner.CleanupPreviewOptions{Scope: "exact", AssetID: r[0].AssetID})
				if err != nil || plan.TrashableCount != 0 || plan.SkippedOfflineCount != 1 {
					t.Fatalf("unsafe preview: %+v, err=%v", plan, err)
				}
			}
			expectSkipped(t, db, item)
			if _, err := os.Stat(candidate); err != nil {
				t.Fatalf("candidate must remain in place: %v", err)
			}
		})
	}
}

func TestCleanupInvalidatesChangedKeepAndNeverOverwritesOnRestore(t *testing.T) {
	db, r := cleanupPairs(t)
	keep := r[0]
	extra := filepath.Join(filepath.Dir(keep.URI), "extra.jpg")
	body, err := os.ReadFile(keep.URI)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(extra, body, 0600); err != nil {
		t.Fatal(err)
	}
	_, extraID, _, err := db.UpsertAssetReplica(ledger.IngestItem{SourceID: keep.SourceID, URI: extra, SHA256: keep.SHA256, SizeBytes: keep.SizeBytes, MediaType: domain.MediaPhoto})
	if err != nil {
		t.Fatal(err)
	}

	// An existing trashed item with the same name must also survive.
	home := filepath.Dir(keep.URI)
	trashDir := filepath.Join(home, ".homeroll", "trash", time.Now().Format("2006-01-02"))
	if err := os.MkdirAll(trashDir, 0700); err != nil {
		t.Fatal(err)
	}
	oldTrash := filepath.Join(trashDir, filepath.Base(r[1].URI))
	if err := os.WriteFile(oldTrash, []byte("older copy"), 0600); err != nil {
		t.Fatal(err)
	}
	changed := false
	result, err := planner.ExecuteTrashCleanupWithProgress(context.Background(), db, []planner.CleanupActionItem{
		{ReplicaID: r[1].ID, KeepReplicaID: keep.ID}, {ReplicaID: extraID, KeepReplicaID: keep.ID},
	}, true, 0, func(p planner.CleanupProgress) {
		if !changed && p.TrashedCount == 1 {
			if err := os.WriteFile(keep.URI, []byte("abcd"), 0600); err != nil {
				t.Fatal(err)
			}
			changed = true
		}
	})
	if err != nil || result.TrashedCount != 1 || result.SkippedCount != 1 {
		t.Fatalf("changed keep must invalidate verification: %+v err=%v", result, err)
	}
	old, err := os.ReadFile(oldTrash)
	if err != nil || string(old) != "older copy" {
		t.Fatalf("existing trash file changed: %q, err=%v", old, err)
	}
	moved := result.Logs[0]
	if err := os.WriteFile(moved.OriginalURI, []byte("new contents"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := planner.RestoreTrashedItem(db, moved.ID); err == nil {
		t.Fatal("restore overwrote an existing destination")
	}
	existing, err := os.ReadFile(moved.OriginalURI)
	if err != nil || string(existing) != "new contents" {
		t.Fatalf("existing file changed: %s, err=%v", existing, err)
	}
	if _, err := os.Stat(moved.TrashedURI); err != nil {
		t.Fatal("trashed copy must remain recoverable")
	}
}

func TestManagedLibraryFilesAreNeitherCandidatesNorKeptCopies(t *testing.T) {
	db, r := cleanupPairs(t)
	src := r[0]
	dir := filepath.Dir(src.URI)
	bundle := filepath.Join(dir, "System.PhotosLibrary", "originals")
	if err := os.MkdirAll(bundle, 0700); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(src.URI)
	if err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(dir, "innocent-looking")
	if err := os.Symlink(bundle, alias); err != nil {
		t.Fatal(err)
	}
	for i, loc := range []string{bundle, alias} {
		name := []string{"protected.jpg", "via-symlink.jpg"}[i]
		path := filepath.Join(loc, name)
		if err := os.WriteFile(path, body, 0600); err != nil {
			t.Fatal(err)
		}
		_, id, _, err := db.UpsertAssetReplica(ledger.IngestItem{
			SourceID: src.SourceID, URI: path, OriginalName: name, SHA256: src.SHA256,
			SizeBytes: src.SizeBytes, MediaType: domain.MediaPhoto,
		})
		if err != nil {
			t.Fatal(err)
		}
		expectSkipped(t, db, planner.CleanupActionItem{ReplicaID: id, KeepReplicaID: src.ID})
		expectSkipped(t, db, planner.CleanupActionItem{ReplicaID: src.ID, KeepReplicaID: id})
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("library file moved: %v", err)
		}
	}
	plan, err := planner.BuildCleanupPlanWithOptions(db, planner.CleanupPreviewOptions{Scope: "exact", AssetID: src.AssetID})
	if err != nil || plan.TrashableCount != 1 {
		t.Fatalf("unexpected protected library preview: %+v, err=%v", plan, err)
	}
	for _, c := range plan.Groups[0].Redundant {
		if c.ReplicaID != r[1].ID && (c.Action == "move_to_trash" || !strings.Contains(c.Reason, "系统图库")) {
			t.Fatalf("managed-library preview missing protection: %+v", c)
		}
	}

	// A once-ordinary undo destination can become a link to a library later.
	undoDir := filepath.Join(dir, "uploads")
	if err := os.Mkdir(undoDir, 0700); err != nil {
		t.Fatal(err)
	}
	undoPath := filepath.Join(undoDir, "undo.jpg")
	if err := os.WriteFile(undoPath, body, 0600); err != nil {
		t.Fatal(err)
	}
	_, id, _, err := db.UpsertAssetReplica(ledger.IngestItem{SourceID: src.SourceID, URI: undoPath, SHA256: src.SHA256, SizeBytes: src.SizeBytes, MediaType: domain.MediaPhoto})
	if err != nil {
		t.Fatal(err)
	}
	got, err := planner.ExecuteTrashCleanup(db, []planner.CleanupActionItem{{ReplicaID: id, KeepReplicaID: src.ID}}, true)
	if err != nil || len(got.Logs) != 1 {
		t.Fatalf("ordinary file could not be moved: %+v err=%v", got, err)
	}
	if err := os.Rename(undoDir, undoDir+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(bundle, undoDir); err != nil {
		t.Fatal(err)
	}
	if _, err := planner.RestoreTrashedItem(db, got.Logs[0].ID); err == nil || !strings.Contains(err.Error(), "unsafe") {
		t.Fatalf("undo into a library must be refused: %v", err)
	}
	if _, err := os.Stat(got.Logs[0].TrashedURI); err != nil {
		t.Fatal(err)
	}
}

func TestSequenceFramesProtectedEvenWithoutPreview(t *testing.T) {
	db, r := cleanupPairs(t)
	src := r[0]
	body, err := os.ReadFile(src.URI)
	if err != nil {
		t.Fatal(err)
	}
	for _, files := range [][2]string{{"FrAmE_000267.jpg", "photo.jpg"}, {"ordinary.jpg", "frame-123.exr"}} {
		path := filepath.Join(filepath.Dir(src.URI), files[0])
		if err := os.WriteFile(path, body, 0600); err != nil {
			t.Fatal(err)
		}
		_, id, _, err := db.UpsertAssetReplica(ledger.IngestItem{
			SourceID: src.SourceID, URI: path, OriginalName: files[1], SHA256: src.SHA256,
			SizeBytes: src.SizeBytes, MediaType: domain.MediaPhoto,
		})
		if err != nil {
			t.Fatal(err)
		}
		expectSkipped(t, db, planner.CleanupActionItem{ReplicaID: id, KeepReplicaID: src.ID})
		expectSkipped(t, db, planner.CleanupActionItem{ReplicaID: src.ID, KeepReplicaID: id})
		expectSkipped(t, db, planner.CleanupActionItem{ReplicaID: id, KeepReplicaID: src.ID, ClusterKind: "post_align"})

		// Historic cleanup records still support undo.
		dst := path + ".trash"
		if err := os.Rename(path, dst); err != nil {
			t.Fatal(err)
		}
		rep, err := db.GetReplicaByID(id)
		if err != nil {
			t.Fatal(err)
		}
		log, err := db.MarkReplicaTrashed(rep, dst, "legacy")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := planner.RestoreTrashedItem(db, log.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(path); err != nil {
			t.Fatal(err)
		}
	}
	plan, err := planner.BuildCleanupPlanWithOptions(db, planner.CleanupPreviewOptions{Scope: "exact", AssetID: src.AssetID})
	if err != nil || plan.TrashableCount != 1 {
		t.Fatalf("only the ordinary copy should be eligible: %+v, err=%v", plan, err)
	}
}
