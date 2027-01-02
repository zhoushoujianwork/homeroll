package photoprint

import (
	"errors"
	"fmt"
	"math"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// SchemaVersion is the wire contract version for printer plugin descriptors.
const SchemaVersion = "photoprint/v1"

const (
	defaultMaxBytes  int64 = 64 << 20
	defaultMaxPixels int64 = 64_000_000

	minWidthMM  = 25.0
	maxWidthMM  = 320.0
	minHeightMM = 25.0
	maxHeightMM = 460.0
	minDPI      = 72
	maxDPI      = 600
)

var (
	pluginIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,62}$`)
	mediaIDPattern  = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,254}$`)
	pwgSizePattern  = regexp.MustCompile(`_([0-9]+(?:\.[0-9]+)?)x([0-9]+(?:\.[0-9]+)?)(mm|in)$`)
)

// LocalizedText holds bilingual display copy for UI clients.
type LocalizedText struct {
	ZH string `json:"zh"`
	EN string `json:"en"`
}

// MediaSpec describes a supported paper size and native rendering DPI.
type MediaSpec struct {
	ID       string        `json:"id"`
	Name     LocalizedText `json:"name"`
	WidthMM  float64       `json:"width_mm"`
	HeightMM float64       `json:"height_mm"`
	DPI      int           `json:"dpi"`
	Default  bool          `json:"default,omitempty"`
}

// Capabilities declares which printing workflows a plugin supports.
type Capabilities struct {
	CreativePrint  bool `json:"creative_print"`
	DirectPrint    bool `json:"direct_print"`
	StatusReadback bool `json:"status_readback"`
	ColorProfiles  bool `json:"color_profiles"`
	Borderless     bool `json:"borderless"`
}

// Limits declares accepted payload formats and upper bounds.
type Limits struct {
	Formats   []string `json:"formats"`
	MaxBytes  int64    `json:"max_bytes"`
	MaxPixels int64    `json:"max_pixels"`
}

// Spec is the formal photoprint/v1 descriptor for a photo printer plugin.
type Spec struct {
	SchemaVersion string        `json:"schema_version"`
	ID            string        `json:"id"`
	Name          string        `json:"name"`
	Vendor        string        `json:"vendor"`
	Models        []string      `json:"models"`
	Version       string        `json:"version"`
	Status        string        `json:"status"`
	Transport     string        `json:"transport"`
	Platforms     []string      `json:"platforms"`
	Requirements  []string      `json:"requirements,omitempty"`
	Summary       LocalizedText `json:"summary"`
	SetupHint     LocalizedText `json:"setup_hint"`
	DocURL        string        `json:"doc_url,omitempty"`
	Capabilities  Capabilities  `json:"capabilities"`
	Limits        Limits        `json:"limits"`
	Media         []MediaSpec   `json:"media"`
}

// DescribedPlugin is an optional extension interface for plugins that publish a
// formal photoprint/v1 Spec.
type DescribedPlugin interface {
	Plugin
	Spec() Spec
}

// Describe returns a safe copy of p's declared Spec when p implements
// DescribedPlugin, or synthesizes a clean photoprint/v1 fallback descriptor.
func Describe(p Plugin) Spec {
	if p == nil {
		return Spec{
			SchemaVersion: SchemaVersion,
			Models:        []string{},
			Platforms:     []string{},
			Limits:        Limits{Formats: []string{}},
			Media:         []MediaSpec{},
		}
	}
	if dp, ok := p.(DescribedPlugin); ok {
		return cloneSpec(dp.Spec())
	}
	return Spec{
		SchemaVersion: SchemaVersion,
		ID:            p.ID(),
		Name:          p.Name(),
		Vendor:        "Community",
		Models:        []string{},
		Version:       "0.0.0",
		Status:        "community",
		Transport:     "other",
		Platforms:     []string{"macos", "linux", "windows"},
		Capabilities: Capabilities{
			CreativePrint: true,
			DirectPrint:   true,
		},
		Limits: Limits{
			Formats:   []string{"image/jpeg"},
			MaxBytes:  defaultMaxBytes,
			MaxPixels: defaultMaxPixels,
		},
		Media: []MediaSpec{},
	}
}

func cloneSpec(s Spec) Spec {
	s.Models = cloneNonNilStrings(s.Models)
	s.Platforms = cloneNonNilStrings(s.Platforms)
	if len(s.Requirements) > 0 {
		s.Requirements = slices.Clone(s.Requirements)
	} else {
		s.Requirements = nil
	}
	s.Limits.Formats = cloneNonNilStrings(s.Limits.Formats)
	if s.Media == nil {
		s.Media = []MediaSpec{}
	} else {
		s.Media = slices.Clone(s.Media)
	}
	return s
}

func cloneNonNilStrings(in []string) []string {
	if in == nil {
		return []string{}
	}
	return slices.Clone(in)
}

