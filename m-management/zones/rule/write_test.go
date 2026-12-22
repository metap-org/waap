package rule_test

import (
	"testing"

	"github.com/google/uuid"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
)

func TestWritesAreVersioned(t *testing.T) {
	f := newFixture(t)
	f.mode(model.ChangeControlOff)
	// The account comes from the zone, never from the client.
	assert.Equal(
		t,
		200,
		f.create(
			t,
			model.FirewallRules,
			map[string]any{"zoneId": f.zone.String(), "accountId": "mine"},
		),
	)
	assert.Equal(t, "acc", f.records.Written(model.FirewallRules)["accountId"])
	assert.Equal(t, 200, f.update(t, nil))
	f.records.Writes = nil
	_, err := f.Delete(t.Context(), model.FirewallRules, f.rule, 2, f.who, nil)
	assert.NoError(t, err)
}

func TestAGlobalRuleOrAnUnknownZoneHasNoAccount(t *testing.T) {
	for _, zone := range []string{"", uuid.NewString()} {
		f := newFixture(t)
		f.mode(model.ChangeControlOff)
		assert.Equal(
			t,
			200,
			f.create(t, model.IPAccessLists, map[string]any{"zoneId": zone, "accountId": "mine"}),
		)
		assert.Nil(t, f.records.Written(model.IPAccessLists)["accountId"])
	}
}

func TestMovingARuleIsCheckedAgainstTheOtherZonesQuota(t *testing.T) {
	f := newFixture(t)
	f.mode(model.ChangeControlOff)
	assert.Equal(t, 200, f.update(t, map[string]any{"zoneId": uuid.NewString()}))
	f.guards.AssertCalled(t, "WithinQuota", any1, any1, any1, any1, any1)
}

func TestBadRulesAreRefused(t *testing.T) {
	for _, tc := range []struct {
		entity, field string
		value         any
	}{
		{model.FirewallRules, "matchCondition", map[string]any{"field": "nope"}},
		{model.IPAccessLists, "value", "not an address"},
		{model.IPAccessLists, "expiresAt", "tomorrow"},
	} {
		f := newFixture(t)
		assert.Equal(t, 422, f.create(t, tc.entity, map[string]any{tc.field: tc.value}), tc.field)
		_, err := f.Update(
			t.Context(),
			tc.entity,
			f.rule,
			1,
			obj(map[string]any{tc.field: tc.value}),
			f.who,
			nil,
		)
		assert.Error(t, err, tc.field)
		assert.Empty(t, f.records.Log())
	}
	// A DDoS policy has nothing of its own to validate.
	f := newFixture(t)
	f.mode(model.ChangeControlOff)
	assert.Equal(t, 200, f.create(t, model.DdosPolicies, nil))
}

func TestWriteFailures(t *testing.T) {
	f := newFixture(t)
	f.mode(model.ChangeControlOff)
	f.records.FailWrites(model.FirewallRules)
	assert.Equal(t, 500, f.create(t, model.FirewallRules, nil))
	assert.Equal(t, 500, f.update(t, nil))
	assert.Equal(t, 500, f.delete(t))

	f.records.FailReads("get", model.FirewallRules)
	assert.Equal(t, 500, f.update(t, nil))
	assert.Equal(t, 500, f.update(t, map[string]any{"zoneId": uuid.NewString()}))
	assert.Equal(t, 500, f.delete(t))
}

// A temporary entry is made permanent by clearing its expiry.
func TestAnExpiryCanBeCleared(t *testing.T) {
	f := newFixture(t)
	f.mode(model.ChangeControlOff)
	assert.Equal(t, 200, f.update(t, map[string]any{"expiresAt": nil}))
}

// When a rule went to log only is the server's to say (ADR-0053).
func TestTheServerDatesARuleGoingToLogOnly(t *testing.T) {
	f := newFixture(t)
	f.mode(model.ChangeControlOff)
	assert.Equal(t, 200, f.create(t, model.FirewallRules, map[string]any{
		"zoneId":       f.zone.String(),
		"mode":         "logOnly",
		"logOnlySince": "2020-01-01T00:00:00Z",
	}))
	assert.NotEqual(
		t,
		"2020-01-01T00:00:00Z",
		f.records.Written(model.FirewallRules)["logOnlySince"],
	)
	assert.NotNil(t, f.records.Written(model.FirewallRules)["logOnlySince"])

	assert.Equal(t, 200, f.update(t, map[string]any{"mode": "logOnly"}))
	assert.NotNil(t, f.records.Written(model.FirewallRules)["logOnlySince"])
	f.records.Store(model.FirewallRules, f.rule, map[string]any{
		"zoneId": f.zone.String(),
		"mode":   "logOnly",
	})
	assert.Equal(t, 200, f.update(t, map[string]any{"mode": "enforce"}))
	written := f.records.Written(model.FirewallRules)
	assert.Contains(t, written, "logOnlySince")
	assert.Nil(t, written["logOnlySince"], "enforcing again clears it")

	f.records.Store(model.FirewallRules, f.rule, map[string]any{"zoneId": f.zone.String()})
	assert.Equal(t, 200, f.update(t, map[string]any{"logOnlySince": "2020-01-01T00:00:00Z"}))
	assert.NotContains(
		t,
		f.records.Written(model.FirewallRules),
		"logOnlySince",
		"a client's value is dropped",
	)

	f.records.FailReads("get", model.FirewallRules)
	assert.Equal(t, 500, f.update(t, map[string]any{"mode": "logOnly"}))
}
