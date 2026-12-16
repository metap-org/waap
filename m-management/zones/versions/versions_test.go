package versions_test

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/waap/m-management/zones/versions"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fixture is records holding one zone with one firewall rule.
type fixture struct {
	versions.History
	records    *actiontest.Records
	who        *permission.RequestContext
	zone, rule uuid.UUID
}

func newFixture() *fixture {
	f := &fixture{
		records: &actiontest.Records{},
		who:     actiontest.Caller("analyst"),
		zone:    uuid.New(),
		rule:    uuid.New(),
	}
	f.History = versions.History{Records: f.records}
	f.records.Store(model.Zones, f.zone, map[string]any{"accountId": "acc"})
	f.records.Store(
		model.FirewallRules,
		f.rule,
		map[string]any{"zoneId": f.zone.String(), "name": "one"},
	)
	return f
}

// published stores a config version of the fixture's zone with one rule named name.
func (f *fixture) published(number int, at time.Time, name string) {
	f.records.Store(model.ConfigVersions, uuid.New(), map[string]any{
		model.FieldZoneID:      f.zone.String(),
		model.FieldVersion:     number,
		model.FieldPublishedAt: at.UTC().Format(time.RFC3339),
		model.FieldSources: map[string]any{
			"firewallRules": []map[string]any{
				{"id": f.rule.String(), "data": map[string]any{"name": name}},
			},
		},
	})
}

func TestTheZoneAsItStandsAndAsItWas(t *testing.T) {
	f := newFixture()
	now := time.Now()
	f.published(1, now.Add(-100*time.Hour), "too old")
	f.published(2, now.Add(-2*time.Hour), "earlier")
	f.published(3, now.Add(-time.Hour), "later")

	current, err := f.Current(t.Context(), f.zone, f.who)
	require.NoError(t, err)
	require.Len(t, current[model.FirewallRules], 1)

	since, err := f.Since(t.Context(), f.zone, now.Add(-72*time.Hour), f.who)
	require.NoError(t, err)
	require.Len(t, since, 2, "newest first, back to the cut-off")
	assert.JSONEq(t, `"later"`, string(since[0][model.FirewallRules][0].Data["name"]))
	assert.JSONEq(t, `"earlier"`, string(since[1][model.FirewallRules][0].Data["name"]))
}

func TestTheHistoryGoesThroughEveryPage(t *testing.T) {
	f := newFixture()
	now := time.Now()
	for n := range versions.SnapshotPage + 2 {
		f.published(n+1, now.Add(-time.Duration(n)*time.Minute), "r")
	}
	since, err := f.Since(t.Context(), f.zone, now.Add(-time.Hour*24), f.who)
	require.NoError(t, err)
	assert.Len(t, since, versions.SnapshotPage+2)
}

func TestAHistoryThatCannotBeRead(t *testing.T) {
	f := newFixture()
	f.records.Store(model.ConfigVersions, uuid.New(), map[string]any{
		model.FieldZoneID: f.zone.String(),
	})
	f.records.Stored[lastConfigVersion(f)].Data[model.FieldSources] = []byte("{")
	_, err := f.Since(t.Context(), f.zone, time.Now().Add(-time.Hour), f.who)
	assert.Error(t, err, "a snapshot that is not JSON")

	f = newFixture()
	f.records.FailReads("list", model.ConfigVersions)
	_, err = f.Since(t.Context(), f.zone, time.Now(), f.who)
	assert.Error(t, err)
}

func lastConfigVersion(f *fixture) uuid.UUID {
	for id, r := range f.records.Stored {
		if r.Entity == model.ConfigVersions {
			return id
		}
	}
	return uuid.Nil
}

func TestZoneStateIsReadPageByPage(t *testing.T) {
	f := newFixture()
	for range versions.SnapshotPage {
		f.records.Store(model.FirewallRules, uuid.New(), map[string]any{"zoneId": f.zone.String()})
	}
	snap, locks, err := versions.ReadZoneState(t.Context(), f.records, f.zone, f.who)
	require.NoError(t, err)
	assert.Len(t, snap[model.FirewallRules], versions.SnapshotPage+1)
	assert.Len(t, locks, versions.SnapshotPage+1)
	hash, err := versions.Hash(snap)
	require.NoError(t, err)
	assert.NotEmpty(t, hash)

	f.records.FailReads("list", model.DdosPolicies)
	_, err = f.Current(t.Context(), f.zone, f.who)
	assert.Error(t, err)
}

func TestSmallHelpers(t *testing.T) {
	assert.True(t, versions.IsVersioned(model.FirewallRules))
	assert.False(t, versions.IsVersioned(model.Zones))
	assert.Equal(t, uuid.Nil, versions.ZoneOfRule(action.Object{model.FieldZoneID: []byte(`"x"`)}))
	who := actiontest.Caller("viewer")
	assert.True(t, versions.AsAdmin(who).IsAdmin())
	assert.False(t, who.IsAdmin(), "the caller's own context is untouched")
}

func TestSyncHasConfig(t *testing.T) {
	f := newFixture()
	require.NoError(t, versions.SyncHasConfig(t.Context(), f.records, f.zone, f.who))
	assert.Equal(t, true, f.records.Written(model.Zones)["hasConfig"])
	f.records.Writes = nil
	require.NoError(t, versions.SyncHasConfig(t.Context(), f.records, f.zone, f.who))
	assert.Empty(t, f.records.Log())
	f.records.FailReads("list", model.DdosPolicies)
	assert.Error(t, versions.SyncHasConfig(t.Context(), f.records, f.zone, f.who))
}

func TestHelpersOnBadInput(t *testing.T) {
	_, err := versions.Hash(versions.Snapshot{
		"x": {{ID: "a", Data: action.Object{"v": []byte("{")}}},
	})
	assert.Error(t, err, "a value that is not JSON")
	assert.Equal(t, uuid.Nil, versions.ZoneOfRule(action.Object{}))
	id := uuid.New()
	assert.Equal(
		t,
		id,
		versions.ZoneOfRule(action.Object{model.FieldZoneID: []byte(`"` + id.String() + `"`)}),
	)

	f := newFixture()
	delete(f.records.Stored, f.zone)
	assert.Error(t, versions.SyncHasConfig(t.Context(), f.records, f.zone, f.who), "no zone")
}
