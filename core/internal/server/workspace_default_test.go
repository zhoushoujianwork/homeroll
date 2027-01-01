package server

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
)

func TestWorkspaceDefaultPersistenceAndSafety(t *testing.T) {
	f := newAutoFixture(t, 2)
	other := t.TempDir()
	second, err := f.db.UpsertSource("another", domain.SourceLocal, other, 1)
	if err != nil {
		t.Fatal(err)
	}
	disks := map[string]workspaceDisk{
		f.source: {volume: "first", ssd: true, free: 10},
		other:    {volume: "second", ssd: true, free: 99},
	}
	f.workspaceProbe = func(path string, _ bool) workspaceDisk { return disks[path] }
	read := func() tierState {
		t.Helper()
		var st tierState
		f.call("archive/tiers", nil, 200, &st)
		return st
	}
	first := read()
	id := first.Layout.Workspace
	if !first.WorkspaceAuto || first.WorkspaceDisabled || id == "" || id == second.ID || first.Layout.Levels[1][0] != id || first.Layout.Release[id] != "keep" {
		t.Fatal(first)
	}
	if _, err := os.Stat(f.cfg.TargetLocation); !os.IsNotExist(err) {
		t.Fatal("created archive directory")
	}
	if files, err := os.ReadDir(f.source); err != nil || len(files) != 2 {
		t.Fatal("modified workspace")
	}
	newSource, err := f.db.UpsertSource("new", domain.SourceLocal, t.TempDir(), 1)
	if err != nil {
		t.Fatal(err)
	}
	disks[newSource.Location] = workspaceDisk{volume: "third", ssd: true, free: 1000}
	restart := &Server{db: f.db, workspaceProbe: f.workspaceProbe}
	next, err := restart.loadTierState()
	if err != nil || next.Layout.Workspace != id || !next.WorkspaceAuto || len(next.Warnings) != 1 {
		t.Fatal(next, err)
	}
	save := func(state tierState, l tierLayout) tierState {
		t.Helper()
		var p tierBatch
		f.call("archive/tiers/preview", autoBody{"revision": state.Revision, "layout": l}, 200, &p)
		f.call("archive/tiers/apply", autoBody{"preview_id": p.ID, "confirm": true}, 200, nil)
		return read()
	}
	next.Layout.Release[newSource.ID] = "after"
	next = save(next, next.Layout)
	if !next.WorkspaceAuto {
		t.Fatal(next)
	}
	disks[f.source] = workspaceDisk{volume: "different", ssd: true, free: 100}
	bad := read()
	if bad.Layout.Workspace != id || bad.Revision == next.Revision || !bad.WorkspaceAuto {
		t.Fatal(bad)
	}
	for _, node := range bad.Nodes {
		if node.ID == id && node.Online {
			t.Fatal(node)
		}
	}
	for _, action := range []string{"stage", "copy", "ready", "finish", "workspace_release", "release"} {
		f.call(workPreview, autoBody{"revision": bad.Revision, "action": action}, 409, nil)
	}
	f.call("archive/workspace", nil, 409, nil)
	manual := tierLayout{Workspace: second.ID, Levels: [][]string{{id, newSource.ID}, {second.ID}, bad.Layout.Levels[2]}}
	st := save(bad, manual)
	if st.WorkspaceAuto || st.Layout.Workspace != second.ID || st.WorkspaceDisabled {
		t.Fatal(st)
	}
	if _, err := f.db.UpsertSource("fourth", domain.SourceLocal, t.TempDir(), 1); err != nil {
		t.Fatal(err)
	}
	st = read()
	if st.Layout.Workspace != second.ID || st.Layout.Release[newSource.ID] != "keep" {
		t.Fatal(st)
	}
	off := tierLayout{Levels: [][]string{append(st.Layout.Levels[0], second.ID), st.Layout.Levels[2]}}
	st = save(st, off)
	if st.WorkspaceAuto || !st.WorkspaceDisabled || st.Layout.Workspace != "" {
		t.Fatal(st)
	}
	if _, err := f.db.UpsertSource("fifth", domain.SourceLocal, t.TempDir(), 1); err != nil {
		t.Fatal(err)
	}
	if st = read(); !st.WorkspaceDisabled || st.Layout.Workspace != "" {
		t.Fatal(st)
	}
}

func TestWorkspaceDefaultWithoutTarget(t *testing.T) {
	f := newAutoFixture(t, 1)
	if _, err := f.db.SaveArchiveConfig(domain.ArchiveConfig{}); err != nil {
		t.Fatal(err)
	}
	ssd := t.TempDir()
	src, err := f.db.UpsertSource("empty", domain.SourceLocal, ssd, 1)
	if err != nil {
		t.Fatal(err)
	}
	f.workspaceProbe = func(path string, _ bool) workspaceDisk {
		if path == ssd {
			return workspaceDisk{volume: "a", ssd: true, free: 42}
		}
		return workspaceDisk{}
	}
	st, err := f.loadTierState()
	if err != nil || st.Layout.Workspace != src.ID || len(st.Layout.Levels[2]) != 0 {
		t.Fatal(st, err)
	}
	var stage tierBatch
	f.call(workPreview, autoBody{"revision": st.Revision, "action": "stage"}, 200, &stage)
	f.call(workApply, autoBody{"preview_id": stage.ID, "confirm": true, "selected_indices": []int{0}}, 200, nil)
	var p workspacePage
	f.call("archive/workspace", nil, 200, &p)
	if !p.WorkspaceAuto || p.Pending != 1 {
		t.Fatal(p)
	}
	f.call(workPreview, autoBody{"revision": st.Revision, "action": "finish"}, 409, nil)
	if _, err := f.db.SaveArchiveConfig(f.cfg); err != nil {
		t.Fatal(err)
	}
	st, err = f.loadTierState()
	if err != nil || st.Layout.Workspace != src.ID || len(st.Layout.Levels[2]) != 1 || len(st.Warnings) != 1 {
		t.Fatal(st, err)
	}
}

func TestWorkspaceLegacyBinding(t *testing.T) {
	f, st, path := workFixture(t, 1)
	saved, err := json.Marshal(savedTiers{Inventory: tierInventory(st.Nodes), Layout: st.Layout})
	if err != nil || f.db.SetSetting(tierSetting, string(saved)) != nil {
		t.Fatal(err)
	}
	if _, err := f.db.UpsertSource("new", domain.SourceLocal, t.TempDir(), 1); err != nil {
		t.Fatal(err)
	}
	next, err := f.loadTierState()
	if err != nil || next.Layout.Workspace != st.Layout.Workspace || next.WorkspaceAuto || next.binding == nil || next.binding.Location != path {
		t.Fatal(next, err)
	}
}

func TestWorkspaceRejectsUnsafeCandidates(t *testing.T) {
	f := newAutoFixture(t, 1)
	for _, d := range []workspaceDisk{{ssd: true, free: 99}, {volume: "v", free: 99}, {volume: "v", ssd: true}} {
		f.workspaceProbe = func(string, bool) workspaceDisk { return d }
		st, err := f.loadTierState()
		if err != nil || st.Layout.Workspace != "" || st.WorkspaceDisabled {
			t.Fatal(st, err)
		}
	}
	f.workspaceProbe = func(string, bool) workspaceDisk { return workspaceDisk{volume: "v", ssd: true, free: 99} }
	if _, err := f.db.UpsertSource("nested", domain.SourceLocal, f.source+"/subfolder", 1); err != nil {
		t.Fatal(err)
	}
	st, err := f.loadTierState()
	if err != nil || st.Layout.Workspace != "" {
		t.Fatal(st, err)
	}
}
