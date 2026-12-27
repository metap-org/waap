package zonegroup_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/web"
	"github.com/metap-org/metap/pkg/web/webtest"
	"github.com/metap-org/waap/m-management/zones/entities"
	"github.com/metap-org/waap/m-management/zones/guard"
	"github.com/metap-org/waap/m-management/zones/zonegroup"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// revoker remembers the scopes whose roles were taken away.
type revoker struct {
	revoked []string
	err     error
}

var _ zonegroup.RoleRevoker = (*revoker)(nil)

func (r *revoker) RevokeOn(
	_ context.Context,
	_ *permission.RequestContext,
	scopeType string,
	id uuid.UUID,
) error {
	r.revoked = append(r.revoked, scopeType+" "+id.String())
	return r.err
}

// fixture is one open account with a group in it.
type fixture struct {
	action.Backend
	records        *actiontest.Records
	sink           *actiontest.Sink
	locks          *actiontest.Locker
	roles          *revoker
	who            *permission.RequestContext
	account, group uuid.UUID
}

func newFixture() *fixture {
	f := &fixture{
		records: &actiontest.Records{},
		sink:    &actiontest.Sink{},
		locks:   &actiontest.Locker{},
		roles:   &revoker{},
		who:     actiontest.Caller("admin"),
		account: uuid.New(),
		group:   uuid.New(),
	}
	f.records.Store(model.Accounts, f.account, map[string]any{"status": "open"})
	f.records.Store(model.ZoneGroups, f.group, map[string]any{
		"accountId": f.account.String(),
		"name":      "Sales",
	})
	f.Backend = zonegroup.NewService(zonegroup.Deps{
		Records: f.records,
		Groups: guard.Groups{
			Records: f.records,
			Locks:   f.locks,
		},
		Roles: f.roles,
		Sink:  f.sink,
	}).Backend()
	return f
}

func (f *fixture) zone(status string) uuid.UUID {
	id := uuid.New()
	f.records.Store(model.Zones, id, map[string]any{
		"zoneGroupId": f.group.String(),
		"status":      status,
	})
	return id
}

func fields(pairs map[string]any) action.Object {
	records, id := &actiontest.Records{}, uuid.New()
	records.Store("x", id, pairs)
	return records.Stored[id].Data
}

func (f *fixture) add(t *testing.T, account, name string) (action.Record, error) {
	t.Helper()
	return f.Create(t.Context(), model.ZoneGroups, fields(map[string]any{
		"accountId": account,
		"name":      name,
	}), f.who, nil)
}

func (f *fixture) drop(t *testing.T) error {
	t.Helper()
	_, err := f.Delete(t.Context(), model.ZoneGroups, f.group, 1, f.who, nil)
	return err
}

func TestEveryRouteRefusesStrangers(t *testing.T) {
	app := webtest.New(t, entities.ZoneGroupEntity())
	app.Mount(func(r *web.Router, state *web.State) { zonegroup.Routes(r, state) })
	app.AssertProtected()
}

func TestCreatingAGroup(t *testing.T) {
	f := newFixture()
	made, err := f.add(t, f.account.String(), "  Blogs ")
	require.NoError(t, err)
	assert.JSONEq(t, `"Blogs"`, string(f.records.Stored[made.ID].Data["name"]))

	_, err = f.add(t, "", "x")
	assert.Equal(t, 422, actiontest.Status(err), "no account")
	_, err = f.add(t, uuid.NewString(), "x")
	assert.Equal(t, 404, actiontest.Status(err), "an account they cannot read")
	_, err = f.Create(t.Context(), model.ZoneGroups, fields(map[string]any{
		"accountId": f.account.String(),
	}), f.who, nil)
	require.NoError(t, err, "a missing name is metap's to refuse")

	f.records.Store(model.Accounts, f.account, map[string]any{"status": model.AccountClosed})
	_, err = f.add(t, f.account.String(), "x")
	assert.Equal(t, 409, actiontest.Status(err), "a closed account")
}

