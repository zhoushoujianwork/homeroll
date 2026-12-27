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

func TestBurstCleanupPlanAndEverythingScope(t *testing.T) {
	tmp := t.TempDir()
	db, err := ledger.Open(filepath.Join(tmp, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	t.Setenv("HOME", tmp)

	burstDir := filepath.Join(tmp, "bursts")
	_ = os.MkdirAll(burstDir, 0o755)

	// Create 3 local burst frames sharing a burst_id (frame 2 is largest -> recommended cover)
	f1 := filepath.Join(burstDir, "IMG_1001.jpg")
	f2 := filepath.Join(burstDir, "IMG_1002.jpg")
	f3 := filepath.Join(burstDir, "IMG_1003.jpg")
	_ = os.WriteFile(f1, []byte("burst-frame-1-small"), 0o644)
	_ = os.WriteFile(f2, []byte("burst-frame-2-largest-sharpest-cover-shot-bytes"), 0o644)
	_ = os.WriteFile(f3, []byte("burst-frame-3-med-size"), 0o644)

	srcLocal, err := db.UpsertSource("Local Bursts", domain.SourceLocal, burstDir, 90)
	if err != nil {
		t.Fatal(err)
	}
	srcApple, err := db.UpsertSource("Apple Photos", domain.SourceApplePhotos, "apple-photos://library", 80)
	if err != nil {
		t.Fatal(err)
	}

	ingest := func(srcID, uri, name, sha, burstID string, size int64, quality int) string {
		_, repID, _, err := db.UpsertAssetReplica(ledger.IngestItem{
			SourceID:       srcID,
			URI:            uri,
			OriginalName:   name,
			SizeBytes:      size,
			SHA256:         sha,
			PerceptualHash: "0123456789abcdef",
			Width:          4000,
			Height:         3000,
			MediaType:      domain.MediaPhoto,
			DateSource:     domain.DateSourceEXIF,
			DateReliable:   true,
			BurstID:        burstID,
			Category:       domain.CategoryFamily,
			QualityScore:   quality,
		})
		if err != nil {
			t.Fatal(err)
		}
		return repID
	}

	rep1 := ingest(srcLocal.ID, f1, "IMG_1001.jpg", "1111111111111111111111111111111111111111111111111111111111111111", "BURST_LOCAL_1", int64(len("burst-frame-1-small")), 80)
	rep2 := ingest(srcLocal.ID, f2, "IMG_1002.jpg", "2222222222222222222222222222222222222222222222222222222222222222", "BURST_LOCAL_1", int64(len("burst-frame-2-largest-sharpest-cover-shot-bytes")), 95)
	_ = ingest(srcLocal.ID, f3, "IMG_1003.jpg", "3333333333333333333333333333333333333333333333333333333333333333", "BURST_LOCAL_1", int64(len("burst-frame-3-med-size")), 85)

	// Remote Apple Photos burst stack (2 frames)
	_ = ingest(srcApple.ID, "apple-photos://asset/A1", "IMG_2001.HEIC", "4444444444444444444444444444444444444444444444444444444444444444", "BURST_REMOTE_1", 500000, 95)
	_ = ingest(srcApple.ID, "apple-photos://asset/A2", "IMG_2002.HEIC", "5555555555555555555555555555555555555555555555555555555555555555", "BURST_REMOTE_1", 400000, 80)

	// 1. Bursts scope preview
	burstPlan, err := planner.BuildCleanupPlan(db, "bursts", 0, nil)
	if err != nil {
		t.Fatalf("BuildCleanupPlan(bursts): %v", err)
	}
	if burstPlan.MaxDistance != 14 {
		t.Fatalf("expected default burst max_distance=14, got %d", burstPlan.MaxDistance)
	}
	if burstPlan.GroupCount != 2 || burstPlan.TrashableCount != 2 || burstPlan.SkippedRemoteCount != 1 {
		t.Fatalf("unexpected burst cleanup plan: %+v", burstPlan)
	}

	var localBurstGrp planner.CleanupGroup
	for _, g := range burstPlan.Groups {
		if g.ClusterKind != "burst" {
			t.Fatalf("expected cluster_kind=burst, got %s", g.ClusterKind)
		}
		if g.KeepReplicaID == rep2 {
			localBurstGrp = g
		}
	}
	if localBurstGrp.ClusterID == "" || len(localBurstGrp.Redundant) != 2 {
		t.Fatalf("expected local burst group with cover %s and 2 redundant frames, got %+v", rep2, burstPlan.Groups)
	}

	// 2. Keep override switches kept frame to rep1
	ovPlan, err := planner.BuildCleanupPlan(db, "bursts", 12, map[string]string{localBurstGrp.ClusterID: rep1})
	if err != nil {
		t.Fatal(err)
	}
	if ovPlan.MaxDistance != 12 {
		t.Fatalf("expected explicit burst max_distance=12, got %d", ovPlan.MaxDistance)
	}
	foundOverride := false
	for _, g := range ovPlan.Groups {
		if g.ClusterID == localBurstGrp.ClusterID && g.KeepReplicaID == rep1 {
			foundOverride = true
		}
	}
	if !foundOverride {
		t.Fatalf("expected keep_overrides to keep %s", rep1)
	}

	// 3. "everything" scope must deduplicate replicas across similar + bursts
	everythingPlan, err := planner.BuildCleanupPlan(db, "everything", 8, nil)
	if err != nil {
		t.Fatalf("BuildCleanupPlan(everything): %v", err)
	}
	seen := map[string]bool{}
	for _, g := range everythingPlan.Groups {
		for _, c := range g.Redundant {
			if seen[c.ReplicaID] {
				t.Fatalf("replica %s double-counted in everything scope", c.ReplicaID)
			}
			seen[c.ReplicaID] = true
		}
	}

	// 4. Execute safe trash cleanup on the 2 non-best local burst frames
	var actions []planner.CleanupActionItem
	for _, c := range localBurstGrp.Redundant {
		actions = append(actions, planner.CleanupActionItem{
			ReplicaID:     c.ReplicaID,
			KeepReplicaID: c.KeepReplicaID,
			Reason:        c.Reason,
		})
	}
	execRes, err := planner.ExecuteTrashCleanup(db, actions, true)
	if err != nil {
		t.Fatalf("ExecuteTrashCleanup bursts: %v", err)
	}
	if execRes.TrashedCount != 2 {
		t.Fatalf("expected 2 trashed burst frames, got %+v", execRes)
	}
	if _, err := os.Stat(f2); err != nil {
		t.Fatalf("best burst cover frame must remain untouched: %v", err)
	}
	if _, err := os.Stat(f1); !os.IsNotExist(err) {
		t.Fatalf("non-best burst frame 1 should be moved to trash")
	}
}
