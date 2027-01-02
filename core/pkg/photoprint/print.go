// Package photoprint defines the build-time extension point for photo printers.
// Device IDs must bind the plugin, physical printer and destination. Plugins
// must never derive network addresses or file paths from user-supplied IDs.
package photoprint

import (
	"context"
	"time"
)

type Device struct {
	// ReadStatus pins the discovered endpoint. Empty job ID requests preflight only.
	ReadStatus func(context.Context, string) (Status, error) `json:"-"`
	// CalibrationID identifies a physical printer across DHCP changes. It
	// never authorizes a job. ID still pins the exact discovered endpoint.
	CalibrationID string   `json:"calibration_id,omitempty"`
	ID            string   `json:"id"`
	Plugin        string   `json:"plugin"`
	Name          string   `json:"name"`
	Transport     string   `json:"transport,omitempty"`
	AddressHint   string   `json:"address_hint,omitempty"`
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

// Status is a read-only snapshot. Impressions never establish job success.
type Status struct {
	DeviceID     string    `json:"device_id"`
	PrinterState string    `json:"printer_state"`
	Reasons      []string  `json:"reasons"`
	Accepting    bool      `json:"accepting"`
	MediaReady   []string  `json:"media_ready"`
	Queued       *int      `json:"queued,omitempty"`
	JobID        string    `json:"job_id,omitempty"`
	JobState     string    `json:"job_state,omitempty"`
	JobReasons   []string  `json:"job_reasons,omitempty"`
	Impressions  *int      `json:"impressions,omitempty"`
	UpdatedAt    time.Time `json:"updated_at"`
}
