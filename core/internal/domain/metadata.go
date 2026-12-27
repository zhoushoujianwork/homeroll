package domain

// PhotoMetadata is the local photo index. Keep the original wall clock even
// when capture_time is normalized to UTC. Coordinates never go to a geocoder.
type PhotoMetadata struct {
	LocalTime      string   `json:"local_time,omitempty"` // YYYY-MM-DDTHH:MM:SS
	Offset         string   `json:"offset,omitempty"`     // ±HH:MM when recorded
	TimeBasis      string   `json:"time_basis,omitempty"` // place or system for inferred display zones
	Camera         string   `json:"camera,omitempty"`
	Lens           string   `json:"lens,omitempty"`
	ISO            int      `json:"iso,omitempty"`
	Aperture       float64  `json:"aperture,omitempty"`
	Exposure       string   `json:"exposure,omitempty"`
	FocalLength    float64  `json:"focal_length,omitempty"`
	Latitude       *float64 `json:"latitude,omitempty"`
	Longitude      *float64 `json:"longitude,omitempty"`
	Altitude       *float64 `json:"altitude,omitempty"`
	LocationSource string   `json:"location_source,omitempty"`
	Place          string   `json:"place,omitempty"` // approximate, from offline data
	Favorite       *bool    `json:"favorite,omitempty"`
}

const (
	DateSourcePhotoKit DateSource = "photokit"
	DateSourceTakeout  DateSource = "takeout"
)
