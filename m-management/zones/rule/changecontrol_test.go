package rule_test

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/waap/m-management/zones/guard"
	"github.com/metap-org/waap/m-management/zones/versions"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUnderChangeControlRulesAreNotWrittenDirectly(t *testing.T) {
	f := newFixture(t)
	f.mode(model.ChangeControlReview)
	assert.Equal(
		t,
		409,
		f.create(t, model.FirewallRules, map[string]any{"zoneId": f.zone.String()}),
	)
	assert.Equal(t, 409, f.create(t, model.FirewallRules, nil)) // a global rule
	assert.Equal(t, 409, f.update(t, nil))
	assert.Equal(t, 409, f.delete(t))
	assert.Empty(t, f.records.Log())
}

// A change request being published writes what it was approved to write.
func TestPublishingWritesUnderChangeControl(t *testing.T) {
	f := newFixture(t)
	f.recordsVersions()
	ctx := guard.Publishing(t.Context())
	_, err := f.Create(ctx, model.FirewallRules, nil, f.who, nil)
	require.NoError(t, err)
	_, err = f.Update(ctx, model.FirewallRules, f.rule, 1, nil, f.who, nil)
	require.NoError(t, err)
	_, err = f.Delete(ctx, model.FirewallRules, f.rule, 2, f.who, nil)
	require.NoError(t, err)
}

// Moving a rule needs the zone it leaves and the zone it goes to both to be free.
func TestMovingChecksBothZones(t *testing.T) {
	f := newFixture(t)
	other := uuid.New()
	f.guards.EXPECT().ChangeControl(any1, f.zone, any1).Return(model.ChangeControlOff, nil)
	f.guards.EXPECT().ChangeControl(any1, other, any1).Return(model.ChangeControlReview, nil)
	assert.Equal(t, 409, f.update(t, map[string]any{"zoneId": other.String()}))
}

func TestATemporaryRuleMayBeLifted(t *testing.T) {
	f := newFixture(t)
	f.mode(model.ChangeControlReview)
	f.recordsVersions()
	f.records.Store(
		model.FirewallRules,
		f.rule,
		map[string]any{"zoneId": f.zone.String(), "expiresAt": in(time.Hour)},
	)
	assert.Equal(t, 200, f.delete(t))
}

// The emergency channel: a short-lived rule that only restricts, and not a renewal of one.
func TestEmergencyRules(t *testing.T) {
	soon := in(time.Hour)
	for _, tc := range []struct {
		name, entity string
		data         map[string]any
		status       int
	}{
		{"block", model.FirewallRules, map[string]any{"action": "block", "expiresAt": soon}, 200},
		{"blacklist", model.IPAccessLists, map[string]any{"type": "blacklist", "value": "10.0.0.1", "expiresAt": soon}, 200},
		{"allow is not a restriction", model.FirewallRules, map[string]any{"action": "allow", "expiresAt": soon}, 409},
		{"whitelist is not either", model.IPAccessLists, map[string]any{"type": "whitelist", "value": "10.0.0.1", "expiresAt": soon}, 409},
		{"too long", model.FirewallRules, map[string]any{"action": "block", "expiresAt": in(100 * time.Hour)}, 409},
		{"already over", model.FirewallRules, map[string]any{"action": "block", "expiresAt": in(-time.Hour)}, 409},
		{"a DDoS policy never", model.DdosPolicies, map[string]any{"expiresAt": soon}, 409},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			f.mode(model.ChangeControlReview)
			f.history.EXPECT().Current(any1, any1, any1).Return(nil, nil).Maybe()
			f.history.EXPECT().Since(any1, any1, any1, any1).Return(nil, nil).Maybe()
			f.history.EXPECT().Changed(any1, any1, any1, any1, any1).Maybe()
			tc.data["zoneId"] = f.zone.String()
			assert.Equal(t, tc.status, f.create(t, tc.entity, tc.data))
		})
	}
}

// The same effect as a temporary rule the zone has, or had lately, is a renewal.
func TestEmergencyRulesAreNotRenewed(t *testing.T) {
	block := map[string]any{"action": "block", "expiresAt": in(time.Hour)}
	had := versions.Snapshot{model.FirewallRules: {{Data: obj(block)}}}
	for _, tc := range []struct {
		name       string
		current    versions.Snapshot
		recent     []versions.Snapshot
		currentErr error
		recentErr  error
		global     bool
		status     int
	}{
		{name: "has it now", current: had, status: 409},
		{name: "had it lately", recent: []versions.Snapshot{{}, had}, status: 409},
		{name: "a global one is only compared with now", global: true, status: 200},
		{name: "never had it", recent: []versions.Snapshot{{}}, status: 200},
		{name: "current state unreadable", currentErr: actiontest.ErrDown, status: 500},
		{name: "history unreadable", recentErr: actiontest.ErrDown, status: 500},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			f.mode(model.ChangeControlReview)
			f.history.EXPECT().Current(any1, any1, any1).Return(tc.current, tc.currentErr)
			f.history.EXPECT().Since(any1, any1, any1, any1).Return(tc.recent, tc.recentErr).Maybe()
			f.history.EXPECT().Changed(any1, any1, any1, any1, any1).Maybe()
			data := map[string]any{"action": "block", "expiresAt": block["expiresAt"]}
			if !tc.global {
				data["zoneId"] = f.zone.String()
			}
			assert.Equal(t, tc.status, f.create(t, model.FirewallRules, data))
		})
	}
}
