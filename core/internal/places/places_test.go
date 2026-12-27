package places

import (
	"math"
	"strings"
	"testing"
)

func TestOfflinePlaces(t *testing.T) {
	for _, tc := range []struct {
		lat, lon   float64
		name, zone string
	}{
		{22.54554, 114.0683, "深圳", "Asia/Shanghai"},
		{1.28967, 103.85007, "新加坡", "Asia/Singapore"},
		{37.77493, -122.41942, "San Francisco", "America/Los_Angeles"},
		{0, -160, "0.0°, -160.0°", ""},
		{91, 1, "", ""}, {math.NaN(), 100, "", ""},
	} {
		name, z := Nearest(tc.lat, tc.lon)
		if !strings.Contains(name, tc.name) || (tc.zone == "" && z != nil) || (tc.zone != "" && (z == nil || z.String() != tc.zone)) {
			t.Errorf("got %q %v for %+v", name, z, tc)
		}
	}
}
