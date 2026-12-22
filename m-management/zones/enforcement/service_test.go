package enforcement_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/query"
	"github.com/metap-org/waap/m-management/zones/changes"
	"github.com/metap-org/waap/m-management/zones/enforcement"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var now = time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)

func daysAgo(
	n int,
) string {
	return now.Add(-time.Duration(n) * 24 * time.Hour).Format(time.RFC3339)
}

// records is the record backend with events: grouped counts come from rows, keyed by the field
// grouped on and the rule filtered on ("triggeredById/" for every rule).
type records struct {
	*actiontest.Records
	rows map[string][]string
	// refused are the entities, or the fields grouped on, the caller may not read.
	refused map[string]bool
	fail    error
	asked   []query.AggregateSpec
}

var _ action.Backend = (*records)(nil)

func (r *records) Aggregate(
	_ context.Context,
	_ string,
	spec query.AggregateSpec,
	_ *permission.RequestContext,
) ([]json.RawMessage, error) {
	r.asked = append(r.asked, spec)
	if r.refused[*spec.GroupBy] {
		return nil, action.Forbidden("request data")
	}
	if r.fail != nil {
		return nil, r.fail
	}
	var out []json.RawMessage
	for _, row := range r.rows[*spec.GroupBy+"/"+spec.Filters[model.FieldTriggeredByID]] {
		out = append(out, json.RawMessage(row))
	}
	return out, nil
}

func (r *records) List(
	ctx context.Context,
	entity string,
	in query.ListInput,
	rc *permission.RequestContext,
) (action.ListResult, error) {
	if r.refused[entity] {
		return action.ListResult{}, action.Forbidden("reports")
	}
	return r.Records.List(ctx, entity, in, rc)
}

// changesSpy records the change asked for and answers as the change request service would.
type changesSpy struct {
	applied, proposed []changes.ProposeInput
	err               error
}

var _ enforcement.Changes = (*changesSpy)(nil)

func (c *changesSpy) ApplyNow(
	_ context.Context,
	_ *permission.RequestContext,
	_ uuid.UUID,
	in changes.ProposeInput,
) (changes.Outcome, error) {
	c.applied = append(c.applied, in)
	return changes.Outcome{Diff: []changes.DiffEntry{{Kind: "update"}}}, c.err
}

func (c *changesSpy) Propose(
	_ context.Context,
	_ *permission.RequestContext,
	_ uuid.UUID,
	in changes.ProposeInput,
) (changes.Outcome, error) {
	c.proposed = append(c.proposed, in)
	return changes.Outcome{ID: "cr1"}, c.err
}

type fixture struct {
	enforcement.Service
	records *records
	changes *changesSpy
	who     *permission.RequestContext
	zone    uuid.UUID
	r1, r2  uuid.UUID
}

// newFixture: a zone in monitor for 10 days with two rules, r1 (enforce) and r2 (logOnly).
func newFixture() *fixture {
	f := &fixture{
		records: &records{
			Records: &actiontest.Records{},
			rows:    map[string][]string{},
			refused: map[string]bool{},
		},
		changes: &changesSpy{},
		who:     actiontest.Caller("admin"),
		zone:    uuid.New(),
		r1:      uuid.New(),
		r2:      uuid.New(),
	}
	f.Service = enforcement.Service{
		Records: f.records,
		Changes: f.changes,
		Now:     func() time.Time { return now },
	}
	f.zoneIs(map[string]any{"protectionMode": "monitor", "monitorSince": daysAgo(10)})
	f.records.Store(model.FirewallRules, f.r1, map[string]any{
		"zoneId":  f.zone.String(),
		"name":    "Block admin",
		"action":  "block",
		"enabled": true,
	})
	f.records.Store(model.FirewallRules, f.r2, map[string]any{
		"zoneId":       f.zone.String(),
		"name":         "Challenge bots",
		"mode":         "logOnly",
		"logOnlySince": daysAgo(2),
	})
	for _, id := range []uuid.UUID{f.r1, f.r2} {
		f.createdAt(id, now.Add(-30*24*time.Hour))
	}
	return f
}

// createdAt dates a stored record (the test double stamps the real clock).
func (f *fixture) createdAt(id uuid.UUID, at time.Time) {
	rec := f.records.Stored[id]
	rec.CreatedAt = at
	f.records.Stored[id] = rec
}

func (f *fixture) zoneIs(data map[string]any) { f.records.Store(model.Zones, f.zone, data) }

