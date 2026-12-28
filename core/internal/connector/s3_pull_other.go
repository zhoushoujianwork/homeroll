//go:build !darwin

package connector

import "os"

// Fail closed on filesystems without hard links. A file created after
// preview must never be replaced, even if the destination looked empty.
func publishPull(root *os.Root, stage, name string) error {
	return root.Link(stage, name)
}
