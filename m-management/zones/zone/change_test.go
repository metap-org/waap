package zone_test

import (
	"testing"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Backend is how the guarded record backend, and so REST, writes a zone.
func TestWritesGoThroughTheGuards(t *testing.T) {
	f := newFixture(t)
	f.quotaAllows()
	f.guards.EXPECT().CheckChange(any1, any1, any1, any1).Return(nil)
	backend, ctx := f.Backend(), t.Context()

	created, err := backend.Create(ctx, model.Zones, nil, f.who, nil)
	require.NoError(t, err)
	_, err = backend.Update(ctx, model.Zones, created.ID, 1, nil, f.who, nil)
	require.NoError(t, err)
	_, err = backend.Transition(ctx, model.Zones, created.ID, action.Move{
		Action:          "pause",
		ExpectedVersion: 2,
	}, nil, f.who, nil)
	require.NoError(t, err)
	_, err = backend.Delete(ctx, model.Zones, created.ID, 3, f.who, nil)
	require.NoError(t, err)
	assert.Equal(
		t,
		[]string{
			"create waf.zones",
			"update waf.zones",
			"transition waf.zones",
			"delete waf.zones",
		},
		f.records.Log(),
	)
}

func TestARefusedChangeWritesNothing(t *testing.T) {
	f := newFixture(t)
	f.guards.EXPECT().CheckChange(any1, f.id, any1, f.who).Return(action.Conflict("refused", ""))

	_, err := f.Update(t.Context(), f.who, f.id, 1, nil, nil)
	wantStatus(t, 409, err)
	_, err = f.Transition(t.Context(), f.who, f.id, "pause", 1, nil, nil)
	wantStatus(t, 409, err)
	_, err = f.Update(t.Context(), f.who, f.id, 1, fields(map[string]any{"originPort": 0}), nil)
	wantStatus(t, 422, err)
	assert.Empty(t, f.records.Log())
}

func TestDeleteIsBlockedByWhatStillReferencesTheZone(t *testing.T) {
	for _, entity := range []string{model.ScanJobs, model.Incidents} {
		f := newFixture(t)
		f.records.Store(entity, uuid.New(), map[string]any{"zoneId": f.id.String()})
		_, err := f.Delete(t.Context(), f.who, f.id, 1, nil)
		wantStatus(t, 409, err)

		f.records.FailReads("list", entity)
		_, err = f.Delete(t.Context(), f.who, f.id, 1, nil)
		wantStatus(t, 500, err)
		assert.Empty(t, f.records.Log(), entity)
	}
}
