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
	zone    uuid.UUID
}

func newFixture(t *testing.T, status string) *fixture {
	f := &fixture{
		records: &actiontest.Records{},
		scanner: scanningmock.NewScanner(t),
		who:     actiontest.Caller("admin"),
		job:     uuid.New(),
		zone:    uuid.New(),
	}
	f.Service = scanning.Service{
		Records: f.records,
		Sink:    &actiontest.Sink{Records: f.records},
		Scanner: f.scanner,
	}
	f.records.Store(model.Zones, f.zone, map[string]any{
		model.FieldHostname:           "shop.example.com",
		model.FieldVerificationStatus: model.VerificationVerified,
	})
	f.records.Store(model.ScanJobs, f.job, map[string]any{
		model.FieldZoneID:   f.zone.String(),
		model.FieldScanType: "quickScan",
	})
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
	f.scanner.EXPECT().Dispatch(mock.Anything, scanning.ScanRequest{
		ScanJobID:    f.job,
		ZoneID:       f.zone.String(),
		ScanType:     "quickScan",
		Target:       "shop.example.com",
		CallbackPath: "/internal/scan-jobs/" + f.job.String() + "/findings",
	}).Return(202, nil)
	got, err := f.run(t)
	require.NoError(t, err)
	assert.True(t, got.Dispatched)
	assert.Equal(t, []string{"run"}, f.moves())
}

