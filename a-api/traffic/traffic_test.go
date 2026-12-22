package traffic_test

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/kit/scope"
	"github.com/metap-org/waap/a-api/traffic"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var now = time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)

func TestValidate(t *testing.T) {
	zone := uuid.NewString()
	row, err := traffic.Count{ZoneID: zone, Day: "2026-12-22", Requests: 42}.Validate(now)
	require.NoError(t, err)
	assert.Equal(t, traffic.Row{
		ZoneID:   zone,
		Day:      time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC),
		Requests: 42,
	}, row)

	_, err = traffic.Count{ZoneID: "x", Day: "22/12", Requests: 0}.Validate(now)
	for _, want := range []string{"zoneId", "day must", "requests"} {
		assert.ErrorContains(t, err, want)
	}
	_, err = traffic.Count{ZoneID: zone, Day: "2027-01-05", Requests: 1}.Validate(now)
	assert.ErrorContains(t, err, "future")
}

func TestPlanTotalIsScoped(t *testing.T) {
	zone := uuid.NewString()
	st, err := traffic.PlanTotal(
		"db.zone_requests",
		scope.All().Limit("zone", zone, "other"),
		zone,
		now,
	)
	require.NoError(t, err)
	assert.Equal(
		t,
		"SELECT toInt64(sum(requests)) FROM db.zone_requests WHERE zone_id = ? AND day >= ? AND zone_id IN (?, ?)",
		st.SQL,
	)
	assert.Equal(t, []any{zone, "2026-12-22", zone, "other"}, st.Args)

	st, err = traffic.PlanTotal("t", scope.All().Limit("zone", "other"), zone, now)
	require.NoError(t, err)
	assert.True(t, st.Empty, "a zone the caller may not read totals nothing")

	st, err = traffic.PlanTotal("t", scope.All().Limit("zone"), zone, now)
	require.NoError(t, err)
	assert.True(t, st.Empty)

	_, err = traffic.PlanTotal("t", scope.Scope{}, zone, now)
	assert.Error(t, err, "the zero scope is refused")
}
