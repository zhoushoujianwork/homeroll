package server

// Display-only totals for this release preview. Only the server-owned items
// bound to the preview ID participate in apply.
type tierSafety struct {
	Verified     tierSafetyTotal     `json:"verified"`
	Missing      tierSafetyTotal     `json:"missing"`
	Unverified   tierSafetyTotal     `json:"unverified"`
	PendingCloud tierSafetyTotal     `json:"pending_cloud"`
	Examples     []tierSafetyExample `json:"examples"`
}

type tierSafetyTotal struct {
	Count int   `json:"count"`
	Bytes int64 `json:"bytes"`
}

type tierSafetyExample struct {
	Source string `json:"source"`
	Reason string `json:"reason"`
}

func (t *tierSafetyTotal) add(size int64) {
	t.Count++
	t.Bytes += size
}

func (s *tierSafety) reject(source string, size int64, missing bool) {
	reason := "unverified"
	if missing {
		reason = "missing"
		s.Missing.add(size)
	} else {
		s.Unverified.add(size)
	}
	if len(s.Examples) < 5 {
		s.Examples = append(s.Examples, tierSafetyExample{Source: source, Reason: reason})
	}
}
