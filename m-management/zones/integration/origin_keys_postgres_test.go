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

// On a real database: the origin keys go out to the control plane only, a client cannot write
// them, and switching the slot the edge sends is a traffic setting under change control
// (ADR-0051).
func TestOriginKeysAreTheControlPlanesAlone(t *testing.T) {
	f := newChangeFixture(t)
	// What newOriginKey writes, through the record service underneath the guards.
	got, err := f.state.Crud.Get(f.ctx, model.Zones, f.zone.ID, f.admin)
	require.NoError(t, err)
	_, err = f.state.Crud.Update(f.ctx, model.Zones, f.zone.ID, got.Record.Version, action.Object{
		model.FieldOriginKeyA:     jsonMarshal(t, "secret-a"),
		model.FieldOriginKeyAHint: jsonMarshal(t, "et-a"),
	}, f.admin, nil)
	require.NoError(t, err)

	read := func(rc *permission.RequestContext) action.Object {
		list, err := f.backend.List(f.ctx, model.Zones, query.ListInput{Limit: 10}, rc)
		require.NoError(t, err)
		for _, z := range list.Data {
			if z.ID == f.zone.ID {
				return z.Data
			}
		}
		require.FailNow(t, "zone not listed")
		return nil
	}
	assert.NotContains(t, read(f.admin), model.FieldOriginKeyA, "not even the operator")
	assert.JSONEq(t, `"et-a"`, string(read(f.admin)[model.FieldOriginKeyAHint]))
	control := &permission.RequestContext{
		TenantID: f.admin.TenantID,
		UserID:   uuid.NewString(),
		Roles:    []string{permission.RoleAdmin, model.RoleControlPlane},
		HasRoles: true,
	}
	assert.JSONEq(t, `"secret-a"`, string(read(control)[model.FieldOriginKeyA]))

	zone, err := f.backend.Get(f.ctx, model.Zones, f.zone.ID, f.admin)
	require.NoError(t, err)
	_, err = f.backend.Update(f.ctx, model.Zones, f.zone.ID, zone.Record.Version, action.Object{
		model.FieldOriginKeyA: jsonMarshal(t, "mine"),
	}, f.admin, nil)
	assert.Equal(t, "validation_failed", code(t, err), "a client never writes a key")
	_, err = f.backend.Update(f.ctx, model.Zones, f.zone.ID, zone.Record.Version, action.Object{
		model.FieldOriginKeySlot: jsonMarshal(t, "b"),
	}, f.admin, nil)
	assert.Equal(t, "validation_failed", code(t, err), "slot B holds no key")

	// Under review the switch is a change request; with control off it is written.
	f.control("review")
	zone, err = f.backend.Get(f.ctx, model.Zones, f.zone.ID, f.admin)
	require.NoError(t, err)
	_, err = f.backend.Update(f.ctx, model.Zones, f.zone.ID, zone.Record.Version, action.Object{
		model.FieldOriginKeySlot: jsonMarshal(t, "a"),
	}, f.admin, nil)
	assert.Equal(t, "change_request_required", code(t, err))
	f.control("off")
	zone, err = f.backend.Get(f.ctx, model.Zones, f.zone.ID, f.admin)
	require.NoError(t, err)
	updated, err := f.backend.Update(f.ctx, model.Zones, f.zone.ID, zone.Record.Version,
		action.Object{model.FieldOriginKeySlot: jsonMarshal(t, "a")}, f.admin, nil)
	require.NoError(t, err)
	assert.JSONEq(t, `"a"`, string(updated.Data[model.FieldOriginKeySlot]))
	assert.NotContains(t, updated.Data, model.FieldOriginKeyA)
}
