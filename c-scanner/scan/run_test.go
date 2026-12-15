package scan

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func runner(engine Engine, reporter Reporter) Runner {
	return Runner{
		Engine:   engine,
		Reporter: reporter,
		Limits: Limits{
			Quick: time.Minute,
			Full:  time.Minute,
		},
	}
}

func TestAScanIsReportedInBatches(t *testing.T) {
	rec := &recorder{}
	runner(Fixed{Findings: findings(MaxBatch*2 + 3)}, rec).Run(t.Context(), job(jobID))
	batches, _ := rec.seen()
	require.Len(t, batches, 3)
	for _, b := range batches[:2] {
		assert.Len(t, b.Findings, MaxBatch)
		assert.True(t, b.More)
		assert.Nil(t, b.Succeeded)
	}
	last := batches[2]
	assert.Len(t, last.Findings, 3)
	assert.False(t, last.More)
	require.NotNil(t, last.Succeeded)
	assert.True(t, *last.Succeeded)
}

func TestAScanThatFailsIsReportedFailed(t *testing.T) {
	for name, engine := range map[string]Engine{
		"engine error": engineFunc(func(context.Context, Job, func(Finding) error) error {
			return errBoom
		}),
		// An engine that stops quietly when its time is up still ran out of time.
		"time limit": engineFunc(func(ctx context.Context, _ Job, _ func(Finding) error) error {
			<-ctx.Done()
			return nil
		}),
	} {
		rec := &recorder{}
		r := runner(engine, rec)
		r.Limits.Quick = time.Millisecond
		r.Run(t.Context(), job(jobID))
		batches, _ := rec.seen()
		require.Len(t, batches, 1, name)
		assert.False(t, *batches[0].Succeeded, name)
	}

	// A batch that cannot be delivered stops the scan; the end is still reported.
	rec := &recorder{fail: func(n int, _ Batch) error {
		if n == 1 {
			return errBoom
		}
		return nil
	}}
	runner(Fixed{Findings: findings(MaxBatch + 1)}, rec).Run(t.Context(), job(jobID))
	batches, _ := rec.seen()
	require.Len(t, batches, 2)
	assert.False(t, *batches[1].Succeeded)
}

func TestTheEndIsReportedEvenWhenTheContextEnded(t *testing.T) {
	rec := &recorder{}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	j := job(jobID)
	j.ScanType = FullScan
	runner(Fixed{}, rec).Run(ctx, j)
	runner(Fixed{}, rec).Abandon(ctx, j)
	batches, _ := rec.seen()
	require.Len(t, batches, 2)
	assert.False(t, *batches[0].Succeeded)
	assert.False(t, *batches[1].Succeeded)

	// A failed last report is logged; nothing else can be done.
	failing := &recorder{fail: func(int, Batch) error { return errBoom }}
	runner(Fixed{}, failing).Run(t.Context(), job(jobID))
	runner(Fixed{}, failing).Abandon(t.Context(), job(jobID))
	batches, _ = failing.seen()
	assert.Len(t, batches, 2)
}
