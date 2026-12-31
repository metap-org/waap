package zonegroup

import (
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/tenancy"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func held(role, scopeType, id string) permission.ScopedRole {
	return permission.ScopedRole{
		Role:      role,
		ScopeType: scopeType,
		ScopeID:   id,
	}
}

// A caller with no role on a group or a zone costs no query: there is no database here.
func TestOtherScopesPassWithoutAQuery(t *testing.T) {
	account := held("admin", model.ScopeAccount, uuid.NewString())
	got, err := Roles{}.Effective(t.Context(), uuid.New(), []permission.ScopedRole{
		account,
		held(permission.RoleAdmin, model.ScopeZoneGroup, uuid.NewString()),
		held(permission.RoleAdmin, model.ScopeZone, uuid.NewString()),
		held("viewer", model.ScopeZone, "not an id"),
	})
	require.NoError(t, err)
	assert.Equal(t, []permission.ScopedRole{account}, got,
		"admin on a group or a zone counts for nothing")
}

// A request whose zones cannot be read fails: it never goes on with part of the caller's roles.
func TestRolesThatCannotBeWorkedOut(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), "postgres://127.0.0.1:1/none?connect_timeout=1")
	require.NoError(t, err)
	defer pool.Close()
	roles := Roles{Router: tenancy.NewSingleDatabaseRouter(pool, nil)}
	got, err := roles.Effective(t.Context(), uuid.New(), []permission.ScopedRole{
		held("admin", model.ScopeAccount, uuid.NewString()),
		held("viewer", model.ScopeZoneGroup, uuid.NewString()),
	})
	require.Error(t, err)
	assert.Empty(t, got)

	_, err = roles.Parent(t.Context(), uuid.New(), permission.ScopeRef{
		Type: model.ScopeZone,
		ID:   uuid.NewString(),
	})
	require.Error(t, err)

	who := &permission.RequestContext{TenantID: uuid.NewString()}
	require.Error(t, roles.RevokeOn(t.Context(), who, model.ScopeZone, uuid.New()))
	who.ScopedRoles = []permission.ScopedRole{held("viewer", model.ScopeAccount, uuid.NewString())}
	_, err = roles.InAccountsOf(t.Context(), who)
	require.Error(t, err)
	who.TenantID = "not-a-tenant"
	require.Error(t, roles.RevokeOn(t.Context(), who, model.ScopeZone, uuid.New()))
	_, err = roles.InAccountsOf(t.Context(), who)
	require.Error(t, err)
}

// Someone with no role on an account or anything in it shares none, and costs no query.
func TestNoRoleInAnAccountIsNoAccount(t *testing.T) {
	got, err := Roles{}.InAccountsOf(t.Context(), &permission.RequestContext{
		ScopedRoles: []permission.ScopedRole{
			held("viewer", model.ScopeZoneHistory, "a:b"),
			held("viewer", model.ScopeZone, "not an id"),
		},
	})
	require.NoError(t, err)
	assert.Empty(t, got)
}

// Only a zone and a group are in an account; anything else is answered with no database.
func TestOtherScopesAreInNoAccount(t *testing.T) {
	for _, scope := range []permission.ScopeRef{
		{Type: model.ScopeAccount, ID: uuid.NewString()},
		{Type: model.ScopeZoneHistory, ID: uuid.NewString()},
		{Type: model.ScopeZone, ID: "not an id"},
	} {
		got, err := Roles{}.Parent(t.Context(), uuid.New(), scope)
		require.NoError(t, err)
		assert.Zero(t, got)
	}
}

func TestARoleOnAGroupIsThatRoleOnItsZones(t *testing.T) {
	group, account := uuid.NewString(), uuid.NewString()
	one, two, loose := uuid.NewString(), uuid.NewString(), uuid.NewString()
	_, narrow := split([]permission.ScopedRole{
		held("analyst", model.ScopeZoneGroup, group),
		held("viewer", model.ScopeZone, loose),
		held("viewer", model.ScopeZone, uuid.NewString()), // a zone that is gone
	})
	got := expand(narrow, []zoneRef{
		{
			id:      one,
			account: account,
			group:   group,
		},
		{
			id:      two,
			account: account,
			group:   group,
		},
		{
			id:      loose,
			account: account,
		},
	})
	assert.Equal(t, []permission.ScopedRole{
		held("analyst", model.ScopeZoneGroup, group),
		held("analyst", model.ScopeZone, one),
		held("analyst", model.ScopeZoneHistory, account+"/"+one),
		held("analyst", model.ScopeZone, two),
		held("analyst", model.ScopeZoneHistory, account+"/"+two),
		held("viewer", model.ScopeZone, loose),
		held("viewer", model.ScopeZoneHistory, account+"/"+loose),
	}, got)
}
