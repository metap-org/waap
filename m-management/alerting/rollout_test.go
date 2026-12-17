package alerting_test

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// rolloutPolicy is an enabled rolloutStalled policy allowing wait minutes (0: the default).
func (f *fixture) rolloutPolicy(wait int) uuid.UUID {
	id := uuid.New()
	data := map[string]any{
		"name":           "rollout",
		"enabled":        true,
		"kind":           model.AlertKindRolloutStalled,
		"thresholdCount": 1,
		"channels":       map[string]string{"email": "ops@b.test"},
	}
	if wait > 0 {
		data["windowMinutes"] = wait
	}
	f.records.Store(model.AlertPolicies, id, data)
	return id
}

// version stores a config version of zone, published ago, rolled out or not.
func (f *fixture) version(zone string, number int, ago time.Duration, rolledOut bool) {
	data := map[string]any{
		"zoneId":      zone,
		"number":      number,
		"publishedAt": time.Now().UTC().Add(-ago).Format(time.RFC3339),
	}
	if rolledOut {
		data["rolledOutAt"] = time.Now().UTC().Format(time.RFC3339)
	}
	f.records.Store(model.ConfigVersions, uuid.New(), data)
}

// A zone's newest version that waited too long is alerted once; one still in time, one rolled out
// and an older version of a zone are not. Events are not read for a rollout policy.
func TestAStalledRolloutIsAlertedOncePerVersion(t *testing.T) {
	f := newFixture(t)
	f.rolloutPolicy(0)
	f.version("a", 1, time.Hour, true)
	f.version("a", 2, 30*time.Minute, false) // stalled
	f.version("b", 7, 2*time.Hour, false)    // older than b's newest
	f.version("b", 8, 2*time.Minute, false)  // still in time
	f.version("c", 3, time.Hour, true)       // done
	f.records.Store(model.ConfigVersions, uuid.New(), map[string]any{
		"zoneId": "d", "number": 1, "publishedAt": "not a time",
	})
	f.sender.EXPECT().Deliver(any1, any1, any1).Return(true, "").Once()

	out, err := f.Evaluate(t.Context(), f.who)
	require.NoError(t, err)
	require.Len(t, out["fired"], 1)
	written := f.records.Written(model.AlertNotifications)
	assert.Equal(t, "a", written["zoneId"])

	again, err := f.Evaluate(t.Context(), f.who)
	require.NoError(t, err)
	assert.Empty(t, again["fired"])
	assert.Equal(t, 1, again["suppressed"])
}

// No version anywhere rolled out means no edge node reports: nothing looks stalled.
func TestWithoutEdgeReportsNoRolloutIsStalled(t *testing.T) {
	f := newFixture(t)
	f.rolloutPolicy(5)
	f.version("a", 1, time.Hour, false)

	out, err := f.Evaluate(t.Context(), f.who)
	require.NoError(t, err)
	assert.Empty(t, out["fired"])
}

func TestRolloutAlertFailures(t *testing.T) {
	for n, reached := 1, true; reached; n++ {
		f := newFixture(t)
		f.rolloutPolicy(1)
		f.version("a", 1, time.Hour, true)
		f.version("b", 1, time.Hour, false)
		f.sender.EXPECT().Deliver(any1, any1, any1).Return(true, "").Maybe()
		hit := f.records.FailNth(n)
		_, err := f.Evaluate(t.Context(), f.who)
		reached = hit()
		if reached {
			assert.Error(t, err)
		}
	}

	f := newFixture(t)
	f.rolloutPolicy(1)
	f.version("b", 1, time.Hour, false)
	f.version("a", 1, time.Hour, true)
	f.who = actiontest.Caller("viewer")
	_, err := f.Evaluate(t.Context(), f.who)
	assert.Equal(t, 403, actiontest.Status(err))
}
