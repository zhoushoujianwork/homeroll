package domain

// ArchiveCoverage counts active input replicas by ledger evidence only.
// Neither an archive record nor a device count authorizes source release.
type ArchiveCoverage struct {
	Missing   CoverageTotal `json:"missing"`
	CloudOnly CoverageTotal `json:"cloud_only"`
	LocalOnly CoverageTotal `json:"local_only"`
	Both      CoverageTotal `json:"both"`
}

type CoverageTotal struct {
	Count int   `json:"count"`
	Bytes int64 `json:"bytes"`
}

type SourceCoverage struct {
	SourceID string          `json:"source_id"`
	Name     string          `json:"name"`
	Coverage ArchiveCoverage `json:"coverage"`
}

// ValidRepairGroup includes the optional history filter as well as the two
// coverage groups that can be repaired locally.
func ValidRepairGroup(group string) bool {
	return group == "missing" || group == "cloud_only" || group == "unregistered"
}
