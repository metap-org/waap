package alerting_test

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/waap/m-management/alerting"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func (f *fixture) correlate(t *testing.T, in alerting.CorrelateInput) alerting.Correlation {
	out, err := f.Correlate(t.Context(), f.who, in)
	require.NoError(t, err)
	return out
}

func TestOneIncidentPerNoisyAddress(t *testing.T) {
	f, now := newFixture(t), time.Now()
	undated := seen(5, "z", "9.9.9.9", now)
	for i := range undated {
		undated[i].Data = action.Object{"zoneId": []byte(`"z"`), "sourceIp": []byte(`"9.9.9.9"`)}
	}
	f.analyticsHas(
		seen(12, "z", "1.2.3.4", now),
		seen(4, "z", "5.5.5.5", now),                   // under the threshold
		seen(9, "z", "6.6.6.6", now.Add(-2*time.Hour)), // outside the window
		seen(9, "", "7.7.7.7", now),                    // of no zone
		undated,                                        // dated by when it was stored
	)
	out := f.correlate(t, alerting.CorrelateInput{})
	assert.Len(t, out.CreatedIncidents, 2)
	assert.Equal(t, 5, out.Threshold)

	for _, id := range out.CreatedIncidents { // the workflow opens a new incident
		f.records.Stored[id].Data[model.FieldStatus] = []byte(`"open"`)
	}
	again := f.correlate(t, alerting.CorrelateInput{})
	assert.Empty(t, again.CreatedIncidents)
	assert.Equal(t, 2, again.SkippedExisting)
}

func TestSeverityFollowsTheVolume(t *testing.T) {
	for count, severity := range map[int]string{5: "low", 10: "medium", 50: "high", 200: "critical"} {
		f := newFixture(t)
		f.analyticsHas(seen(count, "z", "1.1.1.1", time.Now()))
		f.correlate(t, alerting.CorrelateInput{})
		assert.Equal(t, severity, f.records.Written(model.Incidents)["severity"], count)
	}
}

func TestTheSweepCanBeNarrowed(t *testing.T) {
	f, window, threshold, zone := newFixture(t), int64(30), 1, "z"
	f.events.EXPECT().Recent(any1, f.who, map[string]string{"zoneId": "z"}, any1).Return(nil, nil)
	out := f.correlate(t, alerting.CorrelateInput{
		WindowMinutes: &window,
		Threshold:     &threshold,
		ZoneID:        &zone,
	})
	assert.EqualValues(t, 30, out.WindowMinutes)
}

func TestSweepBounds(t *testing.T) {
	f, tooShort, tooLong, none := newFixture(t), int64(0), int64(24*60+1), 0
	for _, in := range []alerting.CorrelateInput{{WindowMinutes: &tooShort}, {WindowMinutes: &tooLong}, {Threshold: &none}} {
		_, err := f.Correlate(t.Context(), f.who, in)
		assert.Equal(t, 422, actiontest.Status(err))
	}
}

// A sweep that fails part-way opens no incident at all.
func TestASweepIsAllOrNothing(t *testing.T) {
	for n, reached := 1, true; reached; n++ {
		f := newFixture(t)
		f.analyticsHas(seen(5, "z", "1.1.1.1", time.Now()), seen(5, "z", "2.2.2.2", time.Now()))
		hit := f.records.FailNth(n)
		_, err := f.Correlate(t.Context(), f.who, alerting.CorrelateInput{})
		reached = hit()
		if reached {
			assert.Error(t, err)
			assert.Empty(t, f.records.Log())
		}
	}
}

func TestSweepFailures(t *testing.T) {
	f := newFixture(t)
	f.events.EXPECT().Recent(any1, any1, any1, any1).Return(nil, actiontest.ErrDown)
	_, err := f.Correlate(t.Context(), f.who, alerting.CorrelateInput{})
	assert.ErrorIs(t, err, actiontest.ErrDown)

	f = newFixture(t)
	f.analyticsHas()
	f.who.TenantID = uuid.Nil.String() + "x"
	_, err = f.Correlate(t.Context(), f.who, alerting.CorrelateInput{})
	assert.Error(t, err)
}

// An incident someone is already handling still covers its address: a sweep opens none beside it.
func TestAnIncidentBeingHandledIsNotOpenedAgain(t *testing.T) {
	for _, status := range []string{model.IncidentAcknowledged, model.IncidentMitigating} {
		f := newFixture(t)
		f.analyticsHas(seen(12, "z", "1.2.3.4", time.Now()))
		first := f.correlate(t, alerting.CorrelateInput{})
		require.Len(t, first.CreatedIncidents, 1)
		f.records.Stored[first.CreatedIncidents[0]].Data[model.FieldStatus] = []byte(
			`"` + status + `"`,
		)

		again := f.correlate(t, alerting.CorrelateInput{})
		assert.Empty(t, again.CreatedIncidents, status)
		assert.Equal(t, 1, again.SkippedExisting, status)
	}
}
