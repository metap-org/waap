package rollback_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/waap/m-management/zones/changes"
	"github.com/metap-org/waap/m-management/zones/rollback"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// changesSpy remembers what a rollback asked the change request service for, and answers as told.
type changesSpy struct {
	applied, proposed []changes.ProposeInput
	fail              error
}

var _ rollback.Changes = (*changesSpy)(nil)

func (c *changesSpy) ApplyNow(
	_ context.Context,
	_ *permission.RequestContext,
	_ uuid.UUID,
	in changes.ProposeInput,
) (changes.Outcome, error) {
	c.applied = append(c.applied, in)
	return changes.Outcome{Status: model.ChangePublished}, c.fail
}

func (c *changesSpy) Propose(
	_ context.Context,
	_ *permission.RequestContext,
	_ uuid.UUID,
	in changes.ProposeInput,
) (changes.Outcome, error) {
	c.proposed = append(c.proposed, in)
	return changes.Outcome{ID: "cr-1", Status: model.ChangeDraft}, c.fail
}

type fixture struct {
	rollback.Service
	records *actiontest.Records
	spy     *changesSpy
	zone    uuid.UUID
	version uuid.UUID
}

// newFixture is a zone under the given change control with one rule, and a config version of it
// that had no rule at all.
func newFixture(t *testing.T, mode string) *fixture {
	f := &fixture{
		records: &actiontest.Records{},
		spy:     &changesSpy{},
		zone:    uuid.New(),
		version: uuid.New(),
	}
	account := uuid.New()
	f.records.Store(model.Accounts, account, map[string]any{"changeControl": mode})
	f.records.Store(model.Zones, f.zone, map[string]any{"accountId": account.String()})
	f.records.Store(model.FirewallRules, uuid.New(), map[string]any{
		model.FieldZoneID: f.zone.String(),
		"name":            "added since",
	})
	f.records.Store(model.ConfigVersions, f.version, map[string]any{
		model.FieldZoneID:  f.zone.String(),
		model.FieldVersion: 4,
		model.FieldSources: map[string]any{
			"zone":                map[string]any{"id": f.zone.String(), "data": map[string]any{}},
			"globalFirewallRules": []map[string]any{{"id": "g", "data": map[string]any{}}},
			"ipAccessLists": []map[string]any{{"id": "old", "data": map[string]any{
				"expiresAt": "2026-12-01T00:00:00Z",
			}}},
		},
	})
	f.Service = rollback.Service{
		Records: f.records,
		Changes: f.spy,
		Now:     func() time.Time { return now },
	}
	return f
}

func (f *fixture) rollback(t *testing.T) (rollback.Result, error) {
	return f.Rollback(t.Context(), actiontest.Caller("admin"), f.version)
}

func TestWithoutChangeControlARollbackAppliesAtOnce(t *testing.T) {
	f := newFixture(t, model.ChangeControlOff)
	got, err := f.rollback(t)
	require.NoError(t, err)
	assert.True(t, got.Applied)
	assert.Equal(t, 4, got.RestoredVersion)
	assert.Equal(t, 1, got.Operations)
	require.Len(t, f.spy.applied, 1)
	assert.Equal(t, "Rollback to config version 4", f.spy.applied[0].Title)
	assert.Contains(t, f.spy.applied[0].Description, "1 record(s) for every zone, 1 expired")
	assert.Empty(t, f.spy.proposed)
	require.Len(t, got.Skipped, 2)
}

func TestUnderChangeControlARollbackIsProposed(t *testing.T) {
	for _, mode := range []string{model.ChangeControlReview, model.ChangeControlFourEyes} {
		f := newFixture(t, mode)
		got, err := f.rollback(t)
		require.NoError(t, err, mode)
		assert.False(t, got.Applied, mode)
		assert.Equal(t, "cr-1", got.ChangeRequestID, mode)
		assert.Len(t, f.spy.proposed, 1, mode)
		assert.Empty(t, f.spy.applied, mode)
	}
}

func TestAZoneAlreadyAsTheVersionWritesNothing(t *testing.T) {
	f := newFixture(t, model.ChangeControlOff)
	for id, r := range f.records.Stored {
		if r.Entity == model.FirewallRules {
			delete(f.records.Stored, id)
		}
	}
	got, err := f.rollback(t)
	require.NoError(t, err)
	assert.True(t, got.Applied)
	assert.Zero(t, got.Operations)
	assert.Empty(t, f.spy.applied)
}

func TestWhatARollbackRefuses(t *testing.T) {
	f := newFixture(t, model.ChangeControlOff)
	_, err := f.Rollback(t.Context(), actiontest.Caller("admin"), uuid.New())
	assert.Error(t, err, "no such version")

	f = newFixture(t, model.ChangeControlOff)
	f.records.Stored[f.version].Data[model.FieldZoneID] = []byte(`"x"`)
	_, err = f.rollback(t)
	assert.Equal(t, 400, actiontest.Status(err), "a version with no zone")

	f = newFixture(t, model.ChangeControlOff)
	f.records.Stored[f.version].Data[model.FieldSources] = []byte(`"x"`)
	_, err = f.rollback(t)
	assert.Equal(t, 500, actiontest.Status(err), "a snapshot that cannot be read")

	f = newFixture(t, model.ChangeControlOff)
	f.records.FailReads("list", model.DdosPolicies)
	_, err = f.rollback(t)
	assert.Error(t, err, "the zone's records cannot be read")

	f = newFixture(t, model.ChangeControlOff)
	delete(f.records.Stored, f.zone)
	_, err = f.rollback(t)
	assert.Error(t, err, "no zone")

	f = newFixture(t, model.ChangeControlOff)
	f.records.FailReads("get", model.Accounts)
	_, err = f.rollback(t)
	assert.Error(t, err, "its change control cannot be read")

	f = newFixture(t, model.ChangeControlOff)
	f.spy.fail = errors.New("refused")
	_, err = f.rollback(t)
	assert.Error(t, err, "the change was refused")
}

func TestTheClockIsTheSystemsByDefault(t *testing.T) {
	f := newFixture(t, model.ChangeControlOff)
	f.Now = nil
	_, err := f.rollback(t)
	require.NoError(t, err)
}
