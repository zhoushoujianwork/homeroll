package server

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
)

const workPreview = "archive/tiers/run/preview"
const workApply = "archive/tiers/run/apply"

func workFixture(t *testing.T, n int) (*autoFixture, tierState, string) {
	t.Helper()
	f := newAutoFixture(t, n)
	path := t.TempDir()
	src, err := f.db.UpsertSource("SSD", domain.SourceLocal, path, 1)
	if err != nil {
		t.Fatal(err)
	}
	var state tierState
	f.call("archive/tiers", nil, 200, &state)
	for _, action := range []string{"stage", "finish"} {
		f.call(workPreview, autoBody{"revision": state.Revision, "action": action}, 409, nil)
	}
	var input string
	for _, node := range state.Nodes {
		if node.Location == f.source {
			input = node.ID
		}
	}
	draft := tierLayout{Levels: [][]string{{input}, {src.ID}, state.Layout.Levels[1]}, Release: map[string]string{src.ID: "after"}, Workspace: src.ID}
	req := autoBody{"revision": state.Revision, "layout": draft}
	f.call("archive/tiers/preview", req, 400, nil)
	draft.Release[src.ID] = "keep"
	var preview tierBatch
	f.call("archive/tiers/preview", req, 200, &preview)
	f.call("archive/tiers/apply", autoBody{"preview_id": preview.ID, "confirm": true}, 200, &state)
	if state.Layout.Workspace != src.ID {
		t.Fatal(state)
	}
	f.call(workPreview, autoBody{"revision": state.Revision, "action": "copy"}, 409, nil)
	return f, state, path
}

func TestTierWorkspaceSelection(t *testing.T) {
	f, state, ssd := workFixture(t, 23)
	preview := func(action string, offset int) tierBatch {
		t.Helper()
		var b tierBatch
		f.call(workPreview, autoBody{"revision": state.Revision, "action": action, "offset": offset}, 200, &b)
		return b
	}
	first := preview("stage", 0)
	second := preview("stage", 20)
	if len(first.Items) != 20 || first.NextOffset != 20 || len(second.Items) != 3 || second.NextOffset != 0 {
		t.Fatal(first, second)
	}
	apply := autoBody{"preview_id": first.ID, "confirm": true, "selected_indices": []int{1}}
	f.call(workApply, apply, 409, nil)
	apply["preview_id"] = second.ID
	delete(apply, "selected_indices")
	f.call(workApply, apply, 400, nil)
	for _, bad := range []any{nil, []int{}, []any{nil}, []int{-1}, []int{3}, []float64{0.5}, []int{0, 0}} {
		apply["selected_indices"] = bad
		f.call(workApply, apply, 400, nil)
	}
	apply["selected_indices"] = []int{1, 2}
	var result struct {
		Completed int
		Warnings  []string
	}
	f.call(workApply, apply, 200, &result)
	if result.Completed != 2 || len(result.Warnings) != 0 {
		t.Fatal(result)
	}
	f.call(workApply, apply, 409, nil)
	for i, item := range second.Items {
		if len(item.Targets) != 1 || !tierUnder(ssd, item.Targets[0]) || item.OriginalName != filepath.Base(item.Source) {
			t.Fatal(item)
		}
		if _, err := os.Stat(item.Targets[0]); (i == 0 && !os.IsNotExist(err)) || (i > 0 && err != nil) {
			t.Fatal(i, err)
		}
		if _, err := os.Stat(item.Source); err != nil {
			t.Fatal(err)
		}
	}
	if m, _, err := f.db.ListArchivedAssetIDsForTarget(ssd); err != nil || len(m) != 0 {
		t.Fatal(m, err)
	}
	if b := preview("stage", 20); len(b.Items) != 1 || b.Items[0].Source != second.Items[0].Source {
		t.Fatal(b)
	}
	if err := os.MkdirAll(f.cfg.TargetLocation, 0700); err != nil {
		t.Fatal(err)
	}
	finish := preview("finish", 0)
	if len(finish.Items) != 2 {
		t.Fatal(finish)
	}
	for _, item := range finish.Items {
		if !tierUnder(ssd, item.Source) || len(item.Targets) != 1 || !tierUnder(f.cfg.TargetLocation, item.Targets[0]) || (item.OriginalName != second.Items[1].OriginalName && item.OriginalName != second.Items[2].OriginalName) {
			t.Fatal(item)
		}
	}
	apply["preview_id"] = finish.ID
	apply["selected_indices"] = []int{1}
	f.call(workApply, apply, 200, &result)
	if result.Completed != 1 {
		t.Fatal(result)
	}
	if b := preview("finish", 0); len(b.Items) != 1 || b.Items[0].Source != finish.Items[0].Source {
		t.Fatal(b)
	}
	if _, err := os.Stat(finish.Items[1].Source); err != nil {
		t.Fatal(err)
	}
	if m, _, err := f.db.ListArchivedAssetIDsForTarget(f.cfg.TargetLocation); err != nil || len(m) != 1 {
		t.Fatal(m, err)
	}
}

