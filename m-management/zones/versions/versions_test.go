package versions_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/metap/pkg/kit/errcode"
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

// stored is the zone's versions, oldest first.
func (f *fixture) stored(t *testing.T) []action.Record {
	sort := model.FieldVersion
	page, err := f.records.List(t.Context(), model.PolicyVersions, listSorted(sort), f.who)
	require.NoError(t, err)
	return page.Data
}

func text(raw json.RawMessage) string {
	var s string
	_ = json.Unmarshal(raw, &s)
	return s
}

func TestHistoryKeepsABaselineThenEachChange(t *testing.T) {
	f, ctx := newFixture(), t.Context()
	f.Baseline(ctx, f.zone, f.who)
	f.Baseline(ctx, f.zone, f.who) // only once
	f.Changed(ctx, f.zone, f.who, "Updated", model.FirewallRules)
	assert.Len(t, f.stored(t), 1, "nothing changed, so no new version")

	f.records.Store(model.IPAccessLists, uuid.New(), map[string]any{"zoneId": f.zone.String()})
	f.Changed(ctx, f.zone, f.who, "Created", model.IPAccessLists)
	f.records.Store(model.DdosPolicies, uuid.New(), map[string]any{"zoneId": f.zone.String()})
	f.Changed(ctx, f.zone, f.who, "Created", model.DdosPolicies)
	f.records.Store(
		model.FirewallRules,
		f.rule,
		map[string]any{"zoneId": f.zone.String(), "name": "two"},
	)
	f.Changed(ctx, f.zone, f.who, "Updated", model.FirewallRules)
	f.Changed(ctx, uuid.Nil, f.who, "Updated", model.FirewallRules) // global rules have no history
	f.Changed(versions.WithoutVersions(ctx), f.zone, f.who, "Updated", "x")

	rows := f.stored(t)
	require.Len(t, rows, 4)
	assert.Equal(t, "Created IP access list entry", text(rows[1].Data[model.FieldSummary]))
	assert.Equal(t, "Created DDoS policy", text(rows[2].Data[model.FieldSummary]))
	assert.Equal(t, "Updated firewall rule", text(rows[3].Data[model.FieldSummary]))
	assert.Equal(t, "acc", text(rows[3].Data[model.FieldAccountID]))

	current, err := f.Current(ctx, f.zone, f.who)
	require.NoError(t, err)
	assert.Len(t, current[model.FirewallRules], 1)
	since, err := f.Since(ctx, f.zone, time.Now().Add(-time.Hour), f.who)
	require.NoError(t, err)
	assert.Len(t, since, 4)
	since, err = f.Since(ctx, f.zone, time.Now().Add(time.Hour), f.who)
	require.NoError(t, err)
	assert.Empty(t, since)
}

// History is a record of the past, never a reason to refuse the write it follows.
func TestHistoryFailuresDoNotStopTheCaller(t *testing.T) {
	for _, breakIt := range []func(*fixture){
		func(f *fixture) { f.records.FailReads("list", model.PolicyVersions) },
		func(f *fixture) { f.records.FailReads("list", model.FirewallRules) },
		func(f *fixture) { f.records.FailWrites(model.PolicyVersions) },
	} {
		f := newFixture()
		breakIt(f)
		f.Baseline(t.Context(), f.zone, f.who)
		f.Changed(t.Context(), f.zone, f.who, "Updated", model.FirewallRules)
		assert.Empty(t, f.records.Log())
	}
}

// Two writers racing for one number: the unique index refuses one, which takes the next.
func TestRecordVersionRetriesATakenNumber(t *testing.T) {
	taken := action.NewError(409, errcode.UniqueViolation, "")
	for failures, wantErr := range map[int]bool{1: false, 99: true} {
		f, left := newFixture(), failures
		f.records.FailWrite = func(actiontest.Write) error {
			if left > 0 {
				left--
				return taken
			}
			return nil
		}
		_, err := versions.RecordVersion(
			t.Context(),
			f.records,
			f.zone,
			f.who,
			versions.Published("s", "req", "boss"),
		)
		assert.Equal(t, wantErr, err != nil)
	}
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
}

func TestSmallHelpers(t *testing.T) {
	assert.True(t, versions.IsVersioned(model.FirewallRules))
	assert.False(t, versions.IsVersioned(model.Zones))
	assert.Equal(t, uuid.Nil, versions.ZoneOfRule(action.Object{model.FieldZoneID: []byte(`"x"`)}))
	who := actiontest.Caller("viewer")
	assert.True(t, versions.AsAdmin(who).IsAdmin())
	assert.False(t, who.IsAdmin(), "the caller's own context is untouched")
}

// A stored value that is not JSON cannot be put in a version.
func TestAnUnreadableValueStopsTheVersion(t *testing.T) {
	f := newFixture()
	f.records.Stored[f.rule].Data["name"] = []byte("{")
	_, err := versions.RecordVersion(t.Context(), f.records, f.zone, f.who, versions.Note{})
	assert.Error(t, err)
	snap, _, err := versions.ReadZoneState(t.Context(), f.records, f.zone, f.who)
	require.NoError(t, err)
	_, err = versions.Hash(snap)
	assert.Error(t, err)
}

func TestRecordVersionReportsWhatItCannotRead(t *testing.T) {
	f := newFixture()
	f.records.FailReads("list", model.PolicyVersions)
	_, err := versions.RecordVersion(t.Context(), f.records, f.zone, f.who, versions.Note{})
	assert.ErrorIs(t, err, actiontest.ErrDown)
	_, err = f.Since(t.Context(), f.zone, time.Time{}, f.who)
	assert.ErrorIs(t, err, actiontest.ErrDown)
}

// An entity without a label of its own is named as it is.
func TestChangeSummaryNamesUnknownEntities(t *testing.T) {
	f := newFixture()
	f.Changed(t.Context(), f.zone, f.who, "Touched", "x.other")
	assert.Equal(t, "Touched x.other", text(f.stored(t)[0].Data[model.FieldSummary]))
}

func TestNoBaselineForGlobalRules(t *testing.T) {
	f := newFixture()
	f.Baseline(t.Context(), uuid.Nil, f.who)
	assert.Empty(t, f.records.Log())
}
