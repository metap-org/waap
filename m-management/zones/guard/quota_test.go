package guard_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/waap/m-management/zones/guard"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
)

type plans struct {
	res model.PlanResolution
	err error
}

func (p plans) Resolve(
	context.Context,
	uuid.UUID,
) (model.PlanResolution, error) {
	return p.res, p.err
}

// limits is an enforced plan allowing n zones and n rules per zone.
func limits(n int) plans {
	return plans{res: model.PlanResolution{
		Enforced: true,
		Plan: model.Plan{
			Name:            "Tiny",
			MaxZones:        n,
			MaxRulesPerZone: n,
		},
	}}
}

func (f *fixture) quota(
	t *testing.T,
	p model.PlanLookup,
	entity string,
	data map[string]any,
) int {
	checks := guard.Quota{
		Records: f.records,
		Plans:   p,
		Locks:   &actiontest.Locker{},
	}
	return actiontest.Status(checks.Within(t.Context(), entity, obj(data), f.who, writeNothing))
}

func TestPlanLimits(t *testing.T) {
	f := newFixture()
	f.records.Store(model.FirewallRules, uuid.New(), map[string]any{"zoneId": f.zone.String()})
	inZone := map[string]any{"zoneId": f.zone.String()}
	inAccount := map[string]any{"accountId": f.account.String()}

	for _, tc := range []struct {
		name   string
		plan   model.PlanLookup
		entity string
		data   map[string]any
		status int
	}{
		{"no plans", nil, model.Zones, nil, 200},
		{"not enforced", plans{}, model.Zones, nil, 200},
		{"plans unavailable", plans{err: actiontest.ErrDown}, model.Zones, nil, 200},
		{"zone limit reached", limits(1), model.Zones, inAccount, 409},
		{"the default account when none is named", limits(1), model.Zones, nil, 409},
		{"room left", limits(2), model.Zones, inAccount, 200},
		{"unlimited", limits(model.Unlimited), model.Zones, inAccount, 200},
		{"rule limit reached", limits(1), model.FirewallRules, inZone, 409},
		{"a global rule has no quota", limits(0), model.FirewallRules, nil, 200},
		{"a rule of an unknown zone counts that zone", limits(1), model.FirewallRules, map[string]any{"zoneId": uuid.NewString()}, 200},
		{"nothing else is limited", limits(0), model.DdosPolicies, inZone, 200},
	} {
		assert.Equal(t, tc.status, f.quota(t, tc.plan, tc.entity, tc.data), tc.name)
	}
	assert.Equal(
		t,
		200,
		actiontest.Status(
			guard.RuleChecks{
				Records: f.records,
			}.WithinQuota(
				t.Context(),
				model.FirewallRules,
				nil,
				f.who,
				writeNothing,
			),
		),
	)
}

func TestQuotaWithoutADefaultAccountCountsEveryZone(t *testing.T) {
	f := newFixture()
	delete(f.records.Stored, f.account)
	assert.Equal(t, 409, f.quota(t, limits(1), model.Zones, nil))
}

func TestQuotaFailures(t *testing.T) {
	f := newFixture()
	f.records.FailReads("list", model.Zones)
	assert.Equal(t, 500, f.quota(t, limits(1), model.Zones, nil))

	f = newFixture()
	locked := guard.Quota{
		Records: f.records,
		Plans:   limits(9),
		Locks:   &actiontest.Locker{Err: actiontest.ErrDown},
	}
	assert.ErrorIs(
		t,
		locked.Within(t.Context(), model.Zones, nil, f.who, writeNothing),
		actiontest.ErrDown,
	)
	f.who.TenantID = "not-a-tenant"
	assert.Error(t, locked.Within(t.Context(), model.Zones, nil, f.who, writeNothing))
}

// Without a database lock, the count is still held within the process.
func TestQuotaLocksInProcessByDefault(t *testing.T) {
	f := newFixture()
	ran := false
	err := guard.ZoneChecks{
		Records: f.records,
		Plans:   limits(9),
	}.WithinQuota(t.Context(), action.Object{}, f.who,
		func(context.Context) error { ran = true; return nil })
	assert.NoError(t, err)
	assert.True(t, ran)
}

func TestARemovedZoneHoldsNoPlaceInThePlan(t *testing.T) {
	f := newFixture()
	inAccount := map[string]any{"accountId": f.account.String()}
	f.records.Store(model.Zones, uuid.New(), map[string]any{
		"accountId": f.account.String(),
		"status":    model.ZoneStatusRemoved,
	})
	assert.Equal(t, 200, f.quota(t, limits(2), model.Zones, inAccount))
	assert.Equal(t, 409, f.quota(t, limits(1), model.Zones, inAccount))
}

func TestQuotaFailsWhenRemovedZonesCannotBeCounted(t *testing.T) {
	f := newFixture()
	lists := 0
	f.records.FailRead = func(op, entity string) error {
		if op == "list" && entity == model.Zones {
			if lists++; lists == 2 {
				return actiontest.ErrDown
			}
		}
		return nil
	}
	assert.Equal(t, 500, f.quota(t, limits(1), model.Zones, map[string]any{
		"accountId": f.account.String(),
	}))
}
