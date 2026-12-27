package requestdata_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/query"
	"github.com/metap-org/waap/m-management/requestdata"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// checker grants request data everywhere (all) or on the accounts named; err fails every check.
type checker struct {
	all       bool
	accounts  map[string]bool // by scope id: accounts, and zones
	err       error
	scopedErr error
	zoneErr   error // for a zone only
	scoped    int
}

var _ requestdata.Checker = (*checker)(nil)

func (c *checker) CheckResource(
	context.Context,
	*permission.RequestContext,
	string,
	string,
) (permission.PermissionDecision, error) {
	if c.all {
		return permission.Allowed(), c.err
	}
	return permission.Forbidden(), c.err
}

func (c *checker) CheckResourceIn(
	_ context.Context,
	_ *permission.RequestContext,
	_, _ string,
	scope permission.ScopeRef,
) (permission.PermissionDecision, error) {
	c.scoped++
	if scope.Type == model.ScopeZone && c.zoneErr != nil {
		return permission.Forbidden(), c.zoneErr
	}
	if c.accounts[scope.ID] {
		return permission.Allowed(), c.scopedErr
	}
	return permission.Forbidden(), c.scopedErr
}

// aggregating answers an aggregate with no groups (the records fake has none of its own).
type aggregating struct{ *actiontest.Records }

func (aggregating) Aggregate(
	context.Context,
	string,
	query.AggregateSpec,
	*permission.RequestContext,
) ([]json.RawMessage, error) {
	return []json.RawMessage{}, nil
}

type fixture struct {
	records      *actiontest.Records
	perms        *checker
	b            requestdata.Backend
	who          *permission.RequestContext
	open, closed uuid.UUID // zones of an account the caller sees, and of one it does not
}

func newFixture() *fixture {
	f := &fixture{
		records: &actiontest.Records{},
		perms:   &checker{accounts: map[string]bool{"acc-open": true}},
		who:     actiontest.Caller("admin"),
		open:    uuid.New(),
		closed:  uuid.New(),
	}
	f.records.Store(model.Zones, f.open, map[string]any{"accountId": "acc-open"})
	f.records.Store(model.Zones, f.closed, map[string]any{"accountId": "acc-closed"})
	f.b = requestdata.New(aggregating{f.records}, f.records, f.perms)
	return f
}

func (f *fixture) event(zone uuid.UUID) uuid.UUID {
	id := uuid.New()
	f.records.Store(model.SecurityEvents, id, map[string]any{
		"zoneId":      zone.String(),
		"action":      "blocked",
		"sourceIp":    "203.0.113.7",
		"requestPath": "/login",
	})
	return id
}

func list(t *testing.T, f *fixture, entity string) map[string]action.Object {
	t.Helper()
	res, err := f.b.List(context.Background(), entity, query.ListInput{Limit: 50}, f.who)
	require.NoError(t, err)
	out := map[string]action.Object{}
	for _, r := range res.Data {
		out[r.ID.String()] = r.Data
	}
	return out
}

// Request data is hidden on the zones of accounts the caller does not see it in; the rule and the
// action stay, and the record says it was hidden.
func TestRequestDataIsHiddenPerAccount(t *testing.T) {
	f := newFixture()
	seen, unseen := f.event(f.open), f.event(f.closed)
	f.event(f.closed) // a second record of a zone already asked about
	orphan := f.event(uuid.New())
	noAccount := uuid.New()
	f.records.Store(model.Zones, noAccount, map[string]any{"hostname": "x"})
	accountless := f.event(noAccount)
	zoneless := uuid.New()
	f.records.Store(model.SecurityEvents, zoneless, map[string]any{
		"sourceIp": "203.0.113.8",
		"action":   "blocked",
	})
	sibling := uuid.New() // another zone of the closed account: its answer is reused
	f.records.Store(model.Zones, sibling, map[string]any{"accountId": "acc-closed"})
	f.event(sibling)

	got := list(t, f, model.SecurityEvents)

	assert.JSONEq(t, `"203.0.113.7"`, string(got[seen.String()]["sourceIp"]))
	assert.NotContains(t, got[seen.String()], requestdata.FieldMasked)
	for _, id := range []uuid.UUID{unseen, orphan, accountless, zoneless} {
		assert.NotContains(t, got[id.String()], "sourceIp")
		assert.NotContains(t, got[id.String()], "requestPath")
		assert.JSONEq(t, `"blocked"`, string(got[id.String()]["action"]))
		assert.JSONEq(t, `true`, string(got[id.String()][requestdata.FieldMasked]))
	}
	assert.Equal(t, 2, f.perms.scoped, "one check per account, not per record")
	stored, _ := f.records.Get(context.Background(), model.SecurityEvents, unseen, f.who)
	assert.Contains(t, stored.Record.Data, "sourceIp", "the stored record is not changed")

	f.perms.all = true
	assert.Contains(t, list(t, f, model.SecurityEvents)[unseen.String()], "sourceIp")
}

