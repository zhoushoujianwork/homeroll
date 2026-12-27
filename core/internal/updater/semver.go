package updater

import (
	"fmt"
	"strconv"
	"strings"
)

// SemVer represents a parsed Semantic Version 2.0.0 value.
type SemVer struct {
	Major      int
	Minor      int
	Patch      int
	Prerelease []string
}

// ParseSemVer parses major.minor.patch[-prerelease][+build] with an optional leading "v".
func ParseSemVer(raw string) (SemVer, error) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "v")
	s = strings.TrimPrefix(s, "V")
	if s == "" {
		return SemVer{}, fmt.Errorf("empty version string")
	}
	if idx := strings.IndexByte(s, '+'); idx >= 0 {
		s = s[:idx]
	}
	var pre []string
	if idx := strings.IndexByte(s, '-'); idx >= 0 {
		prePart := s[idx+1:]
		s = s[:idx]
		if prePart == "" {
			return SemVer{}, fmt.Errorf("invalid prerelease in version %q", raw)
		}
		pre = strings.Split(prePart, ".")
		for _, id := range pre {
			if id == "" {
				return SemVer{}, fmt.Errorf("empty prerelease identifier in version %q", raw)
			}
		}
	}

	parts := strings.Split(s, ".")
	if len(parts) < 2 || len(parts) > 3 {
		return SemVer{}, fmt.Errorf("invalid semver %q", raw)
	}
	major, err := strconv.Atoi(parts[0])
	if err != nil || major < 0 {
		return SemVer{}, fmt.Errorf("invalid major version in %q", raw)
	}
	minor, err := strconv.Atoi(parts[1])
	if err != nil || minor < 0 {
		return SemVer{}, fmt.Errorf("invalid minor version in %q", raw)
	}
	patch := 0
	if len(parts) == 3 {
		patch, err = strconv.Atoi(parts[2])
		if err != nil || patch < 0 {
			return SemVer{}, fmt.Errorf("invalid patch version in %q", raw)
		}
	}
	return SemVer{
		Major:      major,
		Minor:      minor,
		Patch:      patch,
		Prerelease: pre,
	}, nil
}

// CompareSemVer compares two SemVer strings according to SemVer 2.0.0 precedence.
// Returns -1 if a < b, 0 if a == b, and 1 if a > b.
func CompareSemVer(a, b string) (int, error) {
	va, err := ParseSemVer(a)
	if err != nil {
		return 0, err
	}
	vb, err := ParseSemVer(b)
	if err != nil {
		return 0, err
	}
	if va.Major != vb.Major {
		return cmpInt(va.Major, vb.Major), nil
	}
	if va.Minor != vb.Minor {
		return cmpInt(va.Minor, vb.Minor), nil
	}
	if va.Patch != vb.Patch {
		return cmpInt(va.Patch, vb.Patch), nil
	}
	// Prerelease has lower precedence than normal version.
	if len(va.Prerelease) == 0 && len(vb.Prerelease) == 0 {
		return 0, nil
	}
	if len(va.Prerelease) == 0 {
		return 1, nil
	}
	if len(vb.Prerelease) == 0 {
		return -1, nil
	}

	n := len(va.Prerelease)
	if len(vb.Prerelease) < n {
		n = len(vb.Prerelease)
	}
	for i := 0; i < n; i++ {
		pa, pb := va.Prerelease[i], vb.Prerelease[i]
		if pa == pb {
			continue
		}
		na, errA := strconv.Atoi(pa)
		nb, errB := strconv.Atoi(pb)
		switch {
		case errA == nil && errB == nil:
			return cmpInt(na, nb), nil
		case errA == nil && errB != nil:
			// Numeric identifiers always have lower precedence than non-numeric identifiers.
			return -1, nil
		case errA != nil && errB == nil:
			return 1, nil
		default:
			if pa < pb {
				return -1, nil
			}
			return 1, nil
		}
	}
	return cmpInt(len(va.Prerelease), len(vb.Prerelease)), nil
}

// IsNewerVersion returns true iff candidate is strictly newer than installed:
// semver(candidate) > semver(installed) OR (semver equal AND candidateBuild > installedBuild).
func IsNewerVersion(candidateVer string, candidateBuild int, installedVer string, installedBuild int) (bool, error) {
	cmp, err := CompareSemVer(candidateVer, installedVer)
	if err != nil {
		return false, err
	}
	if cmp > 0 {
		return true, nil
	}
	if cmp < 0 {
		return false, nil
	}
	return candidateBuild > installedBuild, nil
}

// CompareOSVersion compares two dot-separated numeric OS versions (e.g. "12.6" vs "13.0").
func CompareOSVersion(currentOS, minOS string) (int, error) {
	a, err := parseDotVersion(currentOS)
	if err != nil {
		return 0, err
	}
	b, err := parseDotVersion(minOS)
	if err != nil {
		return 0, err
	}
	maxLen := len(a)
	if len(b) > maxLen {
		maxLen = len(b)
	}
	for i := 0; i < maxLen; i++ {
		va, vb := 0, 0
		if i < len(a) {
			va = a[i]
		}
		if i < len(b) {
			vb = b[i]
		}
		if va != vb {
			return cmpInt(va, vb), nil
		}
	}
	return 0, nil
}

// IsOSCompatible returns true when minOS is empty or currentOS >= minOS.
func IsOSCompatible(currentOS, minOS string) bool {
	minTrim := strings.TrimSpace(minOS)
	if minTrim == "" {
		return true
	}
	curTrim := strings.TrimSpace(currentOS)
	if curTrim == "" {
		return true
	}
	cmp, err := CompareOSVersion(curTrim, minTrim)
	if err != nil {
		return false
	}
	return cmp >= 0
}

func parseDotVersion(raw string) ([]int, error) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "v")
	s = strings.TrimPrefix(s, "V")
	if idx := strings.IndexAny(s, "-+"); idx >= 0 {
		s = s[:idx]
	}
	if s == "" {
		return nil, fmt.Errorf("empty os version")
	}
	parts := strings.Split(s, ".")
	out := make([]int, 0, len(parts))
	for _, p := range parts {
		n, err := strconv.Atoi(strings.TrimSpace(p))
		if err != nil || n < 0 {
			return nil, fmt.Errorf("invalid os version segment %q in %q", p, raw)
		}
		out = append(out, n)
	}
	return out, nil
}

func cmpInt(a, b int) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}
