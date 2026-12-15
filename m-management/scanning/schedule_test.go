package scanning

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/stretchr/testify/assert"

	"github.com/metap-org/waap/model"
)

func scanJob(schedule, status string, created time.Time, lastRun *time.Time) action.Record {
	data := action.Object{}
	data[model.FieldSchedule], _ = json.Marshal(schedule)
	if lastRun != nil {
		data[model.FieldLastRunAt], _ = json.Marshal(lastRun.Format(time.RFC3339))
	}
	return action.Record{
		ID:        uuid.New(),
		Data:      data,
		Status:    &status,
		CreatedAt: created,
	}
}

func TestAScheduledJobIsDueOnceItsNextRunHasPassed(t *testing.T) {
	now := time.Date(2026, 12, 15, 3, 30, 0, 0, time.UTC)
	daily := "0 3 * * *"
	yesterday := now.Add(-24 * time.Hour)
	ranToday := time.Date(2026, 12, 15, 3, 0, 5, 0, time.UTC)

	assert.True(t, due(scanJob(daily, model.ScanJobCompleted, yesterday, &yesterday), now),
		"last run yesterday, 03:00 today has passed")
	assert.False(t, due(scanJob(daily, model.ScanJobCompleted, yesterday, &ranToday), now),
		"already ran at 03:00 today")
	assert.True(t, due(scanJob(daily, model.ScanJobIdle, yesterday, nil), now),
		"never run: counted from when it was created")
	assert.False(t, due(scanJob(daily, model.ScanJobIdle, now.Add(-time.Minute), nil), now),
		"created after 03:00, the first run is tomorrow")
	assert.False(
		t,
		due(scanJob("", model.ScanJobIdle, yesterday, nil), now),
		"no schedule: run by hand only",
	)
	assert.False(t, due(scanJob(daily, model.ScanJobQueued, yesterday, nil), now), "already queued")
	assert.False(
		t,
		due(scanJob(daily, model.ScanJobRunning, yesterday, nil), now),
		"already running",
	)
	assert.False(
		t,
		due(scanJob("not a cron", model.ScanJobIdle, yesterday, nil), now),
		"a schedule that does not parse",
	)
}
