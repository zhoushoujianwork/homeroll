//go:build !darwin && !linux && !windows

package planner

import "errors"

func renameNoReplace(from, to string) error {
	return errors.New("safe no-replace rename unsupported on this platform")
}
