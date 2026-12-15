package scan

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOnlyTheJobManagementSendsIsValid(t *testing.T) {
	require.NoError(t, job(jobID).Validate())
	for name, change := range map[string]func(*Job){
		"id":       func(j *Job) { j.ScanJobID = "x" },
		"type":     func(j *Job) { j.ScanType = "deepScan" },
		"url":      func(j *Job) { j.Target = "https://shop.example.com" },
		"port":     func(j *Job) { j.Target = "shop.example.com:8080" },
		"ip":       func(j *Job) { j.Target = "10.0.0.1" },
		"one":      func(j *Job) { j.Target = "localhost" },
		"empty":    func(j *Job) { j.Target = "" },
		"long":     func(j *Job) { j.Target = strings.Repeat("a.", 130) + "com" },
		"label":    func(j *Job) { j.Target = strings.Repeat("a", 64) + ".com" },
		"dash":     func(j *Job) { j.Target = "-shop.example.com" },
		"dot":      func(j *Job) { j.Target = "shop..example.com" },
		"callback": func(j *Job) { j.CallbackPath = "/api/users" },
	} {
		j := job(jobID)
		change(&j)
		assert.ErrorIs(t, j.Validate(), ErrInvalidJob, name)
	}
	for _, scanType := range []string{FullScan, APIScan} {
		j := job(jobID)
		j.ScanType = scanType
		assert.NoError(t, j.Validate(), scanType)
	}
	j := job(jobID)
	j.Target = "API-1.Shop.example.com"
	assert.NoError(t, j.Validate())
}

func TestTheFixedEngine(t *testing.T) {
	var got []Finding
	engine := Fixed{Findings: findings(3)}
	require.NoError(t, engine.Scan(t.Context(), job(jobID), func(f Finding) error {
		got = append(got, f)
		return nil
	}))
	assert.Len(t, got, 3)

	err := engine.Scan(t.Context(), job(jobID), func(Finding) error { return errBoom })
	assert.ErrorIs(t, err, errBoom)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	assert.ErrorIs(t, engine.Scan(ctx, job(jobID), nil), context.Canceled)
}
