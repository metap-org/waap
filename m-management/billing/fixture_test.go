package billing

import (
	"testing"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/require"
)

// fixture has three offered plans, one account with its admin, and the operator.
type fixture struct {
	*PlanSource
	records          *actiontest.Records
	operator, member *permission.RequestContext
	account          uuid.UUID
	small, mid, big  uuid.UUID
}

func newFixture() *fixture {
	f := &fixture{
		records:  &actiontest.Records{},
		operator: actiontest.Caller("admin"),
		member:   actiontest.Caller(),
		account:  uuid.New(),
		small:    uuid.New(),
		mid:      uuid.New(),
		big:      uuid.New(),
	}
	f.PlanSource = Config{Enforce: true}.PlanSource(f.records)
	f.member.ScopedRoles = []permission.ScopedRole{
		{Role: permission.RoleAdmin, ScopeType: model.ScopeAccount, ScopeID: f.account.String()},
	}
	f.records.Store(model.Accounts, f.account, map[string]any{"name": "Acme", "slug": "acme"})
	f.plan(f.small, "small", 1, 5)
	f.plan(f.mid, "mid", 5, 25)
	f.plan(f.big, "big", model.Unlimited, model.Unlimited)
	return f
}

func (f *fixture) plan(id uuid.UUID, name string, zones, rules int) {
	f.records.Store(model.Plans, id, map[string]any{
		"name":            name,
		"maxZones":        zones,
		"maxRulesPerZone": rules,
		"enabled":         true,
		"isDefault":       name == "small",
	})
}

// subscribe puts the account on a plan.
func (f *fixture) subscribe(plan uuid.UUID) uuid.UUID {
	id := uuid.New()
	f.records.Store(
		model.Subscriptions,
		id,
		map[string]any{"accountId": f.account.String(), "planId": plan.String()},
	)
	return id
}

func (f *fixture) ask(t *testing.T, plan uuid.UUID) (action.Object, error) {
	return f.RequestPlanChange(t.Context(), f.member, "", plan.String(), "please")
}

// asked is a waiting request for plan.
func (f *fixture) asked(t *testing.T, plan uuid.UUID) uuid.UUID {
	_, err := f.ask(t, plan)
	require.NoError(t, err)
	return f.records.Writes[len(f.records.Writes)-1].ID
}

func (f *fixture) decide(t *testing.T, id uuid.UUID, approve bool) (map[string]any, error) {
	return f.DecidePlanChange(t.Context(), f.operator, id, approve, "ok", now)
}
