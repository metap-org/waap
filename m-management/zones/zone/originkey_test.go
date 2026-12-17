package zone_test

import (
	"testing"

	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A new key goes into the slot the edge does not send, is answered once, and leaves the slot in use
// as it is.
func TestANewOriginKeyGoesIntoTheUnusedSlot(t *testing.T) {
	f := newFixture(t)

	first, err := f.NewOriginKey(t.Context(), f.who, f.id)
	require.NoError(t, err)
	assert.Equal(t, model.OriginKeySlotA, first.Slot, "no lock yet: slot A")
	assert.Empty(t, first.Active)
	assert.Len(t, first.Key, 43)
	assert.Equal(t, first.Key[39:], first.Hint)
	written := f.records.Written(model.Zones)
	assert.Equal(t, first.Key, written[model.FieldOriginKeyA])
	assert.Equal(t, first.Hint, written[model.FieldOriginKeyAHint])
	assert.NotContains(t, written, model.FieldOriginKeySlot, "the edge is not switched")

	f.store(map[string]any{
		"hostname":               "shop.example.com",
		model.FieldOriginKeyA:    first.Key,
		model.FieldOriginKeySlot: model.OriginKeySlotA,
	})
	next, err := f.NewOriginKey(t.Context(), f.who, f.id)
	require.NoError(t, err)
	assert.Equal(t, model.OriginKeySlotB, next.Slot)
	assert.Equal(t, model.OriginKeySlotA, next.Active)
	assert.NotEqual(t, first.Key, next.Key)

	f.store(map[string]any{"hostname": "shop.example.com", model.FieldOriginKeySlot: "b"})
	again, err := f.NewOriginKey(t.Context(), f.who, f.id)
	require.NoError(t, err)
	assert.Equal(t, model.OriginKeySlotA, again.Slot)
}

func TestANewOriginKeyNeedsTheZone(t *testing.T) {
	f := newFixture(t)
	f.records.FailReads("get", model.Zones)
	_, err := f.NewOriginKey(t.Context(), f.who, f.id)
	assert.ErrorIs(t, err, actiontest.ErrDown)

	f = newFixture(t)
	hit := f.records.FailNth(2) // the save
	_, err = f.NewOriginKey(t.Context(), f.who, f.id)
	require.True(t, hit())
	assert.ErrorIs(t, err, actiontest.ErrDown)
}
