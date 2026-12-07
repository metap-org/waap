package ruleset

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestUnderAttackAppliesUntilItEndsOnAnActiveZoneInEitherMode(t *testing.T) {
	now := time.Now()
	later, earlier := now.Add(time.Minute), now.Add(-time.Second)
	on := CompiledZone{
		Status:           "active",
		ProtectionMode:   "monitor",
		UnderAttackUntil: &later,
	}
	assert.True(t, on.UnderAttack(now), "monitor mode does not switch it off")
	assert.False(t, on.UnderAttack(later), "over at its end time, with no new rule-set")

	over, paused, off := on, on, on
	over.UnderAttackUntil, paused.Status, off.UnderAttackUntil = &earlier, "paused", nil
	assert.False(t, over.UnderAttack(now))
	assert.False(t, paused.UnderAttack(now))
	assert.False(t, off.UnderAttack(now))
}
