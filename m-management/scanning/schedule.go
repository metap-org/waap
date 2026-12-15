// Layer: APP · service. Starts the scan jobs whose schedule is due (a periodic task, see m-management/sweep).

package scanning

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/jobs/cron"
	"github.com/metap-org/metap/pkg/kit/standard"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/query"

	"github.com/metap-org/waap/model"
)

// scheduleTimezone is the timezone a job's schedule is read in: the portal writes schedules in UTC.
const scheduleTimezone = "UTC"

// maxScheduledPages bounds one pass over the scan jobs (pages of model.DefaultMaxListLimit).
const maxScheduledPages = 100

// RunDue starts every scan job whose schedule has a run due by now: the next occurrence after its
// last run (or, never run, after it was created) is not later than now. A job already queued or
// running is left alone, and so is one whose schedule does not parse (logged). With no scanner
// deployed nothing is started, since a queued job would only wait forever. It returns how many it
// started.
func (s Service) RunDue(
	ctx context.Context,
	rc *permission.RequestContext,
	now time.Time,
) (int, error) {
	if s.Scanner == nil {
		return 0, nil
	}
	started := 0
	var cursor *string
	for range maxScheduledPages {
		page, err := s.Records.List(ctx, model.ScanJobs, query.ListInput{
			Limit:  model.DefaultMaxListLimit,
			Cursor: cursor,
		}, rc)
		if err != nil {
			return started, fmt.Errorf("%s: %w", model.ScanJobs, err)
		}
		for _, job := range page.Data {
			if !due(job, now) {
				continue
			}
			if _, err := s.Run(ctx, rc, job.ID); err != nil {
				// One job failing to start (the scanner refused it, a workflow conflict) must not
				// stop the others; the next pass tries it again.
				slog.Warn(
					"scheduled scan did not start",
					"scan_job_id",
					job.ID,
					standard.LogError,
					err,
				)
				continue
			}
			started++
		}
		if page.Page.NextCursor == nil {
			break
		}
		cursor = page.Page.NextCursor
	}
	return started, nil
}

// due is whether job's schedule has a run due by now.
func due(job action.Record, now time.Time) bool {
	schedule, _ := stringField(job.Data[model.FieldSchedule])
	if schedule == "" {
		return false
	}
	if job.Status != nil &&
		(*job.Status == model.ScanJobQueued || *job.Status == model.ScanJobRunning) {
		return false
	}
	last := job.CreatedAt
	if raw, ok := stringField(job.Data[model.FieldLastRunAt]); ok {
		if t, err := time.Parse(time.RFC3339, raw); err == nil {
			last = t
		}
	}
	next, err := cron.NextRunAt(schedule, scheduleTimezone, last)
	if err != nil {
		slog.Warn("scan job schedule does not parse", "scan_job_id", job.ID, standard.LogError, err)
		return false
	}
	return !next.After(now)
}

// stringField is a string field of a record ("" and false when absent or not a string).
func stringField(raw json.RawMessage) (string, bool) {
	var v string
	if len(raw) == 0 || json.Unmarshal(raw, &v) != nil {
		return "", false
	}
	return v, true
}