// Only a zone whose ownership is verified is scanned; nothing is queued otherwise.
func TestRunScansOnlyAVerifiedZone(t *testing.T) {
	for name, zone := range map[string]map[string]any{
		"unverified": {
			model.FieldHostname:           "shop.example.com",
			model.FieldVerificationStatus: model.VerificationUnverified,
		},
		"no hostname": {model.FieldVerificationStatus: model.VerificationVerified},
	} {
		f := newFixture(t, "idle")
		f.records.Store(model.Zones, f.zone, zone)
		_, err := f.run(t)
		assert.Equal(t, 409, actiontest.Status(err), name)
		assert.Empty(t, f.moves(), name)
	}

	f := newFixture(t, "idle")
	f.records.Store(model.ScanJobs, f.job, map[string]any{})
	_, err := f.run(t)
	assert.Equal(t, 422, actiontest.Status(err), "a job with no zone")

	f = newFixture(t, "idle")
	f.records.Store(model.ScanJobs, f.job, map[string]any{model.FieldZoneID: uuid.NewString()})
	_, err = f.run(t)
	assert.Error(t, err, "a zone that cannot be read")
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
		Findings: []scanning.Finding{
			{Severity: "high", Category: "xss", Endpoint: "/q", Description: &text},
			{Severity: "low", Category: "tls", Endpoint: "/"},
		},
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

// A batch that says more follow records its findings and leaves the job running.
func TestABatchWithMoreToComeLeavesTheJobRunning(t *testing.T) {
	f := newFixture(t, model.ScanJobQueued)
	batch := two
	batch.More = true
	got, err := f.submit(t, batch)
	require.NoError(t, err)
	assert.Len(t, got.CreatedFindings, 2)
	assert.Equal(t, []string{"start"}, f.moves())
	assert.Empty(t, f.records.Written(model.ScanJobs)["lastRunAt"])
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
// known stores a finding an earlier run of the fixture's job reported.
func (f *fixture) known(category, endpoint, status string) uuid.UUID {
	id := uuid.New()
	f.records.Store(model.ScanFindings, id, map[string]any{
		model.FieldScanJobID:         f.job.String(),
		model.FieldCategory:          category,
		model.FieldEndpoint:          endpoint,
		model.FieldSeverity:          "low",
		model.FieldRemediationStatus: status,
		model.FieldFirstSeenAt:       "2026-01-01T00:00:00Z",
	})
	return id
}

var again = func() scanning.FindingsInput {
	text := "still there"
	return scanning.FindingsInput{
		Findings: []scanning.Finding{
			{Severity: "high", Category: "xss", Endpoint: "/a", Description: &text},
			{Severity: "low", Category: "tls", Endpoint: "/"},
			{Severity: "low", Category: "tls", Endpoint: "/"}, // twice in one call
			{Severity: "info", Category: "new", Endpoint: "/b"},
		},
	}
}()

// A finding seen before is updated, not added again, and one marked fixed is reopened.
func TestAFindingReportedAgainIsTheSameFinding(t *testing.T) {
	f := newFixture(t, model.ScanJobRunning)
	fixed := f.known("xss", "/a", model.FindingFixed)
	accepted := f.known("tls", "/", model.FindingAccepted)
	f.known("xss", "/other", model.FindingOpen) // another endpoint: another finding

	got, err := f.submit(t, again)
	require.NoError(t, err)
	assert.Len(t, got.CreatedFindings, 1)
	assert.ElementsMatch(t, []uuid.UUID{fixed, accepted}, got.UpdatedFindings)
	assert.Equal(t, []uuid.UUID{fixed}, got.ReopenedFindings)
	assert.Equal(t, []string{"reopen", "complete"}, f.moves())

	reopened := f.records.Stored[fixed].Data
	assert.JSONEq(t, `"high"`, string(reopened[model.FieldSeverity]))
	assert.JSONEq(t, `"still there"`, string(reopened[model.FieldDescription]))
	assert.JSONEq(t, `"2026-01-01T00:00:00Z"`, string(reopened[model.FieldFirstSeenAt]))
	assert.NotEmpty(t, reopened[model.FieldLastSeenAt])
	assert.JSONEq(
		t,
		`"accepted"`,
		string(f.records.Stored[accepted].Data[model.FieldRemediationStatus]),
		"the customer's decision stands",
	)
}

func TestSubmittingKnownFindingsIsAllOrNothing(t *testing.T) {
	for n, reached := 1, true; reached; n++ {
		f := newFixture(t, model.ScanJobRunning)
		f.known("xss", "/a", model.FindingFixed)
		f.known("tls", "/", model.FindingOpen)
		hit := f.records.FailNth(n)
		_, err := f.submit(t, again)
		reached = hit()
		if reached {
			assert.Error(t, err)
			assert.Empty(t, f.records.Log())
		}
	}
}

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

// A finding takes its job's account, new or known.
func TestAFindingTakesItsJobsAccount(t *testing.T) {
	f := newFixture(t, model.ScanJobRunning)
	account := uuid.NewString()
	f.records.Store(model.ScanJobs, f.job, map[string]any{
		model.FieldZoneID:    f.zone.String(),
		model.FieldAccountID: account,
	})
	job := f.records.Stored[f.job]
	running := model.ScanJobRunning
	job.Status = &running
	f.records.Stored[f.job] = job
	known := f.known("tls", "/", model.FindingOpen)

	got, err := f.submit(t, again)
	require.NoError(t, err)
	for _, id := range append(got.CreatedFindings, known) {
		assert.JSONEq(t, `"`+account+`"`, string(f.records.Stored[id].Data[model.FieldAccountID]))
	}
}

func TestAssigningAFindingToMe(t *testing.T) {
	f := newFixture(t, model.ScanJobRunning)
	id := f.known("xss", "/a", model.FindingOpen)
	_, err := f.ClaimFinding(t.Context(), f.who, id)
	require.NoError(t, err)
	assert.JSONEq(t, `"`+f.who.UserID+`"`, string(f.records.Stored[id].Data[model.FieldAssignedTo]))

	_, err = f.ClaimFinding(t.Context(), f.who, uuid.New())
	assert.Error(t, err, "no such finding")
	who := *f.who
	who.UserID = ""
	_, err = f.ClaimFinding(t.Context(), &who, id)
	assert.Equal(t, 400, actiontest.Status(err))
}