func (f *fixture) readiness(t *testing.T) enforcement.Readiness {
	t.Helper()
	got, err := f.Readiness(t.Context(), f.who, f.zone)
	require.NoError(t, err)
	return got
}

func (f *fixture) rule(
	t *testing.T,
	got enforcement.Readiness,
	id uuid.UUID,
) enforcement.RuleReadiness {
	t.Helper()
	for _, r := range got.Rules {
		if r.ID == id.String() {
			return r
		}
	}
	require.FailNow(t, "no such rule in the report")
	return enforcement.RuleReadiness{}
}

func count(group string, n int) string { return fmt.Sprintf(`{"group":%q,"count":%d}`, group, n) }

func TestTheReportSaysWhatEachHeldBackRuleWouldHaveDone(t *testing.T) {
	f := newFixture()
	f.records.rows["triggeredById/"] = []string{count(f.r1.String(), 40)}
	f.records.rows["sourceIp/"+f.r1.String()] = []string{
		count("192.0.2.1", 30),
		count("192.0.2.2", 10),
	}
	f.records.rows["requestPath/"+f.r1.String()] = []string{count("/login", 30)}
	// A visitor reported being blocked by r1; another report names a request of no rule.
	f.records.Store(model.FalsePositives, uuid.New(), map[string]any{
		"zoneId":    f.zone.String(),
		"status":    "open",
		"requestId": "ray1",
	})
	f.records.Store(model.FalsePositives, uuid.New(), map[string]any{
		"zoneId":    f.zone.String(),
		"status":    "open",
		"requestId": "ray-ddos",
	})
	f.records.Store(model.FalsePositives, uuid.New(), map[string]any{
		"zoneId":    f.zone.String(),
		"status":    "open",
		"requestId": "ray-gone",
	})
	f.records.Store(model.FalsePositives, uuid.New(), map[string]any{
		"zoneId": f.zone.String(),
		"status": "open",
	})
	f.records.Store(model.SecurityEvents, uuid.New(), map[string]any{
		"zoneId":        f.zone.String(),
		"rayId":         "ray1",
		"triggeredBy":   "firewallRule",
		"triggeredById": f.r1.String(),
	})
	f.records.Store(model.SecurityEvents, uuid.New(), map[string]any{
		"zoneId":      f.zone.String(),
		"rayId":       "ray-ddos",
		"triggeredBy": "ddosPolicy",
	})

	got := f.readiness(t)
	assert.Equal(t, "monitor", got.ProtectionMode)
	assert.Equal(t, enforcement.WindowDays, got.WindowDays)
	assert.True(t, got.EnoughData, "both rules have been held back for 10 days by the zone")
	assert.False(t, got.RequestDataHidden)
	r1 := f.rule(t, got, f.r1)
	assert.True(t, r1.HeldBack)
	assert.Equal(t, 10, *r1.HeldBackDays)
	assert.Equal(t, 40, r1.WouldAct)
	assert.Equal(t, 2, *r1.Addresses)
	assert.Equal(t, "/login", *r1.TopPath)
	assert.InDelta(t, 0.75, *r1.TopPathShare, 1e-9)
	assert.Equal(t, 1, r1.OpenReports)
	assert.True(t, r1.Suspect)
	assert.Equal(t, []string{enforcement.ReasonOpenReports, enforcement.ReasonOnePath}, r1.Reasons)
	assert.Equal(t, "Block admin", r1.Name)
	assert.True(t, r1.Enabled)
	r2 := f.rule(t, got, f.r2)
	assert.Equal(t, 10, *r2.HeldBackDays, "the zone held it back before the rule went log only")
	assert.Zero(t, r2.WouldAct)
	assert.Nil(t, r2.Addresses)
	assert.False(t, r2.Suspect)

	first := f.records.asked[0]
	assert.Equal(t, map[string]string{
		"zoneId":      f.zone.String(),
		"triggeredBy": "firewallRule",
		"enforced":    "false",
	}, first.Filters, "only what the edge held back")
	assert.Equal(t, now.Add(-7*24*time.Hour).Format(time.RFC3339), *first.Since)
}

func TestInAnEnforcingZoneOnlyLogOnlyRulesAreHeldBack(t *testing.T) {
	f := newFixture()
	f.zoneIs(map[string]any{"protectionMode": "enforce"})
	got := f.readiness(t)
	assert.False(t, f.rule(t, got, f.r1).HeldBack)
	assert.Nil(t, f.rule(t, got, f.r1).HeldBackDays)
	r2 := f.rule(t, got, f.r2)
	assert.True(t, r2.HeldBack)
	assert.Equal(t, 2, *r2.HeldBackDays)
	assert.False(t, r2.EnoughData)
	assert.False(t, got.EnoughData, "a rule held back for 2 days is not enough (a warning only)")
}