func TestAnAccountHasSoManyGroups(t *testing.T) {
	f := newFixture()
	for range model.MaxZoneGroupsPerAccount - 2 {
		f.records.Store(model.ZoneGroups, uuid.New(), map[string]any{
			"accountId": f.account.String(),
		})
	}
	_, err := f.add(t, f.account.String(), "the last")
	require.NoError(t, err)
	_, err = f.add(t, f.account.String(), "one too many")
	assert.Equal(t, 409, actiontest.Status(err))

	f.records.FailReads("list", model.ZoneGroups)
	_, err = f.add(t, f.account.String(), "x")
	assert.ErrorIs(t, err, actiontest.ErrDown)
}

func TestEditingAGroup(t *testing.T) {
	f := newFixture()
	edit := func(id uuid.UUID, version int32, pairs map[string]any) error {
		_, err := f.Update(t.Context(), model.ZoneGroups, id, version, fields(pairs), f.who, nil)
		return err
	}
	require.NoError(t, edit(f.group, 1, map[string]any{
		"name":      " Shops",
		"accountId": f.account.String(),
	}), "the account it has")
	assert.JSONEq(t, `"Shops"`, string(f.records.Stored[f.group].Data["name"]))
	assert.Equal(t, 422, actiontest.Status(edit(f.group, 2, map[string]any{
		"accountId": uuid.NewString(),
	})))
	assert.Equal(t, 404, actiontest.Status(edit(uuid.New(), 1, map[string]any{
		"accountId": f.account.String(),
	})))
}

func TestDeletingAGroup(t *testing.T) {
	f := newFixture()
	live := f.zone(model.ZoneStatusActive)
	assert.Equal(t, 409, actiontest.Status(f.drop(t)), "a zone is in it")
	assert.Empty(t, f.records.Writes)
	assert.Empty(t, f.roles.revoked)

	delete(f.records.Stored, live)
	var removed []uuid.UUID
	for range model.DefaultMaxListLimit + 1 {
		removed = append(removed, f.zone(model.ZoneStatusRemoved))
	}
	require.NoError(t, f.drop(t), "removed zones do not hold it")
	for _, id := range removed {
		assert.JSONEq(t, `null`, string(f.records.Stored[id].Data["zoneGroupId"]))
	}
	assert.NotContains(t, f.records.Stored, f.group)
	assert.Equal(t, []string{"zone_group " + f.group.String()}, f.roles.revoked)
	assert.Contains(t, f.locks.Keys, "zone_group|"+f.group.String(),
		"no zone lands in it meanwhile")
}

func TestAGroupThatCannotBeDeletedStays(t *testing.T) {
	for name, breakIt := range map[string]func(*fixture){
		"group unreadable": func(f *fixture) { f.records.FailReads("get", model.ZoneGroups) },
		"zones uncounted":  func(f *fixture) { f.records.FailReads("list", model.Zones) },
		"zone not saved":   func(f *fixture) { f.records.FailWrites(model.Zones) },
		"group not saved":  func(f *fixture) { f.records.FailWrites(model.ZoneGroups) },
		"roles kept":       func(f *fixture) { f.roles.err = actiontest.ErrDown },
		"no lock":          func(f *fixture) { f.locks.Err = actiontest.ErrDown },
		"zones unlisted": func(f *fixture) {
			reads := 0
			f.records.FailRead = func(op, _ string) error {
				if op == "list" {
					reads++
				}
				if reads > 2 { // the two counts pass
					return actiontest.ErrDown
				}
				return nil
			}
		},
	} {
		f := newFixture()
		f.zone(model.ZoneStatusRemoved)
		breakIt(f)
		assert.ErrorIs(t, f.drop(t), actiontest.ErrDown, name)
	}
	f := newFixture()
	f.who.TenantID = "not-a-tenant"
	require.Error(t, f.drop(t))
}

// A backend built without the roles cannot take them away, so it deletes nothing.
func TestAGroupIsNotDeletedWithoutItsRoles(t *testing.T) {
	f := newFixture()
	b := zonegroup.NewService(zonegroup.Deps{Records: f.records}).Backend()
	_, err := b.Delete(t.Context(), model.ZoneGroups, f.group, 1, f.who, nil)
	assert.Equal(t, 400, actiontest.Status(err))
}
