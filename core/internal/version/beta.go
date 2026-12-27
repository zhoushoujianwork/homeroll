package version

// PhotoBetaEnabled reports whether the immutable launch channel opens the
// Beta photo features. UI metadata and updater preferences can change later.
func PhotoBetaEnabled(channel string) bool {
	return channel == "dev" || channel == "beta"
}