// A role held on a zone (or on its group, which is a role on each of its zones) that was granted
// request data sees it on that zone and no other; the zones of a group are asked about once.
func TestRequestDataByARoleOnTheZone(t *testing.T) {
	f := newFixture()
	other, twin := uuid.New(), uuid.New()
	f.records.Store(model.Zones, other, map[string]any{"accountId": "acc-closed"})
	f.records.Store(model.Zones, twin, map[string]any{"accountId": "acc-closed"})
	f.perms.accounts[f.closed.String()] = true
	f.perms.accounts[twin.String()] = true
	f.who.ScopedRoles = nil
	for _, zone := range []uuid.UUID{f.closed, twin} {
		for _, role := range []string{"viewer", "analyst"} {
			f.who.ScopedRoles = append(f.who.ScopedRoles, permission.ScopedRole{
				Role:      role,
				ScopeType: model.ScopeZone,
				ScopeID:   zone.String(),
			})
		}
	}
	seen, seenToo, unseen := f.event(f.closed), f.event(twin), f.event(other)
	got := list(t, f, model.SecurityEvents)
	assert.Contains(t, got[seen.String()], "sourceIp")
	assert.Contains(t, got[seenToo.String()], "sourceIp")
	assert.NotContains(t, got[unseen.String()], "sourceIp")
	assert.Equal(t, 2, f.perms.scoped, "the account, then the roles held on the zones, once each")
}

func TestAReportsContactAndAnIncidentsAddressAreRequestData(t *testing.T) {
	f := newFixture()
	report, incident := uuid.New(), uuid.New()
	f.records.Store(model.FalsePositives, report, map[string]any{
		"zoneId":          f.closed.String(),
		"sourceIp":        "203.0.113.7",
		"reporterContact": "me@example.test",
		"description":     "blocked at login",
	})
	f.records.Store(model.Incidents, incident, map[string]any{
		"zoneId": f.closed.String(),
		"title":  "Repeated blocks from 203.0.113.7 in 15 minutes",
	})
	other := uuid.New()
	f.records.Store(model.Zones, other, map[string]any{"hostname": "x"})

	r := list(t, f, model.FalsePositives)[report.String()]
	assert.NotContains(t, r, "reporterContact")
	assert.JSONEq(t, `"blocked at login"`, string(r["description"]))
	i := list(t, f, model.Incidents)[incident.String()]
	assert.JSONEq(t, `"Repeated blocks from … in 15 minutes"`, string(i["title"]))
	assert.NotContains(t, list(t, f, model.Zones)[other.String()], requestdata.FieldMasked,
		"other entities pass through")
}

// Filtering or grouping by request data would answer by counting: allowed only where it is seen.
func TestAskingByRequestDataNeedsTheRight(t *testing.T) {
	f := newFixture()
	f.event(f.open)
	ctx := context.Background()
	by := func(filters ...[2]string) error {
		_, err := f.b.List(ctx, model.SecurityEvents, query.ListInput{
			Limit:   5,
			Filters: filters,
		}, f.who)
		return err
	}
	ip := [2]string{"sourceIp", "203.0.113.7"}

	assert.Equal(t, 403, actiontest.Status(by(ip)))
	assert.Equal(t, 403, actiontest.Status(by(ip, [2]string{"zoneId", f.closed.String()})))
	assert.Equal(t, 403, actiontest.Status(by(ip, [2]string{"zoneId", "not-a-zone"})))
	assert.NoError(t, by(ip, [2]string{"zoneId", f.open.String()}))
	assert.NoError(t, by([2]string{"action", "blocked"}))

	group := func(field string, filters map[string]string) error {
		_, err := f.b.Aggregate(ctx, model.SecurityEvents, query.AggregateSpec{
			GroupBy: &field,
			Filters: filters,
		}, f.who)
		return err
	}
	assert.Equal(t, 403, actiontest.Status(group("sourceIp", nil)))
	assert.NoError(t, group("sourceIp", map[string]string{"zoneId": f.open.String()}))
	assert.NoError(t, group("action", nil))

	f.perms.all = true
	assert.NoError(t, by(ip))
	assert.NoError(t, group("sourceIp", nil))
}

