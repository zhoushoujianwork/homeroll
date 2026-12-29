//go:build !darwin

package planner

import "os"

func tierPublish(root *os.Root, stage, name string) error {
	return root.Link(stage, name)
}
