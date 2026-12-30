package planner_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/connector"
	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	"github.com/zhoushoujianwork/rollmori/core/internal/media"
	"github.com/zhoushoujianwork/rollmori/core/internal/planner"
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
	if ids, ok := res.EventPayload(db)["removed_asset_ids"].([]string); !ok || len(ids) != 0 {
		t.Fatalf("asset must stay visible while its master remains active: %v", ids)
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
		if srcID == srcLocal.ID {
			var err error
			sha, err = media.HashFileSHA256(uri)
			if err != nil {
				t.Fatal(err)
			}
		}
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
	remote := ingest(srcApple.ID, "apple-photos://asset/A2", "IMG_2002.HEIC", "5555555555555555555555555555555555555555555555555555555555555555", "BURST_REMOTE_1", 400000, 80)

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

	// 3. "everything" scope must deduplicate replicas across exact + bursts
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
			ClusterKind:   c.ClusterKind,
			ClusterID:     c.ClusterID,
			ReplicaID:     c.ReplicaID,
			KeepReplicaID: c.KeepReplicaID,
			Reason:        c.Reason,
		})
	}
	// Even a genuine burst cannot be cleaned by an old similarity request
	// or by guessing the stack ID.
	missingKind := actions[0]
	missingKind.ClusterKind = ""
	missingKind.ClusterID = ""
	expectSkipped(t, db, missingKind)
	wrongStack := actions[0]
	wrongStack.ClusterID = "bst_other"
	expectSkipped(t, db, wrongStack)
	// A cancelled job must only report the moved frame, not the skipped
	// read-only frame or the pending second local frame.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	partial := append([]planner.CleanupActionItem{{ReplicaID: remote, KeepReplicaID: rep2}}, actions...)
	result, err := planner.ExecuteTrashCleanupWithProgress(ctx, db, partial, true, 0, func(p planner.CleanupProgress) {
		if p.TrashedCount == 1 {
			cancel()
		}
	})
	if err != context.Canceled || result.SkippedCount != 1 || len(result.Logs) != 1 {
		t.Fatalf("unexpected partial burst cleanup: %+v, %v", result, err)
	}
	if ids, ok := result.EventPayload(db)["removed_asset_ids"].([]string); !ok || len(ids) != 1 || ids[0] != result.Logs[0].AssetID {
		t.Fatalf("unexpected partial burst delta: %v", ids)
	}
	if _, err := planner.RestoreTrashedItem(db, result.Logs[0].ID); err != nil {
		t.Fatal(err)
	}
	if ids, ok := result.EventPayload(db)["removed_asset_ids"].([]string); !ok || len(ids) != 0 {
		t.Fatalf("restored assets must stay visible: %v", ids)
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

func TestPostAlignCleanupKeepOneSourceAndArchiveOnly(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	db, err := ledger.Open(filepath.Join(tmp, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	srcA := filepath.Join(tmp, "srcA")
	srcB := filepath.Join(tmp, "srcB")
	archiveDir := filepath.Join(tmp, "ArchiveDrive")
	_ = os.MkdirAll(srcA, 0o755)
	_ = os.MkdirAll(srcB, 0o755)
	_ = os.MkdirAll(archiveDir, 0o755)

	p1A := filepath.Join(srcA, "IMG_20260501_100000.jpg")
	p1B := filepath.Join(srcB, "IMG_20260501_dup.jpg")
	p2A := filepath.Join(srcA, "IMG_20260502_110000.jpg")
	_ = os.WriteFile(p1A, []byte("photo-one-payload-bytes-0001"), 0o644)
	_ = os.WriteFile(p1B, []byte("photo-one-payload-bytes-0001"), 0o644)
	_ = os.WriteFile(p2A, []byte("photo-two-payload-bytes-0002"), 0o644)

	if _, err := connector.ScanLocalDirectory(db, "主库", domain.SourceLocal, srcA); err != nil {
		t.Fatal(err)
	}
	if _, err := connector.ScanLocalDirectory(db, "备份盘", domain.SourceYiKeImport, srcB); err != nil {
		t.Fatal(err)
	}

	if _, err := db.SaveArchiveConfig(domain.ArchiveConfig{
		TargetKind:        domain.SourceLocal,
		TargetLocation:    archiveDir,
		VolumeName:        "ArchiveDrive",
		ScreenshotMode:    "original",
		ScreenshotQuality: 78,
		ScreenshotMaxEdge: 1920,
		BurstMode:         "all",
		KeepOneSource:     true,
	}); err != nil {
		t.Fatal(err)
	}

	syncPlan, err := planner.BuildArchivePlanWithOptions(db, domain.SourceLocal, archiveDir, true, planner.PlanOptions{
		ScreenshotMode: "original",
		BurstMode:      "all",
	})
	if err != nil {
		t.Fatal(err)
	}
	applyRes, err := planner.ApplyLocalPlan(db, syncPlan.ID, true)
	if err != nil || applyRes.CopiedCount != 2 {
		t.Fatalf("ApplyLocalPlan: err=%v res=%+v", err, applyRes)
	}

	// Also scan archiveDir as a local source to prove replicas inside target_location are NEVER proposed or trashed.
	if _, err := connector.ScanLocalDirectory(db, "ArchiveSource", domain.SourceLocal, archiveDir); err != nil {
		t.Fatal(err)
	}

	// 1. post_align with keep_one_source=true (default from config):
	// Keeps 1 canonical source copy for each of the 2 archived assets, and proposes trashing ONLY the extra duplicate p1B.
	planKeepOne, err := planner.BuildCleanupPlanWithOptions(db, planner.CleanupPreviewOptions{
		Scope: "post_align",
	})
	if err != nil {
		t.Fatalf("BuildCleanupPlanWithOptions(keep_one=true): %v", err)
	}
	if planKeepOne.KeepOneSource == nil || !*planKeepOne.KeepOneSource {
		t.Fatalf("expected keep_one_source=true, got %+v", planKeepOne.KeepOneSource)
	}
	if planKeepOne.ArchiveOnline == nil || !*planKeepOne.ArchiveOnline {
		t.Fatalf("expected archive_online=true, got %+v", planKeepOne.ArchiveOnline)
	}
	if planKeepOne.KeptSourceCount != 2 || planKeepOne.GroupCount != 1 || planKeepOne.TrashableCount != 1 {
		t.Fatalf("unexpected keep_one_source=true plan: %+v", planKeepOne)
	}
	candKeepOne := planKeepOne.Groups[0].Redundant[0]
	if candKeepOne.URI != p1B || candKeepOne.KeepReplicaID == "" || candKeepOne.KeepArchivePath == "" {
		t.Fatalf("unexpected candidate in keep_one_source=true: %+v", candKeepOne)
	}

	// Execute & undo restore in keep_one_source=true mode
	execKeepOne, err := planner.ExecuteTrashCleanup(db, []planner.CleanupActionItem{{
		ReplicaID:       candKeepOne.ReplicaID,
		KeepReplicaID:   candKeepOne.KeepReplicaID,
		KeepArchivePath: candKeepOne.KeepArchivePath,
	}}, true)
	if err != nil || execKeepOne.TrashedCount != 1 {
		t.Fatalf("ExecuteTrashCleanup(keep_one=true): err=%v res=%+v", err, execKeepOne)
	}
	if _, err := os.Stat(p1A); err != nil {
		t.Fatalf("kept source p1A must remain on disk: %v", err)
	}
	if _, err := os.Stat(p1B); !os.IsNotExist(err) {
		t.Fatalf("redundant duplicate p1B should have moved to trash")
	}
	if _, err := planner.RestoreTrashedItem(db, execKeepOne.Logs[0].ID); err != nil {
		t.Fatalf("RestoreTrashedItem(keep_one=true): %v", err)
	}
	if _, err := os.Stat(p1B); err != nil {
		t.Fatalf("restored p1B must exist on disk: %v", err)
	}

	// 2. post_align with keep_one_source=false:
	// Proposes trashing all 3 local source copies outside archiveDir while keeping ONLY archive copies.
	keepFalse := false
	planArchiveOnly, err := planner.BuildCleanupPlanWithOptions(db, planner.CleanupPreviewOptions{
		Scope:         "post_align",
		KeepOneSource: &keepFalse,
	})
	if err != nil {
		t.Fatalf("BuildCleanupPlanWithOptions(keep_one=false): %v", err)
	}
	if planArchiveOnly.KeepOneSource == nil || *planArchiveOnly.KeepOneSource {
		t.Fatalf("expected keep_one_source=false, got %+v", planArchiveOnly.KeepOneSource)
	}
	if planArchiveOnly.KeptSourceCount != 0 || planArchiveOnly.GroupCount != 2 || planArchiveOnly.TrashableCount != 3 {
		t.Fatalf("unexpected keep_one_source=false plan: %+v", planArchiveOnly)
	}

	var archiveOnlyActions []planner.CleanupActionItem
	var oneArchivePath string
	var oneSourceRepID string
	for _, g := range planArchiveOnly.Groups {
		if g.KeepReplicaID != "" || g.KeepArchivePath == "" {
			t.Fatalf("expected archive-only group without keep_replica_id, got %+v", g)
		}
		for _, c := range g.Redundant {
			if strings.HasPrefix(c.URI, archiveDir) {
				t.Fatalf("archive copy must NEVER be proposed for trash: %s", c.URI)
			}
			if c.Action != "move_to_trash" || c.KeepReplicaID != "" || c.KeepArchivePath == "" {
				t.Fatalf("unexpected archive-only candidate: %+v", c)
			}
			oneArchivePath = c.KeepArchivePath
			oneSourceRepID = c.ReplicaID
			archiveOnlyActions = append(archiveOnlyActions, planner.CleanupActionItem{
				ReplicaID:       c.ReplicaID,
				KeepArchivePath: c.KeepArchivePath,
			})
		}
	}

	// 3. Safety checks BEFORE trashing:
	// 3a. Spoofed keep_archive_path pointing to an unrelated existing file must be refused
	spoofPath := filepath.Join(tmp, "unrelated.jpg")
	_ = os.WriteFile(spoofPath, []byte("unrelated-bytes"), 0o644)
	spoofRes, err := planner.ExecuteTrashCleanup(db, []planner.CleanupActionItem{{
		ReplicaID:       oneSourceRepID,
		KeepArchivePath: spoofPath,
	}}, true)
	if err != nil || spoofRes.TrashedCount != 0 || spoofRes.SkippedCount != 1 {
		t.Fatalf("spoofed keep_archive_path must be refused: err=%v res=%+v", err, spoofRes)
	}

	// 3b. Attempting to trash a replica located inside archiveDir must be refused
	var archiveReplicaID string
	dups, _ := db.ListDuplicateClusters()
	for _, d := range dups {
		for _, r := range d.Replicas {
			if strings.HasPrefix(r.URI, archiveDir) {
				archiveReplicaID = r.ID
				break
			}
		}
	}
	if archiveReplicaID == "" {
		t.Fatalf("expected to find scanned archive replica in ledger")
	}
	selfArchiveRes, err := planner.ExecuteTrashCleanup(db, []planner.CleanupActionItem{{
		ReplicaID:       archiveReplicaID,
		KeepArchivePath: oneArchivePath,
	}}, true)
	if err != nil || selfArchiveRes.TrashedCount != 0 || selfArchiveRes.SkippedCount != 1 {
		t.Fatalf("trashing replica inside archive target must be refused: err=%v res=%+v", err, selfArchiveRes)
	}

	// 3c. Execute archive-only cleanup & verify all 3 local sources move to Trash while archive copies remain intact
	execArchOnly, err := planner.ExecuteTrashCleanup(db, archiveOnlyActions, true)
	if err != nil || execArchOnly.TrashedCount != 3 || len(execArchOnly.Logs) != 3 {
		t.Fatalf("ExecuteTrashCleanup(keep_one=false): err=%v res=%+v", err, execArchOnly)
	}
	for _, srcFile := range []string{p1A, p1B, p2A} {
		if _, err := os.Stat(srcFile); !os.IsNotExist(err) {
			t.Fatalf("expected source %s to be moved to trash", srcFile)
		}
	}
	if _, err := os.Stat(oneArchivePath); err != nil {
		t.Fatalf("archived file must remain intact: %v", err)
	}

	// Restore all 3 via 1-click Undo
	for _, logEntry := range execArchOnly.Logs {
		if _, err := planner.RestoreTrashedItem(db, logEntry.ID); err != nil {
			t.Fatalf("RestoreTrashedItem(%s): %v", logEntry.ID, err)
		}
	}
	for _, srcFile := range []string{p1A, p1B, p2A} {
		if _, err := os.Stat(srcFile); err != nil {
			t.Fatalf("expected restored source %s to exist: %v", srcFile, err)
		}
	}

	// 4. Corrupted (size mismatch) archive file must be skipped & refused
	origArchiveBytes, err := os.ReadFile(oneArchivePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(oneArchivePath, []byte("short"), 0o644); err != nil {
		t.Fatal(err)
	}
	corruptPlan, err := planner.BuildPostAlignCleanupPlan(db, archiveDir, &keepFalse)
	if err != nil {
		t.Fatal(err)
	}
	if corruptPlan.SkippedOfflineCount == 0 {
		t.Fatalf("expected corrupted archive file to increment skipped_offline_count: %+v", corruptPlan)
	}
	corruptExec, err := planner.ExecuteTrashCleanup(db, []planner.CleanupActionItem{{
		ReplicaID:       oneSourceRepID,
		KeepArchivePath: oneArchivePath,
	}}, true)
	if err != nil || corruptExec.TrashedCount != 0 || corruptExec.SkippedCount != 1 {
		t.Fatalf("corrupted archive file must refuse cleanup: err=%v res=%+v", err, corruptExec)
	}
	// Restore archive bytes, then simulate offline archive drive (remove archiveDir)
	_ = os.WriteFile(oneArchivePath, origArchiveBytes, 0o644)
	if err := os.RemoveAll(archiveDir); err != nil {
		t.Fatal(err)
	}
	offlinePlan, err := planner.BuildPostAlignCleanupPlan(db, archiveDir, &keepFalse)
	if err != nil {
		t.Fatal(err)
	}
	if offlinePlan.ArchiveOnline == nil || *offlinePlan.ArchiveOnline {
		t.Fatalf("expected archive_online=false when archive dir missing")
	}
	if offlinePlan.TrashableCount != 0 || offlinePlan.SkippedOfflineCount != 3 {
		t.Fatalf("expected 0 trashable & 3 skipped_offline when drive offline, got %+v", offlinePlan)
	}
	offlineExec, err := planner.ExecuteTrashCleanup(db, archiveOnlyActions, true)
	if err != nil || offlineExec.TrashedCount != 0 || offlineExec.SkippedCount != 3 {
		t.Fatalf("offline archive drive must refuse cleanup: err=%v res=%+v", err, offlineExec)
	}
}

func TestExecuteTrashCleanupWithProgressAndCancel(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	db, err := ledger.Open(filepath.Join(tmp, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	dirA := filepath.Join(tmp, "dirA")
	dirB := filepath.Join(tmp, "dirB")
	_ = os.MkdirAll(dirA, 0o755)
	_ = os.MkdirAll(dirB, 0o755)

	for i := 0; i < 4; i++ {
		body := []byte(fmt.Sprintf("duplicate-content-item-%02d", i))
		_ = os.WriteFile(filepath.Join(dirA, fmt.Sprintf("IMG_%02d.jpg", i)), body, 0o644)
		_ = os.WriteFile(filepath.Join(dirB, fmt.Sprintf("DUP_%02d.jpg", i)), body, 0o644)
	}

	if _, err := connector.ScanLocalDirectory(db, "DirA", domain.SourceLocal, dirA); err != nil {
		t.Fatal(err)
	}
	if _, err := connector.ScanLocalDirectory(db, "DirB", domain.SourceYiKeImport, dirB); err != nil {
		t.Fatal(err)
	}

	plan, err := planner.BuildCleanupPlan(db, "exact", 8, nil)
	if err != nil || plan.TrashableCount != 4 {
		t.Fatalf("expected 4 trashable exact duplicates, err=%v plan=%+v", err, plan)
	}

	var items []planner.CleanupActionItem
	for _, g := range plan.Groups {
		for _, c := range g.Redundant {
			items = append(items, planner.CleanupActionItem{
				ReplicaID:     c.ReplicaID,
				KeepReplicaID: c.KeepReplicaID,
			})
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	progressCalls := 0
	res, err := planner.ExecuteTrashCleanupWithProgress(ctx, db, items, true, 5*time.Millisecond, func(p planner.CleanupProgress) {
		progressCalls++
		if p.TrashedCount >= 1 {
			cancel()
		}
	})
	if err != context.Canceled {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if res.TrashedCount < 1 || res.TrashedCount >= 4 || len(res.Logs) != res.TrashedCount || progressCalls == 0 {
		t.Fatalf("unexpected cancelled cleanup result: res=%+v progressCalls=%d", res, progressCalls)
	}
	next, err := planner.ExecuteTrashCleanup(db, items[res.TrashedCount:], true)
	if err != nil || next.TrashedCount != 4-res.TrashedCount {
		t.Fatal(next, err)
	}
	batches, err := db.CleanupBatches(context.Background())
	if err != nil || len(batches) != 2 || batches[0].Count != next.TrashedCount || batches[1].BatchID != res.Logs[0].BatchID {
		t.Fatal(batches, err)
	}
	for _, entry := range next.Logs {
		if entry.BatchID != batches[0].BatchID || entry.BatchID == res.Logs[0].BatchID {
			t.Fatal(entry)
		}
	}
	// Already trashed item must be restorable via Undo
	if _, err := planner.RestoreTrashedItem(db, res.Logs[0].ID); err != nil {
		t.Fatalf("RestoreTrashedItem after cancel: %v", err)
	}
}

func TestMobileInboxReleasePlanAndArchiveBothSafety(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	db, err := ledger.Open(filepath.Join(tmp, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	inboxDir := filepath.Join(tmp, "MobileInbox")
	archiveDir := filepath.Join(tmp, "UnifiedArchive")
	if err := os.MkdirAll(archiveDir, 0o755); err != nil {
		t.Fatal(err)
	}

	devA, err := db.CreateMobileDevice("Alice iPhone", "iPhone 17", "iPhone18,3", "iOS 26.3", "ios", "0.1.0", "token-alice")
	if err != nil {
		t.Fatal(err)
	}
	devB, err := db.CreateMobileDevice("Bob iPhone", "iPhone 16", "iPhone17,3", "iOS 26.3", "ios", "0.1.0", "token-bob")
	if err != nil {
		t.Fatal(err)
	}

	devADir := filepath.Join(inboxDir, "Alice iPhone", "2026-12")
	devBDir := filepath.Join(inboxDir, "Bob iPhone", "2026-12")
	if err := os.MkdirAll(devADir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(devBDir, 0o755); err != nil {
		t.Fatal(err)
	}

	srcA, err := db.UpsertMobileDeviceSource(devA, filepath.Join(inboxDir, "Alice iPhone"), 65)
	if err != nil {
		t.Fatal(err)
	}
	srcB, err := db.UpsertMobileDeviceSource(devB, filepath.Join(inboxDir, "Bob iPhone"), 65)
	if err != nil {
		t.Fatal(err)
	}

	writeStaged := func(srcID, dir, name string, data []byte) (string, string, string) {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
		sha, err := media.HashFileSHA256(p)
		if err != nil {
			t.Fatal(err)
		}
		assetID, repID, _, err := db.UpsertAssetReplica(ledger.IngestItem{
			SourceID:     srcID,
			URI:          p,
			OriginalName: name,
			SizeBytes:    int64(len(data)),
			SHA256:       sha,
			MediaType:    domain.MediaPhoto,
			CaptureTime:  time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC),
			DateSource:   domain.DateSourceEXIF,
			DateReliable: true,
			Category:     domain.CategoryFamily,
			QualityScore: 80,
		})
		if err != nil {
			t.Fatal(err)
		}
		return p, assetID, repID
	}

	pathA1, _, _ := writeStaged(srcA.ID, devADir, "IMG_A1.jpg", []byte("alice-photo-one-payload"))
	pathB1, _, _ := writeStaged(srcB.ID, devBDir, "IMG_B1.jpg", []byte("bob-photo-one-payload-longer"))

	// 1. Before archive is configured, nothing is releasable; all staged files are skipped safely.
	statsBefore, err := planner.ComputeMobileInboxStats(db, inboxDir, "")
	if err != nil {
		t.Fatal(err)
	}
	if statsBefore.StagingCount != 2 || statsBefore.ReleasableCount != 0 {
		t.Fatalf("unexpected stats before archive config: %+v", statsBefore)
	}
	planBefore, err := planner.BuildMobileInboxReleasePlan(db, inboxDir, "")
	if err != nil {
		t.Fatal(err)
	}
	if planBefore.Scope != "mobile_inbox" || planBefore.TrashableCount != 0 || planBefore.SkippedOfflineCount != 2 {
		t.Fatalf("unexpected plan before archive config: %+v", planBefore)
	}

	// 2. Configure ArchiveBoth (local + cloud) and archive local target.
	cfg, err := db.SaveArchiveConfig(domain.ArchiveConfig{
		TargetKind:     domain.ArchiveBoth,
		TargetLocation: archiveDir,
		CloudLocation:  "s3+https://example.org/virtual/family/homeroll-archive",
		Cloud: &domain.ArchiveCloud{
			Endpoint: "https://example.org",
			Bucket:   "family",
		},
		ScreenshotMode: "original",
		BurstMode:      "all",
		KeepOneSource:  true,
	})
	if err != nil {
		t.Fatal(err)
	}
	plans, err := planner.BuildArchiveTargets(db, cfg)
	if err != nil || len(plans) != 2 {
		t.Fatalf("BuildArchiveTargets: err=%v plans=%+v", err, plans)
	}
	applyRes, err := planner.ApplyLocalTarget(context.Background(), db, plans[0], true, nil)
	if err != nil || applyRes.CopiedCount != 2 {
		t.Fatalf("ApplyLocalTarget: err=%v res=%+v", err, applyRes)
	}

	// Add a 3rd unarchived staging file for Alice after archive ran.
	pathA2, _, _ := writeStaged(srcA.ID, devADir, "IMG_A2_unarchived.jpg", []byte("alice-unarchived-photo"))

	// 3. Stats & device-scoped preview:
	// All devices: 3 staged, 2 releasable. Alice only: 2 staged, 1 releasable.
	statsAll, err := planner.ComputeMobileInboxStats(db, inboxDir, "")
	if err != nil {
		t.Fatal(err)
	}
	if statsAll.StagingCount != 3 || statsAll.ReleasableCount != 2 {
		t.Fatalf("expected 3 staged & 2 releasable across all devices, got %+v", statsAll)
	}
	statsAlice, err := planner.ComputeMobileInboxStats(db, inboxDir, devA.ID)
	if err != nil {
		t.Fatal(err)
	}
	if statsAlice.StagingCount != 2 || statsAlice.ReleasableCount != 1 {
		t.Fatalf("expected 2 staged & 1 releasable for Alice, got %+v", statsAlice)
	}

	planAlice, err := planner.BuildMobileInboxReleasePlan(db, inboxDir, devA.ID)
	if err != nil {
		t.Fatal(err)
	}
	if planAlice.TrashableCount != 1 || planAlice.SkippedOfflineCount != 1 || planAlice.ArchiveOnline == nil || !*planAlice.ArchiveOnline {
		t.Fatalf("unexpected Alice release plan: %+v", planAlice)
	}

	// 4. Execute release for Alice in ArchiveBoth mode -> moves ONLY archived pathA1 to Trash;
	// pathA2 (unarchived) and pathB1 (Bob) remain intact; archive copy remains intact; Undo restores pathA1!
	var items []planner.CleanupActionItem
	var keepArchivePath string
	for _, g := range planAlice.Groups {
		for _, c := range g.Redundant {
			if c.Action == "move_to_trash" {
				keepArchivePath = c.KeepArchivePath
				items = append(items, planner.CleanupActionItem{
					ClusterKind:     c.ClusterKind,
					ClusterID:       c.ClusterID,
					ReplicaID:       c.ReplicaID,
					KeepArchivePath: c.KeepArchivePath,
					Reason:          c.Reason,
				})
			}
		}
	}
	execRes, err := planner.ExecuteTrashCleanup(db, items, true)
	if err != nil || execRes.TrashedCount != 1 || len(execRes.Logs) != 1 {
		t.Fatalf("ExecuteTrashCleanup(mobile_inbox, ArchiveBoth): err=%v res=%+v", err, execRes)
	}
	if _, err := os.Stat(pathA1); !os.IsNotExist(err) {
		t.Fatalf("expected archived staging file %s moved to trash", pathA1)
	}
	if _, err := os.Stat(pathA2); err != nil {
		t.Fatalf("unarchived staging file %s must stay untouched: %v", pathA2, err)
	}
	if _, err := os.Stat(pathB1); err != nil {
		t.Fatalf("other device staging file %s must stay untouched: %v", pathB1, err)
	}
	if _, err := os.Stat(keepArchivePath); err != nil {
		t.Fatalf("unified archive file %s must stay intact: %v", keepArchivePath, err)
	}

	// Undo restores pathA1 back to inbox
	if _, err := planner.RestoreTrashedItem(db, execRes.Logs[0].ID); err != nil {
		t.Fatalf("RestoreTrashedItem: %v", err)
	}
	if _, err := os.Stat(pathA1); err != nil {
		t.Fatalf("expected restored staging file %s: %v", pathA1, err)
	}

	// 5. Simulate offline archive drive -> plan must mark 0 trashable and refuse execution.
	if err := os.RemoveAll(archiveDir); err != nil {
		t.Fatal(err)
	}
	offlinePlan, err := planner.BuildMobileInboxReleasePlan(db, inboxDir, "")
	if err != nil {
		t.Fatal(err)
	}
	if offlinePlan.ArchiveOnline == nil || *offlinePlan.ArchiveOnline {
		t.Fatalf("expected archive_online=false when archive dir missing")
	}
	if offlinePlan.TrashableCount != 0 || offlinePlan.SkippedOfflineCount != 3 {
		t.Fatalf("expected 0 trashable & 3 skipped when archive offline, got %+v", offlinePlan)
	}
	offlineExec, err := planner.ExecuteTrashCleanup(db, items, true)
	if err != nil || offlineExec.TrashedCount != 0 || offlineExec.SkippedCount != 1 {
		t.Fatalf("offline archive must refuse mobile_inbox release: err=%v res=%+v", err, offlineExec)
	}
}
