package scannerpass

import (
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The signer in c-scanner is tested against the same vectors (../../contracts/scannerpass).
type vectors struct {
	Key   string `json:"key"`
	Cases []struct {
		Host   string `json:"host"`
		Expiry int64  `json:"expiry"`
		Pass   string `json:"pass"`
	} `json:"cases"`
}

func load(t *testing.T) vectors {
	raw, err := os.ReadFile("../../contracts/scannerpass/vectors.json")
	require.NoError(t, err)
	var v vectors
	require.NoError(t, json.Unmarshal(raw, &v))
	require.NotEmpty(t, v.Cases)
	return v
}

func TestThePassesTheScannerSignsAreValid(t *testing.T) {
	v := load(t)
	verifier := New([]string{"old-key", v.Key, " "})
	require.True(t, verifier.Enabled())
	for _, c := range v.Cases {
		now := time.Unix(c.Expiry, 0).Add(-time.Hour)
		assert.True(t, verifier.Valid(c.Pass, c.Host, now), c.Host)
		assert.True(
			t,
			verifier.Valid(c.Pass, strings.ToUpper(c.Host), now),
			"host case does not matter",
		)
		assert.False(t, verifier.Valid(c.Pass, "other."+c.Host, now), "another host")
		assert.False(t, verifier.Valid(c.Pass, c.Host, time.Unix(c.Expiry, 0)), "expired")
		assert.False(
			t,
			verifier.Valid(c.Pass, c.Host, time.Unix(c.Expiry, 0).Add(-MaxTTL-time.Second)),
			"expires too far ahead",
		)
		assert.False(t, New([]string{"wrong"}).Valid(c.Pass, c.Host, now), "another key")
	}
}

func TestMalformedPasses(t *testing.T) {
	v := load(t)
	c := v.Cases[0]
	now := time.Unix(c.Expiry, 0).Add(-time.Hour)
	verifier := New([]string{v.Key})
	parts := strings.Split(c.Pass, ".")
	for name, value := range map[string]string{
		"empty":   "",
		"parts":   "v1." + parts[1],
		"version": "v2." + parts[1] + "." + parts[2],
		"expiry":  "v1.soon." + parts[2],
		"mac":     "v1." + parts[1] + ".***",
		"moved":   "v1." + strconv.FormatInt(c.Expiry+1, 10) + "." + parts[2],
	} {
		assert.False(t, verifier.Valid(value, c.Host, now), name)
	}
	assert.False(t, New(nil).Enabled())
	assert.False(t, New(nil).Valid(c.Pass, c.Host, now), "no key, no pass")
}
