package scan

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTheConfiguration(t *testing.T) {
	t.Setenv("SCANNER_TOKEN", "")
	_, err := Load()
	assert.Error(t, err, "no token")

	t.Setenv("SCANNER_TOKEN", "s3cret")
	t.Setenv("SCANNER_API_KEY", "")
	_, err = Load()
	assert.Error(t, err, "no API key")

	t.Setenv("SCANNER_API_KEY", "mk_x")
	t.Setenv("SCANNER_ENGINE", "magic")
	_, err = Load()
	assert.ErrorContains(t, err, "SCANNER_ENGINE")

	t.Setenv("SCANNER_ENGINE", "fixed")
	t.Setenv("SCAN_WORKERS", "0")
	_, err = Load()
	assert.Error(t, err)

	t.Setenv("SCAN_WORKERS", "")
	t.Setenv("PORT", "4300")
	cfg, err := Load()
	require.NoError(t, err)
	assert.Equal(t, "0.0.0.0:4300", cfg.Addr())
	assert.Equal(t, 10, cfg.Workers)
	assert.Equal(t, 15*time.Minute, cfg.Limits.Quick)
	assert.Equal(t, time.Hour, cfg.Limits.Full)

	r := cfg.Runner()
	assert.Equal(t, Fixed{}, r.Engine)
	assert.Equal(t, "mk_x", r.Reporter.(Callback).APIKey)
}
