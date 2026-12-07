//go:build integration

package billing_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/waap/m-management/billing"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The operator holds every account's subscription and request. What is read for one account must
// be that account's: the lookups filter on accountId.
func TestOneAccountNeverSeesOrGetsAnothers(t *testing.T) {
	pool := testPool(t)
	registry := setupRegistryAll(t, pool)
	tenant, userID := singleTenant, uuid.New()
	seedAdmin(t, pool, tenant, userID)
	cleanBilling(t, pool, tenant)
	state, _ := newTestState(t, pool, registry)
	ctx := context.Background()
	opRC := adminContext(tenant, userID)
	src := &billing.PlanSource{
		Enforce: true,
		Backend: state.Crud,
	}

	mk := func(name string, zones int, def bool) action.Record {
		r, err := state.Crud.Create(
			ctx,
			"waf.plans",
			obj(
				t,
				map[string]any{
					"name":            name,
					"maxZones":        zones,
					"maxRulesPerZone": zones * 5,
					"isDefault":       def,
					"enabled":         true,
				},
			),
			opRC,
			nil,
		)
		require.NoError(t, err)
		return r
	}
	_, big, mid := mk("Small", 1, true), mk("Big", 10, false), mk("Mid", 5, false)
	acme, globex := uuid.New(), uuid.New()
	_, err := state.Crud.Create(
		ctx,
		"waf.subscriptions",
		obj(t, map[string]any{"accountId": acme.String(), "planId": big.ID.String()}),
		opRC,
		nil,
	)
	require.NoError(t, err)

	planOf := func(account uuid.UUID) string {
		r, err := src.Resolve(ctx, account)
		require.NoError(t, err)
		return r.Plan.Name
	}
	assert.Equal(t, "Big", planOf(acme))
	assert.Equal(
		t,
		"Small",
		planOf(globex),
		"an account without a subscription gets the default plan",
	)

	acmeRC, globexRC := accountAdminContext(
		tenant,
		userID,
		acme,
	), accountAdminContext(
		tenant,
		userID,
		globex,
	)
	_, err = src.RequestPlanChange(ctx, globexRC, "", mid.ID.String(), "globex private note")
	require.NoError(t, err)
	seen, err := src.MyPlanRequests(ctx, acmeRC, "")
	require.NoError(t, err)
	assert.Empty(t, seen, "another account's request is not mine")
	mine, err := src.MyPlanRequests(ctx, globexRC, "")
	require.NoError(t, err)
	assert.Len(t, mine, 1)
	// And one account's waiting request does not stop another from asking.
	_, err = src.RequestPlanChange(ctx, acmeRC, "", mid.ID.String(), "")
	assert.NoError(t, err)
}
