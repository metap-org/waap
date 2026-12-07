package management

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestARecordValueOfAnotherTypeIsAbsent(t *testing.T) {
	r := Record{Data: map[string]json.RawMessage{
		"s": json.RawMessage(`"x"`),
		"n": json.RawMessage(`2`),
		"b": json.RawMessage(`true`),
	}}

	s, ok := r.Str("s")
	assert.True(t, ok)
	assert.Equal(t, "x", s)
	n, ok := r.Int64("n")
	assert.True(t, ok)
	assert.EqualValues(t, 2, n)
	b, ok := r.Bool("b")
	assert.True(t, ok && b)

	for _, field := range []string{"missing", "b"} {
		_, ok = r.Str(field)
		assert.False(t, ok, field)
		_, ok = r.Int64(field)
		assert.False(t, ok, field)
	}
	_, ok = r.Bool("missing")
	assert.False(t, ok)
	_, ok = r.Bool("s")
	assert.False(t, ok)
}

func TestATokenWithoutATenantGivesNone(t *testing.T) {
	for _, token := range []string{"", "a.b", "a.!!!.c", "a.bm90IGpzb24.c"} {
		assert.Empty(t, tenantFromToken(token), token)
	}
}