func TestAnUnknownStartIsNotEnoughData(t *testing.T) {
	f := newFixture()
	// A zone in monitor from before the date was kept, and a rule younger than the date.
	f.zoneIs(map[string]any{"protectionMode": "monitor"})
	got := f.readiness(t)
	assert.Nil(t, f.rule(t, got, f.r1).HeldBackDays)
	assert.False(t, got.EnoughData)

	f.createdAt(f.r2, now.Add(-24*time.Hour))
	f.records.Stored[f.r2].Data[model.FieldLogOnlySince] = json.RawMessage(`"not a date"`)
	f.zoneIs(map[string]any{"protectionMode": "monitor", "monitorSince": daysAgo(10)})
	assert.Equal(
		t,
		1,
		*f.rule(t, f.readiness(t), f.r2).HeldBackDays,
		"never before the rule existed",
	)
}

func TestWhatTheCallerMayNotSeeIsLeftOut(t *testing.T) {
	f := newFixture()
	f.records.rows["triggeredById/"] = []string{count(f.r1.String(), 40)}
	f.records.refused[model.FieldSourceIP] = true
	f.records.refused[model.FalsePositives] = true
	got := f.readiness(t)
	assert.True(t, got.RequestDataHidden)
	assert.True(t, got.ReportsHidden)
	assert.Nil(t, f.rule(t, got, f.r1).Addresses)

	f.records.refused = map[string]bool{model.FieldRequestPath: true}
	got = f.readiness(t)
	assert.True(t, got.RequestDataHidden)
	assert.Nil(t, f.rule(t, got, f.r1).TopPath)
}

func TestAFewEventsOnOnePathAreNotSuspect(t *testing.T) {
	f := newFixture()
	f.records.rows["triggeredById/"] = []string{count(f.r1.String(), 3)}
	f.records.rows["requestPath/"+f.r1.String()] = []string{count("/login", 3)}
	r1 := f.rule(t, f.readiness(t), f.r1)
	assert.False(t, r1.Suspect)
	assert.Empty(t, r1.Reasons)
}

func TestReadinessFailures(t *testing.T) {
	boom := errors.New("analytics is down")
	for name, breakIt := range map[string]func(*fixture){
		"zone":   func(f *fixture) { f.records.FailReads("get", model.Zones) },
		"rules":  func(f *fixture) { f.records.FailReads("list", model.FirewallRules) },
		"counts": func(f *fixture) { f.records.fail = boom },
		"reports": func(f *fixture) {
			f.records.FailReads("list", model.FalsePositives)
		},
		"a report's event": func(f *fixture) {
			f.records.Store(model.FalsePositives, uuid.New(), map[string]any{
				"zoneId":    f.zone.String(),
				"status":    "open",
				"requestId": "ray1",
			})
			f.records.FailReads("list", model.SecurityEvents)
		},
		"a bad row": func(f *fixture) { f.records.rows["triggeredById/"] = []string{`[]`} },
	} {
		f := newFixture()
		breakIt(f)
		_, err := f.Readiness(t.Context(), f.who, f.zone)
		assert.Error(t, err, name)
	}

	for _, field := range []string{"sourceIp/", "requestPath/"} {
		f := newFixture()
		f.records.rows["triggeredById/"] = []string{count(f.r1.String(), 40)}
		f.records.rows[field+f.r1.String()] = []string{`[]`}
		_, err := f.Readiness(t.Context(), f.who, f.zone)
		assert.Error(t, err, field)
	}
}

func TestEnablingIsOneChange(t *testing.T) {
	f := newFixture()
	got, err := f.Enable(t.Context(), f.who, f.zone, enforcement.EnableInput{
		Enforce: []string{f.r2.String()},
	})
	require.NoError(t, err)
	assert.True(t, got.Applied, "no change control: applied at once")
	assert.Equal(t, 3, got.Operations)
	require.Len(t, f.changes.applied, 1)
	in := f.changes.applied[0]
	assert.Equal(t, "Enable blocking: 1 of 2 rules", in.Title)
	assert.Equal(t, []changes.Operation{
		{
			Op:     changes.OpUpdate,
			Entity: model.Zones,
			ID:     f.zone.String(),
			Data:   action.Object{"protectionMode": json.RawMessage(`"enforce"`)},
		},
		{
			Op:     changes.OpUpdate,
			Entity: model.FirewallRules,
			ID:     f.r1.String(),
			Data:   action.Object{"mode": json.RawMessage(`"logOnly"`)},
		},
		{
			Op:     changes.OpUpdate,
			Entity: model.FirewallRules,
			ID:     f.r2.String(),
			Data:   action.Object{"mode": json.RawMessage(`"enforce"`)},
		},
	}, in.Operations)
	assert.Len(t, got.Diff, 1)
}

