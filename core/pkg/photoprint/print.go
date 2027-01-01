// Package photoprint defines the build-time extension point for photo printers.
// Device IDs must bind the plugin, physical printer and destination. Plugins
// must never derive network addresses or file paths from user-supplied IDs.
package photoprint

import "context"

type Device struct {
	// CalibrationID identifies a physical printer across DHCP changes. It
	// never authorizes a job. ID still pins the exact discovered endpoint.
	CalibrationID string   `json:"calibration_id,omitempty"`
	ID            string   `json:"id"`
	Plugin        string   `json:"plugin"`
	Name          string   `json:"name"`
	Media         []string `json:"media"`
}

// Plugin may be called concurrently. Discover is read-only and returns
// verified targets. Print must recheck identity and media before submitting
// exactly one JPEG, never retry a possibly accepted job, and return its ID.
// Errors shown to users must omit credentials, paths and raw device responses.
type Plugin interface {
	ID() string
	Name() string
	Discover(context.Context) ([]Device, error)
	Print(ctx context.Context, device Device, media string, jpeg []byte) (string, error)
}
