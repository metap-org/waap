package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

// a-api/events pins the same form on its side.
func TestZoneSince(t *testing.T) {
	assert.Equal(t, "z@1700000000000", ZoneSince("z", time.UnixMilli(1700000000000)))
}

func TestZoneHistoryID(t *testing.T) {
	assert.Equal(t, "account/zone", ZoneHistoryID("account", "zone"))
}
