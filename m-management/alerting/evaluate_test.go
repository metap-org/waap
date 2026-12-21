package alerting_test

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// delivers makes every delivery answer ok.
func (f *fixture) delivers(ok bool) {
	f.sender.EXPECT().Deliver(any1, any1, any1).Return(ok, "detail")
}

// Counted per zone, never summed across zones.
func TestEvaluateFiresPerZone(t *testing.T) {
	f, now := newFixture(t), time.Now()
	f.policy(3)
	f.policy(
		0,
	) // a policy without a threshold never fires
	f.records.Store(
		model.AlertPolicies,
		uuid.New(),
		map[string]any{"enabled": true, "thresholdCount": 100},
	) // default window
	f.analyticsHas(
		seen(3, "a", "1.1.1.1", now),
		seen(2, "b", "1.1.1.1", now),
		seen(5, "c", "1.1.1.1", now.Add(-2*time.Hour)),
	)
	f.delivers(true)

	out, err := f.Evaluate(t.Context(), f.who)
	require.NoError(t, err)
	assert.Equal(t, 3, out["policiesEvaluated"])
	require.Len(t, out["fired"], 1)
	assert.Equal(t, "sent", f.records.Written(model.AlertNotifications)["deliveryStatus"])
	assert.Equal(t, "email", f.records.Written(model.AlertNotifications)["channel"])
}

func TestAFailedDeliveryIsStillRecorded(t *testing.T) {
	f := newFixture(t)
	id := f.policy(1)
	f.delivers(false)
	out, err := f.Test(t.Context(), f.who, id)
	require.NoError(t, err)
	assert.Equal(t, false, out["delivered"])
	assert.Equal(t, "failed", f.records.Written(model.AlertNotifications)["deliveryStatus"])
	assert.Equal(t, "detail", f.records.Written(model.AlertNotifications)["detail"])
}

func TestALongDetailIsCut(t *testing.T) {
	f := newFixture(t)
	f.sender.EXPECT().Deliver(any1, any1, any1).Return(false, strings.Repeat("é", 500))
	_, err := f.Test(t.Context(), f.who, f.policy(1))
	require.NoError(t, err)
	assert.Len(t, []rune(f.records.Written(model.AlertNotifications)["detail"].(string)), 200)
}

// Who cannot record a delivery cannot make one: the sender mock expects no call.
func TestNothingGoesOutThatCannotBeRecorded(t *testing.T) {
	f := newFixture(t)
	id := f.policy(1)
	f.analyticsHas(seen(2, "a", "1.1.1.1", time.Now()))
	f.who = actiontest.Caller("viewer")

	_, err := f.Test(t.Context(), f.who, id)
	assert.Equal(t, 403, actiontest.Status(err))
	_, err = f.Evaluate(t.Context(), f.who)
	assert.Equal(t, 403, actiontest.Status(err))

	f.policies.Err = actiontest.ErrDown
	_, err = f.Test(t.Context(), f.who, id)
	assert.ErrorIs(t, err, actiontest.ErrDown)
}

func TestAlertFailures(t *testing.T) {
	for n, reached := 1, true; reached; n++ {
		f := newFixture(t)
		id := f.policy(1)
		f.events.EXPECT().
			Recent(any1, any1, any1, any1).
			Return(seen(2, "a", "1.1.1.1", time.Now()), nil).
			Maybe()
		f.sender.EXPECT().Deliver(any1, any1, any1).Return(true, "").Maybe()
		hit := f.records.FailNth(n)
		_, evaluateErr := f.Evaluate(t.Context(), f.who)
		_, testErr := f.Test(t.Context(), f.who, id)
		reached = hit()
		if reached {
			assert.True(t, evaluateErr != nil || testErr != nil)
		}
	}

	f := newFixture(t)
	f.policy(1)
	f.events.EXPECT().Recent(any1, any1, any1, any1).Return(nil, actiontest.ErrDown)
	_, err := f.Evaluate(t.Context(), f.who)
	assert.ErrorIs(t, err, actiontest.ErrDown)
}

// A zone over the threshold is alerted once per window, not on every sweep.
func TestAZoneIsAlertedOncePerWindow(t *testing.T) {
	f := newFixture(t)
	f.policy(3)
	f.analyticsHas(seen(4, "a", "1.1.1.1", time.Now()))
	f.sender.EXPECT().Deliver(any1, any1, any1).Return(true, "detail").Once()

	out, err := f.Evaluate(t.Context(), f.who)
	require.NoError(t, err)
	require.Len(t, out["fired"], 1)
	assert.Equal(t, "a", f.records.Written(model.AlertNotifications)["zoneId"])

	again, err := f.Evaluate(t.Context(), f.who)
	require.NoError(t, err)
	assert.Empty(t, again["fired"], "the same zone, inside the same window")
	assert.Equal(t, 1, again["suppressed"])
}

// A notification whose time cannot be read does not silence the zone.
func TestAnUnreadableLastAlertDoesNotSuppress(t *testing.T) {
	f := newFixture(t)
	policy := f.policy(3)
	f.records.Store(model.AlertNotifications, uuid.New(), map[string]any{
		model.FieldAlertPolicyID: policy.String(),
		model.FieldZoneID:        "a",
		model.FieldTriggeredAt:   "not a time",
	})
	f.analyticsHas(seen(4, "a", "1.1.1.1", time.Now()))
	f.delivers(true)

	out, err := f.Evaluate(t.Context(), f.who)
	require.NoError(t, err)
	assert.Len(t, out["fired"], 1)
}

func TestATestAlertIsLimitedPerHour(t *testing.T) {
	f := newFixture(t)
	id := f.policy(1)
	f.sender.EXPECT().Deliver(any1, any1, any1).Return(true, "").Times(5)
	for range 5 {
		_, err := f.Test(t.Context(), f.who, id)
		require.NoError(t, err)
	}
	_, err := f.Test(t.Context(), f.who, id)
	assert.Equal(t, 429, actiontest.Status(err))
}