// ValidateSpec verifies that a photoprint/v1 plugin descriptor satisfies the
// contract invariants.
func ValidateSpec(s Spec) error {
	if s.SchemaVersion != SchemaVersion {
		return fmt.Errorf("invalid schema_version %q: want %q", s.SchemaVersion, SchemaVersion)
	}
	if !pluginIDPattern.MatchString(s.ID) {
		return fmt.Errorf("invalid plugin id %q", s.ID)
	}
	if strings.TrimSpace(s.Name) == "" {
		return errors.New("plugin name is required")
	}
	if strings.TrimSpace(s.Vendor) == "" {
		return errors.New("plugin vendor is required")
	}
	if strings.TrimSpace(s.Version) == "" {
		return errors.New("plugin version is required")
	}
	switch s.Status {
	case "ready", "experimental", "community":
	default:
		return fmt.Errorf("invalid plugin status %q", s.Status)
	}
	switch s.Transport {
	case "ipp-bonjour", "usb", "spooler", "bluetooth", "other":
	default:
		return fmt.Errorf("invalid plugin transport %q", s.Transport)
	}
	if len(s.Platforms) == 0 {
		return errors.New("at least one platform is required")
	}
	seenPlatforms := make(map[string]bool, len(s.Platforms))
	for _, platform := range s.Platforms {
		switch platform {
		case "macos", "linux", "windows":
		default:
			return fmt.Errorf("invalid platform %q", platform)
		}
		if seenPlatforms[platform] {
			return fmt.Errorf("duplicate platform %q", platform)
		}
		seenPlatforms[platform] = true
	}
	if s.DocURL != "" {
		u, err := url.Parse(s.DocURL)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
			return fmt.Errorf("invalid doc_url %q: must be https with host and no userinfo", s.DocURL)
		}
	}
	if len(s.Limits.Formats) == 0 {
		return errors.New("limits.formats must not be empty")
	}
	for _, format := range s.Limits.Formats {
		if strings.TrimSpace(format) == "" {
			return errors.New("limits.formats contains empty format")
		}
	}
	if s.Limits.MaxBytes < 0 {
		return fmt.Errorf("limits.max_bytes must be positive when set: %d", s.Limits.MaxBytes)
	}
	if s.Limits.MaxPixels < 0 {
		return fmt.Errorf("limits.max_pixels must be positive when set: %d", s.Limits.MaxPixels)
	}
	seenMedia := make(map[string]bool, len(s.Media))
	for _, m := range s.Media {
		if !mediaIDPattern.MatchString(m.ID) {
			return fmt.Errorf("invalid media id %q", m.ID)
		}
		if seenMedia[m.ID] {
			return fmt.Errorf("duplicate media id %q", m.ID)
		}
		seenMedia[m.ID] = true
		if !validDimension(m.WidthMM, minWidthMM, maxWidthMM) {
			return fmt.Errorf("media %q width_mm out of range [%v, %v]: %v", m.ID, minWidthMM, maxWidthMM, m.WidthMM)
		}
		if !validDimension(m.HeightMM, minHeightMM, maxHeightMM) {
			return fmt.Errorf("media %q height_mm out of range [%v, %v]: %v", m.ID, minHeightMM, maxHeightMM, m.HeightMM)
		}
		if m.DPI < minDPI || m.DPI > maxDPI {
			return fmt.Errorf("media %q dpi out of range [%d, %d]: %d", m.ID, minDPI, maxDPI, m.DPI)
		}
	}
	return nil
}

// ValidatePlugins checks that all registered plugins are non-nil, declare valid
// specs matching their IDs, and have unique IDs.
func ValidatePlugins(plugins []Plugin) error {
	seen := make(map[string]bool, len(plugins))
	for i, p := range plugins {
		if p == nil {
			return fmt.Errorf("plugin at index %d is nil", i)
		}
		spec := Describe(p)
		if err := ValidateSpec(spec); err != nil {
			return fmt.Errorf("plugin %q invalid spec: %w", p.ID(), err)
		}
		if spec.ID != p.ID() {
			return fmt.Errorf("plugin %q spec id mismatch: %q", p.ID(), spec.ID)
		}
		if seen[spec.ID] {
			return fmt.Errorf("duplicate plugin id %q", spec.ID)
		}
		seen[spec.ID] = true
	}
	return nil
}

// ParsePWGMediaSize parses standard PWG media size suffixes such as
// jpn_hagaki_100x148mm or na_index-4x6_4x6in into millimeter dimensions within
// the supported bounds [25, 320] x [25, 460].
func ParsePWGMediaSize(media string) (widthMM, heightMM float64, ok bool) {
	if !mediaIDPattern.MatchString(media) {
		return 0, 0, false
	}
	idx := pwgSizePattern.FindStringSubmatchIndex(media)
	if idx == nil || idx[0] == 0 {
		return 0, 0, false
	}
	w, err1 := strconv.ParseFloat(media[idx[2]:idx[3]], 64)
	h, err2 := strconv.ParseFloat(media[idx[4]:idx[5]], 64)
	if err1 != nil || err2 != nil {
		return 0, 0, false
	}
	unit := media[idx[6]:idx[7]]
	if unit == "in" {
		w *= 25.4
		h *= 25.4
	}
	if !validDimension(w, minWidthMM, maxWidthMM) || !validDimension(h, minHeightMM, maxHeightMM) {
		return 0, 0, false
	}
	return w, h, true
}

func validDimension(v, low, high float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && v >= low && v <= high
}
