package guard_test

import (
	"context"
	"encoding/json"
	"github.com/metap-org/metap/pkg/action"
	"testing"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/waap/m-management/zones/guard"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func (f *fixture) mode(t *testing.T, zone uuid.UUID) string {
	mode, err := guard.RuleChecks{Records: f.records}.ChangeControl(t.Context(), zone, f.who)
	require.NoError(t, err)
	return mode
}

func TestChangeControlIsTheZonesAccounts(t *testing.T) {
	f := newFixture()
	assert.Equal(t, model.ChangeControlOff, f.mode(t, f.zone))
	f.setAccount(model.ChangeControlReview)
	assert.Equal(t, model.ChangeControlReview, f.mode(t, f.zone))
	f.setAccount("")
	assert.Equal(t, model.ChangeControlOff, f.mode(t, f.zone))

	assert.Equal(t, model.ChangeControlOff, f.mode(t, uuid.New()), "no such zone")
	f.records.Store(model.Zones, f.zone, nil)
	assert.Equal(t, model.ChangeControlOff, f.mode(t, f.zone), "a zone without an account")
	f.records.Store(model.Zones, f.zone, map[string]any{"accountId": uuid.NewString()})
	assert.Equal(t, model.ChangeControlOff, f.mode(t, f.zone), "an account that is gone")
}

// A global rule is under the strictest account that is still open.
func TestGlobalChangeControlIsTheStrictest(t *testing.T) {
	f := newFixture()
	for range 50 { // more than one page
		f.records.Store(model.Accounts, uuid.New(), map[string]any{"changeControl": "review"})
	}
	f.records.Store(
		model.Accounts,
		uuid.New(),
		map[string]any{"changeControl": "fourEyes", "status": model.AccountClosed},
	)
	assert.Equal(t, model.ChangeControlReview, f.mode(t, uuid.Nil))
	f.records.Store(model.Accounts, uuid.New(), map[string]any{"changeControl": "fourEyes"})
	assert.Equal(t, model.ChangeControlFourEyes, f.mode(t, uuid.Nil))
}

func TestChangeControlReportsWhatItCannotRead(t *testing.T) {
	for _, tc := range []struct {
		op, entity string
		global     bool
	}{{"get", model.Zones, false}, {"get", model.Accounts, false}, {"list", model.Accounts, true}} {
		f := newFixture()
		f.records.FailReads(tc.op, tc.entity)
		zone := f.zone
		if tc.global {
			zone = uuid.Nil
		}
		_, err := guard.ChangeControl(t.Context(), f.records, zone, f.who)
		assert.ErrorIs(t, err, actiontest.ErrDown, tc.entity)
	}
}

func TestTrafficSettingsNeedAChangeRequestUnderControl(t *testing.T) {
	f := newFixture()
	check := func(ctx context.Context, data map[string]any) int {
		return actiontest.Status(
			guard.ZoneChecks{Records: f.records}.CheckChange(ctx, f.zone, obj(data), f.who),
		)
	}
	moved := map[string]any{"originAddress": "b"}

	assert.Equal(t, 200, check(t.Context(), moved), "control off")
	f.setAccount(model.ChangeControlReview)
	assert.Equal(t, 409, check(t.Context(), moved))
	assert.Equal(t, 200, check(t.Context(), map[string]any{"originAddress": "a"}), "unchanged")
	assert.Equal(t, 200, check(t.Context(), map[string]any{"name": "n"}), "not a traffic setting")
	assert.Equal(t, 200, check(guard.Publishing(t.Context()), moved), "a change request publishing")

	f.records.FailReads("get", model.Zones)
	assert.Equal(t, 500, check(t.Context(), moved))
}

func TestChangeRequestsAreWrittenOnlyByTheirActions(t *testing.T) {
	f := newFixture()
	backend, ctx, id := guard.New(f.records), t.Context(), uuid.New()
	_, err := backend.Create(ctx, model.ChangeRequests, nil, f.who, nil)
	assert.Equal(t, 403, actiontest.Status(err))
	_, err = backend.Update(ctx, model.ChangeRequests, id, 1, nil, f.who, nil)
	assert.Equal(t, 403, actiontest.Status(err))
	_, err = backend.Transition(ctx, model.ChangeRequests, id, action.Move{
		Action:          "x",
		ExpectedVersion: 1,
	}, nil, f.who, nil)
	assert.Equal(t, 403, actiontest.Status(err))
	_, err = backend.Delete(ctx, model.ChangeRequests, id, 1, f.who, nil)
	assert.Equal(t, 403, actiontest.Status(err))
	assert.Empty(t, f.records.Log())
}

// A zone's CDN ranges are a list: sent back unchanged, whatever the spelling, they change nothing.
func TestAListSettingSentBackUnchangedIsNotAChange(t *testing.T) {
	f := newFixture()
	f.records.Stored[f.zone].Data[model.FieldTrustedRanges] = []byte(
		`["198.51.100.0/24", "2001:db8::/32"]`,
	)
	f.setAccount(model.ChangeControlReview)
	check := func(raw string) int {
		data := action.Object{model.FieldTrustedRanges: json.RawMessage(raw)}
		return actiontest.Status(
			guard.ZoneChecks{Records: f.records}.CheckChange(t.Context(), f.zone, data, f.who),
		)
	}
	assert.Equal(t, 200, check(`["198.51.100.0/24","2001:db8::/32"]`))
	assert.Equal(t, 409, check(`["198.51.100.0/24"]`), "a range less")
	assert.Equal(t, 409, check(`{`), "not JSON: changed")
	f.records.Stored[f.zone].Data[model.FieldTrustedRanges] = []byte(`{`)
	assert.Equal(t, 409, check(`[]`), "stored value not JSON: changed")
}

// A removed zone takes no change, whichever way it would come (ADR-0055).
func TestARemovedZoneTakesNoChange(t *testing.T) {
	f := newFixture()
	f.records.Store(model.Zones, f.zone, map[string]any{"status": model.ZoneStatusRemoved})
	_, err := guard.ChangeControl(t.Context(), f.records, f.zone, f.who)
	assert.Equal(t, 409, actiontest.Status(err))

	removed := model.ZoneStatusRemoved
	assert.Error(t, guard.RefuseRemoved(action.Record{Status: &removed}), "the framework column")
	assert.NoError(t, guard.RefuseRemoved(action.Record{}))
}