func TestEveryReadAndWriteAnswerIsHidden(t *testing.T) {
	f := newFixture()
	ctx := context.Background()
	id := f.event(f.closed)

	got, err := f.b.Get(ctx, model.SecurityEvents, id, f.who)
	require.NoError(t, err)
	assert.NotContains(t, got.Record.Data, "sourceIp")
	many, err := f.b.GetMany(ctx, model.SecurityEvents, []uuid.UUID{id}, f.who)
	require.NoError(t, err)
	assert.NotContains(t, many[0].Record.Data, "sourceIp")

	created, err := f.b.Create(ctx, model.FalsePositives, obj(map[string]any{
		"zoneId": f.closed.String(), "sourceIp": "203.0.113.9",
	}), f.who, nil)
	require.NoError(t, err)
	assert.NotContains(t, created.Data, "sourceIp")
	updated, err := f.b.Update(ctx, model.FalsePositives, created.ID, created.Version,
		obj(map[string]any{"description": "x"}), f.who, nil)
	require.NoError(t, err)
	assert.NotContains(t, updated.Data, "sourceIp")
	moved, err := f.b.Transition(ctx, model.FalsePositives, created.ID, action.Move{
		Action:          "dismiss",
		ExpectedVersion: updated.Version,
	}, action.Object{}, f.who, nil)
	require.NoError(t, err)
	assert.NotContains(t, moved.Data, "sourceIp")
	gone, err := f.b.Delete(ctx, model.FalsePositives, created.ID, moved.Version, f.who, nil)
	require.NoError(t, err)
	assert.NotContains(t, gone.Data, "sourceIp")
}

func TestWhenTheRightCannotBeToldReadsFailAndWritesAnswerHidden(t *testing.T) {
	f := newFixture()
	ctx := context.Background()
	id := f.event(f.closed)
	f.perms.err = errors.New("permission store down")

	_, err := f.b.Get(ctx, model.SecurityEvents, id, f.who)
	assert.Error(t, err)
	_, err = f.b.GetMany(ctx, model.SecurityEvents, []uuid.UUID{id}, f.who)
	assert.Error(t, err)
	_, err = f.b.List(ctx, model.SecurityEvents, query.ListInput{
		Limit:   5,
		Filters: [][2]string{{"sourceIp", "x"}},
	}, f.who)
	assert.Error(t, err)
	created, err := f.b.Create(ctx, model.FalsePositives, obj(map[string]any{
		"zoneId": f.closed.String(), "sourceIp": "203.0.113.9",
	}), f.who, nil)
	require.NoError(t, err)
	assert.NotContains(t, created.Data, "sourceIp")
	zone, err := f.b.Create(ctx, model.Zones, obj(map[string]any{"hostname": "a"}), f.who, nil)
	require.NoError(t, err)
	assert.NotContains(t, zone.Data, requestdata.FieldMasked)

	f = newFixture()
	f.event(f.closed)
	f.records.FailReads("get", model.Zones)
	_, err = f.b.List(ctx, model.SecurityEvents, query.ListInput{Limit: 5}, f.who)
	assert.Error(t, err, "a zone's account cannot be read")
	_, err = f.b.List(ctx, model.SecurityEvents, query.ListInput{
		Limit:   5,
		Filters: [][2]string{{"sourceIp", "x"}, {"zoneId", f.open.String()}},
	}, f.who)
	assert.Error(t, err)

	f = newFixture()
	f.event(f.closed)
	f.perms.scopedErr = errors.New("permission store down")
	_, err = f.b.List(ctx, model.SecurityEvents, query.ListInput{Limit: 5}, f.who)
	assert.Error(t, err, "an account's right cannot be told")

	f = newFixture()
	f.event(f.closed)
	f.perms.zoneErr = errors.New("permission store down")
	f.who.ScopedRoles = []permission.ScopedRole{{
		Role:      "viewer",
		ScopeType: model.ScopeZone,
		ScopeID:   f.closed.String(),
	}}
	_, err = f.b.List(ctx, model.SecurityEvents, query.ListInput{Limit: 5}, f.who)
	assert.Error(t, err, "nor a zone's")

	f = newFixture()
	hit := f.records.FailNth(1)
	_, err = f.b.Create(ctx, model.FalsePositives, obj(map[string]any{"zoneId": "z"}), f.who, nil)
	require.True(t, hit())
	assert.Error(t, err)

	f = newFixture()
	f.records.FailReads("list", model.SecurityEvents)
	_, err = f.b.List(ctx, model.SecurityEvents, query.ListInput{Limit: 5}, f.who)
	assert.Error(t, err)
	f.records.FailReads("get", model.SecurityEvents)
	_, err = f.b.Get(ctx, model.SecurityEvents, uuid.New(), f.who)
	assert.Error(t, err)
	_, err = f.b.GetMany(ctx, model.SecurityEvents, []uuid.UUID{uuid.New()}, f.who)
	assert.Error(t, err)
}

func obj(pairs map[string]any) action.Object {
	out := action.Object{}
	for k, v := range pairs {
		out[k], _ = json.Marshal(v)
	}
	return out
}
