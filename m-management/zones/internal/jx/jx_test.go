package jx

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReadingValues(t *testing.T) {
	s, ok := AsString(String("a"))
	assert.True(t, ok && s == "a")
	b, ok := AsBool(Bool(true))
	assert.True(t, ok && b)
	f, ok := AsFloat(json.RawMessage(`2`))
	assert.True(t, ok && f == 2)

	for _, raw := range []json.RawMessage{nil, json.RawMessage(`{}`)} {
		_, ok = AsString(raw)
		assert.False(t, ok)
		_, ok = AsBool(raw)
		assert.False(t, ok)
		_, ok = AsFloat(raw)
		assert.False(t, ok)
	}
}

func TestCloneDoesNotShareTheMap(t *testing.T) {
	data := action.Object{"a": String("1")}
	Clone(data)["b"] = String("2")
	assert.Len(t, data, 1)
}

func TestCount(t *testing.T) {
	records, who := &actiontest.Records{}, actiontest.Caller()
	records.Store("x", uuid.New(), nil)
	records.Store("x", uuid.New(), nil)
	n, err := Count(t.Context(), records, "x", nil, who)
	require.NoError(t, err)
	assert.EqualValues(t, 2, n)

	records.Listed = map[string][]action.Record{"x": {{}}} // a list that gives no total
	n, err = Count(t.Context(), records, "x", nil, who)
	require.NoError(t, err)
	assert.EqualValues(t, 1, n)

	records.FailReads("list", "x")
	_, err = Count(t.Context(), records, "x", nil, who)
	assert.ErrorIs(t, err, actiontest.ErrDown)
}
