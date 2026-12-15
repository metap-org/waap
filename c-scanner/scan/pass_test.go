package scan

import (
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The edge checks passes against the same vectors (e-edge/scannerpass).
func TestThePassMatchesTheContract(t *testing.T) {
	raw, err := os.ReadFile("../../contracts/scannerpass/vectors.json")
	require.NoError(t, err)
	var v struct {
		Key   string `json:"key"`
		Cases []struct {
			Host   string `json:"host"`
			Expiry int64  `json:"expiry"`
			Pass   string `json:"pass"`
		} `json:"cases"`
	}
	require.NoError(t, json.Unmarshal(raw, &v))
	require.NotEmpty(t, v.Cases)
	for _, c := range v.Cases {
		assert.Equal(t, c.Pass, SignPass(v.Key, c.Host, time.Unix(c.Expiry, 0)), c.Host)
	}
}

func TestAPassOutlivesItsScanWithinWhatTheEdgeTakes(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	assert.Equal(t, now.Add(20*time.Minute), passExpiry(now, now.Add(15*time.Minute), true))
	limit := now.Add(passMaxTTL - time.Minute)
	assert.Equal(t, limit, passExpiry(now, now.Add(3*time.Hour), true), "a longer scan")
	assert.Equal(t, limit, passExpiry(now, time.Time{}, false), "no deadline")
}
