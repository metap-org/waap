package events

import (
	"encoding/base64"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/metap-org/metap/pkg/kit/scope"
)

func TestEveryFieldOfAnEventIsBounded(t *testing.T) {
	long := strings.Repeat("a", maxPathLen+1)
	for want, in := range map[string]Incoming{
		"zoneId is required":             {ZoneID: long},
		"triggeredBy must be":            {TriggeredBy: "x"},
		"triggeredById is required":      {TriggeredByID: long},
		"triggeredByName is longer":      {TriggeredByName: &long},
		"requestPath is longer":          {RequestPath: long},
		"rayId is longer":                {RayID: long},
		"occurredAt must be an RFC 3339": {OccurredAt: "yesterday"},
	} {
		_, err := in.Validate(time.Now())
		assert.ErrorContains(t, err, want)
	}
}

func TestARuleNameIsKept(t *testing.T) {
	in, name := validIncoming(), "Block admin"
	in.TriggeredByName = &name

	e, err := in.Validate(now)

	require.NoError(t, err)
	assert.Equal(t, name, e.TriggeredByName)
}

func TestMalformedCursorsAreRefused(t *testing.T) {
	encode := func(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }
	for _, cursor := range []string{
		"!!!",
		encode("no separator"),
		encode("soon|" + uuid.NewString()),
		encode("1|not-an-id"),
	} {
		_, err := PlanList("t", scope.All(), ListQuery{Cursor: cursor})
		assert.ErrorContains(t, err, "malformed cursor", cursor)
	}
}

func TestATimeRangeAndALimit(t *testing.T) {
	until := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)

	plan, err := PlanList("t", scope.All(), ListQuery{
		Range: TimeRange{Until: &until},
		Limit: MaxListLimit + 50,
	})

	require.NoError(t, err)
	assert.Contains(t, plan.SQL, "occurred_at < ")
	assert.Equal(t, MaxListLimit, plan.Limit)
	_, err = ParseTimeRange("", "later")
	assert.ErrorContains(t, err, "until must be")
}

func TestRefusedAggregates(t *testing.T) {
	for want, q := range map[string]AggregateQuery{
		"timeField must be":  {TimeField: "ingestedAt"},
		"at most 10 metrics": {Metrics: make([]string, maxMetrics+1)},
		"unknown bucket":     {Bucket: "year"},
		"cannot group by":    {GroupBy: "id"},
		"unsupported metric": {Metrics: []string{"sum:action"}},
		"unknown field":      {Metrics: []string{"count:id"}},
		"cannot filter on":   {Filters: map[string]string{"id": "x"}},
		"since must be":      {Since: "soon"},
	} {
		_, err := PlanAggregate("t", scope.All(), q)
		assert.ErrorContains(t, err, want)
		var invalid *InvalidQueryError
		assert.ErrorAs(t, err, &invalid, want)
	}
}

func TestEveryPlannerRefusesTheZeroScope(t *testing.T) {
	_, err := PlanList("t", scope.Scope{}, ListQuery{})
	assert.Error(t, err)
	_, err = PlanGet("t", scope.Scope{}, uuid.New())
	assert.Error(t, err)
	_, err = PlanAggregate("t", scope.Scope{}, AggregateQuery{})
	assert.Error(t, err)
}
