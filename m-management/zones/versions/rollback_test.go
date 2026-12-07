package versions_test

import (
	"testing"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/metap/pkg/query"
	"github.com/metap-org/waap/m-management/zones/versions"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func listSorted(field string) query.ListInput { return query.ListInput{Sort: &field} }

// drift keeps version 1, then changes the zone: the rule edited, another added.
func (f *fixture) drift(t *testing.T) (v1, added uuid.UUID) {
	f.Baseline(t.Context(), f.zone, f.who)
	v1 = f.stored(t)[0].ID
	f.records.Store(
		model.FirewallRules,
		f.rule,
		map[string]any{"zoneId": f.zone.String(), "name": "changed"},
	)
	added = uuid.New()
	f.records.Store(
		model.FirewallRules,
		added,
		map[string]any{"zoneId": f.zone.String(), "name": "added"},
	)
	f.records.Writes = nil
	return v1, added
}

func (f *fixture) rollback(t *testing.T, id uuid.UUID) (versions.RollbackResult, error) {
	return versions.RollbackToVersion(t.Context(), f.records, id, f.who)
}

func TestRollbackRestoresTheVersion(t *testing.T) {
	f := newFixture()
	v1, _ := f.drift(t)
	got, err := f.rollback(t, v1)
	require.NoError(t, err)
	assert.Equal(t, versions.RollbackResult{
		RestoredVersion: 1,
		NewVersion:      2,
		Updated:         1,
		Deleted:         1,
	}, got)

	got, err = f.rollback(t, v1) // already there: nothing to write
	require.NoError(t, err)
	assert.Equal(t, versions.RollbackResult{
		RestoredVersion: 1,
		NewVersion:      3,
	}, got)

	// A rule deleted since is created again; hasConfig follows what is left.
	delete(f.records.Stored, f.rule)
	got, err = f.rollback(t, v1)
	require.NoError(t, err)
	assert.Equal(t, 1, got.Created)
}

func TestRollbackFailures(t *testing.T) {
	for name, breakIt := range map[string]func(*fixture){
		"version unreadable":  func(f *fixture) { f.records.FailReads("get", model.PolicyVersions) },
		"state unreadable":    func(f *fixture) { f.records.FailReads("list", model.FirewallRules) },
		"rules not writable":  func(f *fixture) { f.records.FailWrites(model.FirewallRules) },
		"zone unreadable":     func(f *fixture) { f.records.FailReads("get", model.Zones) },
		"new version refused": func(f *fixture) { f.records.FailWrites(model.PolicyVersions) },
	} {
		f := newFixture()
		v1, _ := f.drift(t)
		breakIt(f)
		_, err := f.rollback(t, v1)
		assert.ErrorIs(t, err, actiontest.ErrDown, name)
	}
}

func TestRollbackFailsOnACreateOrAnUpdate(t *testing.T) {
	for _, op := range []string{"create", "update"} {
		f := newFixture()
		v1, added := f.drift(t)
		delete(f.records.Stored, added) // nothing to delete first
		if op == "create" {
			delete(f.records.Stored, f.rule)
		}
		f.records.FailWrites(model.FirewallRules)
		_, err := f.rollback(t, v1)
		assert.ErrorIs(t, err, actiontest.ErrDown, op)
	}
}

func TestRollbackRefusesABrokenVersion(t *testing.T) {
	f := newFixture()
	noZone, broken := uuid.New(), uuid.New()
	f.records.Store(model.PolicyVersions, noZone, nil)
	f.records.Store(
		model.PolicyVersions,
		broken,
		map[string]any{"zoneId": f.zone.String(), "snapshot": 7},
	)
	_, err := f.rollback(t, noZone)
	assert.Equal(t, 400, actiontest.Status(err))
	_, err = f.rollback(t, broken)
	assert.Equal(t, 500, actiontest.Status(err))
	_, err = f.Since(t.Context(), f.zone, f.records.Stored[broken].CreatedAt.Add(-1), f.who)
	assert.Error(t, err)
}

// Approved is what a change request published, or what stood right before one.
func TestWasApproved(t *testing.T) {
	f := newFixture()
	version := func(n int, hash, request string) {
		f.records.Store(model.PolicyVersions, uuid.New(), map[string]any{
			"zoneId":           f.zone.String(),
			model.FieldVersion: n,
			"contentHash":      hash,
			"changeRequestId":  request,
		})
	}
	version(1, "before", "")
	version(2, "published", "req")
	version(3, "direct", "")
	approved := func(hash string) bool {
		id := uuid.New()
		f.records.Store("x", id, map[string]any{"contentHash": hash})
		ok, err := versions.WasApproved(t.Context(), f.records, f.zone, f.records.Stored[id], f.who)
		require.NoError(t, err)
		return ok
	}
	assert.True(t, approved("published"))
	assert.True(t, approved("before"))
	assert.False(t, approved("direct"))
	assert.False(t, approved(""))

	for n := range versions.SnapshotPage { // more than one page of history
		version(10+n, "later", "")
	}
	assert.True(t, approved("published"))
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
