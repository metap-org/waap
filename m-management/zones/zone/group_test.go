package zone_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/waap/m-management/zones/zone"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// inAccount puts the zone in an open account and in group, and returns the account.
func (f *fixture) inAccount(group string) uuid.UUID {
	account := uuid.New()
	f.records.Store(model.Accounts, account, map[string]any{"status": "open"})
	f.store(map[string]any{
		"hostname":    "shop.example.com",
		"status":      "active",
		"accountId":   account.String(),
		"zoneGroupId": group,
	})
	return account
}

// roomIn lets a write into group go ahead.
func (f *fixture) roomIn(group uuid.UUID) {
	f.groups.EXPECT().WithRoom(any1, group, any1, any1).RunAndReturn(func(
		ctx context.Context,
		_ uuid.UUID,
		_ *permission.RequestContext,
		write func(context.Context) error,
	) error {
		return write(ctx)
	})
}

func TestChangingAZonesGroup(t *testing.T) {
	f, group := newFixture(t), uuid.New()
	account := f.inAccount("")
	f.groups.EXPECT().MayManage(any1, account, any1).Return(true, nil)
	f.groups.EXPECT().AccountOf(any1, group, any1).Return(account, nil)
	f.roomIn(group)
	set := func(to string) (zone.ZoneGroupView, error) {
		return f.SetZoneGroup(t.Context(), f.who, f.id, zone.ZoneGroupInput{ZoneGroupID: to})
	}

	got, err := set(group.String())
	require.NoError(t, err)
	assert.Equal(t, group.String(), got.ZoneGroupID)
	assert.Equal(t, group.String(), f.field(f.id, "zoneGroupId"))

	writes := len(f.records.Writes)
	_, err = set(group.String())
	require.NoError(t, err)
	assert.Len(t, f.records.Writes, writes, "the group it is in: nothing to write")

	_, err = set("")
	require.NoError(t, err)
	assert.Empty(t, f.field(f.id, "zoneGroupId"))

	_, err = set("not an id")
	wantStatus(t, 422, err)
	foreign := uuid.New()
	f.groups.EXPECT().AccountOf(any1, foreign, any1).Return(uuid.New(), nil)
	_, err = set(foreign.String())
	wantStatus(t, 422, err)
	gone := uuid.New()
	f.groups.EXPECT().AccountOf(any1, gone, any1).Return(uuid.Nil, actiontest.ErrDown)
	_, err = set(gone.String())
	assert.ErrorIs(t, err, actiontest.ErrDown)
}

func TestWhoMayNotChangeAZonesGroup(t *testing.T) {
	f := newFixture(t)
	set := func() error {
		_, err := f.SetZoneGroup(t.Context(), f.who, f.id, zone.ZoneGroupInput{})
		return err
	}
	wantStatus(t, 400, set()) // in no account

	account := f.inAccount(uuid.NewString())
	f.groups.EXPECT().MayManage(any1, account, any1).Return(false, nil).Once()
	wantStatus(t, 403, set())
	f.groups.EXPECT().MayManage(any1, account, any1).Return(false, actiontest.ErrDown).Once()
	assert.ErrorIs(t, set(), actiontest.ErrDown)

	delete(f.records.Stored, f.id)
	wantStatus(t, 404, set())
}

func TestCreatingAZoneInAGroup(t *testing.T) {
	f, group := newFixture(t), uuid.New()
	account := f.inAccount("")
	create := func(who *permission.RequestContext, pairs map[string]any) (uuid.UUID, error) {
		pairs["hostname"] = "new.example.com"
		pairs["originAddress"] = "203.0.113.8"
		made, err := f.Create(t.Context(), who, fields(pairs), nil)
		return made.ID, err
	}
	in := func(group string) map[string]any { return map[string]any{"zoneGroupId": group} }

	// Someone who only holds a role on a group has to name one.
	member := actiontest.Caller()
	member.ScopedRoles = []permission.ScopedRole{{
		Role:      "lead",
		ScopeType: model.ScopeZoneGroup,
		ScopeID:   group.String(),
	}}
	_, err := create(member, in(""))
	wantStatus(t, 422, err)
	_, err = create(member, in("not an id"))
	wantStatus(t, 422, err)

	f.groups.EXPECT().ForNewZone(any1, group, any1).Return(uuid.Nil, actiontest.ErrDown).Once()
	_, err = create(member, in(group.String()))
	assert.ErrorIs(t, err, actiontest.ErrDown)

	f.groups.EXPECT().ForNewZone(any1, group, any1).Return(account, nil)
	_, err = create(member, map[string]any{
		"zoneGroupId": group.String(),
		"accountId":   uuid.NewString(),
	})
	wantStatus(t, 422, err)

	f.quotaAllows()
	f.roomIn(group)
	id, err := create(member, in(group.String()))
	require.NoError(t, err)
	assert.Equal(t, account.String(), f.field(id, "accountId"), "the group's account")
	assert.Equal(t, group.String(), f.field(id, "zoneGroupId"))

	f.records.Store(model.Accounts, account, map[string]any{"status": model.AccountClosed})
	_, err = create(member, in(group.String()))
	wantStatus(t, 409, err)
	f.records.FailReads("get", model.Accounts)
	_, err = create(member, in(group.String()))
	assert.ErrorIs(t, err, actiontest.ErrDown)
}

// Roles given on one zone end when the account they were given in loses it. A failure to take them
// away undoes the whole of it.
func TestRolesOnAZoneEndWithItsAccount(t *testing.T) {
	want := func(f *fixture) []string { return []string{"zone " + f.id.String()} }

	f := newFixture(t)
	f.removed(time.Now().Add(-31 * 24 * time.Hour))
	f.revoked.err = actiontest.ErrDown
	_, err := f.PurgeRemoved(t.Context(), f.who, time.Now())
	assert.ErrorIs(t, err, actiontest.ErrDown)
	assert.Contains(t, f.records.Stored, f.id)
	f.revoked = revoked{}
	_, err = f.PurgeRemoved(t.Context(), f.who, time.Now())
	require.NoError(t, err)
	assert.Equal(t, want(f), f.revoked.scopes)

	f = newFixture(t)
	f.sink.Records = f.records // a failed unit undoes its writes
	s := f.transferScene()
	accept := func(code string) error {
		_, err := f.AcceptTransfer(t.Context(), f.who, zone.AcceptTransferInput{
			Code:      code,
			AccountID: s.to.String(),
		})
		return err
	}
	code := f.offer(t)
	f.quotaAllows()
	f.revoked.err = actiontest.ErrDown
	assert.ErrorIs(t, accept(code), actiontest.ErrDown)
	assert.Equal(t, s.from.String(), f.field(f.id, "accountId"))
	f.revoked = revoked{}
	require.NoError(t, accept(code))
	assert.Equal(t, want(f), f.revoked.scopes)
	assert.Empty(t, f.field(f.id, "zoneGroupId"))
}
