//go:build integration

package integration_test

import (
	"testing"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/query"
	"github.com/metap-org/waap/m-management/zones/zone"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// accountAdmin is a caller who holds admin inside one account only.
func accountAdmin(tenant string, account uuid.UUID) *permission.RequestContext {
	return &permission.RequestContext{
		TenantID: tenant,
		UserID:   uuid.NewString(),
		HasRoles: true,
		ScopedRoles: []permission.ScopedRole{{
			Role:      permission.RoleAdmin,
			ScopeType: model.ScopeAccount,
			ScopeID:   account.String(),
		}},
	}
}

// On a real database (UC-82, ADR-0058): the seller's account admin offers the zone, the buyer's
// account admin takes it; the zone and its rule then belong to the buyer, whom the seller no longer
// reaches, and an admin of a third account cannot take it with the code.
func TestAZoneMovesToAnotherAccountWithBothAdmins(t *testing.T) {
	f := newChangeFixture(t)
	zones := zoneService(f.state, nil)
	rule, err := f.backend.Create(f.ctx, model.FirewallRules, action.Object{
		"zoneId":   jsonMarshal(t, f.zone.ID.String()),
		"name":     jsonMarshal(t, "r"),
		"enabled":  jsonMarshal(t, true),
		"priority": jsonMarshal(t, 1),
		"ruleType": jsonMarshal(t, "waf"),
		"action":   jsonMarshal(t, "block"),
		"matchCondition": jsonMarshal(
			t,
			map[string]any{"field": "uri.path", "op": "eq", "value": "/x"},
		),
	}, f.admin, nil)
	require.NoError(t, err)
	newAccount := func(name string) uuid.UUID {
		a, err := f.backend.Create(f.ctx, model.Accounts, action.Object{
			"name": jsonMarshal(t, name),
			"slug": jsonMarshal(t, name+"-"+uuid.NewString()[:8]),
		}, f.admin, nil)
		require.NoError(t, err)
		return a.ID
	}
	buyerAccount, thirdAccount := newAccount("buyer"), newAccount("third")
	seller := accountAdmin(f.admin.TenantID, f.account)
	buyer := accountAdmin(f.admin.TenantID, buyerAccount)
	third := accountAdmin(f.admin.TenantID, thirdAccount)

	offer, err := zones.OfferTransfer(f.ctx, seller, f.zone.ID)
	require.NoError(t, err)

	_, err = zones.AcceptTransfer(f.ctx, third, zone.AcceptTransferInput{
		Code:      offer.Code,
		AccountID: buyerAccount.String(),
	})
	require.Error(t, err, "a third account's admin cannot take it into the buyer's account")

	out, err := zones.AcceptTransfer(f.ctx, buyer, zone.AcceptTransferInput{
		Code:      offer.Code,
		AccountID: buyerAccount.String(),
	})
	require.NoError(t, err)
	assert.Equal(t, 1, out.MovedPolicy)
	assert.False(t, out.Verified)

	got, err := f.backend.Get(f.ctx, model.Zones, f.zone.ID, buyer)
	require.NoError(t, err, "the buyer reaches the zone")
	assert.Equal(t, buyerAccount.String(), jsonString0(got.Record.Data["accountId"]))
	assert.Equal(t, jsonString0(f.zone.Data["status"]), jsonString0(got.Record.Data["status"]),
		"its state does not change")
	_, err = f.backend.Get(f.ctx, model.FirewallRules, rule.ID, buyer)
	require.NoError(t, err, "and its rule")
	_, err = f.backend.Get(f.ctx, model.Zones, f.zone.ID, seller)
	require.Error(t, err, "the seller no longer does")
	mine, err := f.backend.List(f.ctx, model.Domains, query.ListInput{Limit: 50}, buyer)
	require.NoError(t, err)
	require.Len(t, mine.Data, 1, "the buyer got its own domain for the apex")
	assert.Equal(t, "unverified", jsonString0(mine.Data[0].Data["verificationStatus"]))

	_, err = zones.AcceptTransfer(f.ctx, buyer, zone.AcceptTransferInput{
		Code:      offer.Code,
		AccountID: buyerAccount.String(),
	})
	assert.Equal(t, model.ErrTransferCode, code(t, err), "a code works once")
}
