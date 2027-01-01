package server

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
)

const albumPath = "archive/workspace"

func TestWorkspaceAlbumUnconfigured(t *testing.T) {
	f := newAutoFixture(t, 1)
	var p workspacePage
	f.call(albumPath, nil, 200, &p)
	if p.Items == nil || len(p.Items) != 0 || p.Revision == "" || p.Workspace != "" {
		t.Fatal(p)
	}
	f.call(albumPath+"?ready=invalid", nil, 400, nil)
	f.call(albumPath+"?offset=-1", nil, 400, nil)
	f.call(workPreview, autoBody{"action": "ready", "revision": p.Revision}, 409, nil)
}

func TestWorkspaceAlbum(t *testing.T) {
	f, state, ssd := workFixture(t, 21)
	// Seed a duplicate within this workspace to verify per-content grouping.
	reps, err := f.db.ListActiveLocalReplicasForAlignment()
	if err != nil || len(reps) != 21 {
		t.Fatal(err)
	}
	for i, r := range append(reps, reps[0]) {
		dst := filepath.Join(ssd, filepath.Base(r.URI))
		if i == 21 {
			dst = filepath.Join(ssd, "duplicate.jpg")
		}
		data, err := os.ReadFile(r.URI)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(dst, data, 0600); err != nil {
			t.Fatal(err)
		}
		if _, _, _, err = f.db.UpsertAssetReplica(ledger.IngestItem{SourceID: state.Layout.Workspace, URI: dst, OriginalName: filepath.Base(dst), SizeBytes: r.SizeBytes, SHA256: r.SHA256}); err != nil {
			t.Fatal(err)
		}
	}
	get := func(query string) workspacePage {
		t.Helper()
		var p workspacePage
		f.call(albumPath+query, nil, 200, &p)
		return p
	}
	p := get("")
	if p.Ready != 0 || p.Pending != 21 || len(p.Items) != 20 || p.NextOffset != 20 || p.Workspace != state.Layout.Workspace || len(get("?offset=20").Items) != 1 {
		t.Fatal(p)
	}
	item := p.Items[0]
	if item.ReplicaID == "" || !tierUnder(ssd, item.Source) || item.OriginalName != filepath.Base(item.Source) {
		t.Fatal(item)
	}
	image := "media/file?replica_id=" + item.ReplicaID + "&workspace="
	f.call(image+p.Workspace, nil, 200, nil)
	f.call(image+"other", nil, 404, nil)
	f.call("media/file?replica_id="+reps[0].ID+"&workspace="+p.Workspace, nil, 404, nil)
	mark := autoBody{"revision": p.Revision, "asset_id": item.AssetID, "sha256": item.SHA256}
	f.call(albumPath, mark, 400, nil)
	mark["ready"] = true
	mark["revision"] = "stale"
	f.call(albumPath, mark, 409, nil)
	mark["revision"] = p.Revision
	mark["asset_id"] = "other"
	f.call(albumPath, mark, 409, nil)
	mark["asset_id"] = item.AssetID
	data, err := os.ReadFile(item.Source)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(item.Source, make([]byte, len(data)), 0600); err != nil {
		t.Fatal(err)
	}
	f.call(albumPath, mark, 409, nil)
	f.call(image+p.Workspace, nil, 404, nil)
	if err = os.WriteFile(item.Source, data, 0600); err != nil {
		t.Fatal(err)
	}
	f.call(albumPath, mark, 200, nil)
	ready := get("?ready=true")
	if ready.Ready != 1 || ready.Pending != 20 || len(ready.Items) != 1 || ready.Items[0] != item || get("?ready=false").NextOffset != 0 {
		t.Fatal(ready)
	}
	if m, err := f.db.WorkspaceReady(t.Context(), reps[0].SourceID); err != nil || len(m) != 0 {
		t.Fatal(m, err)
	}
	preview := autoBody{"action": "ready", "revision": p.Revision}
	f.call(workPreview, preview, 409, nil)
	if err = os.Mkdir(f.cfg.TargetLocation, 0700); err != nil {
		t.Fatal(err)
	}
	var b tierBatch
	f.call(workPreview, preview, 200, &b)
	if len(b.Items) != 1 || b.Items[0].Source != item.Source {
		t.Fatal(b)
	}
	apply := autoBody{"preview_id": b.ID, "confirm": true, "selected_indices": []int{0}}
	mark["ready"] = false
	f.call(albumPath, mark, 200, nil)
	f.call(workApply, apply, 409, nil)
	if get("").Pending != 21 {
		t.Fatal("undo did not restore the item")
	}
	if _, err := os.Stat(b.Items[0].Targets[0]); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	mark["ready"] = true
	f.call(albumPath, mark, 200, nil)
	f.call(workPreview, preview, 200, &b)
	f.call(workApply, autoBody{"preview_id": b.ID, "confirm": true}, 400, nil)
	apply["preview_id"] = b.ID
	f.call(workApply, apply, 200, nil)
	if _, err = os.Stat(b.Items[0].Targets[0]); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(item.Source); err != nil {
		t.Fatal(err)
	}
	if after := get(""); after.Pending != 20 || after.Ready != 0 {
		t.Fatal(after)
	}
	f.call(albumPath, mark, 409, nil)
}
