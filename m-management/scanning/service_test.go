package scanning_test

import (
	"testing"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/waap/m-management/mocks/scanningmock"
	"github.com/metap-org/waap/m-management/scanning"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// fixture is one scan job in the given state, with a scanner that is mocked.
type fixture struct {
	scanning.Service
	records *actiontest.Records
	scanner *scanningmock.Scanner
	who     *permission.RequestContext
	job     uuid.UUID
}

func newFixture(t *testing.T, status string) *fixture {
	f := &fixture{
		records: &actiontest.Records{},
		scanner: scanningmock.NewScanner(t),
		who:     actiontest.Caller("admin"),
		job:     uuid.New(),
	}
	f.Service = scanning.Service{
		Records: f.records,
		Sink:    &actiontest.Sink{Records: f.records},
		Scanner: f.scanner,
	}
	f.records.Store(model.ScanJobs, f.job, nil)
	job := f.records.Stored[f.job]
	job.Status = &status
	f.records.Stored[f.job] = job
	return f
}

// answers is what the scanner says to a job.
func (f *fixture) answers(status int, err error) {
	f.scanner.EXPECT().Dispatch(mock.Anything, mock.Anything).Return(status, err)
}

func (f *fixture) run(t *testing.T) (scanning.ScanRun, error) {
	return f.Run(t.Context(), f.who, f.job)
}

// moves is the workflow transitions made, in order.
func (f *fixture) moves() []string {
	var out []string
	for _, w := range f.records.Writes {
		if w.Op == "transition" {
			out = append(out, w.Action)
		}
	}
	return out
}

func TestRunHandsTheJobToTheScanner(t *testing.T) {
	f := newFixture(t, "idle")
	f.answers(202, nil)
	got, err := f.run(t)
	require.NoError(t, err)
	assert.True(t, got.Dispatched)
	assert.Equal(t, []string{"run"}, f.moves())
}

func TestRunWithoutAScannerOnlyQueues(t *testing.T) {
	f := newFixture(t, "completed")
	f.Scanner = nil
	got, err := f.run(t)
	require.NoError(t, err)
	assert.False(t, got.Dispatched)
	assert.Contains(t, got.Detail, "No scanner")
}

func TestAJobTheScannerRefusesIsFailed(t *testing.T) {
	f := newFixture(t, "idle")
	f.answers(500, nil)
	got, err := f.run(t)
	require.NoError(t, err)
	assert.Contains(t, got.Detail, "500")
	assert.Equal(t, []string{"run", "start", "fail"}, f.moves())
}

func TestRunRefusals(t *testing.T) {
	for _, status := range []string{model.ScanJobQueued, model.ScanJobRunning} {
		_, err := newFixture(t, status).run(t)
		assert.Equal(t, 409, actiontest.Status(err), status)
	}
	f := newFixture(t, "idle")
	f.answers(0, actiontest.ErrDown)
	_, err := f.run(t)
	assert.Equal(t, 502, actiontest.Status(err))
}

// Starting and failing a refused job happen together or not at all.
func TestRunFailures(t *testing.T) {
	for n, reached := 1, true; reached; n++ {
		f := newFixture(t, "idle")
		f.scanner.EXPECT().Dispatch(mock.Anything, mock.Anything).Return(500, nil).Maybe()
		hit := f.records.FailNth(n)
		_, err := f.run(t)
		reached = hit()
		if reached {
			assert.Error(t, err)
			assert.Subset(t, []string{"run"}, f.moves())
		}
	}
	f := newFixture(t, "idle")
	f.answers(500, nil)
	f.who.TenantID = "x"
	_, err := f.run(t)
	assert.Error(t, err)
}

func (f *fixture) submit(t *testing.T, in scanning.FindingsInput) (scanning.Submitted, error) {
	return f.SubmitFindings(t.Context(), f.who, f.job, in)
}

var two = func() scanning.FindingsInput {
	text := "reflected"
	return scanning.FindingsInput{
		Findings: []scanning.Finding{{Severity: "high", Description: &text}, {Severity: "low"}},
	}
}()

func TestFindingsCompleteTheJob(t *testing.T) {
	f := newFixture(t, model.ScanJobQueued)
	got, err := f.submit(t, two)
	require.NoError(t, err)
	assert.Len(t, got.CreatedFindings, 2)
	assert.Equal(t, []string{"start", "complete"}, f.moves())
	assert.NotEmpty(t, f.records.Written(model.ScanJobs)["lastRunAt"])
}

func TestAScanThatDidNotSucceedFailsTheJob(t *testing.T) {
	f, no := newFixture(t, model.ScanJobRunning), false
	_, err := f.submit(t, scanning.FindingsInput{Succeeded: &no})
	require.NoError(t, err)
	assert.Equal(t, []string{"fail"}, f.moves())
}

func TestFindingsRefusals(t *testing.T) {
	_, err := newFixture(t, "completed").submit(t, two)
	assert.Equal(t, 409, actiontest.Status(err))
	f := newFixture(t, model.ScanJobRunning)
	_, err = f.submit(t, scanning.FindingsInput{Findings: make([]scanning.Finding, 501)})
	assert.Equal(t, 413, actiontest.Status(err))
	f.records.Stored[f.job] = action.Record{
		ID:     f.job,
		Entity: model.ScanJobs,
	}
	_, err = f.submit(t, two)
	assert.Equal(t, 409, actiontest.Status(err), "a job with no state")
	assert.Empty(t, f.records.Log())
}

// Findings and the job's state commit together: a failure leaves neither.
func TestSubmittingIsAllOrNothing(t *testing.T) {
	for n, reached := 1, true; reached; n++ {
		f := newFixture(t, model.ScanJobQueued)
		hit := f.records.FailNth(n)
		_, err := f.submit(t, two)
		reached = hit()
		if reached {
			assert.Error(t, err)
			assert.Empty(t, f.records.Log())
		}
	}
	f := newFixture(t, model.ScanJobQueued)
	f.who.TenantID = "x"
	_, err := f.submit(t, two)
	assert.Error(t, err)
}
