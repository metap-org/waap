package scanning_test

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/metap/pkg/web"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/metap-org/waap/m-management/scanning"
	"github.com/metap-org/waap/model"
)

// scheduled stores a scan job with a schedule and returns its id.
func (f *fixture) scheduled(schedule, status string) uuid.UUID {
	id := uuid.New()
	f.records.Store(model.ScanJobs, id, map[string]any{
		model.FieldSchedule: schedule,
		model.FieldZoneID:   f.zone.String(),
	})
	job := f.records.Stored[id]
	job.Status = &status
	f.records.Stored[id] = job
	return id
}

func TestRunDueStartsTheJobsWhoseScheduleHasCome(t *testing.T) {
	f := newFixture(t, model.ScanJobIdle) // the fixture's own job has no schedule: run by hand only
	f.scheduled("0 3 * * *", model.ScanJobIdle)
	f.scheduled("0 3 * * *", model.ScanJobRunning) // already running
	f.answers(202, nil)

	started, err := f.RunDue(t.Context(), f.who, time.Now().Add(48*time.Hour))
	require.NoError(t, err)
	assert.Equal(t, 1, started)

	none, err := f.RunDue(t.Context(), f.who, time.Now())
	require.NoError(t, err)
	assert.Zero(t, none, "created just now: its first 03:00 has not come yet")
}

func TestRunDueGoesThroughEveryPage(t *testing.T) {
	f := newFixture(t, model.ScanJobIdle)
	for range model.DefaultMaxListLimit {
		f.scheduled("0 3 * * *", model.ScanJobIdle)
	}
	f.answers(202, nil)
	started, err := f.RunDue(t.Context(), f.who, time.Now().Add(48*time.Hour))
	require.NoError(t, err)
	assert.Equal(t, model.DefaultMaxListLimit, started, "the jobs span two pages")
}

func TestRunDueKeepsGoingWhenOneJobDoesNotStart(t *testing.T) {
	f := newFixture(t, model.ScanJobIdle)
	f.scheduled("0 3 * * *", model.ScanJobIdle)
	f.scheduled("0 3 * * *", model.ScanJobIdle)
	f.scanner.EXPECT().Dispatch(mock.Anything, mock.Anything).Return(0, errors.New("down")).Once()
	f.scanner.EXPECT().Dispatch(mock.Anything, mock.Anything).Return(202, nil).Once()

	started, err := f.RunDue(t.Context(), f.who, time.Now().Add(48*time.Hour))
	require.NoError(t, err)
	assert.Equal(t, 1, started)
}

func TestRunDueStartsNothingWithoutAScannerAndReportsAFailedRead(t *testing.T) {
	f := newFixture(t, model.ScanJobIdle)
	f.scheduled("0 3 * * *", model.ScanJobIdle)
	f.Scanner = nil
	started, err := f.RunDue(t.Context(), f.who, time.Now().Add(48*time.Hour))
	require.NoError(t, err)
	assert.Zero(t, started, "a queued job would wait forever")

	f = newFixture(t, model.ScanJobIdle)
	f.records.FailNth(1)
	_, err = f.RunDue(t.Context(), f.who, time.Now())
	assert.ErrorIs(t, err, actiontest.ErrDown)
}

func TestTheServiceAsTheProcessBuildsIt(t *testing.T) {
	svc := scanning.Config{}.Service(&web.State{})
	assert.Nil(t, svc.Scanner, "no SCANNER_URL, no scanner")
}
