//go:build !darwin && !windows && !linux

package planner

func autoVolume(base, target string) (string, error) { return "", ErrAutoOffline }
