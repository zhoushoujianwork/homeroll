package server

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

const workspaceOffline = "工作层已离线或磁盘身份不符，请接回原盘或手动更换。"

type workspaceBinding struct {
	Location string
	Volume   string
	Auto     bool
}

type workspaceDisk struct {
	volume string
	free   uint64
	ssd    bool
}

func (s *Server) workspaceDiskAt(path string, choose bool) workspaceDisk {
	if s.workspaceProbe != nil {
		return s.workspaceProbe(path, choose)
	}
	return probeWorkspaceDisk(path, choose)
}

func (s *Server) workspaceMatches(pin *workspaceBinding) bool {
	return pin.Volume == "" || s.workspaceDiskAt(pin.Location, false).volume == pin.Volume
}

// Retain the binding for unrelated edits, including retention or peer changes.
// Manual selections need not be SSDs, but remember the volume where possible.
func (s *Server) previewWorkspace(state tierState, id string) (*workspaceBinding, error) {
	if id == "" {
		return nil, nil
	}
	if id == state.Layout.Workspace && state.binding != nil {
		return state.binding, nil
	}
	for _, n := range state.Nodes {
		if id == n.ID {
			disk := s.workspaceDiskAt(n.Location, false)
			if disk.volume == "" && requiresWorkspaceVolume(n.Location) {
				return nil, errors.New(workspaceOffline)
			}
			return &workspaceBinding{Location: n.Location, Volume: disk.volume}, nil
		}
	}
	return nil, errors.New(workspaceOffline)
}

// Rebuild from the safe default inventory, never from old release policies.
func workspaceLayout(state *tierState, node tierNode) (tierLayout, bool) {
	if node.Kind != "local" || !node.CanRelease || !node.CanTarget {
		return tierLayout{}, false
	}
	inputs := []string{}
	for _, id := range state.Layout.Levels[0] {
		if id != node.ID {
			inputs = append(inputs, id)
		}
	}
	l := tierLayout{Workspace: node.ID, Levels: [][]string{inputs, {node.ID}, state.Layout.Levels[1]}, Release: state.Layout.Release}
	return l, validateTierLayout(state.Nodes, l) == nil
}

func (s *Server) autoWorkspace(state *tierState, inventory string) *savedTiers {
	var result *savedTiers
	var count int
	var free uint64
	// Source IDs are already sorted, which resolves ties consistently.
	for _, n := range state.Nodes {
		if !n.Online || !n.CanRelease || n.Kind != "local" {
			continue
		}
		d := s.workspaceDiskAt(n.Location, true)
		if !d.ssd || d.volume == "" || d.free == 0 || (result != nil && (n.Count < count || n.Count == count && d.free <= free)) {
			continue
		}
		layout, ok := workspaceLayout(state, n)
		if !ok || workspaceAliasOverlap(state.Nodes, n) {
			continue
		}
		count, free = n.Count, d.free
		result = &savedTiers{Default: true, Inventory: inventory, Layout: layout, Binding: &workspaceBinding{Location: n.Location, Volume: d.volume, Auto: true}}
	}
	return result
}

// Reject aliases to another input or destination even through a symlinked ancestor.
func workspaceAliasOverlap(nodes []tierNode, n tierNode) bool {
	for _, other := range nodes {
		if n.ID == other.ID || other.Kind != "local" || !filepath.IsAbs(other.Location) {
			continue
		}
		path := other.Location
		for {
			if resolved, err := filepath.EvalSymlinks(path); err == nil {
				suffix, _ := filepath.Rel(path, other.Location)
				resolved = strings.ToLower(filepath.Join(resolved, suffix))
				root := strings.ToLower(n.Location)
				if tierUnder(root, resolved) || tierUnder(resolved, root) {
					return true
				}
				break
			} else if !os.IsNotExist(err) || filepath.Dir(path) == path {
				break
			}
			path = filepath.Dir(path)
		}
	}
	return false
}

func (s *Server) resolveWorkspace(state *tierState, inventory string) error {
	value, ok, err := s.db.GetSetting(tierSetting)
	if err != nil {
		return err
	}
	if !ok {
		candidate := s.autoWorkspace(state, inventory)
		if candidate == nil {
			return nil
		}
		data, err := json.Marshal(candidate)
		if err != nil {
			return err
		}
		if err = s.db.InitSetting(tierSetting, string(data)); err != nil {
			return err
		}
		// Another caller may have explicitly selected a different folder.
		value, _, err = s.db.GetSetting(tierSetting)
		if err != nil {
			return err
		}
	}
	var saved savedTiers
	valid := json.Unmarshal([]byte(value), &saved) == nil
	exact := valid && saved.Inventory == inventory && validateTierLayout(state.Nodes, saved.Layout) == nil
	if exact {
		state.Layout = saved.Layout
	} else if !saved.Default {
		state.Warnings = append(state.Warnings, "存储列表已变化，请重新确认层级。所有来源暂时保留。")
	}
	if !valid {
		return nil
	}
	id := saved.Layout.Workspace
	if id == "" {
		state.WorkspaceDisabled = true
		return nil
	}
	pin := saved.Binding
	for i, n := range state.Nodes {
		if n.ID != id || (pin != nil && n.Location != pin.Location) {
			continue
		}
		if !exact {
			l, ok := workspaceLayout(state, n)
			if !ok {
				break
			}
			state.Layout = l
		}
		if pin == nil {
			// Old explicit layouts store only the source ID. Bind the original
			// location on first reconnection without racing a newer choice.
			pin, err = s.previewWorkspace(*state, id)
			if err != nil {
				state.Nodes[i].Online = false
				state.workspaceBlocked = true
				state.Warnings = append(state.Warnings, workspaceOffline)
				return nil
			}
			saved.Binding = pin
			updated, e := json.Marshal(saved)
			if e != nil {
				return e
			}
			if e = s.db.ReplaceSettingIfUnchanged(tierSetting, value, string(updated)); e != nil {
				return e
			}
		}
		state.binding = pin
		state.WorkspaceAuto = pin.Auto
		if !n.Online || !s.workspaceMatches(pin) || (!exact && workspaceAliasOverlap(state.Nodes, n)) {
			state.Nodes[i].Online = false
			state.workspaceBlocked = true
			state.Warnings = append(state.Warnings, workspaceOffline)
		}
		return nil
	}
	state.workspaceBlocked = true
	state.Warnings = append(state.Warnings, "工作层来源已变化，请重新选择工作层。")
	return nil
}