func TestUnderChangeControlEnablingIsProposed(t *testing.T) {
	f := newFixture()
	account := uuid.New()
	f.records.Store(model.Accounts, account, map[string]any{"changeControl": "review"})
	f.zoneIs(map[string]any{"protectionMode": "monitor", "accountId": account.String()})
	got, err := f.Enable(t.Context(), f.who, f.zone, enforcement.EnableInput{
		Enforce: []string{f.r1.String()},
	})
	require.NoError(t, err)
	assert.False(t, got.Applied)
	assert.Equal(t, "cr1", got.ChangeRequestID)
	require.Len(t, f.changes.proposed, 1)
	assert.Empty(t, f.changes.applied)
	assert.Len(
		t,
		f.changes.proposed[0].Operations,
		1,
		"only the zone moves: r1 enforces, r2 stays log only",
	)
}

func TestNothingToChangeIsNotAnError(t *testing.T) {
	f := newFixture()
	f.zoneIs(map[string]any{"protectionMode": "enforce"})
	got, err := f.Enable(t.Context(), f.who, f.zone, enforcement.EnableInput{
		Enforce: []string{f.r1.String()},
	})
	require.NoError(t, err)
	assert.True(t, got.Applied)
	assert.Zero(t, got.Operations)
	assert.Empty(t, f.changes.applied)
}

func TestEnableFailures(t *testing.T) {
	f := newFixture()
	_, err := f.Enable(t.Context(), f.who, f.zone, enforcement.EnableInput{
		Enforce: []string{uuid.NewString()},
	})
	assert.Equal(
		t,
		http.StatusUnprocessableEntity,
		actiontest.Status(err),
		"not a rule of this zone",
	)

	f = newFixture()
	f.records.FailReads("get", model.Zones)
	_, err = f.Enable(t.Context(), f.who, f.zone, enforcement.EnableInput{})
	assert.Error(t, err)

	f = newFixture()
	f.changes.err = action.Conflict("refused", "")
	_, err = f.Enable(t.Context(), f.who, f.zone, enforcement.EnableInput{})
	assert.Equal(t, http.StatusConflict, actiontest.Status(err))

	f = newFixture()
	account := uuid.New()
	f.zoneIs(map[string]any{"protectionMode": "monitor", "accountId": account.String()})
	f.records.Store(model.Accounts, account, map[string]any{"changeControl": "review"})
	f.records.FailReads("get", model.Accounts)
	_, err = f.Enable(t.Context(), f.who, f.zone, enforcement.EnableInput{})
	assert.Error(t, err)
}

func TestTheClockDefaultsToNow(t *testing.T) {
	f := newFixture()
	f.Now = nil
	_, err := f.Readiness(t.Context(), f.who, f.zone)
	require.NoError(t, err)
}

// traffic answers a fixed request count, or fails.
type traffic struct {
	n     int64
	err   error
	since time.Time
}

var _ enforcement.Traffic = (*traffic)(nil)

func (t *traffic) RequestsSince(_ context.Context, _ uuid.UUID, since time.Time) (int64, error) {
	t.since = since
	return t.n, t.err
}

func TestTheZonesRequestsJoinTheWarning(t *testing.T) {
	f := newFixture()
	tr := &traffic{n: 12_000}
	f.Traffic = tr
	got := f.readiness(t)
	require.NotNil(t, got.Requests)
	assert.EqualValues(t, 12_000, *got.Requests)
	assert.Equal(t, enforcement.MinRequests, got.MinRequests)
	assert.True(t, got.EnoughData)
	assert.Equal(t, now.Add(-7*24*time.Hour), tr.since, "the report's window")

	tr.n = 9_000
	assert.False(t, f.readiness(t).EnoughData, "10 days but too little traffic: a warning")

	tr.err = errors.New("analytics is down")
	got = f.readiness(t)
	assert.Nil(t, got.Requests, "unknown, and the report still answers")
	assert.True(t, got.EnoughData, "by days only")
}
