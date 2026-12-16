package config

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTheServiceAccountIsRequired(t *testing.T) {
	t.Setenv("CONTROL_SERVICE_EMAIL", "")
	t.Setenv("CONTROL_SERVICE_PASSWORD", "")
	_, err := Load()
	assert.ErrorContains(t, err, "CONTROL_SERVICE_EMAIL")

	t.Setenv("CONTROL_SERVICE_EMAIL", "svc@example.test")
	_, err = Load()
	assert.ErrorContains(t, err, "CONTROL_SERVICE_PASSWORD")
}

func TestDefaults(t *testing.T) {
	t.Setenv("CONTROL_SERVICE_EMAIL", "svc@example.test")
	t.Setenv("CONTROL_SERVICE_PASSWORD", "pw")

	cfg, err := Load()

	require.NoError(t, err)
	assert.Equal(t, "0.0.0.0:4100", cfg.Addr())
	assert.Equal(t, time.Minute, cfg.ResyncInterval)
	assert.Equal(t, 30*time.Second, cfg.RolloutInterval)
	assert.Equal(t, "waf.config-distributor", cfg.Queue)
	assert.Nil(t, cfg.IngestToken)
}
