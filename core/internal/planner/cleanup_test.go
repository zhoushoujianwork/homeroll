package planner_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/zhoushoujianwork/homeroll/core/internal/connector"
	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
	"github.com/zhoushoujianwork/homeroll/core/internal/ledger"
	"github.com/zhoushoujianwork/homeroll/core/internal/planner"
)

func TestSafeTrashCleanupAndOneClickRestore(t *testing.T) {
	tmp := t.TempDir()
	db, err := ledger.Open(filepath.Join(tmp, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	// Isolate Trash destination to temp HOME so tests never pollute real ~/.Trash
	t.Setenv("HOME", tmp)

	dirA := filepath.Join(tmp, "srcA")
	dirB := filepath.Join(tmp, "srcB")
	_ = os.MkdirAll(dirA, 0o755)
	_ = os.MkdirAll(dirB, 0o755)

	origPath := filepath.Join(dirA, "IMG_20260501_100000.jpg")
	dupPath := filepath.Join(dirB, "IMG_20260501_copy.jpg")
	_ = os.WriteFile(origPath, []byte("same-photo-bytes-12345"), 0o644)
	_ = os.WriteFile(dupPath, []byte("same-photo-bytes-12345"), 0o644)

	if _, err := connector.ScanLocalDirectory(db, "主库", domain.SourceLocal, dirA); err != nil {
		t.Fatal(err)
	}
	if _, err := connector.ScanLocalDirectory(db, "一刻导出", domain.SourceYiKeImport, dirB); err != nil {
		t.Fatal(err)
	}

	// 1. Dry-run preview
	plan, err := planner.BuildCleanupPlan(db, "all", 8, nil)
	if err != nil {
		t.Fatalf("BuildCleanupPlan: %v", err)
	}
	if plan.GroupCount != 1 || plan.TrashableCount != 1 {
		t.Fatalf("expected 1 group & 1 trashable item, got %+v", plan)
	}
	cand := plan.Groups[0].Redundant[0]
	if cand.URI != dupPath {
		t.Fatalf("expected lower-priority YiKe copy %s to be redundant, got %s", dupPath, cand.URI)
	}

	// 2. Unconfirmed execution must fail
	if _, err := planner.ExecuteTrashCleanup(db, []planner.CleanupActionItem{{
		ReplicaID:     cand.ReplicaID,
		KeepReplicaID: cand.KeepReplicaID,
	}}, false); err == nil {
		t.Fatalf("expected error when confirm=false")
	}

	// 3. Confirmed execution moves ONLY redundant copy to trash (master intact)
	res, err := planner.ExecuteTrashCleanup(db, []planner.CleanupActionItem{{
		ReplicaID:     cand.ReplicaID,
		KeepReplicaID: cand.KeepReplicaID,
	}}, true)
	if err != nil {
		t.Fatalf("ExecuteTrashCleanup: %v", err)
	}
	if res.TrashedCount != 1 || len(res.Logs) != 1 {
		t.Fatalf("unexpected cleanup result: %+v", res)
	}
	if _, err := os.Stat(origPath); err != nil {
		t.Fatalf("master file must remain untouched: %v", err)
	}
	if _, err := os.Stat(dupPath); !os.IsNotExist(err) {
		t.Fatalf("redundant copy should have moved out of original path")
	}
	if _, err := os.Stat(res.Logs[0].TrashedURI); err != nil {
		t.Fatalf("trashed file must exist in trash for undo: %v", err)
	}

	// Duplicate clusters should now be 0
	dupsAfter, _ := db.ListDuplicateClusters()
	if len(dupsAfter) != 0 {
		t.Fatalf("expected 0 duplicate clusters after cleanup, got %d", len(dupsAfter))
	}

	// 4. One-click restore brings the file right back
	restored, err := planner.RestoreTrashedItem(db, res.Logs[0].ID)
	if err != nil {
		t.Fatalf("RestoreTrashedItem: %v", err)
	}
	if restored.Status != "restored" {
		t.Fatalf("expected restored status, got %+v", restored)
	}
	if _, err := os.Stat(dupPath); err != nil {
		t.Fatalf("restored file must exist at original path: %v", err)
	}
	dupsRestored, _ := db.ListDuplicateClusters()
	if len(dupsRestored) != 1 {
		t.Fatalf("expected duplicate cluster restored, got %d", len(dupsRestored))
	}
}
