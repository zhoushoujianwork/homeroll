//go:build !darwin

package server

func requiresWorkspaceVolume(path string) bool                  { return false }
func probeWorkspaceDisk(path string, choose bool) workspaceDisk { return workspaceDisk{} }
