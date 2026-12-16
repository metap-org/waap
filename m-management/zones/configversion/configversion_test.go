package configversion_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/waap/m-management/zones/configversion"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fixture struct {
	records  *actiontest.Records
	versions configversion.Backend
	who      *permission.RequestContext
	zone     uuid.UUID
	account  string
}

func newFixture(t *testing.T, keep int) *fixture {
	f := &fixture{
		records: &actiontest.Records{},
		who:     actiontest.Caller("control_plane"),
		zone:    uuid.New(),
		account: uuid.NewString(),
	}
	f.who.TenantID = uuid.NewString()
	f.records.Store(model.Zones, f.zone, map[string]any{model.FieldAccountID: f.account})
	f.versions = configversion.New(f.records, nil, keep)
	return f
}

func raw(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

// publish records a version of the fixture's zone with the given content.
func (f *fixture) publish(t *testing.T, content int64) action.Record {
	t.Helper()
	got, err := f.versions.Create(context.Background(), model.ConfigVersions, action.Object{
		model.FieldZoneID:         raw(f.zone.String()),
		model.FieldContentVersion: raw(content),
		model.FieldSources:        raw(map[string]any{"zone": map[string]any{}}),
		model.FieldCompiled:       raw(map[string]any{"hostname": "a.test"}),
		model.FieldVersion:        raw(99),               // the caller's number is ignored
		model.FieldAccountID:      raw(uuid.NewString()), // and so is its account
	}, f.who, nil)
	require.NoError(t, err)
	return got
}

func num(t *testing.T, r action.Record, field string) float64 {
	t.Helper()
	var n float64
	require.NoError(t, json.Unmarshal(r.Data[field], &n), field)
	return n
}

func TestVersionsAreNumberedPerZoneAndTakeItsAccount(t *testing.T) {
	f := newFixture(t, 0)
	first := f.publish(t, 11)
	second := f.publish(t, 22)
	assert.EqualValues(t, 1, num(t, first, model.FieldVersion))
	assert.EqualValues(t, 2, num(t, second, model.FieldVersion))
	assert.JSONEq(t, `"`+f.account+`"`, string(second.Data[model.FieldAccountID]))
	assert.NotEmpty(t, second.Data[model.FieldPublishedAt])

	restored, err := f.versions.Create(context.Background(), model.ConfigVersions, action.Object{
		model.FieldZoneID:         raw(f.zone.String()),
		model.FieldContentVersion: raw(11),
		model.FieldRestoredFrom:   raw(1),
	}, f.who, nil)
	require.NoError(t, err)
	assert.EqualValues(
		t,
		1,
		num(t, restored, model.FieldRestoredFrom),
		"a rollback says what it restored",
	)
}

// The same content published again (a resync, a retry) is the newest version, not a new one.
func TestTheSameContentIsNotANewVersion(t *testing.T) {
	f := newFixture(t, 0)
	first := f.publish(t, 11)
	again := f.publish(t, 11)
	assert.Equal(t, first.ID, again.ID)
	back := f.publish(t, 22)
	assert.EqualValues(t, 2, num(t, back, model.FieldVersion))
	rolledBack := f.publish(t, 11)
	assert.EqualValues(t, 3, num(t, rolledBack, model.FieldVersion),
		"content seen before but not the newest is a new version")
	assert.EqualValues(
		t,
		1,
		num(t, rolledBack, model.FieldRestoredFrom),
		"and says which it brought back",
	)
	assert.NotContains(t, back.Data, model.FieldRestoredFrom, "new content restores nothing")
}

func TestOnlyTheNewestAreKept(t *testing.T) {
	f := newFixture(t, 2)
	for content := range int64(5) {
		f.publish(t, content+1)
	}
	var numbers []float64
	for _, r := range f.records.Stored {
		if r.Entity == model.ConfigVersions {
			numbers = append(numbers, num(t, r, model.FieldVersion))
		}
	}
	assert.ElementsMatch(t, []float64{4, 5}, numbers)
}

func TestWhatIsNotAVersion(t *testing.T) {
	f := newFixture(t, 0)
	ctx := context.Background()
	_, err := f.versions.Create(ctx, model.ConfigVersions, action.Object{
		model.FieldZoneID: raw("nope"),
	}, f.who, nil)
	assert.Equal(t, 422, actiontest.Status(err), "no zone")
	_, err = f.versions.Create(ctx, model.ConfigVersions, action.Object{
		model.FieldZoneID: raw(f.zone.String()),
	}, f.who, nil)
	assert.Equal(t, 422, actiontest.Status(err), "no content version")

	missing := action.Object{
		model.FieldZoneID:         raw(uuid.NewString()),
		model.FieldContentVersion: raw(1),
	}
	_, err = f.versions.Create(ctx, model.ConfigVersions, missing, f.who, nil)
	assert.Error(t, err, "a zone that does not exist")

	who := *f.who
	who.TenantID = "x"
	_, err = f.versions.Create(ctx, model.ConfigVersions, missing, &who, nil)
	assert.Error(t, err, "no tenant to lock in")

	f.records.FailReads("list", model.ConfigVersions)
	_, err = f.versions.Create(ctx, model.ConfigVersions, action.Object{
		model.FieldZoneID:         raw(f.zone.String()),
		model.FieldContentVersion: raw(1),
	}, f.who, nil)
	assert.Error(t, err, "the newest version cannot be read")
}

func TestAFailedWriteOrPruneIsAnError(t *testing.T) {
	f := newFixture(t, 1)
	f.publish(t, 1)
	f.records.FailWrites(model.ConfigVersions)
	_, err := f.versions.Create(context.Background(), model.ConfigVersions, action.Object{
		model.FieldZoneID:         raw(f.zone.String()),
		model.FieldContentVersion: raw(2),
	}, f.who, nil)
	assert.Error(t, err)

	for n, reached := 1, true; reached; n++ {
		f := newFixture(t, 1)
		f.publish(t, 1)
		hit := f.records.FailNth(n)
		_, err := f.versions.Create(context.Background(), model.ConfigVersions, action.Object{
			model.FieldZoneID:         raw(f.zone.String()),
			model.FieldContentVersion: raw(2),
		}, f.who, nil)
		if reached = hit(); reached {
			assert.Error(t, err)
		}
	}
}

// After the fact only the rollout may be written; other entities pass through.
func TestAnUpdateWritesOnlyTheRollout(t *testing.T) {
	f := newFixture(t, 0)
	v := f.publish(t, 1)
	_, err := f.versions.Update(context.Background(), model.ConfigVersions, v.ID, v.Version,
		action.Object{
			model.FieldNodes:          raw(3),
			model.FieldRolledOutAt:    raw("2026-12-16T00:00:00Z"),
			model.FieldContentVersion: raw(7),
		}, f.who, nil)
	require.NoError(t, err)
	w := f.records.Writes[len(f.records.Writes)-1].Data
	assert.Contains(t, w, model.FieldNodes)
	assert.NotContains(t, w, model.FieldContentVersion)

	zone := f.records.Stored[f.zone]
	_, err = f.versions.Update(context.Background(), model.Zones, zone.ID, zone.Version,
		action.Object{"note": raw("x")}, f.who, nil)
	require.NoError(t, err)
	assert.Contains(t, f.records.Writes[len(f.records.Writes)-1].Data, "note")

	created, err := f.versions.Create(
		context.Background(),
		model.Zones,
		action.Object{},
		f.who,
		nil,
	)
	require.NoError(t, err)
	assert.Equal(t, model.Zones, created.Entity)
}

// After Keep is lowered the backlog goes a page per new version.
func TestALoweredKeepPrunesAPageAtATime(t *testing.T) {
	f := newFixture(t, 1000)
	for content := range int64(model.DefaultMaxListLimit + 5) {
		f.publish(t, content+1)
	}
	f.versions = configversion.New(f.records, nil, 1)
	f.publish(t, 9999)
	left := 0
	for _, r := range f.records.Stored {
		if r.Entity == model.ConfigVersions {
			left++
		}
	}
	assert.Equal(t, 6, left, "a page of 50 deleted, the rest next time")
}
