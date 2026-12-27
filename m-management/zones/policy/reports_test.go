package policy

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fixture struct {
	Reports
	records       *actiontest.Records
	who           *permission.RequestContext
	account, zone uuid.UUID
}

func newFixture() *fixture {
	f := &fixture{
		records: &actiontest.Records{},
		who:     actiontest.Caller("admin"),
		account: uuid.New(),
		zone:    uuid.New(),
	}
	f.Reports = Reports{Records: f.records}
	f.records.Store(model.Accounts, f.account, map[string]any{"slug": model.DefaultAccountSlug})
	f.records.Store(model.Zones, f.zone, map[string]any{"accountId": f.account.String()})
	return f
}

type planFunc func(uuid.UUID) (model.PlanResolution, error)

func (p planFunc) Resolve(
	_ context.Context,
	id uuid.UUID,
) (model.PlanResolution, error) {
	return p(id)
}

func TestSyncConfigStateFollowsWhatTheZoneHas(t *testing.T) {
	f := newFixture()
	sync := func() map[string]any {
		out, err := f.SyncConfigState(t.Context(), f.zone, f.who)
		require.NoError(t, err)
		return out
	}
	assert.Equal(t, map[string]any{"hasConfig": false, "changed": false}, sync())
	f.records.Store(model.DdosPolicies, uuid.New(), map[string]any{"zoneId": f.zone.String()})
	assert.Equal(t, map[string]any{"hasConfig": true, "changed": true}, sync())
}

func TestSyncConfigStateFailures(t *testing.T) {
	for _, breakIt := range []func(*actiontest.Records){
		func(r *actiontest.Records) { r.FailReads("list", model.DdosPolicies) },
		func(r *actiontest.Records) { r.FailReads("list", model.FirewallRules) },
		func(r *actiontest.Records) { r.FailReads("get", model.Zones) },
		func(r *actiontest.Records) { r.FailWrites(model.Zones) },
	} {
		f := newFixture()
		f.records.Store(model.FirewallRules, uuid.New(), map[string]any{"zoneId": f.zone.String()})
		breakIt(f.records)
		_, err := f.SyncConfigState(t.Context(), f.zone, f.who)
		assert.ErrorIs(t, err, actiontest.ErrDown)
	}
}

func TestExport(t *testing.T) {
	f := newFixture()
	doc, err := f.Export(t.Context(), f.who)
	require.NoError(t, err)
	assert.Len(t, doc.Entities[model.Zones], 1)
	assert.Empty(t, doc.Truncated)

	f.records.FailReads("list", model.Zones)
	_, err = f.Export(t.Context(), f.who)
	assert.ErrorIs(t, err, actiontest.ErrDown)
}

// A tenant larger than the limit gets what fits, and is told what was cut.
func TestExportSaysWhatItCut(t *testing.T) {
	f := newFixture()
	page := make([]action.Record, 50)
	f.records.Listed = map[string][]action.Record{model.FirewallRules: page}
	doc, err := f.Export(t.Context(), f.who)
	require.NoError(t, err)
	assert.Equal(t, []string{model.FirewallRules}, doc.Truncated)
	assert.Len(t, doc.Entities[model.FirewallRules], maxExportRecords)
}

func TestUsage(t *testing.T) {
	f := newFixture()
	usage := func(in UsageIn) UsageView {
		view, err := f.Usage(t.Context(), f.who, in)
		require.NoError(t, err)
		return view
	}
	view := usage(UsageIn{})
	assert.Equal(t, f.account.String(), view.AccountID, "the default account")
	assert.EqualValues(t, 1, view.Zones)

	f.Plans = planFunc(func(uuid.UUID) (model.PlanResolution, error) {
		return model.PlanResolution{
			Enforced: true,
			Plans:    []model.Plan{{Name: "A"}},
		}, nil
	})
	view = usage(UsageIn{AccountID: uuid.NewString()})
	assert.True(t, view.Enforced)
	assert.Len(t, view.Plans, 1)
	assert.Zero(t, view.Zones)

	f.Plans = planFunc(
		func(uuid.UUID) (model.PlanResolution, error) {
			return model.PlanResolution{}, actiontest.ErrDown
		},
	)
	assert.False(t, usage(UsageIn{}).Enforced, "usage is shown without a plan")

	// A member of exactly one account sees that one.
	mine := uuid.New()
	f.who.ScopedRoles = []permission.ScopedRole{
		{ScopeType: model.ScopeAccount, ScopeID: mine.String()},
	}
	assert.Equal(t, mine.String(), usage(UsageIn{}).AccountID)

	f.who.ScopedRoles = nil
	delete(f.records.Stored, f.account)
	assert.Empty(t, usage(UsageIn{}).AccountID, "no account at all")
}

func TestUsageFailures(t *testing.T) {
	f := newFixture()
	_, err := f.Usage(t.Context(), f.who, UsageIn{AccountID: "x"})
	assert.Error(t, err)
	f.records.FailReads("list", model.Zones)
	_, err = f.Usage(t.Context(), f.who, UsageIn{})
	assert.ErrorIs(t, err, actiontest.ErrDown)
}

func TestValidateReadsTheZone(t *testing.T) {
	f := newFixture()
	report, err := f.Validate(t.Context(), f.zone, f.who)
	require.NoError(t, err)
	assert.Equal(t, []string{"warning:noProtection"}, codes(report))

	report, err = f.Validate(
		t.Context(),
		uuid.Nil,
		f.who,
	) // global records protect no zone in particular
	require.NoError(t, err)
	assert.Empty(t, report.Findings)

	f.records.FailReads("list", model.FirewallRules)
	_, err = f.Validate(t.Context(), f.zone, f.who)
	assert.ErrorIs(t, err, actiontest.ErrDown)
}

// A DDoS policy alone is protection; a disabled list entry is not.
func TestWhatCountsAsProtection(t *testing.T) {
	f := newFixture()
	f.records.Store(model.DdosPolicies, uuid.New(), map[string]any{"zoneId": f.zone.String()})
	f.records.Store(
		model.IPAccessLists,
		uuid.New(),
		map[string]any{"zoneId": f.zone.String(), "enabled": false},
	)
	report, err := f.Validate(t.Context(), f.zone, f.who)
	require.NoError(t, err)
	assert.Equal(t, 1, report.Rules)
	assert.Zero(t, report.Entries)
	assert.Empty(t, report.Findings)
}

// Whoever sees a zone is told how many rules for every zone it is under: those in force, counted
// whatever the caller may read.
func TestCommonRulesAreCountedForAnyone(t *testing.T) {
	f := newFixture()
	past := "2020-01-01T00:00:00Z"
	for _, data := range []map[string]any{
		{"zoneId": "", "enabled": true},
		{"zoneId": "", "enabled": false},
		{"zoneId": "", "enabled": true, "expiresAt": past},
		{"zoneId": f.zone.String(), "enabled": true},
	} {
		f.records.Store(model.FirewallRules, uuid.New(), data)
	}
	f.records.Store(model.IPAccessLists, uuid.New(), map[string]any{"zoneId": ""})
	got, err := f.Common(t.Context(), actiontest.Caller())
	require.NoError(t, err)
	assert.Equal(t, CommonRules{
		FirewallRules: 1,
		IPAccessLists: 1,
	}, got)

	f.records.FailReads("list", model.IPAccessLists)
	_, err = f.Common(t.Context(), f.who)
	assert.ErrorIs(t, err, actiontest.ErrDown)
}
