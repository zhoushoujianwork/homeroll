package ledger

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/media"
)

// SampleDateCandidates returns one lookahead row beyond the requested page.
// Use the same local calendar as Explore, never the date a file was imported.
// One query keeps the order and replica selection consistent during a rescan.
func (db *DB) SampleDateCandidates(ctx context.Context, limit, offset int) ([]PhotoCandidate, error) {
	if limit < 1 || limit > 60 || offset < 0 {
		return nil, errors.New("invalid sample page")
	}
	day, err := photoFacet("day")
	if err != nil {
		return nil, err
	}
	rows, err := db.sql.QueryContext(ctx, reviewCandidateSQL(day+" AS day")+`
  AND a.category!='screenshot'
  AND json_type(a.photo_metadata, '$.camera')='text'
  AND trim(json_extract(a.photo_metadata, '$.camera'), char(9,10,13,32))!=''
  ORDER BY day DESC, a.capture_time DESC, a.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var groups [][]PhotoCandidate
	var last string
	for rows.Next() {
		c, day, err := scanReviewCandidate(rows)
		if err != nil {
			return nil, err
		}
		if screenshotName(c.Name) || screenshotName(filepath.Base(c.Path)) {
			continue
		}
		if day != last || len(groups) == 0 {
			if _, err := time.Parse(time.DateOnly, day); err != nil {
				continue
			}
			groups = append(groups, nil)
			last = day
		}
		i := len(groups) - 1
		// No page can reach deeper into an individual burst than the
		// number of skipped rows plus the requested page and lookahead.
		if len(groups[i])-offset <= limit {
			groups[i] = append(groups[i], c)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return sampleDates(groups, limit+1, offset), nil
}

func screenshotName(name string) bool {
	return media.DetectCategory(name) == domain.CategoryScreenshot || strings.Contains(name, "屏幕快照")
}

// Visit the newest and oldest days, then take the middle of each remaining
// interval breadth-first. Page size does not influence the global order.
func sampleDates(days [][]PhotoCandidate, count, offset int) []PhotoCandidate {
	if len(days) == 0 {
		return nil
	}
	active := make([][]PhotoCandidate, 0, len(days))
	active = append(active, days[0])
	if len(days) > 1 {
		active = append(active, days[len(days)-1])
		type span struct{ lo, hi int }
		queue := []span{{1, len(days) - 1}}
		for len(queue) > 0 {
			run := queue[0]
			queue = queue[1:]
			if run.lo >= run.hi {
				continue
			}
			mid := (run.lo + run.hi) / 2
			active = append(active, days[mid])
			queue = append(queue, span{run.lo, mid}, span{mid + 1, run.hi})
		}
	}
	// Visit every available day before taking another photo from any day.
	// Compact exhausted days in place to keep the walk linear for long bursts.
	out := make([]PhotoCandidate, 0, count)
	for len(active) > 0 {
		next := active[:0]
		for _, group := range active {
			if offset > 0 {
				offset--
			} else {
				out = append(out, group[0])
				if len(out) == count {
					return out
				}
			}
			if len(group) > 1 {
				next = append(next, group[1:])
			}
		}
		active = next
	}
	return out
}
