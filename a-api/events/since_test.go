package events

import (
	"testing"

	"github.com/metap-org/metap/pkg/kit/scope"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The other side of management's model.ZoneSince: a zone that came from another account is read from
// that moment on, every other zone in full.
func TestAZoneIsReadSinceItCameFromAnotherAccount(t *testing.T) {
	list := func(zones ...string) ListPlan {
		p, err := PlanList("e", scope.All().Limit("zone", zones...), ListQuery{})
		require.NoError(t, err)
		return p
	}
	mixed := list("a", "b@1700000000000", "c")
	assert.Contains(t, mixed.SQL, "1 = 1 AND (zone_id IN (?, ?) OR "+
		"(zone_id = ? AND occurred_at >= "+tsParam+")) ORDER BY")
	assert.Equal(t, []any{"a", "c", "b", int64(1700000000000)}, mixed.Args)

	alone := list("b@1700000000000")
	assert.Contains(
		t,
		alone.SQL,
		"1 = 1 AND (zone_id = ? AND occurred_at >= "+tsParam+") ORDER BY",
	)

	broken := list("b@yesterday")
	assert.Contains(t, broken.SQL, "1 = 1 AND 1 = 0 ", "not a moment: nothing is readable")
	assert.Empty(t, broken.Args)
}
