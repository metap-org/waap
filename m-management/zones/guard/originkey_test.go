package guard_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/metap/pkg/query"
	"github.com/metap-org/waap/m-management/zones/guard"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// withKey stores an origin key in slot A of the fixture's zone.
func (f *fixture) withKey() {
	f.records.Store(model.Zones, f.zone, map[string]any{
		"accountId":               f.account.String(),
		"hostname":                "www.example.com",
		"originAddress":           "a",
		"domainId":                f.domain.String(),
		model.FieldOriginKeyA:     "secret-a",
		model.FieldOriginKeyAHint: "et-a",
		model.FieldOriginKeySlot:  "a",
	})
}

// No read or write answer carries a zone's origin keys, except to the control plane; other
// entities and fields are left as they are.
func TestOnlyTheControlPlaneReadsOriginKeys(t *testing.T) {
	f := newFixture()
	f.withKey()
	b := guard.New(f.records)
	ctx := context.Background()
	control := actiontest.Caller(model.RoleControlPlane)

	got, err := b.Get(ctx, model.Zones, f.zone, f.who)
	require.NoError(t, err)
	assert.NotContains(t, got.Record.Data, model.FieldOriginKeyA)
	assert.JSONEq(t, `"et-a"`, string(got.Record.Data[model.FieldOriginKeyAHint]))
	list, err := b.List(ctx, model.Zones, query.ListInput{Limit: 5}, f.who)
	require.NoError(t, err)
	assert.NotContains(t, list.Data[0].Data, model.FieldOriginKeyA)
	many, err := b.GetMany(ctx, model.Zones, []uuid.UUID{f.zone}, f.who)
	require.NoError(t, err)
	assert.NotContains(t, many[0].Record.Data, model.FieldOriginKeyA)

	seen, err := b.Get(ctx, model.Zones, f.zone, control)
	require.NoError(t, err)
	assert.JSONEq(t, `"secret-a"`, string(seen.Record.Data[model.FieldOriginKeyA]))
	stored, _ := f.records.Get(ctx, model.Zones, f.zone, f.who)
	assert.Contains(
		t,
		stored.Record.Data,
		model.FieldOriginKeyA,
		"the stored record is not changed",
	)

	other, err := b.Get(ctx, model.Domains, f.domain, f.who)
	require.NoError(t, err)
	assert.Contains(t, other.Record.Data, "verificationToken")

	updated, err := b.Update(ctx, model.Zones, f.zone, stored.Record.Version,
		obj(map[string]any{"originAddress": "b"}), f.who, nil)
	require.NoError(t, err)
	assert.NotContains(t, updated.Data, model.FieldOriginKeyA)
	moved, err := b.Transition(ctx, model.Zones, f.zone, action.Move{
		Action:          "pause",
		ExpectedVersion: updated.Version,
	}, action.Object{}, f.who, nil)
	require.NoError(t, err)
	assert.NotContains(t, moved.Data, model.FieldOriginKeyA)
	updated = moved
	created, err := b.Create(ctx, model.Accounts, obj(map[string]any{"name": "x"}), f.who, nil)
	require.NoError(t, err)
	assert.NotEmpty(t, created.ID)
	gone, err := b.Delete(ctx, model.Zones, f.zone, updated.Version, f.who, nil)
	require.NoError(t, err)
	assert.NotContains(t, gone.Data, model.FieldOriginKeyA)

	f.records.FailReads("get", model.Zones)
	_, err = b.Get(ctx, model.Zones, f.zone, f.who)
	assert.ErrorIs(t, err, actiontest.ErrDown)
}

// A client never writes a key; a new zone names no slot nor hint; a hint goes back unchanged only.
func TestOriginKeysAreNotAClientsToWrite(t *testing.T) {
	f := newFixture()
	f.withKey()
	ctx := context.Background()
	checks := guard.ZoneChecks{Records: f.records}

	for _, data := range []map[string]any{
		{model.FieldOriginKeyA: "mine"},
		{model.FieldOriginKeyB: "mine"},
		{model.FieldOriginKeyAHint: "zzzz"},
		{model.FieldOriginKeySlot: "b"}, // slot B holds no key
		{model.FieldOriginKeySlot: "c"},
		{model.FieldOriginLock: model.OriginLockLocked},
	} {
		err := checks.CheckChange(ctx, f.zone, obj(data), f.who)
		assert.Equal(t, 422, actiontest.Status(err), data)
	}
	for _, data := range []map[string]any{
		{model.FieldOriginKeyA: nil},
		{model.FieldOriginKeyAHint: "et-a"},
		{model.FieldOriginKeySlot: "a"},
		{model.FieldOriginKeySlot: nil},
	} {
		assert.NoError(t, checks.CheckChange(ctx, f.zone, obj(data), f.who), data)
	}

	for _, field := range []string{
		model.FieldOriginKeyA, model.FieldOriginKeyBHint, model.FieldOriginKeySlot,
		model.FieldOriginLock, model.FieldOriginLockNote,
	} {
		_, err := guard.RefuseOwnershipClaims(model.Zones, obj(map[string]any{field: "x"}))
		assert.Error(t, err, field)
	}
	_, err := guard.RefuseOwnershipClaims(model.Zones, obj(map[string]any{
		model.FieldOriginKeySlot: nil,
	}))
	assert.NoError(t, err)

	f.records.FailReads("get", model.Zones)
	err = guard.CheckOriginKeySlot(ctx, f.records, f.zone,
		obj(map[string]any{model.FieldOriginKeySlot: "a"}), f.who)
	assert.ErrorIs(t, err, actiontest.ErrDown)
}
