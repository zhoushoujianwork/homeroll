package planner

import (
	"errors"
	"os"
)

// RepairTarget is kept only in the in-memory preview. For a new directory,
// bind the nearest existing ancestor without creating anything during review.
type RepairTarget struct {
	path, base string
	dir        os.FileInfo
}

func InspectRepairTarget(target string) (*RepairTarget, error) {
	path, base, err := resolveAutoTarget(target)
	if err != nil {
		return nil, err
	}
	dir, err := os.Stat(base)
	if err != nil || !dir.IsDir() {
		return nil, errors.New("repair destination unavailable")
	}
	return &RepairTarget{path, base, dir}, nil
}

func (t *RepairTarget) Matches(target string) bool {
	if t == nil {
		return false
	}
	now, err := InspectRepairTarget(target)
	return err == nil && t.path == now.path && t.base == now.base && os.SameFile(t.dir, now.dir)
}
