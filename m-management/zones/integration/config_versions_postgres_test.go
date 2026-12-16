//go:build integration

package integration_test

import (
	"encoding/json"
	"sync"
	"testing"

	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/query"
	"github.com/metap-org/waap/m-management/zones/configversion"
	"github.com/metap-org/waap/m-management/zones/rollback"
	"github.com/metap-org/waap/m-management/zones/versions"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// sourceKeys names each zone entity the way the control plane writes it into a version's sources.
var sourceKeys = map[string]string{
	model.DdosPolicies:  "ddosPolicies",
	model.FirewallRules: "firewallRules",
	model.IPAccessLists: "ipAccessLists",
}

// publish records what the control plane would after publishing the fixture's zone as it now is:
// a config version whose sources are the zone and its records, with content as its content version.
func (f *changeFixture) publish(cv configversion.Backend, content int64) action.Record {
	f.t.Helper()
	snap, _, err := versions.ReadZoneState(f.ctx, f.state.Crud, f.zone.ID, f.admin)
	require.NoError(f.t, err)
	zone, err := f.state.Crud.Get(f.ctx, model.Zones, f.zone.ID, f.admin)
	require.NoError(f.t, err)
	sources := map[string]any{
		"zone": map[string]any{
			"id":   f.zone.ID.String(),
			"data": zone.Record.Data,
		},
	}
	for entity, key := range sourceKeys {
		items := []versions.SnapshotItem{}
		items = append(items, snap[entity]...)
		sources[key] = items
	}
	got, err := cv.Create(f.ctx, model.ConfigVersions, action.Object{
		model.FieldZoneID:         jsonMarshal(f.t, f.zone.ID.String()),
		model.FieldContentVersion: jsonMarshal(f.t, content),
		model.FieldSources:        jsonMarshal(f.t, sources),
		model.FieldCompiled:       jsonMarshal(f.t, map[string]any{}),
	}, f.admin, nil)
	require.NoError(f.t, err)
	return got
}

func (f *changeFixture) ipValues() []string {
	f.t.Helper()
	var out []string
	for _, r := range f.records(model.IPAccessLists) {
		out = append(out, jsonString0(r.Data["value"]))
	}
	return out
}

func (f *changeFixture) setZone(field string, value any) {
	f.t.Helper()
	got, err := f.backend.Get(f.ctx, model.Zones, f.zone.ID, f.admin)
	require.NoError(f.t, err)
	_, err = f.backend.Update(f.ctx, model.Zones, f.zone.ID, got.Record.Version,
		action.Object{field: jsonMarshal(f.t, value)}, f.admin, nil)
	require.NoError(f.t, err)
}

func (f *changeFixture) zoneField(field string) string {
	f.t.Helper()
	got, err := f.state.Crud.Get(f.ctx, model.Zones, f.zone.ID, f.admin)
	require.NoError(f.t, err)
	return jsonString0(got.Record.Data[field])
}

// A rollback brings the zone's own records and traffic settings back to what a config version was
// compiled from: with change control off at once, under review as a change request that changes
// nothing until it is approved. Publishing the old content again is recorded as restored from it.
func TestRollingBackToAConfigVersion(t *testing.T) {
	f := newChangeFixture(t)
	cv := configversion.New(f.state.Crud, f.state.Router, 0)
	restore := rollback.Service{
		Records: f.state.Crud,
		Changes: f.changeService(),
	}

	ip1, err := f.backend.Create(f.ctx, model.IPAccessLists, action.Object{
		"zoneId":  jsonMarshal(t, f.zone.ID.String()),
		"type":    jsonMarshal(t, "blacklist"),
		"value":   jsonMarshal(t, "203.0.113.5"),
		"enabled": jsonMarshal(t, true),
	}, f.admin, nil)
	require.NoError(t, err)
	v1 := f.publish(cv, 11)
	assert.EqualValues(t, 1, jsonNum(t, v1.Data["number"]))

	// Then: a second entry, the first deleted, the zone enforcing.
	_, err = f.backend.Create(f.ctx, model.IPAccessLists, action.Object{
		"zoneId":  jsonMarshal(t, f.zone.ID.String()),
		"type":    jsonMarshal(t, "whitelist"),
		"value":   jsonMarshal(t, "198.51.100.7"),
		"enabled": jsonMarshal(t, true),
	}, f.admin, nil)
	require.NoError(t, err)
	_, err = f.backend.Delete(f.ctx, model.IPAccessLists, ip1.ID, ip1.Version, f.admin, nil)
	require.NoError(t, err)
	f.setZone(model.FieldProtectionMode, "enforce")
	v2 := f.publish(cv, 12)
	assert.EqualValues(t, 2, jsonNum(t, v2.Data["number"]))

	out, err := restore.Rollback(f.ctx, f.admin, v1.ID)
	require.NoError(t, err)
	assert.True(t, out.Applied)
	assert.Equal(t, 1, out.RestoredVersion)
	assert.Equal(t, 3, out.Operations, "re-create one, delete one, set the zone back")
	assert.Empty(t, out.ChangeRequestID)
	assert.Equal(t, []string{"203.0.113.5"}, f.ipValues())
	assert.Equal(t, "monitor", f.zoneField(model.FieldProtectionMode))

	// What the control plane publishes next has the old content: version 3, restored from 1.
	v3 := f.publish(cv, 11)
	assert.EqualValues(t, 3, jsonNum(t, v3.Data["number"]))
	assert.EqualValues(t, 1, jsonNum(t, v3.Data["restoredFrom"]))

	// Rolling back to where the zone already is does nothing.
	again, err := restore.Rollback(f.ctx, f.admin, v1.ID)
	require.NoError(t, err)
	assert.True(t, again.Applied)
	assert.Zero(t, again.Operations, "%+v", again.Diff)

	// Under review, the rollback is a draft: nothing changes until it is approved.
	f.control("review")
	draft, err := restore.Rollback(f.ctx, f.admin, v2.ID)
	require.NoError(t, err)
	assert.False(t, draft.Applied)
	require.NotEmpty(t, draft.ChangeRequestID)
	assert.Equal(t, []string{"203.0.113.5"}, f.ipValues())
	cr := f.changeRequest(draft.ChangeRequestID)
	assert.Equal(t, "Rollback to config version 2", jsonString0(cr.Data["title"]))
}

// Publishes of one zone at the same moment each get their own number: the zone's lock serialises
// them and the unique (zoneId, number) constraint backs it up.
func TestConcurrentPublishesGetDistinctNumbers(t *testing.T) {
	f := newChangeFixture(t)
	cv := configversion.New(f.state.Crud, f.state.Router, 0)
	const n = 6
	var wg sync.WaitGroup
	errs := make([]error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = cv.Create(f.ctx, model.ConfigVersions, action.Object{
				model.FieldZoneID:         jsonMarshal(t, f.zone.ID.String()),
				model.FieldContentVersion: jsonMarshal(t, 100+i),
				model.FieldSources:        json.RawMessage(`{}`),
				model.FieldCompiled:       json.RawMessage(`{}`),
			}, f.admin, nil)
		}(i)
	}
	wg.Wait()
	for _, err := range errs {
		require.NoError(t, err)
	}

	sortAsc := "number"
	res, err := f.state.Crud.List(f.ctx, model.ConfigVersions, query.ListInput{
		Limit:   50,
		Sort:    &sortAsc,
		Filters: [][2]string{{"zoneId", f.zone.ID.String()}},
	}, f.admin)
	require.NoError(t, err)
	require.Len(t, res.Data, n)
	for i, v := range res.Data {
		assert.EqualValues(t, i+1, jsonNum(t, v.Data["number"]))
	}
}
