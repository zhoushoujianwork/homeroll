package connector

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	"github.com/zhoushoujianwork/rollmori/core/internal/media"
	"github.com/zhoushoujianwork/rollmori/core/internal/places"
	hruntime "github.com/zhoushoujianwork/rollmori/core/internal/runtime"
)

type coordinates struct {
	Latitude  *float64 `json:"latitude"`
	Longitude *float64 `json:"longitude"`
	Altitude  *float64 `json:"altitude"`
}

func (p coordinates) apply(m *domain.PhotoMetadata, source string) bool {
	if p.Latitude == nil || p.Longitude == nil || !places.Valid(*p.Latitude, *p.Longitude) {
		return false
	}
	// Google exports a pair of zeros for a missing location.
	if source == "takeout" && *p.Latitude == 0 && *p.Longitude == 0 {
		return false
	}
	m.Latitude, m.Longitude, m.Altitude = p.Latitude, p.Longitude, p.Altitude
	m.LocationSource = source
	return true
}

const wallClock = "2006-01-02T15:04:05"

// An instant from PhotoKit/Takeout need not carry the camera's time zone.
// Preserve the instant and label any inferred calendar timezone separately.
func localize(m *domain.PhotoMetadata, taken time.Time, inferZone bool) {
	var zone *time.Location
	if m.Latitude != nil && m.Longitude != nil {
		m.Place, zone = places.Nearest(*m.Latitude, *m.Longitude)
	}
	if taken.IsZero() {
		return
	}
	if inferZone {
		m.TimeBasis = "place"
		if zone == nil {
			zone = time.Local
			m.TimeBasis = "system"
		}
		local := taken.In(zone)
		m.LocalTime, m.Offset = local.Format(wallClock), local.Format("-07:00")
	}
}

type takeoutSidecar struct {
	PhotoTakenTime struct {
		Timestamp string `json:"timestamp"`
	} `json:"photoTakenTime"`
	GeoDataExif coordinates `json:"geoDataExif"`
	GeoData     coordinates `json:"geoData"`
}

func readTakeoutSidecar(path string, m *domain.PhotoMetadata) time.Time {
	var taken time.Time
	for _, suffix := range []string{".supplemental-metadata.json", ".json"} {
		name := path + suffix
		if s, err := os.Lstat(name); err != nil || !s.Mode().IsRegular() || s.Size() > 2<<20 || dataless(s) {
			continue
		}
		f, err := os.Open(name)
		if err != nil {
			continue
		}
		var sc takeoutSidecar
		err = json.NewDecoder(io.LimitReader(f, 2<<20)).Decode(&sc)
		_ = f.Close()
		if err != nil {
			continue
		}
		if m.Latitude == nil && !sc.GeoDataExif.apply(m, "takeout") {
			sc.GeoData.apply(m, "takeout")
		}
		if sec, err := strconv.ParseInt(sc.PhotoTakenTime.Timestamp, 10, 64); err == nil && taken.IsZero() && sec != 0 {
			t := time.Unix(sec, 0).UTC()
			if t.Year() >= 1800 && t.Year() <= time.Now().Year()+1 {
				taken = t
			}
		}
		if m.Latitude != nil && !taken.IsZero() {
			break
		}
	}
	return taken
}

// Source order is original bytes, Takeout's photoTakenTime, filename, file
// timestamp. The export's creationTime is not a capture date.
func fileMetadata(path string, kind domain.SourceKind, mod time.Time) (*domain.PhotoMetadata, time.Time, domain.DateSource, bool) {
	meta, taken, src, err := media.ReadPhotoMetadata(path)
	var ioErr *os.PathError
	if errors.As(err, &ioErr) {
		t, source, reliable := media.ExtractCaptureDate(filepath.Base(path), mod)
		return nil, t, source, reliable
	}
	if kind == domain.SourceGooglePhotos {
		fromGoogle := readTakeoutSidecar(path, &meta)
		if taken.IsZero() && !fromGoogle.IsZero() {
			taken, src = fromGoogle, domain.DateSourceTakeout
		}
	}
	reliable := !taken.IsZero()
	if !reliable {
		taken, src, reliable = media.ExtractCaptureDate(filepath.Base(path), mod)
	}
	localize(&meta, taken, src == domain.DateSourceTakeout || (src == domain.DateSourceQuickTime && meta.Offset == "" && meta.LocalTime == ""))
	return &meta, taken, src, reliable
}

func appleMetadata(rec ApplePhotoRecord) (*domain.PhotoMetadata, time.Time, domain.DateSource, bool) {
	meta := &domain.PhotoMetadata{Favorite: &rec.IsFavorite}
	coordinates{rec.Latitude, rec.Longitude, rec.Altitude}.apply(meta, "photokit")
	t, err := time.Parse(time.RFC3339, rec.CreationDate)
	if err == nil && !t.IsZero() {
		if !strings.HasSuffix(rec.CreationDate, "Z") {
			meta.LocalTime, meta.Offset = t.Format(wallClock), t.Format("-07:00")
		}
		localize(meta, t, meta.LocalTime == "")
		return meta, t, domain.DateSourcePhotoKit, true
	}
	localize(meta, time.Time{}, false)
	t, src, reliable := media.ExtractCaptureDate(rec.OriginalFilename, time.Time{})
	return meta, t, src, reliable
}

