//go:build integration

package integration_test

import (
	"testing"
	"time"

	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// On a real database: a removed zone gives its hostname up at once, its policy cannot be written,
// its domain is released as the apex's last zone, it comes back as pending, and past the restore
// window it is purged with its rules (ADR-0055).
func TestRemovingAndRestoringAZone(t *testing.T) {
	f := newChangeFixture(t)
	zones := zoneService(f.state, nil)
	hostname := jsonString0(f.zone.Data["hostname"])
	_, err := f.backend.Create(f.ctx, model.FirewallRules, action.Object{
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

	out, err := zones.Remove(f.ctx, f.admin, f.zone.ID)
	require.NoError(t, err)
	assert.True(t, out.DomainReleased)
	got, err := f.backend.Get(f.ctx, model.Zones, f.zone.ID, f.admin)
	require.NoError(t, err)
	assert.Equal(t, model.ZoneStatusRemoved, jsonString0(got.Record.Data["status"]))
	assert.Equal(t, f.zone.ID.String()+".removed.invalid", jsonString0(got.Record.Data["hostname"]))
	assert.Equal(t, hostname, jsonString0(got.Record.Data["removedHostname"]))

	_, err = f.backend.Create(f.ctx, model.IPAccessLists, action.Object{
		"zoneId": jsonMarshal(t, f.zone.ID.String()),
		"type":   jsonMarshal(t, "blacklist"),
		"value":  jsonMarshal(t, "203.0.113.9"),
	}, f.admin, nil)
	assert.Equal(t, model.ErrZoneRemoved, code(t, err), "its policy is not written")

	// Its hostname is free: another zone takes it, and the removed one cannot take it back.
	other, err := f.backend.Create(f.ctx, model.Zones, action.Object{
		"hostname":       jsonMarshal(t, hostname),
		"originAddress":  jsonMarshal(t, "1.2.3.4"),
		"protectionMode": jsonMarshal(t, "monitor"),
	}, f.admin, nil)
	require.NoError(t, err)
	_, err = zones.Restore(f.ctx, f.admin, f.zone.ID)
	assert.Equal(t, model.ErrHostnameTaken, code(t, err))
	_, err = f.state.Crud.Delete(f.ctx, model.Zones, other.ID, other.Version, f.admin, nil)
	require.NoError(t, err)

	restored, err := zones.Restore(f.ctx, f.admin, f.zone.ID)
	require.NoError(t, err)
	assert.Equal(t, model.ZoneStatusPending, restored.Status)
	got, err = f.backend.Get(f.ctx, model.Zones, f.zone.ID, f.admin)
	require.NoError(t, err)
	assert.Equal(t, hostname, jsonString0(got.Record.Data["hostname"]))
	assert.NotContains(t, got.Record.Data, "removedAt")

	// Removed again and past its window, it goes with its rules.
	_, err = zones.Remove(f.ctx, f.admin, f.zone.ID)
	require.NoError(t, err)
	n, err := zones.PurgeRemoved(f.ctx, f.admin, time.Now().Add(31*24*time.Hour))
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	_, err = f.backend.Get(f.ctx, model.Zones, f.zone.ID, f.admin)
	assert.Error(t, err)
	assert.Empty(t, f.records(model.FirewallRules))
}