func TestTierWorkspaceGuards(t *testing.T) {
	f, state, ssd := workFixture(t, 3)
	if err := os.WriteFile(filepath.Join(f.source, "frame_123.jpg"), []byte("sequence"), 0600); err != nil {
		t.Fatal(err)
	}
	f.scan()
	reps, err := f.db.ListActiveLocalReplicasForAlignment()
	if err != nil {
		t.Fatal(err)
	}
	byPath := map[string]domain.Replica{}
	for _, rep := range reps {
		byPath[rep.URI] = rep
	}
	r := byPath[f.photo(0)]
	if err := f.db.UpsertArchivedRecord(domain.ArchivedRecord{AssetID: r.AssetID, ReplicaID: r.ID, TargetLocation: f.cfg.TargetLocation, PrimarySHA256: r.SHA256}); err != nil {
		t.Fatal(err)
	}
	r = byPath[f.photo(1)]
	_, id, _, err := f.db.UpsertAssetReplica(ledger.IngestItem{SourceID: r.SourceID, URI: r.URI + ".old", OriginalName: "old.jpg", SizeBytes: r.SizeBytes, SHA256: r.SHA256})
	if err != nil {
		t.Fatal(err)
	}
	old, err := f.db.GetReplicaByID(id)
	if err != nil {
		t.Fatal(err)
	}
	log, err := f.db.MarkReplicaTrashed(old, filepath.Join(f.source, ".trash"), "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.db.SetDeletionScope(log.ID, "local_archive"); err != nil {
		t.Fatal(err)
	}
	var b tierBatch
	f.call(workPreview, autoBody{"revision": state.Revision, "action": "stage"}, 200, &b)
	if len(b.Items) != 1 || b.Items[0].Source != f.photo(2) {
		t.Fatal(b)
	}
	if err := os.Rename(ssd, filepath.Join(t.TempDir(), "old")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(ssd, 0700); err != nil {
		t.Fatal(err)
	}
	var result struct {
		Completed int
		Warnings  []string
	}
	f.call(workApply, autoBody{"preview_id": b.ID, "confirm": true, "selected_indices": []int{0}}, 200, &result)
	if result.Completed != 0 || len(result.Warnings) == 0 {
		t.Fatal(result)
	}
}

func TestTierWorkspaceCurrentArchivesOnly(t *testing.T) {
	f, state, ssd := workFixture(t, 3)
	reps, err := f.db.ListActiveLocalReplicasForAlignment()
	if err != nil || len(reps) != 3 {
		t.Fatal(reps, err)
	}
	cloud := "s3://example"
	state.Nodes = append(state.Nodes, tierNode{ID: "cloud", Kind: "s3-oss", Location: cloud, CanTarget: true})
	state.Layout.Levels[2] = append(state.Layout.Levels[2], "cloud")
	for i, loc := range []string{cloud, "s3://retired"} {
		r := reps[i]
		if err := f.db.UpsertArchivedRecord(domain.ArchivedRecord{AssetID: r.AssetID, ReplicaID: r.ID, TargetKind: domain.SourceS3OSS, TargetLocation: loc, PrimarySHA256: r.SHA256}); err != nil {
			t.Fatal(err)
		}
	}
	// An ordinary indexed file in the work folder already covers the SSD.
	r := reps[2]
	data, err := os.ReadFile(r.URI)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(ssd, "existing.jpg")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := f.db.UpsertAssetReplica(ledger.IngestItem{SourceID: state.Layout.Workspace, URI: path, OriginalName: "existing.jpg", SizeBytes: r.SizeBytes, SHA256: r.SHA256}); err != nil {
		t.Fatal(err)
	}
	b, err := f.planTierRun(t.Context(), state, "stage")
	if err != nil || len(b.Items) != 1 || b.Items[0].Source != reps[1].URI || b.Cloud != nil {
		t.Fatal(b, err)
	}
	for i, n := range state.Nodes {
		if n.ID == state.Layout.Workspace {
			state.Nodes[i].Location = filepath.Join(f.cfg.TargetLocation, "nested")
		}
	}
	if err := validateTierLayout(state.Nodes, state.Layout); err == nil {
		t.Fatal("accepted nested workspace")
	}
}
