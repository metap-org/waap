package presets

import (
	"testing"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/web"
	"github.com/metap-org/waap/m-management/zones/guard"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fixture struct {
	Applier
	records *actiontest.Records
	who     *permission.RequestContext
	zone    uuid.UUID
}

func newFixture() *fixture {
	f := &fixture{
		records: &actiontest.Records{},
		who:     actiontest.Caller("admin"),
		zone:    uuid.New(),
	}
	f.records.Store(model.Zones, f.zone, nil)
	f.Applier = Applier{Guarded: func(*web.State) *guard.Backend { return guard.New(f.records) }}
	return f
}

func (f *fixture) apply(t *testing.T, key string) (Result, error) {
	return f.Apply(t.Context(), f.zone, key, f.who)
}

func TestApplyAddsWhatIsMissingOnce(t *testing.T) {
	f := newFixture()
	got, err := f.apply(t, PresetAPI)
	require.NoError(t, err)
	assert.Equal(
		t,
		[]string{"DDoS policy", "Block access to sensitive files", "Rate limit sign-in"},
		got.Added,
	)
	assert.Equal(t, "rateLimit", f.records.Written(model.FirewallRules)["ruleType"])
	assert.Equal(t, true, f.records.Written(model.Zones)["hasConfig"])

	got, err = f.apply(t, PresetAPI)
	require.NoError(t, err)
	assert.Empty(t, got.Added)
}

// A zone that already enforces gets the preset's rules in log only (ADR-0053).
func TestAnEnforcingZoneGetsThePresetsRulesInLogOnly(t *testing.T) {
	f := newFixture()
	f.records.Store(model.Zones, f.zone, map[string]any{"protectionMode": "enforce"})
	_, err := f.apply(t, PresetEssential)
	require.NoError(t, err)
	assert.Equal(t, "logOnly", f.records.Written(model.FirewallRules)["mode"])

	f = newFixture()
	_, err = f.apply(t, PresetEssential)
	require.NoError(t, err)
	assert.NotContains(t, f.records.Written(model.FirewallRules), "mode")
}

func TestApplyFailures(t *testing.T) {
	_, err := newFixture().apply(t, "nope")
	assert.Equal(t, 422, actiontest.Status(err))

	for name, breakIt := range map[string]func(*actiontest.Records){
		"zone unreadable":     func(r *actiontest.Records) { r.FailReads("get", model.Zones) },
		"policies unreadable": func(r *actiontest.Records) { r.FailReads("list", model.DdosPolicies) },
		"rules unreadable":    func(r *actiontest.Records) { r.FailReads("list", model.FirewallRules) },
		"policy refused":      func(r *actiontest.Records) { r.FailWrites(model.DdosPolicies) },
		"rule refused":        func(r *actiontest.Records) { r.FailWrites(model.FirewallRules) },
		"zone refused":        func(r *actiontest.Records) { r.FailWrites(model.Zones) },
	} {
		f := newFixture()
		breakIt(f.records)
		_, err := f.apply(t, PresetEssential)
		assert.ErrorIs(t, err, actiontest.ErrDown, name)
	}
}
