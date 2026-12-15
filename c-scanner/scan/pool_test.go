package scan

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func id(n int) string { return fmt.Sprintf("6f1c3c5e-3d5f-4c62-9d6e-%012d", n) }

// blocking is an engine that holds every job until release is closed.
func blocking(started chan<- string, release <-chan struct{}) Engine {
	return engineFunc(func(ctx context.Context, job Job, _ func(Finding) error) error {
		started <- job.ScanJobID
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
}

func TestThePoolRunsBoundedWork(t *testing.T) {
	started, release := make(chan string, 10), make(chan struct{})
	rec := &recorder{}
	pool := NewPool(runner(blocking(started, release), rec), 1, 1)
	ctx, stop := context.WithCancel(t.Context())
	pool.Start(ctx)

	assert.Equal(t, Accepted, pool.Submit(job(id(1))))
	assert.Equal(t, id(1), <-started) // the one worker is busy with it
	assert.Equal(t, Duplicate, pool.Submit(job(id(1))), "still running")
	assert.Equal(t, Accepted, pool.Submit(job(id(2))))
	assert.Equal(t, Duplicate, pool.Submit(job(id(2))), "still queued")
	assert.Equal(t, Full, pool.Submit(job(id(3))))

	close(release)
	assert.Equal(t, id(2), <-started)
	require.Eventually(t, func() bool {
		batches, _ := rec.seen()
		return len(batches) == 2
	}, time.Second, time.Millisecond)
	assert.Equal(t, Accepted, pool.Submit(job(id(1))), "done: may run again")

	stop()
	pool.Wait()
	assert.Equal(t, Stopping, pool.Submit(job(id(4))))
}

// On the way down, a running job reports failed and a queued one abandoned.
func TestStoppingReportsEveryJobItHad(t *testing.T) {
	started := make(chan string, 10)
	rec := &recorder{}
	pool := NewPool(runner(blocking(started, nil), rec), 1, 5)
	ctx, stop := context.WithCancel(t.Context())
	pool.Start(ctx)
	require.Equal(t, Accepted, pool.Submit(job(id(1))))
	<-started
	require.Equal(t, Accepted, pool.Submit(job(id(2))))
	require.Equal(t, Accepted, pool.Submit(job(id(3))))

	stop()
	pool.Wait()
	batches, jobs := rec.seen()
	assert.ElementsMatch(t, []string{id(1), id(2), id(3)}, jobs)
	for _, b := range batches {
		assert.False(t, *b.Succeeded)
	}
}