type MetadataProgress struct {
	Total, Processed, Indexed int
}

// BackfillPhotoMetadata scans only headers of existing, online files. File
// I/O happens outside short database batches. Skips remain eligible on remount.
func BackfillPhotoMetadata(ctx context.Context, db *ledger.DB, report func(MetadataProgress)) (MetadataProgress, error) {
	var progress MetadataProgress
	total, err := db.PendingPhotoMetadataCount()
	if err != nil {
		return progress, err
	}
	progress.Total = total
	report(progress)
	limiter := hruntime.AdaptiveLimiterFromContext(ctx)
	if limiter != nil {
		limiter.SetRemaining(total)
	}
	var cursor string
	type change struct {
		candidate ledger.MetadataCandidate
		metadata  domain.PhotoMetadata
		taken     time.Time
		source    domain.DateSource
	}
	type rowOutcome struct {
		symlink bool
		ok      bool
		change  change
	}
	last := time.Now()
	for progress.Processed < total {
		if err := ctx.Err(); err != nil {
			return progress, err
		}
		rows, err := db.PendingPhotoMetadata(cursor, 128)
		if err != nil || len(rows) == 0 {
			return progress, err
		}
		batch := make([]change, 0, len(rows))
		if limiter == nil || limiter.Max() <= 1 || len(rows) <= 1 {
			for _, c := range rows {
				if err := ctx.Err(); err != nil {
					return progress, err
				}
				cursor = c.ReplicaID
				progress.Processed++
				if time.Since(last) > 350*time.Millisecond {
					report(progress)
					last = time.Now()
				}
				info, err := os.Lstat(c.URI)
				// Previous scans could register a link with its target's hash.
				// Never follow it or keep offering a retry on every app launch.
				if err == nil && info.Mode()&os.ModeSymlink != 0 {
					if err := db.SkipMetadataLink(c); err != nil {
						return progress, err
					}
					continue
				}
				if err != nil || !info.Mode().IsRegular() || info.Size() != c.SizeBytes || dataless(info) {
					continue
				}
				meta, t, source, _ := fileMetadata(c.URI, c.Kind, info.ModTime())
				if meta == nil {
					continue
				}
				current, err := os.Lstat(c.URI)
				if err != nil || !os.SameFile(info, current) || !info.ModTime().Equal(current.ModTime()) || current.Size() != info.Size() {
					continue
				}
				batch = append(batch, change{c, *meta, t, source})
			}
		} else {
			outcomes := make([]rowOutcome, len(rows))
			baseProcessed := progress.Processed
			var doneInPage atomic.Int64
			var wg sync.WaitGroup
			for idx, c := range rows {
				if err := limiter.Acquire(ctx); err != nil {
					break
				}
				wg.Add(1)
				go func(idx int, c ledger.MetadataCandidate) {
					defer wg.Done()
					start := time.Now()
					var bytesRead int64
					info, err := os.Lstat(c.URI)
					if err == nil && info.Mode()&os.ModeSymlink != 0 {
						outcomes[idx] = rowOutcome{symlink: true}
					} else if err == nil && info.Mode().IsRegular() && info.Size() == c.SizeBytes && !dataless(info) {
						bytesRead = info.Size()
						meta, t, source, _ := fileMetadata(c.URI, c.Kind, info.ModTime())
						if meta != nil {
							current, err2 := os.Lstat(c.URI)
							if err2 == nil && os.SameFile(info, current) && info.ModTime().Equal(current.ModTime()) && current.Size() == info.Size() {
								outcomes[idx] = rowOutcome{ok: true, change: change{c, *meta, t, source}}
							}
						}
					}
					done := int(doneInPage.Add(1))
					limiter.SetRemaining(max(0, total-(baseProcessed+done)))
					limiter.Release(bytesRead, time.Since(start), nil)
				}(idx, c)
			}
			wg.Wait()
			if err := ctx.Err(); err != nil {
				return progress, err
			}
			for idx, c := range rows {
				cursor = c.ReplicaID
				progress.Processed++
				if outcomes[idx].symlink {
					if err := db.SkipMetadataLink(c); err != nil {
						return progress, err
					}
					continue
				}
				if outcomes[idx].ok {
					batch = append(batch, outcomes[idx].change)
				}
			}
			if time.Since(last) > 350*time.Millisecond || progress.Processed >= total {
				report(progress)
				last = time.Now()
			}
		}
		if len(batch) == 0 {
			continue
		}
		written := 0
		err = db.WithBatchTx(func() error {
			for _, b := range batch {
				if err := db.SavePhotoMetadata(b.candidate, b.metadata, b.taken, b.source); err != nil {
					if errors.Is(err, ledger.ErrMetadataStale) {
						continue
					}
					return err
				}
				written++
			}
			return nil
		})
		if err != nil {
			return progress, err
		}
		progress.Indexed += written
		if time.Since(last) > 350*time.Millisecond {
			report(progress)
			last = time.Now()
		}
	}
	return progress, ctx.Err()
}
