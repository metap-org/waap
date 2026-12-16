package alerting_test

import (
	"testing"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// incident stores an incident in the given state.
func (f *fixture) incident(status string) uuid.UUID {
	id := uuid.New()
	f.records.Store(model.Incidents, id, map[string]any{model.FieldZoneID: uuid.NewString()})
	rec := f.records.Stored[id]
	rec.Status = &status
	f.records.Stored[id] = rec
	return id
}

func TestTakingAnOpenIncidentAcknowledgesIt(t *testing.T) {
	f := newFixture(t)
	id := f.incident(model.IncidentOpen)
	_, err := f.Claim(t.Context(), f.who, id)
	require.NoError(t, err)
	w := f.records.Writes[len(f.records.Writes)-1]
	assert.Equal(t, "transition", w.Op)
	assert.Equal(t, model.IncidentAcknowledge, w.Action)
	assert.JSONEq(t, `"`+f.who.UserID+`"`, string(w.Data[model.FieldAssignedTo]))
}

func TestTakingAnIncidentAlreadyUnderWayOnlyAssignsIt(t *testing.T) {
	f := newFixture(t)
	id := f.incident(model.IncidentMitigating)
	_, err := f.Claim(t.Context(), f.who, id)
	require.NoError(t, err)
	assert.Equal(
		t,
		f.who.UserID,
		mustString(t, f.records.Written(model.Incidents)[model.FieldAssignedTo]),
	)
	assert.Equal(t, "update", f.records.Writes[len(f.records.Writes)-1].Op)
}

func TestWhatCannotBeTaken(t *testing.T) {
	f := newFixture(t)
	_, err := f.Claim(t.Context(), f.who, f.incident(model.IncidentResolved))
	assert.Equal(t, 409, actiontest.Status(err), "resolved")

	_, err = f.Claim(t.Context(), f.who, uuid.New())
	assert.Error(t, err, "no such incident")

	who := *f.who
	who.UserID = ""
	_, err = f.Claim(t.Context(), &who, f.incident(model.IncidentOpen))
	assert.Equal(t, 400, actiontest.Status(err), "no member")

	who = *f.who
	who.TenantID = "x"
	_, err = f.Claim(t.Context(), &who, f.incident(model.IncidentOpen))
	assert.Error(t, err, "no unit for the caller")

	for _, status := range []string{model.IncidentOpen, model.IncidentAcknowledged} {
		f := newFixture(t)
		id := f.incident(status)
		f.records.FailWrites(model.Incidents)
		_, err := f.Claim(t.Context(), f.who, id)
		assert.Error(t, err, status)
	}
}

func mustString(t *testing.T, v any) string {
	t.Helper()
	s, ok := v.(string)
	require.True(t, ok, "%v is not a string", v)
	return s
}
