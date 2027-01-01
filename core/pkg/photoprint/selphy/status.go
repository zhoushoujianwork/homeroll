package selphy

import (
	"context"
	"regexp"
	"strconv"

	"github.com/zhoushoujianwork/rollmori/core/pkg/photoprint"
)

const jobQuery = `{
 OPERATION Get-Job-Attributes` + common + `
 ATTR integer job-id `

const jobFields = `
 ATTR keyword requested-attributes job-id,job-state,job-state-reasons,job-impressions-completed
 STATUS successful-ok
}`

var keyword = regexp.MustCompile(`^[a-zA-Z0-9._-]{1,128}$`)

func keywords(values []string) []string {
	out := []string{}
	for _, v := range values {
		if keyword.MatchString(v) && len(out) < 32 {
			out = append(out, v)
		}
	}
	return out
}

func count(raw string) *int {
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		return nil
	}
	return &n
}

func snapshot(a attributes, id string, job attributes) photoprint.Status {
	s := photoprint.Status{
		PrinterState: map[string]string{"3": "idle", "4": "processing", "5": "stopped"}[a.one("printer-state")],
		Reasons:      keywords(a["printer-state-reasons"]), Accepting: a.one("printer-is-accepting-jobs") == "true",
		MediaReady: keywords(a["media-ready"]), Queued: count(a.one("queued-job-count")), JobID: id,
	}
	if s.PrinterState == "" {
		s.PrinterState = "unknown"
	}
	if id != "" {
		s.JobState = "unknown"
		if job.one("job-id") == id {
			states := map[string]string{"3": "pending", "4": "pending-held", "5": "processing", "6": "processing-stopped", "7": "canceled", "8": "aborted", "9": "completed"}
			if state := states[job.one("job-state")]; state != "" {
				s.JobState = state
			}
			s.JobReasons = keywords(job["job-state-reasons"])
			s.Impressions = count(job.one("job-impressions-completed"))
		}
	}
	return s
}

// A busy or stopped printer still needs monitoring. Verify its identity
// independently from the stricter readiness checks in identify.
func monitor(uri, uuid string) func(context.Context, string) (photoprint.Status, error) {
	return func(ctx context.Context, id string) (photoprint.Status, error) {
		a, err := probe(ctx, uri)
		if current, ok := identityUUID(a); err != nil || !ok || current != uuid {
			return photoprint.Status{}, errUnavailable
		}
		var job attributes
		if id != "" {
			n, err := strconv.ParseInt(id, 10, 32)
			if err != nil || n <= 0 || strconv.FormatInt(n, 10) != id {
				return photoprint.Status{}, errUnavailable
			}
			// Expired job records do not imply success, even if the printer is idle.
			job, _ = request(ctx, uri, jobQuery+id+jobFields, "", nil)
		}
		return snapshot(a, id, job), nil
	}
}
