// Package places matches GPS fixes to nearby populated places without a network service.
package places

import (
	"bufio"
	"bytes"
	"compress/gzip"
	_ "embed"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"
	_ "time/tzdata" // Windows and minimal Linux installations may not have the IANA database.
)

// GeoNames CC BY 4.0, see NOTICE.md.
//
//go:embed cities.tsv.gz
var compressed []byte

type city struct {
	lat, lon   float64
	name, zone string
}

// The latitude bands bound the search even near the poles or the date line.
var bands = sync.OnceValue(func() *[181][]city {
	var index [181][]city
	r, err := gzip.NewReader(bytes.NewReader(compressed))
	if err != nil {
		return &index
	}
	defer r.Close()
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		p := strings.Split(sc.Text(), "\t")
		if len(p) != 4 {
			continue
		}
		lat, a := strconv.ParseFloat(p[0], 64)
		lon, b := strconv.ParseFloat(p[1], 64)
		if a != nil || b != nil || !Valid(lat, lon) {
			continue
		}
		i := int(lat + 90)
		index[i] = append(index[i], city{lat, lon, p[2], p[3]})
	}
	return &index
})

func Valid(lat, lon float64) bool {
	return lat >= -90 && lat <= 90 && lon >= -180 && lon <= 180
}

var locations sync.Map

// Nearest returns an approximate place, never a street address. Outside 40 km
// keep a coarse searchable area and don't infer a timezone.
func Nearest(lat, lon float64) (string, *time.Location) {
	if !Valid(lat, lon) {
		return "", nil
	}
	const rad = math.Pi / 180
	best := math.Pow(math.Sin(40.0/(2*6371)), 2)
	var closest city
	cosLat := math.Cos(lat * rad)
	data := bands()
	for i := max(0, int(lat+90)-1); i <= min(180, int(lat+90)+1); i++ {
		for _, c := range data[i] {
			if math.Abs(lat-c.lat) > 0.36 {
				continue
			}
			dy, dx := math.Sin((lat-c.lat)*rad/2), math.Sin((lon-c.lon)*rad/2)
			v := dy*dy + dx*dx*cosLat*math.Cos(c.lat*rad)
			if v < best {
				best, closest = v, c
			}
		}
	}
	if closest.name == "" {
		return fmt.Sprintf("%.1f°, %.1f°", lat, lon), nil
	}
	if cached, ok := locations.Load(closest.zone); ok {
		return closest.name, cached.(*time.Location)
	}
	loc, err := time.LoadLocation(closest.zone)
	if err != nil {
		return closest.name, nil
	}
	locations.Store(closest.zone, loc)
	return closest.name, loc
}
