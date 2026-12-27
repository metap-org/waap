package guard_test

import (
	"testing"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/permission/permissiontest"
	"github.com/metap-org/waap/m-management/zones/guard"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type groupsFixture struct {
	guard.Groups
	records        *actiontest.Records
	policies       *permissiontest.Store
	account, group uuid.UUID
}

func newGroups() *groupsFixture {
	f := &groupsFixture{
		records:  &actiontest.Records{},
		policies: &permissiontest.Store{},
		account:  uuid.New(),
		group:    uuid.New(),
	}
	f.records.Store(model.ZoneGroups, f.group, map[string]any{"accountId": f.account.String()})
	f.Groups = guard.Groups{
		Records:     f.records,
		Permissions: permission.NewPermissionService(f.policies),
	}
	return f
}

// lead is a caller with the role "lead" on one scope.
func lead(scopeType string, id uuid.UUID) *permission.RequestContext {
	who := actiontest.Caller()
	who.ScopedRoles = []permission.ScopedRole{{
		Role:      "lead",
		ScopeType: scopeType,
		ScopeID:   id.String(),
	}}
	return who
}

// Whoever may edit the account's groups manages them; a role on one group does not.
func TestWhoManagesZoneGroups(t *testing.T) {
	f := newGroups()
	may := func(who *permission.RequestContext) bool {
		ok, err := f.MayManage(t.Context(), f.account, who)
		require.NoError(t, err)
		return ok
	}
	assert.False(t, may(lead(model.ScopeAccount, f.account)), "nothing granted yet")
	f.policies.Allow("lead", model.ZoneGroups, "update")
	assert.True(t, may(lead(model.ScopeAccount, f.account)))
	assert.True(t, may(actiontest.Caller("lead")), "system-wide")
	assert.True(t, may(actiontest.Caller("admin")))
	assert.False(t, may(lead(model.ScopeAccount, uuid.New())), "another account")
	assert.False(t, may(lead(model.ScopeZoneGroup, f.group)), "one group")

	none := guard.Groups{Records: f.records}
	ok, err := none.MayManage(t.Context(), f.account, actiontest.Caller("admin"))
	require.NoError(t, err)
	assert.False(t, ok, "built without permissions, nobody does")
}

func TestWhoPutsANewZoneInAGroup(t *testing.T) {
	f := newGroups()
	f.policies.Allow("lead", model.Zones, "create")
	account, err := f.ForNewZone(t.Context(), f.group, lead(model.ScopeZoneGroup, f.group))
	require.NoError(t, err)
	assert.Equal(t, f.account, account, "the group's account")

	for name, who := range map[string]*permission.RequestContext{
		"another group":         lead(model.ScopeZoneGroup, uuid.New()),
		"the account's zones":   lead(model.ScopeAccount, f.account),
		"every account's zones": actiontest.Caller("lead"),
	} {
		_, err := f.ForNewZone(t.Context(), f.group, who)
		assert.Equal(t, 422, actiontest.Status(err), name)
	}
	_, err = f.ForNewZone(t.Context(), uuid.New(), actiontest.Caller("admin"))
	assert.Equal(t, 422, actiontest.Status(err), "no such group")

	f = newGroups()
	_, err = f.ForNewZone(t.Context(), f.group, lead(model.ScopeZoneGroup, f.group))
	assert.Equal(t, 422, actiontest.Status(err), "a role that creates no zones")
	f.policies.Allow("lead", model.ZoneGroups, "update")
	_, err = f.ForNewZone(t.Context(), f.group, lead(model.ScopeAccount, f.account))
	require.NoError(t, err, "whoever manages the account's groups")
}

func TestGroupChecksThatCannotBeMade(t *testing.T) {
	f := newGroups()
	f.policies.Err = actiontest.ErrDown
	for _, who := range []*permission.RequestContext{
		lead(model.ScopeZoneGroup, f.group), actiontest.Caller("admin"),
	} {
		_, err := f.ForNewZone(t.Context(), f.group, who)
		assert.ErrorIs(t, err, actiontest.ErrDown)
	}
	who := actiontest.Caller("admin")
	who.TenantID = "not-a-tenant"
	_, err := f.MayManage(t.Context(), f.account, who)
	require.Error(t, err)
	require.Error(t, f.WithRoom(t.Context(), f.group, who, writeNothing))

	f.records.FailReads("get", model.ZoneGroups)
	_, err = f.ForNewZone(t.Context(), f.group, actiontest.Caller("admin"))
	assert.ErrorIs(t, err, actiontest.ErrDown)
}

func TestAGroupHoldsSoManyZones(t *testing.T) {
	f, who := newGroups(), actiontest.Caller("admin")
	put := func(status string) {
		f.records.Store(model.Zones, uuid.New(), map[string]any{
			"zoneGroupId": f.group.String(),
			"status":      status,
		})
	}
	for range model.MaxZonesPerGroup - 1 {
		put(model.ZoneStatusActive)
	}
	put(model.ZoneStatusRemoved)
	require.NoError(t, f.WithRoom(t.Context(), f.group, who, writeNothing),
		"a removed zone takes no place")
	put(model.ZoneStatusPending)
	assert.Equal(t, 409,
		actiontest.Status(f.WithRoom(t.Context(), f.group, who, writeNothing)))

	assert.Equal(t, 422, actiontest.Status(f.WithRoom(t.Context(), uuid.New(), who, writeNothing)),
		"a group deleted meanwhile")
	f.records.FailReads("list", model.Zones)
	assert.ErrorIs(t, f.WithRoom(t.Context(), f.group, who, writeNothing), actiontest.ErrDown)
}
