//go:build integration

package integration_test

import (
	"testing"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/query"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// On a real database (ADR-0057): an admin who holds the role only in their account creates a zone
// (this was a 403), sees their account's domain and not another's, and does not inherit another
// account's proof of the same apex.
func TestAnAccountAdminOnboardsWithTheirOwnDomain(t *testing.T) {
	f := newChangeFixture(t)
	// f.zone is the first account's, under an apex that account has now proved.
	domainID := uuid.MustParse(jsonString0(f.zone.Data["domainId"]))
	domain, err := f.state.Crud.Get(f.ctx, model.Domains, domainID, f.admin)
	require.NoError(t, err)
	_, err = f.state.Crud.Update(
		f.ctx,
		model.Domains,
		domainID,
		domain.Record.Version,
		action.Object{
			"verificationStatus": jsonMarshal(t, "verified"),
		},
		f.admin,
		nil,
	)
	require.NoError(t, err)
	apex := jsonString0(domain.Record.Data["apexDomain"])

	other, err := f.backend.Create(f.ctx, model.Accounts, action.Object{
		"name": jsonMarshal(t, "Other"),
		"slug": jsonMarshal(t, "other-"+uuid.NewString()[:8]),
	}, f.admin, nil)
	require.NoError(t, err)
	customer := &permission.RequestContext{
		TenantID: f.admin.TenantID,
		UserID:   uuid.NewString(),
		HasRoles: true,
		ScopedRoles: []permission.ScopedRole{{
			Role:      permission.RoleAdmin,
			ScopeType: model.ScopeAccount,
			ScopeID:   other.ID.String(),
		}},
	}

	zone, err := f.backend.Create(f.ctx, model.Zones, action.Object{
		"hostname":       jsonMarshal(t, "other."+apex),
		"originAddress":  jsonMarshal(t, "1.2.3.4"),
		"protectionMode": jsonMarshal(t, "monitor"),
		"accountId":      jsonMarshal(t, other.ID.String()),
	}, customer, nil)
	require.NoError(t, err, "an account's own admin creates its zone")
	assert.NotEqual(t, "verified", jsonString0(zone.Data["verificationStatus"]),
		"another account's proof of the apex is not inherited")
	assert.NotEqual(t, domainID.String(), jsonString0(zone.Data["domainId"]))

	seen, err := f.backend.List(f.ctx, model.Domains, query.ListInput{Limit: 50}, customer)
	require.NoError(t, err)
	require.Len(t, seen.Data, 1, "only their account's domain")
	assert.Equal(t, other.ID.String(), jsonString0(seen.Data[0].Data["accountId"]))
	assert.Equal(t, "unverified", jsonString0(seen.Data[0].Data["verificationStatus"]))

	_, err = f.backend.Create(f.ctx, model.Domains, action.Object{
		"apexDomain": jsonMarshal(t, "mine.org"),
	}, f.admin, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "first zone", "a domain comes with its zone")
	_, err = f.backend.Update(f.ctx, model.Zones, zone.ID, zone.Version, action.Object{
		"accountId": jsonMarshal(t, f.account.String()),
	}, f.admin, nil)
	assert.Equal(t, "validation_failed", code(t, err), "a zone does not move to another account")
}
