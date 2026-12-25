package zone_test

import (
	"testing"

	"github.com/metap-org/waap/m-management/zones/zone"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/permission/permissiontest"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
)

// Who may flip Under Attack: whoever may change the zone's firewall rules.
func TestRuleEditors(t *testing.T) {
	policies := &permissiontest.Store{}
	check := zone.RuleEditors{Permissions: permission.NewPermissionService(policies)}
	zone := fields(map[string]any{"accountId": uuid.NewString()})
	may := func(who *permission.RequestContext) (bool, error) {
		return check.MayEditRules(t.Context(), uuid.New(), zone, who)
	}

	allowed, err := may(actiontest.Caller("ops"))
	assert.False(t, allowed)
	assert.NoError(t, err)

	policies.Allow("ops", model.FirewallRules, "update")
	allowed, err = may(actiontest.Caller("ops"))
	assert.True(t, allowed)
	assert.NoError(t, err)

	broken := actiontest.Caller("admin")
	broken.TenantID = "not-a-tenant"
	_, err = may(broken)
	assert.Error(t, err)

	// A member's check needs the policies at once; an admin's only for the record snapshot.
	policies.Err = actiontest.ErrDown
	for _, role := range []string{"ops", "admin"} {
		_, err := may(actiontest.Caller(role))
		assert.ErrorIs(t, err, actiontest.ErrDown, role)
	}
}

// Who may take a zone into an account by transfer: whoever may create a zone in it.
func TestZoneCreators(t *testing.T) {
	policies := &permissiontest.Store{}
	check := zone.RuleEditors{Permissions: permission.NewPermissionService(policies)}
	account := uuid.New()
	may := func(who *permission.RequestContext) (bool, error) {
		return check.MayCreateZoneIn(t.Context(), account, who)
	}

	allowed, err := may(actiontest.Caller("ops"))
	assert.False(t, allowed)
	assert.NoError(t, err)

	policies.Allow("ops", model.Zones, "create")
	allowed, err = may(actiontest.Caller("ops"))
	assert.True(t, allowed)
	assert.NoError(t, err)

	// A role held in another account does not reach this one.
	elsewhere := actiontest.Caller()
	elsewhere.ScopedRoles = []permission.ScopedRole{{
		Role:      "ops",
		ScopeType: model.ScopeAccount,
		ScopeID:   uuid.NewString(),
	}}
	allowed, err = may(elsewhere)
	assert.False(t, allowed)
	assert.NoError(t, err)
	elsewhere.ScopedRoles[0].ScopeID = account.String()
	allowed, err = may(elsewhere)
	assert.True(t, allowed, "held in this account")
	assert.NoError(t, err)

	broken := actiontest.Caller("admin")
	broken.TenantID = "not-a-tenant"
	_, err = may(broken)
	assert.Error(t, err)

	policies.Err = actiontest.ErrDown
	for _, role := range []string{"ops", "admin"} {
		_, err := may(actiontest.Caller(role))
		assert.ErrorIs(t, err, actiontest.ErrDown, role)
	}
}
