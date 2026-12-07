package zone_test

import (
	"testing"

	"github.com/metap-org/waap/m-management/zones/zone"

	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func (f *fixture) enable(t *testing.T, hours int) error {
	_, err := f.EnableUnderAttack(t.Context(), f.who, f.id, zone.UnderAttackInput{Hours: hours})
	return err
}

func (f *fixture) disable(t *testing.T) error {
	_, err := f.DisableUnderAttack(t.Context(), f.who, f.id)
	return err
}

func TestUnderAttackOnAndOff(t *testing.T) {
	f := newFixture(t)
	require.NoError(t, f.enable(t, 0))
	assert.NotNil(t, f.records.Written(model.Zones)["underAttackUntil"])

	require.NoError(t, f.disable(t))
	require.NoError(t, f.disable(t)) // already off: nothing more happens
	assert.Len(t, f.records.Log(), 2)
	assert.Len(t, f.sink.Entries, 2)
}

func TestUnderAttackRefusals(t *testing.T) {
	f := newFixture(t)
	wantStatus(t, 422, f.enable(t, 73))
	f.editors.allowed = false
	wantStatus(t, 403, f.enable(t, 1))
	wantStatus(t, 403, f.disable(t))
	f.editors.allowed = true
	f.store(map[string]any{"status": "paused"})
	wantStatus(t, 409, f.enable(t, 1))
	assert.Empty(t, f.records.Log())
}

func TestUnderAttackFailures(t *testing.T) {
	for _, breakIt := range []func(*fixture){
		func(f *fixture) { f.records.FailReads("get", model.Zones) },
		func(f *fixture) { f.records.FailWrites(model.Zones) },
		func(f *fixture) { f.editors.err = actiontest.ErrDown },
		func(f *fixture) { f.sink.Err = actiontest.ErrDown },
		func(f *fixture) { f.who.TenantID = "not-a-tenant" },
	} {
		for _, run := range []func(*fixture) error{
			func(f *fixture) error { return f.enable(t, 1) },
			func(f *fixture) error { return f.disable(t) },
		} {
			f := newFixture(t)
			f.store(map[string]any{"status": "active", "underAttackUntil": "2030-01-01T00:00:00Z"})
			breakIt(f)
			assert.Error(t, run(f))
		}
	}
}
